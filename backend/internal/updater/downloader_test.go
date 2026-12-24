package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDownloadResumableMultiThreadAndRetry(t *testing.T) {
	payload := bytes.Repeat([]byte("moshiro-range-data-0123456789abcdef"), 20000) // ~700 KiB
	wantSumBytes := sha256.Sum256(payload)
	wantSum := hex.EncodeToString(wantSumBytes[:])

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		// Inject one transient failure to verify retry/failover.
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		rangeHdr := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.Split(rangeHdr, "-")
		start, _ := strconv.Atoi(parts[0])
		end, _ := strconv.Atoi(parts[1])
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "bundle.zip")
	var maxSeen int64
	gotSum, err := downloadResumable(context.Background(), server.Client(), server.URL+"/bundle.zip", dst, 4, func(done, total int64) {
		if done > maxSeen {
			maxSeen = done
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotSum != wantSum {
		t.Fatalf("sha256 mismatch: got %s want %s", gotSum, wantSum)
	}
	if maxSeen != int64(len(payload)) {
		t.Fatalf("progress ended at %d, want %d", maxSeen, len(payload))
	}
	gotData, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(gotData, payload) {
		t.Fatalf("downloaded file mismatch (err=%v)", err)
	}
}
