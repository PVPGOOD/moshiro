package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckBackend(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"healthy", http.StatusOK, `{"status":"ok"}`, false},
		{"unavailable", http.StatusServiceUnavailable, "", true},
		{"unexpected response", http.StatusOK, `{"status":"starting"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/healthz" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			if err := checkBackend(server.Client(), server.URL); (err != nil) != tc.wantErr {
				t.Errorf("checkBackend() = %v, want error = %v", err, tc.wantErr)
			}
		})
	}
}

func TestCredentialSources(t *testing.T) {
	credential := "msa_" + strings.Repeat("a", 48)
	file := filepath.Join(t.TempDir(), "node")
	if err := os.WriteFile(file, []byte(credential+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		direct string
		env    bool
		file   string
		ok     bool
	}{
		{credential, false, "", true}, {"", true, "", true}, {"", false, file, true},
		{"", false, "", false}, {credential, true, "", false}, {"", true, file, false}, {"bad", false, "", false},
	} {
		t.Setenv("MOSHIRO_CREDENTIAL", credential)
		got, err := resolveCredential(tc.direct, tc.env, tc.file)
		if (err == nil) != tc.ok || tc.ok && got != credential {
			t.Fatalf("unexpected result env=%t file=%t", tc.env, tc.file != "")
		}
		if tc.ok && tc.env && os.Getenv("MOSHIRO_CREDENTIAL") != "" {
			t.Fatal("credential still present in process environment")
		}
	}
}
func TestEnrollmentToPipe(t *testing.T) {
	t.Chdir(t.TempDir())
	credential := "msa_" + strings.Repeat("b", 48)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/enroll" || r.Method != "POST" {
			t.Error("wrong enrollment endpoint")
		}
		fmt.Fprintf(w, `{"credential":%q,"node_id":42,"probe_port":12345}`, credential)
	}))
	defer srv.Close()
	var out strings.Builder
	if err := exchange([]string{"-backend", srv.URL}, strings.NewReader("mst_test\n"), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != credential+"\n" {
		t.Fatal("expected only credential")
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatal("enrollment must not persist config")
	}
}
