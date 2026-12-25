package uninstall

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunRemovesConfigAndBinaries(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "moshiro")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "agent.json")
	if err := os.WriteFile(cfgPath, []byte(`{"probe_port":19455}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath+".tmp", []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "moshiro-agent")
	for _, p := range []string{binPath, binPath + ".bak", binPath + ".prev"} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := Run(Options{
		ConfigPath:  cfgPath,
		BinaryPath:  binPath,
		SkipService: true,
		Logf:        func(string, ...any) {},
	}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{cfgPath, cfgPath + ".tmp", cfgDir, binPath, binPath + ".bak", binPath + ".prev"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, stat err=%v", p, err)
		}
	}
}
