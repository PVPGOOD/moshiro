package console

import (
	"testing"

	"moshiro/backend/internal/agent"
)

func TestStripTraceSummaryPreservesRawHops(t *testing.T) {
	res := &agent.DiagResult{
		Kind:    agent.DiagTrace,
		Target:  "113.88.78.94",
		Success: true,
		Trace: map[string]any{
			"protocol_used": "icmp",
			"total_hops":    3,
			"as_path":       []string{"AS54600", "AS4134"},
			"summary":       "3 跳 · AS54600[US] → AS4134(中国电信 163)",
			"hops": []map[string]any{
				{"hop": 1, "ip": "107.149.65.62", "asn": "AS54600", "country": "US"},
				{"hop": 2, "ip": "59.43.189.217", "asn": "", "carrier": "中国电信 CN2"},
				{"hop": 3, "ip": "218.30.49.65", "asn": "AS4134", "carrier": "中国电信 163"},
			},
		},
	}

	stripTraceSummary(res)

	if _, exists := res.Trace["summary"]; exists {
		t.Fatalf("expected summary to be stripped, got %v", res.Trace["summary"])
	}
	if _, exists := res.Trace["as_path"]; exists {
		t.Fatalf("expected as_path to be stripped, got %v", res.Trace["as_path"])
	}
	hops, ok := res.Trace["hops"].([]map[string]any)
	if !ok || len(hops) != 3 {
		t.Fatalf("expected 3 raw hops preserved, got %#v", res.Trace["hops"])
	}
	if hops[1]["ip"] != "59.43.189.217" || hops[1]["carrier"] != "中国电信 CN2" {
		t.Fatalf("expected CN2 hop preserved verbatim, got %#v", hops[1])
	}
	if res.Trace["protocol_used"] != "icmp" || res.Trace["total_hops"] != 3 {
		t.Fatalf("expected trace metadata preserved verbatim, got %#v", res.Trace)
	}

	// Nil-safe check
	stripTraceSummary(nil)
	stripTraceSummary(&agent.DiagResult{})
}
