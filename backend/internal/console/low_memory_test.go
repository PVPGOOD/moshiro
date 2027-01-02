package console

import (
	"path/filepath"
	"testing"
)

func TestDisableASN(t *testing.T) {
	t.Setenv("MOSHIRO_DISABLE_ASN", "1")
	c, err := Open(filepath.Join(t.TempDir(), "test.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.agentHub.ASNDB() != nil || c.ClaimCode() == "" {
		t.Fatal("expected setup without an ASN database")
	}
}
