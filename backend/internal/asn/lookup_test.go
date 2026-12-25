package asn

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLookupIP2ASN(t *testing.T) {
	db := New("", "", nil)
	sample := strings.Join([]string{
		"59.38.104.0\t59.38.111.255\t4134\tCN\tCHINANET-BACKBONE - No.31,Jin-rong Street",
		"59.43.0.0\t59.43.255.255\t0\tNone\tNot routed",
		"107.149.63.0\t107.149.68.255\t54600\tUS\tPEG-SV - PEG TECH INC",
		"2606:4700:4700::\t2606:4700:47ff:ffff:ffff:ffff:ffff:ffff\t13335\tUS\tCLOUDFLARENET",
	}, "\n")
	if err := db.LoadTSV(strings.NewReader(sample)); err != nil {
		t.Fatalf("LoadTSV failed: %v", err)
	}

	// Unrouted prefixes must NOT be hardcoded; they fall through to upstream RIPEstat IRR/WHOIS.
	if _, ok := db.Lookup("59.43.189.217"); ok {
		t.Fatalf("expected unrouted 59.43.189.217 to miss ip2asn without hardcoded override")
	}

	ct163, ok := db.Lookup("59.38.104.106")
	if !ok || ct163.ASN != "AS4134" || ct163.Country != "CN" || ct163.Source != "ip2asn" {
		t.Fatalf("unexpected 163 lookup: ok=%v info=%+v", ok, ct163)
	}

	peg, ok := db.Lookup("107.149.65.62")
	if !ok || peg.ASN != "AS54600" || peg.Country != "US" || peg.Source != "ip2asn" {
		t.Fatalf("unexpected IPv4 ip2asn lookup: ok=%v info=%+v", ok, peg)
	}

	cf, ok := db.Lookup("2606:4700:4700::1111")
	if !ok || cf.ASN != "AS13335" || cf.Source != "ip2asn" {
		t.Fatalf("unexpected IPv6 ip2asn lookup: ok=%v info=%+v", ok, cf)
	}
}

func TestRIPEStatIRRFallbackAndBackboneDetection(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Query().Get("resource") {
		case "59.43.189.217":
			_, _ = w.Write([]byte(`{"data":{"records":[[{"key":"netname","value":"CN2-BB"},{"key":"descr","value":"Chinatelecom Next Carrying Network backbone"}]],"irr_records":[[{"key":"route","value":"59.43.0.0/16"},{"key":"descr","value":"Chinatelecom Next Carrying Network backbone"},{"key":"origin","value":"4809"}]]}}`))
		case "218.30.49.65":
			_, _ = w.Write([]byte(`{"data":{"records":[[{"key":"netname","value":"CHINANET-US-POP"},{"key":"descr","value":"Chinanet POP in American"}]],"irr_records":[[{"key":"route","value":"218.30.0.0/15"},{"key":"origin","value":"4134"}]]}}`))
		case "240e:3b7:3cc0:f30:c4de:7b59:de37:7":
			_, _ = w.Write([]byte(`{"data":{"records":[[{"key":"netname","value":"CT-IPV6-BROADBAND-ADDRESS"},{"key":"descr","value":"Chinatelecom IPv6 address for fixed broadband"}]],"irr_records":[[{"key":"route6","value":"240e::/20"},{"key":"origin","value":"4134"}],[{"key":"route6","value":"240e:3b7::/32"},{"key":"origin","value":"134774"}]]}}`))
		default:
			_, _ = w.Write([]byte(`{"data":{"records":[],"irr_records":[]}}`))
		}
	}))
	defer srv.Close()

	db := New("", "", nil)
	db.ripeStatAPI = srv.URL + "/?resource="
	if err := db.LoadASNCatalogCSV(strings.NewReader(strings.Join([]string{
		"asn,name,class,cc",
		"AS4809,China Telecom Next Generation Carrier Network,Carrier,CN",
		"AS4134,China Telecom Backbone,Carrier,CN",
		"AS2914,\"NTT America, Inc.\",T1,US",
		"AS3356,Lumen (Level 3),T1,US",
		"AS134774,CHINANET Guangdong province Shenzhen MAN network,Unknown,CN",
	}, "\n"))); err != nil {
		t.Fatalf("LoadASNCatalogCSV failed: %v", err)
	}
	if ntt, ok := db.LookupASNMeta("AS2914"); !ok || ntt.Name != "NTT America, Inc." || ntt.Class != "T1" {
		t.Fatalf("unexpected NTT ASN meta: ok=%v meta=%+v", ok, ntt)
	}
	if lumen, ok := db.LookupASNMeta("3356"); !ok || lumen.Name != "Lumen (Level 3)" || lumen.Class != "T1" {
		t.Fatalf("unexpected Lumen ASN meta: ok=%v meta=%+v", ok, lumen)
	}

	trace := map[string]any{
		"hops": []any{
			map[string]any{"hop": 1, "ip": "59.43.189.217"},
			map[string]any{"hop": 2, "ip": "218.30.49.65"},
			map[string]any{"hop": 3, "ip": "240e:3b7:3cc0:f30:c4de:7b59:de37:7"},
		},
	}
	db.EnrichTrace(trace)
	hops := trace["hops"].([]any)
	h0 := hops[0].(map[string]any)
	h1 := hops[1].(map[string]any)
	h2 := hops[2].(map[string]any)
	if h0["asn"] != "AS4809" || h0["asn_source"] != "ripestat-irr" || h0["carrier"] != "China Telecom Next Generation Carrier Network" || h0["asn_class"] != "Carrier" {
		t.Fatalf("unexpected CN2 RIPEstat enrichment: %+v", h0)
	}
	if _, hasCountry := h0["country"]; hasCountry {
		t.Fatalf("expected no hardcoded country from RIPEstat WHOIS, got %+v", h0)
	}
	if h1["asn"] != "AS4134" || h1["netname"] != "CHINANET-US-POP" || h1["carrier"] != "China Telecom Backbone" || h1["asn_class"] != "Carrier" {
		t.Fatalf("unexpected US-POP RIPEstat enrichment: %+v", h1)
	}
	if _, hasCountry := h1["country"]; hasCountry {
		t.Fatalf("expected US-POP hop to not be stamped CN, got %+v", h1)
	}
	if h2["asn"] != "AS134774" || h2["netname"] != "CT-IPV6-BROADBAND-ADDRESS" || h2["carrier"] != "CHINANET Guangdong province Shenzhen MAN network" {
		t.Fatalf("expected most-specific route6 AS134774, got %+v", h2)
	}
	if hits.Load() != 3 {
		t.Fatalf("expected 3 RIPEstat hits, got %d", hits.Load())
	}
	// Repeat must serve from cache.
	db.EnrichTrace(trace)
	if hits.Load() != 3 {
		t.Fatalf("expected cached RIPEstat lookup (still 3 hits), got %d", hits.Load())
	}
}

