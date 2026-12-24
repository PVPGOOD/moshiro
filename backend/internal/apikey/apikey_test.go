package apikey

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCreateVerifyRevoke(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "keys.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	svc := New(db)
	ctx := context.Background()

	created, err := svc.Create(ctx, "admin", CreateInput{
		Name:        "mcp-ops",
		Scopes:      []string{ScopeOverviewRead, ScopeTrafficRead, "bogus:scope"},
		ExpiresDays: 30,
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(created.Key.Scopes) != 2 {
		t.Fatalf("expected bogus scope stripped, got %+v", created.Key.Scopes)
	}
	verified, err := svc.Verify(ctx, created.SecretKey)
	if err != nil || verified.ID != created.Key.ID {
		t.Fatalf("verify failed: %v", err)
	}
	if !verified.HasScope(ScopeTrafficRead) || verified.HasScope(ScopeUpdateWrite) {
		t.Fatalf("unexpected scope check result: %+v", verified.Scopes)
	}
	if _, err := svc.Revoke(ctx, created.Key.ID); err != nil {
		t.Fatalf("revoke failed: %v", err)
	}
	if _, err := svc.Verify(ctx, created.SecretKey); err != ErrRevoked {
		t.Fatalf("expected ErrRevoked, got %v", err)
	}
}
