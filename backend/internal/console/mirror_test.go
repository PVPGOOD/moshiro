package console

import (
	"moshiro/backend/internal/agent"
	"path/filepath"
	"testing"
)

func TestMigrateNodeMirror(t *testing.T) {
	db, err := openStore(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := agent.New(db)
	n, err := svc.CreateNode(t.Context(), "https://example.com", agent.CreateNodeInput{Name: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE agent_nodes DROP COLUMN github_mirror; PRAGMA user_version=16"); err != nil {
		t.Fatal(err)
	}
	if err = migrateStore(db); err != nil {
		t.Fatal(err)
	}
	row, err := svc.GetNode(t.Context(), n.Node.ID)
	if err != nil || row.Name != "existing" || row.GitHubMirror != "" {
		t.Fatalf("migration error %v", err)
	}
}