func TestIPMapLookupAndEnrichTrace(t *testing.T) {
	db := New("", "", nil)
	csvData := strings.Join([]string{
		"202.97.93.89/32,GUANGZHOU-CN-30-WS0E,Guangzhou,Guangdong,China,CN,CHN,23.11667,113.25,38",
		"59.43.186.213/32,BEIJING-CN-OLD,Beijing,Beijing,China,CN,CHN,39.9,116.4,10",
		"59.43.186.213/32,LOS_ANGELES-US-CA-9Q5C,Los Angeles,California,United States,US,USA,34.05223,-118.24368,36",
		"218.30.49.66/32,LOS_ANGELES-US-CA-9Q5C,Los Angeles,California,United States,US,USA,34.05223,-118.24368,36.5",
		"192.168.199.5/32,JAKARTA-ID,Jakarta,Jakarta Raya,Indonesia,ID,IDN,-6.2,106.8,45",
	}, "\n")
	if err := db.LoadIPMapCSV(strings.NewReader(csvData)); err != nil {
		t.Fatalf("LoadIPMapCSV failed: %v", err)
	}

	if _, ok := db.LookupRegion("192.168.199.5"); ok {
		t.Fatalf("expected private IP 192.168.199.5 to be skipped")
	}

	cn2, ok := db.LookupRegion("59.43.186.213")
	if !ok || cn2.City != "Los Angeles" || cn2.Province != "California" || cn2.CountryCode != "US" {
		t.Fatalf("unexpected CN2 IPmap lookup: ok=%v reg=%+v", ok, cn2)
	}

	trace := map[string]any{
		"hops": []any{
			map[string]any{"hop": 1, "ip": "59.43.186.213"},
			map[string]any{"hop": 2, "ip": "202.97.93.89"},
			map[string]any{"hop": 3, "ip": "218.30.49.66"},
		},
	}
	db.EnrichTrace(trace)
	hops := trace["hops"].([]any)
	h0 := hops[0].(map[string]any)
	h1 := hops[1].(map[string]any)
	h2 := hops[2].(map[string]any)
	if h0["country"] != "US" || h0["city"] != "Los Angeles" || h0["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected LAX hop, got %+v", h0)
	}
	if h1["country"] != "CN" || h1["city"] != "Guangzhou" || h1["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected CAN hop, got %+v", h1)
	}
	if h2["country"] != "US" || h2["city"] != "Los Angeles" || h2["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected LAX hop, got %+v", h2)
	}
}

