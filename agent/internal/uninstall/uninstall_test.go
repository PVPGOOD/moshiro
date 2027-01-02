package uninstall

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunRemovesBinaries(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "moshiro-agent")
	for _, p := range []string{binPath, binPath + ".bak", binPath + ".prev"} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := Run(Options{
		BinaryPath:  binPath,
		SkipService: true,
		Logf:        func(string, ...any) {},
	}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{binPath, binPath + ".bak", binPath + ".prev"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, stat err=%v", p, err)
		}
	}
}
