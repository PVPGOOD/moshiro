package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultWorkers = 4
	minRangeBytes  = 256 << 10 // 256 KiB
	maxChunkRetry  = 3
	maxDownloadLen = 256 << 20 // 256 MiB
)

type chunkState struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Done  int64 `json:"done"`
}

type downloadMeta struct {
	URL    string       `json:"url"`
	Total  int64        `json:"total"`
	Chunks []chunkState `json:"chunks"`
}

type progressFunc func(downloaded, total int64)

func partPath(dst string) string { return dst + ".part" }
func metaPath(dst string) string { return dst + ".meta.json" }

func cleanupDownload(dst string) {
	_ = os.Remove(partPath(dst))
	_ = os.Remove(metaPath(dst))
}

func probeRange(ctx context.Context, client *http.Client, url string) (total int64, supportsRange bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	res, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, false
	}
	if cl := res.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(cl, 10, 64); err == nil && n > 0 && n <= maxDownloadLen {
			total = n
		}
	}
	supportsRange = res.Header.Get("Accept-Ranges") == "bytes" && total >= minRangeBytes
	return total, supportsRange
}

func loadMeta(dst, url string) (*downloadMeta, bool) {
	raw, err := os.ReadFile(metaPath(dst))
	if err != nil {
		return nil, false
	}
	var m downloadMeta
	if err := json.Unmarshal(raw, &m); err != nil || m.URL != url || m.Total <= 0 || len(m.Chunks) == 0 {
		return nil, false
	}
	if _, err := os.Stat(partPath(dst)); err != nil {
		return nil, false
	}
	return &m, true
}

func saveMeta(dst string, m *downloadMeta) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := metaPath(dst) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, metaPath(dst))
}

func makeChunks(total int64, workers int) []chunkState {
	if workers < 1 {
		workers = 1
	}
	size := total / int64(workers)
	chunks := make([]chunkState, 0, workers)
	for i := range workers {
		start := int64(i) * size
		end := start + size - 1
		if i == workers-1 {
			end = total - 1
		}
		chunks = append(chunks, chunkState{Start: start, End: end})
	}
	return chunks
}

// downloadResumable uses multi-threaded HTTP Range requests with per-chunk retry
// and sidecar resume metadata, falling back cleanly to single-stream download.
// For GitHub URLs, transport failures also fall back to the configured mirror prefix.
func downloadResumable(ctx context.Context, client *http.Client, url, dst string, workers int, onProgress progressFunc) (string, error) {
	hash, err := downloadResumableOnce(ctx, client, url, dst, workers, onProgress)
	if err == nil || ctx.Err() != nil {
		return hash, err
	}
	alt := mirrorURL(url)
	if alt == "" {
		return "", err
	}
	cleanupDownload(dst)
	return downloadResumableOnce(ctx, client, alt, dst, workers, onProgress)
}

func downloadResumableOnce(ctx context.Context, client *http.Client, url, dst string, workers int, onProgress progressFunc) (string, error) {
	total, supportsRange := probeRange(ctx, client, url)
	if !supportsRange {
		return downloadSingle(ctx, client, url, dst, total, onProgress)
	}
	if workers <= 0 {
		workers = defaultWorkers
	}
	meta, ok := loadMeta(dst, url)
	if !ok || meta.Total != total {
		meta = &downloadMeta{
			URL:    url,
			Total:  total,
			Chunks: makeChunks(total, workers),
		}
		f, err := os.OpenFile(partPath(dst), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
		if err != nil {
			return "", err
		}
		if err := f.Truncate(total); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
		if err := saveMeta(dst, meta); err != nil {
			return "", err
		}
	}

	file, err := os.OpenFile(partPath(dst), os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()

	var initial int64
	for _, c := range meta.Chunks {
		initial += c.Done
	}
	var downloaded atomic.Int64
	downloaded.Store(initial)
	if onProgress != nil {
		onProgress(initial, total)
	}

	var mu sync.Mutex
	var firstErr error
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for idx := range meta.Chunks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := downloadChunk(ctx, client, url, file, meta, i, &mu, dst, &downloaded, onProgress); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
			}
		}(idx)
	}
	wg.Wait()
	if firstErr != nil {
		// Preserve .part and .meta.json when paused/canceled via caller context.
		if !errors.Is(firstErr, context.Canceled) {
			mu.Lock()
			_ = saveMeta(dst, meta)
			mu.Unlock()
		}
		return "", firstErr
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(partPath(dst), dst); err != nil {
		return "", err
	}
	_ = os.Remove(metaPath(dst))
	return fileSHA256(dst)
}

func downloadChunk(
	ctx context.Context,
	client *http.Client,
	url string,
	file *os.File,
	meta *downloadMeta,
	idx int,
	mu *sync.Mutex,
	dst string,
	downloaded *atomic.Int64,
	onProgress progressFunc,
) error {
	for attempt := range maxChunkRetry {
		mu.Lock()
		c := meta.Chunks[idx]
		mu.Unlock()
		start := c.Start + c.Done
		if start > c.End {
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, c.End))

		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
			continue
		}
		if res.StatusCode != http.StatusPartialContent {
			res.Body.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
			continue
		}

		buf := make([]byte, 32<<10)
		offset := start
		var readErr error
		for {
			n, rerr := res.Body.Read(buf)
			if n > 0 {
				if _, werr := file.WriteAt(buf[:n], offset); werr != nil {
					readErr = werr
					break
				}
				offset += int64(n)
				cur := downloaded.Add(int64(n))
				mu.Lock()
				meta.Chunks[idx].Done = offset - meta.Chunks[idx].Start
				_ = saveMeta(dst, meta)
				mu.Unlock()
				if onProgress != nil {
					onProgress(cur, meta.Total)
				}
			}
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				readErr = rerr
				break
			}
		}
		res.Body.Close()
		if readErr == nil && offset > c.End {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
	}
	return fmt.Errorf("chunk %d failed after %d retries", idx, maxChunkRetry)
}

func downloadSingle(ctx context.Context, client *http.Client, url, dst string, total int64, onProgress progressFunc) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned HTTP %d", res.StatusCode)
	}
	if total <= 0 && res.ContentLength > 0 {
		total = res.ContentLength
	}
	file, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	buf := make([]byte, 32<<10)
	var done int64
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := file.Write(buf[:n]); werr != nil {
				file.Close()
				return "", werr
			}
			hasher.Write(buf[:n])
			done += int64(n)
			if onProgress != nil {
				onProgress(done, total)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			file.Close()
			return "", rerr
		}
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