func TestIPMapOnlineFallbackNoClientParamAndCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.RawQuery != "" {
			t.Errorf("expected no query string (no ?client=), got %q", r.URL.RawQuery)
		}
		if r.URL.Path == "/59.43.186.213" {
			_, _ = w.Write([]byte(`{"locations":[{"cityName":"Los Angeles","stateName":"California","countryName":"United States","countryCodeAlpha2":"US"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"locations":[]}`))
	}))
	defer srv.Close()

	db := New("", "", nil)
	db.ipmapAPI = srv.URL + "/"

	trace := map[string]any{
		"hops": []any{
			map[string]any{"hop": 1, "ip": "59.43.186.213"},
			map[string]any{"hop": 2, "ip": "59.43.186.213"},
		},
	}
	db.EnrichTrace(trace)
	hops := trace["hops"].([]any)
	h0 := hops[0].(map[string]any)
	if h0["city"] != "Los Angeles" || h0["country"] != "US" || h0["region_source"] != "ripe-ipmap-api" {
		t.Fatalf("unexpected online fallback hop: %+v", h0)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected deduplicated online call (1 hit), got %d", hits.Load())
	}
	db.EnrichTrace(trace)
	if hits.Load() != 1 {
		t.Fatalf("expected cached lookup (still 1 hit), got %d", hits.Load())
	}
}

func TestLookupTargetsDNSAndBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("resource") == "59.43.189.217" {
			_, _ = w.Write([]byte(`{"data":{"records":[[{"key":"netname","value":"CN2-BB"},{"key":"descr","value":"Chinatelecom Next Carrying Network backbone"}]],"irr_records":[[{"key":"route","value":"59.43.0.0/16"},{"key":"origin","value":"4809"}]]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"records":[],"irr_records":[]}}`))
	}))
	defer srv.Close()

	db := New("", "", nil)
	db.ripeStatAPI = srv.URL + "/?resource="
	if err := db.LoadASNCatalogCSV(strings.NewReader(strings.Join([]string{
		"asn,name,class,cc",
		"AS4809,China Telecom Next Generation Carrier Network,Carrier,CN",
		"AS4134,China Telecom Backbone,Carrier,CN",
		"AS2914,\"NTT America, Inc.\",T1,US",
		"AS3356,Lumen (Level 3),T1,US",
		"AS134774,CHINANET Guangdong province Shenzhen MAN network,Unknown,CN",
	}, "\n"))); err != nil {
		t.Fatalf("LoadASNCatalogCSV failed: %v", err)
	}
	if ntt, ok := db.LookupASNMeta("AS2914"); !ok || ntt.Name != "NTT America, Inc." || ntt.Class != "T1" {
		t.Fatalf("unexpected NTT ASN meta: ok=%v meta=%+v", ok, ntt)
	}
	if lumen, ok := db.LookupASNMeta("3356"); !ok || lumen.Name != "Lumen (Level 3)" || lumen.Class != "T1" {
		t.Fatalf("unexpected Lumen ASN meta: ok=%v meta=%+v", ok, lumen)
	}

	results := db.LookupTargets(context.Background(), []string{"59.43.189.217", "10.0.0.1", "localhost"})
	if len(results) < 3 {
		t.Fatalf("expected at least 3 results, got %+v", results)
	}
	var gotCN2, gotPriv, gotLocalhost bool
	for _, r := range results {
		if r.IP == "59.43.189.217" && r.ASN == "AS4809" && r.NetName == "CN2-BB" && r.Country == "" {
			gotCN2 = true
		}
		if r.IP == "10.0.0.1" && r.Private {
			gotPriv = true
		}
		if r.ResolvedFrom == "localhost" && r.Private {
			gotLocalhost = true
		}
	}
	if !gotCN2 || !gotPriv || !gotLocalhost {
		t.Fatalf("unexpected LookupTargets results: %+v", results)
	}
}

