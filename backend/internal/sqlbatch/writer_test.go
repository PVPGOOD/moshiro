package sqlbatch

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func TestConcurrentCommitAndIsolation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE results(id INTEGER PRIMARY KEY CHECK(id>0))"); err != nil {
		t.Fatal(err)
	}
	w := New(db)
	var wg sync.WaitGroup
	var transactions sync.Map
	const count = 300
	start := make(chan struct{})
	for i := range count {
		wg.Go(func() {
			<-start
			err := w.Do(t.Context(), func(ctx context.Context, tx *sql.Tx) error {
				transactions.Store(tx, true)
				_, err := tx.ExecContext(ctx, "INSERT INTO results VALUES (?)", i)
				return err
			})
			if (err != nil) != (i == 0) {
				t.Errorf("id=%d error=%v", i, err)
			}
		})
	}
	close(start)
	wg.Wait()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM results").Scan(&n); err != nil || n != count-1 {
		t.Fatalf("rows=%d err=%v", n, err)
	}
	var batches int
	transactions.Range(func(_, _ any) bool { batches++; return true })
	if batches >= count {
		t.Fatalf("transactions=%d", batches)
	}
	t.Logf("%d writes in %d transactions including retries", count, batches)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if w.Do(ctx, nil) != context.Canceled {
		t.Fatal("expected cancellation")
	}
}
