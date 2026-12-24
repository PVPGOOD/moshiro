package agent

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestNodeLifecycleAndEnrollment(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))

	created, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{
		Name:      "hk-edge-1",
		Region:    "hk",
		ProbeHost: "203.0.113.10",
		ProbePort: 19400,
		Protocols: []string{"tcp", "quic"},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if created.Node.State != StatePending {
		t.Fatalf("expected pending state, got %s", created.Node.State)
	}
	if ok, err := svc.HasToken(ctx, created.Install.Token); err != nil || !ok {
		t.Fatalf("expected valid install token, ok=%v err=%v", ok, err)
	}

	enrolled, err := svc.Enroll(ctx, EnrollInput{
		Token:   created.Install.Token,
		OS:      "linux",
		Arch:    "amd64",
		Version: "v0.3.0",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if enrolled.Credential == "" {
		t.Fatal("expected non-empty node credential")
	}
	// One-time token cannot be reused.
	if _, err := svc.Enroll(ctx, EnrollInput{Token: created.Install.Token}); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken on reuse, got %v", err)
	}
	if err := svc.RecordHeartbeat(ctx, enrolled.NodeID, WorkIdle, ""); err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}
	node, err := svc.VerifyCredential(ctx, enrolled.Credential)
	if err != nil {
		t.Fatalf("VerifyCredential: %v", err)
	}
	if node.State != StateOnline {
		t.Fatalf("expected online state after heartbeat, got %s", node.State)
	}

	paused := true
	disabled := true
	updated, err := svc.UpdateNode(ctx, node.ID, UpdateNodeInput{Paused: &paused, Disabled: &disabled})
	if err != nil {
		t.Fatalf("UpdateNode: %v", err)
	}
	if updated.State != StateDisabled {
		t.Fatalf("expected disabled state, got %s", updated.State)
	}
	if _, err := svc.VerifyCredential(ctx, enrolled.Credential); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestMutualMeasurementTasks(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))

	a, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "tokyo-1"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "singapore-1"})
	if err != nil {
		t.Fatal(err)
	}

	// Self-measurement task should be rejected.
	if _, err := svc.CreateTask(ctx, CreateTaskInput{
		Name:          "invalid",
		SourceAgentID: a.Node.ID,
		TargetAgentID: a.Node.ID,
	}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("expected ErrBadInput for self task, got %v", err)
	}

	task, err := svc.CreateTask(ctx, CreateTaskInput{
		Name:          "Tokyo <-> Singapore",
		SourceAgentID: a.Node.ID,
		TargetAgentID: b.Node.ID,
		Protocol:      ProtocolBoth,
		Bidirectional: true,
		IntervalSec:   120,
		DurationSec:   10,
		MaxBytesMB:    32,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if task.SourceAgentName != "tokyo-1" || task.TargetAgentName != "singapore-1" {
		t.Fatalf("unexpected pair names: %s -> %s", task.SourceAgentName, task.TargetAgentName)
	}

	enabled := false
	pausedTask, err := svc.UpdateTask(ctx, task.ID, UpdateTaskInput{Enabled: &enabled})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if pausedTask.Status != TaskPaused {
		t.Fatalf("expected paused task, got %s", pausedTask.Status)
	}

	if err := svc.DeleteTask(ctx, task.ID); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	list, err := svc.ListTasks(ctx)
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("expected empty task list, len=%d err=%v", len(list.Items), err)
	}
}
