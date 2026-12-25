package console

import (
	"context"
	"strings"
	"testing"
)

func TestRunDNSLookupLocalAndPTR(t *testing.T) {
	results := runDNSLookup(context.Background(), []string{"localhost", "127.0.0.1", "localhost"}, "ALL")
	if len(results) != 2 {
		t.Fatalf("expected deduplicated 2 results, got %+v", results)
	}
	if results[0].Query != "localhost" || results[0].Type != "ALL" {
		t.Fatalf("unexpected localhost result: %+v", results[0])
	}
	var hasLoopback bool
	for _, rec := range results[0].Records {
		if strings.HasSuffix(rec, ":127.0.0.1") || strings.HasSuffix(rec, ":::1") {
			hasLoopback = true
		}
	}
	if !hasLoopback {
		t.Fatalf("expected loopback A/AAAA for localhost, got %+v", results[0])
	}
	if results[1].Type != "PTR" {
		t.Fatalf("expected IP input to switch to PTR automatically, got %+v", results[1])
	}
}
