package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"moshiro/backend/internal/metrics"
)

func TestConfigTargets(t *testing.T) {
	tasks := []Task{
		{Enabled: true, SourceAgentID: 1, TargetAgentID: 2},
		{Enabled: true, SourceAgentID: 2, TargetAgentID: 3},
		{Enabled: true, SourceAgentID: 2, TargetAgentID: 4, Bidirectional: true},
		{Enabled: true, SourceAgentID: 5, TargetAgentID: 1},
		{SourceAgentID: 6, TargetAgentID: 2},
	}
	got := configTargets(tasks, map[int64]bool{2: true}, true)
	if len(got) != 3 || !got[1] || !got[2] || !got[4] {
		t.Fatalf("targets=%v", got)
	}
}

func TestHubConnectionBurst(t *testing.T) {
	db := openTestDB(t)
	db.SetMaxOpenConns(1)
	svc := New(db)
	hub := NewHub(svc, nil)
	server := httptest.NewTLSServer(http.HandlerFunc(hub.HandleConnect))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	const count = 32
	var clients []*websocket.Conn
	for i := range count {
		node, err := svc.CreateNode(ctx, server.URL, CreateNodeInput{Name: fmt.Sprintf("node-%d", i), Protocols: []string{"tcp"}})
		if err != nil {
			t.Fatal(err)
		}
		enrolled, err := svc.Enroll(ctx, server.URL, EnrollInput{Token: node.Install.Token, OS: "linux", Arch: "amd64"})
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := websocket.Dial(ctx, server.URL, &websocket.DialOptions{HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + enrolled.Credential}}, CompressionMode: websocket.CompressionContextTakeover})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		clients = append(clients, c)
		if err = c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"agent.hello","payload":{}}`)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(c *websocket.Conn, want string) {
		t.Helper()
		_, p, err := c.Read(ctx)
		var env Envelope
		if err != nil || json.Unmarshal(p, &env) != nil || env.Type != want {
			t.Fatalf("want %s got %s err=%v", want, env.Type, err)
		}
	}
	for _, c := range clients {
		read(c, "config.sync")
	}
	hub.BroadcastConfig(ctx)
	for i, c := range clients {
		p := fmt.Sprintf(`{"v":1,"type":"probe.report","payload":{"attempt_id":"test-%d","protocol":"tcp"}}`, i)
		if err := c.Write(ctx, websocket.MessageText, []byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range clients {
		read(c, "probe.ack")
	}
	var rows int
	if err := db.QueryRow("SELECT COUNT(*) FROM agent_probe_results").Scan(&rows); err != nil || rows != count {
		t.Fatalf("rows=%d err=%v", rows, err)
	}
}

func TestLongTelemetryReport(t *testing.T) {
	ctx := t.Context()
	svc := New(openTestDB(t))
	st, err := metrics.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc.SetMetrics(st)
	created, err := svc.CreateNode(ctx, "https://example.com", CreateNodeInput{Name: "test", Protocols: []string{"tcp"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Node.TelemetryReportSec != 10 {
		t.Fatalf("interval=%d", created.Node.TelemetryReportSec)
	}
	ticks := make([]TelemetryTick, 60)
	for i := range ticks {
		ticks[i].TS = time.Now().Unix() - 60 + int64(i)
	}
	err = svc.RecordHeartbeatPayload(ctx, created.Node.ID, HeartbeatPayload{Telemetry: &Telemetry{}, TelemetryBatch: ticks})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB().QueryRow("SELECT COUNT(*) FROM node_telemetry_raw").Scan(&n); err != nil || n != 60 {
		t.Fatalf("samples=%d err=%v", n, err)
	}
	if _, err := st.DB().Exec("DROP TABLE probe_history"); err != nil {
		t.Fatal(err)
	}
	if svc.RecordProbeReport(ctx, created.Node.ID, ProbeReport{AttemptID: "result", Protocol: "tcp"}) == nil {
		t.Fatal("unexpected success without metrics commit")
	}
}

func TestReportTimeout(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	n := Node{LastHeartbeatAt: now.Format(time.RFC3339), ProbeReady: true}
	for _, tc := range []struct {
		interval, age int
		want          string
	}{{10, 46, StateOffline}, {60, 61, StateOnline}, {60, 121, StateOffline}} {
		n.TelemetryReportSec = tc.interval
		computeNodeState(&n, true, now.Add(time.Duration(tc.age)*time.Second))
		if n.State != tc.want {
			t.Fatalf("interval=%d age=%d state=%s", tc.interval, tc.age, n.State)
		}
	}
}

func TestDueDiagIDs(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))
	created, err := svc.CreateNode(ctx, "https://example.com", CreateNodeInput{Name: "test", Protocols: []string{"tcp"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	_, err = svc.db.ExecContext(ctx, `INSERT INTO agent_diag_tasks(id,name,agent_id,kind,last_run_at,enabled,interval_sec) VALUES
 (1,'new',?1,'dns','',1,60),(2,'disabled',?1,'dns','',0,60),(3,'recent',?1,'dns',?2,1,60),(4,'due',?1,'dns',?3,1,60)`, created.Node.ID, now.Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]string{1: "[1]", 4: "[1 4]"} {
		ids, err := svc.dueDiagIDs(ctx, now, limit)
		if err != nil || fmt.Sprint(ids) != want {
			t.Fatalf("ids=%v err=%v", ids, err)
		}
	}
}

func TestStableReleaseOnReconnect(t *testing.T) {
	db := openTestDB(t)
	db.SetMaxOpenConns(1)
	svc := New(db)
	h := NewHub(svc, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(h.HandleConnect))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	node, err := svc.CreateNode(ctx, srv.URL, CreateNodeInput{Name: "test", Protocols: []string{"tcp"}})
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := svc.Enroll(ctx, srv.URL, EnrollInput{Token: node.Install.Token, OS: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		c, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{HTTPClient: srv.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + enrolled.Credential}}})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		if err = c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"agent.hello","payload":{"version":"v0.7.17-11-gabcdef","runtime_mode":"native"}}`)); err != nil {
			t.Fatal(err)
		}
		read := func(want string) json.RawMessage {
			t.Helper()
			_, raw, err := c.Read(ctx)
			var env Envelope
			if err != nil || json.Unmarshal(raw, &env) != nil || env.Type != want {
				t.Fatalf("want %s got %s err=%v", want, env.Type, err)
			}
			return env.Payload
		}
		read("config.sync")
		if i == 0 {
			h.SetStableRelease("v0.7.18")
		}
		var msg UpdateTriggerPayload
		if json.Unmarshal(read("update.trigger"), &msg) != nil || !msg.Automatic || msg.Force || msg.TargetVersion != "v0.7.18" {
			t.Fatal("unexpected automatic update")
		}
		h.BroadcastConfig(ctx)
		if err = h.TriggerUpdate(ctx, node.Node.ID, false, ""); err != nil {
			t.Fatal(err)
		}
		msg = UpdateTriggerPayload{}
		if json.Unmarshal(read("update.trigger"), &msg) != nil || msg.Automatic || msg.TargetVersion != "" {
			t.Fatal("expected manual trigger without duplicate automatic update")
		}
		if err = c.CloseNow(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAutomaticTargetPolicy(t *testing.T) {
	n := Node{Version: "v0.7.17", AutoUpdate: true, UpdateChannel: UpdateChannelStable}
	const target = "v0.7.18"
	if !automaticTarget(n, false, target, "") || automaticTarget(n, true, target, "") || automaticTarget(n, false, target, target) {
		t.Fatal("pause or deduplication")
	}
	for _, change := range []func(*Node){
		func(n *Node) { n.Version = target }, func(n *Node) { n.Version = "v0.8.0" }, func(n *Node) { n.Version = "dev" },
		func(n *Node) { n.AutoUpdate = false }, func(n *Node) { n.Disabled = true }, func(n *Node) { n.UpdateChannel = UpdateChannelPinned }, func(n *Node) { n.RuntimeMode = "container" },
	} {
		copy := n
		change(&copy)
		if automaticTarget(copy, false, target, "") {
			t.Fatal("ineligible node")
		}
	}
}

func TestLiveProcesses(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db := openTestDB(t)
	db.SetMaxOpenConns(1)
	svc := New(db)
	h := NewHub(svc, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(h.HandleConnect))
	defer srv.Close()
	node, err := svc.CreateNode(ctx, srv.URL, CreateNodeInput{Name: "live"})
	if err != nil {
		t.Fatal(err)
	}
	id := node.Node.ID
	if _, err = h.RequestProcSnapshot(ctx, id, 0); err != ErrProcessDenied || node.Node.ProcHistory {
		t.Fatal("must default to private")
	}
	enabled := true
	if _, err = svc.UpdateNode(ctx, id, UpdateNodeInput{ProcLive: &enabled}); err != nil {
		t.Fatal(err)
	}
	en, err := svc.Enroll(ctx, srv.URL, EnrollInput{Token: node.Install.Token})
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{HTTPClient: srv.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + en.Credential}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err = c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"agent.hello","payload":{}}`)); err != nil {
		t.Fatal(err)
	}
	read := func(kind string) json.RawMessage {
		t.Helper()
		_, b, err := c.Read(ctx)
		var env Envelope
		if err != nil || json.Unmarshal(b, &env) != nil || env.Type != kind {
			t.Fatalf("want %s, got %s, %v", kind, env.Type, err)
		}
		return env.Payload
	}
	var cfg ConfigSyncPayload
	if json.Unmarshal(read("config.sync"), &cfg) != nil || !cfg.ProcLive || cfg.ProcCmd {
		t.Fatal("incorrect policy")
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			s, err := h.RequestProcSnapshot(ctx, id, 0)
			if err == nil && (len(s.Entries) != 1 || s.Entries[0].Cmdline != "") {
				err = fmt.Errorf("unfiltered result")
			}
			results <- err
		}()
	}
	var req struct {
		ID string `json:"request_id"`
	}
	if json.Unmarshal(read("proc.snapshot"), &req) != nil || req.ID == "" {
		t.Fatal("no request")
	}
	reply := fmt.Sprintf(`{"v":1,"type":"proc.snapshot.result","payload":{"request_id":%q,"allowed":true,"snapshot":{"ts":1,"entries":[{"pid":1,"cmdline":"hidden"}]}}}`, req.ID)
	if err = c.Write(ctx, websocket.MessageText, []byte(reply)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = <-results; err != nil {
			t.Fatal(err)
		}
	}
	enabled = false
	if _, err = svc.UpdateNode(ctx, id, UpdateNodeInput{ProcLive: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.RequestProcSnapshot(ctx, id, 0); err != ErrProcessDenied {
		t.Fatal("cached result leaked")
	}
}

func TestMirrorBroadcast(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db := openTestDB(t)
	db.SetMaxOpenConns(1)
	svc := New(db)
	h := NewHub(svc, nil)
	var mirror atomic.Value
	mirror.Store("https://mirror.example.com/")
	h.SetMirrorSource(func() string { return mirror.Load().(string) })
	srv := httptest.NewTLSServer(http.HandlerFunc(h.HandleConnect))
	defer srv.Close()
	node, err := svc.CreateNode(ctx, srv.URL, CreateNodeInput{Name: "mirror"})
	if err != nil {
		t.Fatal(err)
	}
	en, err := svc.Enroll(ctx, srv.URL, EnrollInput{Token: node.Install.Token})
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{HTTPClient: srv.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + en.Credential}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err = c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"agent.hello","payload":{}}`)); err != nil {
		t.Fatal(err)
	}
	check := func(want string, version int) {
		t.Helper()
		_, b, err := c.Read(ctx)
		var env Envelope
		var cfg ConfigSyncPayload
		if err != nil || json.Unmarshal(b, &env) != nil || env.Type != "config.sync" || json.Unmarshal(env.Payload, &cfg) != nil || cfg.GitHubMirror != want || cfg.ConfigVersion != version {
			t.Fatalf("want mirror %q got %q version %d err %v", want, cfg.GitHubMirror, cfg.ConfigVersion, err)
		}
	}
	check("https://mirror.example.com/", 1)
	mirror.Store("")
	h.BroadcastConfig(ctx)
	check("off", 1)
	set := func(value string) {
		t.Helper()
		if _, err := svc.UpdateNodeAndSync(ctx, node.Node.ID, UpdateNodeInput{GitHubMirror: &value}, h); err != nil {
			t.Fatal(err)
		}
	}
	set("https://node.example.com")
	check("https://node.example.com/", 2)
	mirror.Store("https://default.example.com/")
	h.BroadcastConfig(ctx) // The unchanged override is deduplicated. The next frame must be version 3.
	set("off")
	check("off", 3)
	set("")
	check("https://default.example.com/", 4)
}