func TestMMDBExtractionAndRegionAlt(t *testing.T) {
	// High-confidence GeoLite2-City with zh-CN names.
	geoRaw := map[string]any{
		"country":      map[string]any{"iso_code": "CN", "names": map[string]any{"en": "China", "zh-CN": "中国"}},
		"subdivisions": []any{map[string]any{"names": map[string]any{"en": "Guangdong", "zh-CN": "广东"}}},
		"city":         map[string]any{"names": map[string]any{"en": "Guangzhou", "zh-CN": "广州市"}},
		"location":     map[string]any{"accuracy_radius": uint64(20)},
	}
	reg, meta, ok := extractMMDBCity(geoRaw, "geolite2-city", true)
	if !ok || reg.CountryCode != "CN" || reg.Province != "广东" || reg.City != "广州市" || meta.AccuracyRadiusKM != 20 || !meta.HasSubOrCity {
		t.Fatalf("unexpected GeoLite2 extraction: ok=%v reg=%+v meta=%+v", ok, reg, meta)
	}

	// Merged-IP nested ASN + proxy flags extraction.
	mergedRaw := map[string]any{
		"country": map[string]any{"iso_code": "US", "names": map[string]any{"en": "United States", "zh-CN": "美国"}},
		"asn": map[string]any{
			"autonomous_system_number":       uint64(13335),
			"autonomous_system_organization": "Cloudflare, Inc.",
		},
		"proxy": map[string]any{"is_cdn": true, "is_hosting": true, "is_vpn": false},
	}
	asnInfo, ok := extractMMDBASN(mergedRaw, "merged-ip")
	if !ok || asnInfo.ASN != "AS13335" || asnInfo.Country != "US" || asnInfo.Source != "merged-ip" {
		t.Fatalf("unexpected Merged-IP ASN extraction: ok=%v info=%+v", ok, asnInfo)
	}
	flags := extractMMDBProxyFlags(mergedRaw)
	if !hasFlag(flags, "cdn") || !hasFlag(flags, "hosting") || hasFlag(flags, "vpn") {
		t.Fatalf("unexpected proxy flags: %+v", flags)
	}

	// Disagreement formatting: omit city noise when primary is country-only or same city in another language.
	primaryCountryOnly := Region{CountryCode: "CN", Label: "中国", Source: "merged-ip"}
	dbipBeijing := Region{CountryCode: "CN", City: "Beijing", cityEN: "Beijing", Label: "China Beijing", Source: "dbip-lite"}
	if got := buildRegionAlt(primaryCountryOnly, dbipBeijing, true, Region{}, false); got != "" {
		t.Fatalf("expected empty region_alt for country-only CN vs Beijing, got %q", got)
	}
	primaryGZ := Region{CountryCode: "CN", City: "广州市", cityEN: "Guangzhou", Label: "中国 广东 广州市", Source: "geolite2-city"}
	mergedGZ := Region{CountryCode: "CN", City: "广州", cityEN: "Guangzhou", Label: "中国 广东 广州", Source: "merged-ip"}
	dbipGZ := Region{CountryCode: "CN", City: "Guangzhou", cityEN: "Guangzhou", Label: "China Guangdong Guangzhou", Source: "dbip-lite"}
	if got := buildRegionAlt(primaryGZ, mergedGZ, true, dbipGZ, true); got != "" {
		t.Fatalf("expected empty region_alt for same city in zh/en, got %q", got)
	}
	primaryUS := Region{CountryCode: "US", Label: "美国", Source: "merged-ip"}
	dbipAR := Region{CountryCode: "AR", City: "Buenos Aires", cityEN: "Buenos Aires", Label: "Argentina Buenos Aires", Source: "dbip-lite"}
	if got := buildRegionAlt(primaryUS, dbipAR, true, Region{}, false); got != "dbip-lite: Argentina Buenos Aires" {
		t.Fatalf("unexpected country diff region_alt: %q", got)
	}

	// Backbones detected by netname even if descr omits "backbone".
	if !detectBackbone("CHINANET-BB", "") {
		t.Fatalf("expected CHINANET-BB to be detected as backbone")
	}
	if detectBackbone("CHINANET-GD", "CHINANET Guangdong province network") {
		t.Fatalf("expected provincial CHINANET-GD not to be marked as backbone")
	}
}

func TestRIPEStatRetryOnTransientError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"records":[[{"key":"netname","value":"CHINANET-BB"},{"key":"descr","value":"CHINANET backbone network"}]],"irr_records":[[{"key":"route","value":"202.97.0.0/16"},{"key":"origin","value":"4134"}]]}}`))
	}))
	defer srv.Close()

	db := New("", "", nil)
	db.ripeStatAPI = srv.URL + "/?resource="
	info, ok := db.lookupRIPEStat(context.Background(), "202.97.93.81")
	if !ok || info.ASN != "AS4134" || !info.IsBackbone {
		t.Fatalf("expected retry to succeed with backbone flag, got ok=%v info=%+v", ok, info)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 transient failure + 1 success), got %d", attempts.Load())
	}
}
