package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOverridePolicy(t *testing.T) {
	for _, data := range []string{
		`{"backend":"https://example.com"}`, `{"credential":"value"}`, `{"allow-shell-exec":true}`,
		`{"listen":"0.0.0.0:42"}`, `{"listen":"127.0.0.1:0"}`, `{"github-mirror":"http://mirror.example"}`,
		`{"update-api":"https://example.com/?q=test"}`, `{"backend-proxy":"bad"}`,
		`{"github-mirror":"off","github-mirror":"off"}`, `{"backend-proxy":"off","bad":""}`, `{"update-api":null}`, `{}` + "{}", `null`, `[]`,
	} {
		if got, err := decodeOverrides([]byte(data)); err == nil || got != (overrides{}) {
			t.Fatalf("accepted invalid input %s", data)
		}
	}
	got, err := decodeOverrides([]byte(`{"backend-proxy":"off","github-mirror":"off","listen":"[::1]:3333","update-api":"https://example.com/api"}`))
	if err != nil || got.proxy == nil || *got.proxy != "" || got.mirror != "off" || got.listen != "[::1]:3333" || got.api != "https://example.com/api" {
		t.Fatalf("invalid settings %+v %v", got, err)
	}
}
func TestOptionalOverrideFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), overrideName)
	if got, err := readOverrides(path); err != nil || got.present {
		t.Fatal("missing file must be optional")
	}
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf"+`{"github-mirror":"https://mirror.example.com/"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readOverrides(path); err != nil || !got.present || got.proxy != nil || got.mirror != "https://mirror.example.com/" {
		t.Fatalf("valid file: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(path, path+".link"); err != nil {
			t.Fatal(err)
		}
		if _, err := readOverrides(path + ".link"); err == nil {
			t.Fatal("symlink accepted")
		}
		if err := os.Chmod(path, 0666); err != nil {
			t.Fatal(err)
		}
		if _, err := readOverrides(path); err == nil {
			t.Fatal("unsafe permissions accepted")
		}
	}
	if err := os.WriteFile(path, make([]byte, overrideLimit+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOverrides(path); err == nil {
		t.Fatal("oversized file accepted")
	}
}
