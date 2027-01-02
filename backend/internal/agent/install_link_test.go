package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"moshiro/backend/internal/installcode"
)

func TestInstallLinkLifecycle(t *testing.T) {
	db := openTestDB(t)
	db.SetMaxOpenConns(1)
	svc := New(db)
	ctx := context.Background()
	const origin = "https://admin.example.com"
	created, err := svc.CreateNode(ctx, origin, CreateNodeInput{Name: "short-link"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(cmds InstallCommands, valid bool) {
		t.Helper()
		var prev string
		for i, cmd := range []string{cmds.ShellCmd, cmds.PowerShell} {
			_, tail, found := strings.Cut(cmd, origin+"/")
			code, _, _ := strings.Cut(tail, " ")
			if !found || !installcode.Valid(code) || prev == code {
				t.Fatal("invalid or duplicate code")
			}
			prev = code
			if _, err := svc.Enroll(ctx, origin, EnrollInput{Token: code}); !errors.Is(err, ErrInvalidToken) {
				t.Fatal("short code allowed as credential")
			}
			token, windows, err := svc.ResolveInstallCode(ctx, code)
			if err != nil || valid && (token != cmds.Token || windows != (i == 1)) || !valid && token != "" {
				t.Fatalf("unexpected resolution for platform %d, valid=%t, err=%v", i, valid, err)
			}
		}
	}
	check(created.Install, true)
	rotated, err := svc.RotateToken(ctx, origin, created.Node.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(created.Install, false)
	check(rotated.Install, true)
	results := make(chan error, 8)
	for range 8 {
		go func() { _, e := svc.Enroll(ctx, origin, EnrollInput{Token: rotated.Install.Token}); results <- e }()
	}
	successes := 0
	for range 8 {
		if e := <-results; e == nil {
			successes++
		} else if !errors.Is(e, ErrInvalidToken) {
			t.Fatal(e)
		}
	}
	if successes != 1 {
		t.Fatalf("accepted %d enrollments", successes)
	}
	check(rotated.Install, false)
	next, err := svc.RotateToken(ctx, origin, created.Node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE agent_install_links SET expires_at='2000-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	check(next.Install, false)
}
