package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBootGuardRollbackAfterMaxAttempts(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "moshiro-backend")
	prev := bin + ".prev"
	if err := os.WriteFile(bin, []byte("broken-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prev, []byte("good-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MarkPendingUpdate(bin, "v0.2.0"); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 3; i++ {
		rolled, _, err := CheckBootGuard(bin, "", 3)
		if err != nil {
			t.Fatal(err)
		}
		if rolled {
			t.Fatalf("unexpected rollback on attempt %d", i)
		}
	}

	// 4th attempt exceeds maxAttempts=3 -> auto rollback.
	rolled, target, err := CheckBootGuard(bin, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !rolled || target != "v0.2.0" {
		t.Fatalf("expected rollback for v0.2.0, got rolled=%v target=%q", rolled, target)
	}
	got, _ := os.ReadFile(bin)
	if string(got) != "good-v1" {
		t.Fatalf("expected good-v1 after rollback, got %q", string(got))
	}
	if _, err := os.Stat(markerPath(bin)); !os.IsNotExist(err) {
		t.Fatal("expected pending update marker to be removed after rollback")
	}
}
