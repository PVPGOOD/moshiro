package asn

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIndexLazyReuseAndRemoval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, rangeFile)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err = gz.Write([]byte("8.8.8.0\t8.8.8.255\t123\tUS\tExample\n")); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	d := New(dir, "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	d.StartBackgroundRefresh(ctx, time.Hour)
	cancel()
	d.Wait()
	if d.tbl != nil {
		t.Fatal("unexpected startup load")
	}
	if _, err = os.Stat(path + ".sqlite"); !os.IsNotExist(err) {
		t.Fatal("unexpected startup build")
	}
	d.buildMissing(context.Background())
	if d.tbl == nil {
		t.Fatal("missing index")
	}
	d.Close()
	d = New(dir, "", nil)
	defer d.Close()
	if d.tbl != nil {
		t.Fatal("expected lazy open")
	}
	check := func() {
		if info, ok := d.Lookup("8.8.8.8"); !ok || info.ASN != "AS123" {
			t.Fatalf("unexpected lookup: %+v", info)
		}
		if _, ok := d.Lookup("8.8.9.0"); ok {
			t.Fatal("past range end")
		}
	}
	check()
	if err = d.buildIndex(ctx, ranges, strings.NewReader("8.8.8.0\t8.8.8.255\t222\tUS\tOther\n"), path, path); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	check()
	if err = d.RemoveSourceFile("ip2asn"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path + ".sqlite"); !os.IsNotExist(err) {
		t.Fatal("retained index")
	}
	if _, ok := d.Lookup("8.8.8.8"); ok {
		t.Fatal("stale result")
	}
}

func TestRegionDiskScore(t *testing.T) {
	d := New(t.TempDir(), "", nil)
	defer d.Close()
	path := d.indexPath(regions)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	raw := "8.8.8.8/32,x,A,B,C,CC,,,,5\n8.8.8.8/32,x,D,B,C,CC,,,,7\n8.8.8.8/32,x,E,B,C,CC,,,,6\n"
	if err := d.buildIndex(context.Background(), regions, strings.NewReader(raw), path, path); err != nil {
		t.Fatal(err)
	}
	if v, ok := d.LookupRegion("8.8.8.8"); !ok || v.City != "D" {
		t.Fatalf("bad region %+v", v)
	}
}

func TestCatalogDiskLookup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, asnCatalogFile), []byte("asn,name,class,cc\nAS123,Example,Content,us\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d := New(dir, "", nil)
	d.buildMissing(context.Background())
	d.Close()
	d = New(dir, "", nil)
	defer d.Close()
	if d.asns != nil {
		t.Fatal("catalog opened on startup")
	}
	if meta, ok := d.LookupASNMeta("123"); !ok || meta.Name != "Example" || meta.CC != "US" {
		t.Fatalf("catalog lookup: %+v", meta)
	}
}

func TestMMDBDecodeLimits(t *testing.T) {
	for _, record := range [][]byte{{0x20, 0}, {0xff, 0xff, 0xff, 0xff}} {
		path := filepath.Join(t.TempDir(), "data")
		if err := os.WriteFile(path, record, 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		r := mmdbReader{file: f}
		_, _, err = r.decode(0, 0)
		f.Close()
		if err == nil || !strings.Contains(err.Error(), "mmdb record too") {
			t.Fatalf("unexpected decode error: %v", err)
		}
	}
}
