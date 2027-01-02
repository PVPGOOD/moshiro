package asn

import (
	"compress/bzip2"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const rangeFile = "ip2asn-combined.tsv.gz"

func (d *DB) indexPath(region bool) string {
	name := rangeFile
	if region {
		name = ipmapFile
	}
	return filepath.Join(d.cacheDir, name)
}

func indexDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA cache_size=-2048; PRAGMA temp_store=FILE"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (d *DB) indexSlot(region bool) **sql.DB {
	if region {
		return &d.ipmap
	}
	return &d.tbl
}

func (d *DB) openExisting() {
	for _, region := range []bool{false, true} {
		path := d.indexPath(region)
		src, err := os.Stat(path)
		if err != nil {
			continue
		}
		idx, err := os.Stat(path + ".sqlite")
		if err != nil || idx.ModTime().Before(src.ModTime()) {
			continue
		}
		db, err := indexDB(path + ".sqlite")
		if err != nil {
			continue
		}
		name := "ranges"
		if region {
			name = "regions"
		}
		var one int
		if db.QueryRow("SELECT 1 FROM "+name+" LIMIT 1").Scan(&one) != nil {
			db.Close()
			continue
		}
		d.mu.Lock()
		slot := d.indexSlot(region)
		if *slot == nil {
			*slot = db
		} else {
			db.Close()
		}
		d.mu.Unlock()
	}
}

func (d *DB) buildMissing(ctx context.Context) {
	for _, region := range []bool{false, true} {
		d.mu.RLock()
		ready := *d.indexSlot(region) != nil
		d.mu.RUnlock()
		if ready || ctx.Err() != nil {
			continue
		}
		path := d.indexPath(region)
		if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) >= DefaultRefresh {
			continue
		}
		if err := d.importFile(ctx, region, path); err != nil {
			d.log.Warn("IP index unavailable", "error", err)
		}
	}
}

func (d *DB) downloadIndex(ctx context.Context, region bool, url string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", defaultHTTPUserAgent)
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
	}
	if d.cacheDir != "" {
		if err = os.MkdirAll(d.cacheDir, 0700); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(d.cacheDir, ".ip-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n > limit {
		return errors.New("IP database exceeds download limit")
	}
	return d.importFile(ctx, region, f.Name())
}

func (d *DB) importFile(ctx context.Context, region bool, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader
	if region {
		r = bzip2.NewReader(f)
	} else {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	target := ""
	if d.cacheDir != "" {
		target = d.indexPath(region)
	}
	return d.buildIndex(ctx, region, &indexReader{ctx: ctx, r: r, file: f}, path, target)
}

// Bound decompression and release the input before replacing it on Windows.
type indexReader struct {
	ctx  context.Context
	r    io.Reader
	file *os.File
	n    int64
}

func (r *indexReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	r.n += int64(n)
	if r.n > 1<<30 {
		return 0, errors.New("IP source exceeds expanded size limit")
	}
	if err == io.EOF {
		r.file.Close()
	}
	return n, err
}

// Build in a disposable database. Readers keep the previous generation until commit.
func (d *DB) buildIndex(ctx context.Context, region bool, r io.Reader, source, target string) error {
	path := ":memory:"
	if target != "" {
		f, err := os.CreateTemp(d.cacheDir, ".ip-index-*")
		if err != nil {
			return err
		}
		path = f.Name()
		defer os.Remove(path)
		if err = f.Close(); err != nil {
			return err
		}
	}
	db, err := indexDB(path)
	if err != nil {
		return err
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	schema := "CREATE TABLE ranges(family INTEGER,first BLOB,last BLOB,asn TEXT,country TEXT,org TEXT,PRIMARY KEY(family,first)) WITHOUT ROWID"
	insert := "INSERT OR REPLACE INTO ranges VALUES(length(?1),?1,?2,?3,?4,?5)"
	scan := scanRanges
	if region {
		schema = "CREATE TABLE regions(ip BLOB PRIMARY KEY,score REAL,country TEXT,cc TEXT,province TEXT,city TEXT) WITHOUT ROWID"
		insert = "INSERT INTO regions VALUES(?,?,?,?,?,?) ON CONFLICT(ip) DO UPDATE SET score=excluded.score,country=excluded.country,cc=excluded.cc,province=excluded.province,city=excluded.city WHERE excluded.score>regions.score"
		scan = scanRegions
	}
	if _, err = db.Exec("PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF; " + schema); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(insert)
	if err != nil {
		return err
	}
	defer stmt.Close()
	rows := 0
	// Yield after short bursts to leave CPU time for probes and the control plane.
	start := time.Now()
	err = scan(r, func(args ...any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.Exec(args...); err != nil {
			return err
		}
		rows++
		if rows%256 == 0 && target != "" && time.Since(start) >= 10*time.Millisecond {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(30 * time.Millisecond):
			}
			start = time.Now()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if rows == 0 {
		return errors.New("empty IP index")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if target != "" {
		if err = db.Close(); err != nil {
			return err
		}
		if source != target {
			if err = os.Rename(source, target); err != nil {
				return err
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	slot := d.indexSlot(region)
	if *slot != nil {
		(*slot).Close()
		*slot = nil
	}
	if target != "" {
		if err = os.Rename(path, target+".sqlite"); err != nil {
			if _, statErr := os.Stat(target + ".sqlite"); statErr == nil {
				*slot, _ = indexDB(target + ".sqlite")
			}
			return err
		}
		db, err = indexDB(target + ".sqlite")
		if err != nil {
			return err
		}
	}
	*slot = db
	db = nil
	return nil
}
