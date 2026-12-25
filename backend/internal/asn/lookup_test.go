package asn

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLookupOverridesAndIP2ASN(t *testing.T) {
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

	// CN2 override must supply AS4809 even though ip2asn marks 59.43.0.0/16 as unrouted.
	cn2, ok := db.Lookup("59.43.189.217")
	if !ok || cn2.ASN != "AS4809" || cn2.Carrier != "中国电信 CN2" || cn2.Source != "override" {
		t.Fatalf("unexpected CN2 lookup: ok=%v info=%+v", ok, cn2)
	}

	// 59.38.104.106 must be ordinary China Telecom 163 (AS4134), NOT CN2.
	ct163, ok := db.Lookup("59.38.104.106")
	if !ok || ct163.ASN != "AS4134" || ct163.Carrier != "中国电信 163" {
		t.Fatalf("unexpected 163 lookup: ok=%v info=%+v", ok, ct163)
	}

	// Standard IPv4 lookup from ip2asn.
	peg, ok := db.Lookup("107.149.65.62")
	if !ok || peg.ASN != "AS54600" || peg.Country != "US" || peg.Source != "ip2asn" {
		t.Fatalf("unexpected IPv4 ip2asn lookup: ok=%v info=%+v", ok, peg)
	}

	// Standard IPv6 lookup from ip2asn.
	cf, ok := db.Lookup("2606:4700:4700::1111")
	if !ok || cf.ASN != "AS13335" || cf.Carrier != "Cloudflare" || cf.Source != "ip2asn" {
		t.Fatalf("unexpected IPv6 ip2asn lookup: ok=%v info=%+v", ok, cf)
	}

	// EnrichTrace fills missing fields and applies CN2 override cleanly.
	trace := map[string]any{
		"hops": []any{
			map[string]any{"hop": 1, "ip": "59.43.189.217", "asn": ""},
			map[string]any{"hop": 2, "ip": "107.149.65.62", "asn": ""},
		},
	}
	db.EnrichTrace(trace)
	hops := trace["hops"].([]any)
	h0 := hops[0].(map[string]any)
	h1 := hops[1].(map[string]any)
	if h0["asn"] != "AS4809" || h0["asn_source"] != "override" {
		t.Fatalf("expected hop 1 enriched with AS4809 override, got %+v", h0)
	}
	if h1["asn"] != "AS54600" || h1["asn_source"] != "ip2asn" {
		t.Fatalf("expected hop 2 enriched with AS54600 ip2asn, got %+v", h1)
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

	// Private IPs in RIPE dump must be skipped.
	if _, ok := db.LookupRegion("192.168.199.5"); ok {
		t.Fatalf("expected private IP 192.168.199.5 to be skipped")
	}

	// Higher-score Los Angeles entry must win over stale lower-score Beijing entry.
	cn2, ok := db.LookupRegion("59.43.186.213")
	if !ok || cn2.City != "Los Angeles" || cn2.Province != "California" || cn2.CountryCode != "US" {
		t.Fatalf("unexpected CN2 IPmap lookup: ok=%v reg=%+v", ok, cn2)
	}

	// Overseas CN2/163 PoPs must preserve RIPE IPmap's country ("US") even when ASN override says CN.
	trace := map[string]any{
		"hops": []any{
			map[string]any{"hop": 1, "ip": "59.43.186.213", "asn": ""},
			map[string]any{"hop": 2, "ip": "202.97.93.89", "asn": ""},
			map[string]any{"hop": 3, "ip": "218.30.49.66", "asn": ""},
		},
	}
	db.EnrichTrace(trace)
	hops := trace["hops"].([]any)
	h0 := hops[0].(map[string]any)
	h1 := hops[1].(map[string]any)
	h2 := hops[2].(map[string]any)
	if h0["asn"] != "AS4809" || h0["country"] != "US" || h0["city"] != "Los Angeles" || h0["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected CN2 LAX hop, got %+v", h0)
	}
	if h1["asn"] != "AS4134" || h1["country"] != "CN" || h1["city"] != "Guangzhou" || h1["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected 163 CAN hop, got %+v", h1)
	}
	if h2["asn"] != "AS4134" || h2["country"] != "US" || h2["city"] != "Los Angeles" || h2["region_source"] != "ripe-ipmap" {
		t.Fatalf("expected 163 LAX hop, got %+v", h2)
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
	// Second trace must hit in-memory cache without another HTTP request.
	db.EnrichTrace(trace)
	if hits.Load() != 1 {
		t.Fatalf("expected cached lookup (still 1 hit), got %d", hits.Load())
	}
}
