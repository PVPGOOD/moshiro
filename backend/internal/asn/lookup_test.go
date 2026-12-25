package asn

import (
	"strings"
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

func TestParseRegionString(t *testing.T) {
	r := ParseRegionString("中国|0|广东省|深圳市|电信")
	if r.Country != "中国" || r.Province != "广东省" || r.City != "深圳市" || r.ISP != "电信" {
		t.Fatalf("unexpected parsed region: %+v", r)
	}
	if r.Label != "中国 广东省 深圳市 电信" {
		t.Fatalf("unexpected label: %q", r.Label)
	}
	r2 := ParseRegionString("美国|0|加利福尼亚|圣何塞|0")
	if r2.ISP != "" || r2.Label != "美国 加利福尼亚 圣何塞" {
		t.Fatalf("unexpected US region: %+v", r2)
	}
}
