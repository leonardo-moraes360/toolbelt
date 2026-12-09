package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
)

func callBus(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := Default().Call(context.Background(), name, args)
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].Text, res.IsError
}

func mustBus(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	out, isErr := callBus(t, name, args)
	if isErr {
		t.Fatalf("%s: %s", name, out)
	}
	return out
}

func failBus(t *testing.T, name string, args map[string]any, sub string) {
	t.Helper()
	if out, isErr := callBus(t, name, args); !isErr || !strings.Contains(out, sub) {
		t.Fatalf("%s deveria falhar com %q: %s", name, sub, out)
	}
}

func busEnvelopes(t *testing.T, out string) []bus.Envelope {
	t.Helper()
	var envs []bus.Envelope
	if err := json.Unmarshal([]byte(out), &envs); err != nil {
		t.Fatalf("envelopes: %v\n%s", err, out)
	}
	return envs
}

// busChannel creates channel fx (as a human would via the CLI) and returns the invites.
func busChannel(t *testing.T) (root, ownerCode, workerCode string) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := bus.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, ownerInv, err := s.CreateChannel("fx", "claude-main", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	workerInv, err := s.CreateInvite("fx", bus.RoleWorker, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	return root, ownerInv.Code, workerInv.Code
}

// TestBusMCPFlow: two MCP agents (simulated by swapping the connection's
// in-memory sessions) talk and close a thread.
func TestBusMCPFlow(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, workerCode := busChannel(t)

	failBus(t, "tb_bus_send", map[string]any{"to": "topic:x", "type": "query"}, "tb_bus_join")
	out := mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "vendor": "anthropic", "cwd": root})
	if strings.Contains(out, "token") {
		t.Fatalf("resposta do join expõe token: %s", out)
	}
	out = mustBus(t, "tb_bus_send", map[string]any{
		"to": "role:worker", "type": "task.assign", "thread": "TKT-001",
		"payload": map[string]any{"ticket": "TKT-001"}, "idempotency_key": "TKT-001/assign/1",
	})
	if !strings.Contains(out, `"from": "agent:claude-main"`) {
		t.Fatalf("send: %s", out)
	}
	failBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": workerCode, "name": "x", "cwd": root}, "already in channel")
	ownerSessions := busState.sessions

	ResetBusSessions() // "another connection"
	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": workerCode, "name": "grok-1", "role": "worker", "cwd": root})
	envs := busEnvelopes(t, mustBus(t, "tb_bus_recv", map[string]any{"wait": "1s"}))
	if len(envs) != 1 || envs[0].Params.Type != bus.TypeTaskAssign {
		t.Fatalf("recv: %+v", envs)
	}
	failBus(t, "tb_bus_send", map[string]any{"to": "role:worker", "type": "task.assign"}, "router or supervisor")
	mustBus(t, "tb_bus_claim", map[string]any{"thread": "TKT-001"})
	mustBus(t, "tb_bus_complete", map[string]any{"thread": "TKT-001", "epoch": 1, "result": map[string]any{"verdict": "PASS"}})

	busState.mu.Lock()
	busState.sessions = ownerSessions
	busState.mu.Unlock()
	envs = busEnvelopes(t, mustBus(t, "tb_bus_recv", map[string]any{"channel": "fx"}))
	if len(envs) != 1 || envs[0].Params.Type != bus.TypeTaskResult {
		t.Fatalf("dono deveria receber task.result: %+v", envs)
	}
}

// TestBusMCPParent: tb_bus_send carries parent; the broker, not the client,
// decides who may link; the tree stays CLI only.
func TestBusMCPParent(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, _ := busChannel(t)
	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "cwd": root})
	assignArgs := func(thread, parent string) map[string]any {
		a := map[string]any{"to": "role:worker", "type": "task.assign", "thread": thread}
		if parent != "" {
			a["parent"] = parent
		}
		return a
	}
	mustBus(t, "tb_bus_send", assignArgs("TKT-001", ""))
	failBus(t, "tb_bus_send", assignArgs("TKT-001/api", "TKT-001"), "parent_not_owned")
	mustBus(t, "tb_bus_claim", map[string]any{"thread": "TKT-001"})
	out := mustBus(t, "tb_bus_send", assignArgs("TKT-001/api", "TKT-001"))
	if !strings.Contains(out, `"parent": "TKT-001"`) {
		t.Fatalf("envelope without parent: %s", out)
	}
	failBus(t, "tb_bus_send", map[string]any{"to": "topic:x", "type": "query", "thread": "a", "parent": "TKT-001"}, "parent_requires_assign")
	out = mustBus(t, "tb_bus_complete", map[string]any{"thread": "TKT-001", "epoch": 1})
	if !strings.Contains(out, "TKT-001/api") {
		t.Fatalf("complete should warn about the open child: %s", out)
	}
	if _, ok := Default().Get("tb_bus_tree"); ok {
		t.Fatal("the delegation tree is CLI only")
	}
}

func TestBusMCPNoChannelCreateTool(t *testing.T) {
	for _, tool := range Default().List() {
		if strings.HasPrefix(tool.Name, "tb_bus_") && (strings.Contains(tool.Name, "channel") || strings.Contains(tool.Name, "invite")) {
			t.Fatalf("criar canal/convite não pode ser exposto via MCP: %s", tool.Name)
		}
	}
	for _, name := range []string{"tb_bus_join", "tb_bus_send", "tb_bus_recv", "tb_bus_claim", "tb_bus_release", "tb_bus_complete", "tb_bus_heartbeat", "tb_bus_status", "tb_bus_tasks"} {
		if _, ok := Default().Get(name); !ok {
			t.Errorf("ferramenta ausente: %s", name)
		}
	}
}

func busLastSeen(t *testing.T, root, name string) time.Time {
	t.Helper()
	s, err := bus.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.Status("fx")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range st.Agents {
		if a.Name == name {
			return a.LastSeen
		}
	}
	t.Fatalf("agent %s missing", name)
	return time.Time{}
}

// AC10: the MCP server heartbeats bound sessions with no tool calls, and
// stops when the connection context ends.
func TestBusMCPBackgroundHeartbeat(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, _ := busChannel(t)
	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "cwd": root})
	before := busLastSeen(t, root, "claude-main")

	time.Sleep(20 * time.Millisecond)
	due := map[string]time.Time{}
	heartbeatDue(time.Now(), due)
	after := busLastSeen(t, root, "claude-main")
	if !after.After(before) {
		t.Fatalf("heartbeat did not renew last_seen: %v vs %v", after, before)
	}
	if next := due["fx"]; time.Until(next) < 30*time.Second {
		t.Fatalf("next heartbeat should follow lease/3, got %v", next)
	}
	time.Sleep(20 * time.Millisecond)
	heartbeatDue(time.Now(), due) // not due yet: no write
	if !busLastSeen(t, root, "claude-main").Equal(after) {
		t.Fatal("heartbeat ran before its interval")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { RunBusHeartbeats(ctx, time.Millisecond); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunBusHeartbeats did not stop on cancel")
	}
}

// AC12/AC13: heartbeat and status tools exist, status leaks no secrets, and
// no MCP tool runs the watchdog.
func TestBusMCPHeartbeatStatus(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, workerCode := busChannel(t)
	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "cwd": root})
	mustBus(t, "tb_bus_claim", map[string]any{"thread": "T1"})
	out := mustBus(t, "tb_bus_heartbeat", map[string]any{})
	if !strings.Contains(out, `"T1"`) || !strings.Contains(out, "heartbeat_interval") {
		t.Fatalf("heartbeat: %s", out)
	}
	out = mustBus(t, "tb_bus_status", map[string]any{})
	for _, secret := range []string{ownerCode, workerCode, `"session"`, "token", "payload"} {
		if strings.Contains(out, secret) {
			t.Fatalf("status leaks %q: %s", secret, out)
		}
	}
	if !strings.Contains(out, `"T1"`) {
		t.Fatalf("status: %s", out)
	}
	for _, tool := range Default().List() {
		if strings.HasPrefix(tool.Name, "tb_bus_") && (strings.Contains(tool.Name, "watchdog") ||
			strings.Contains(tool.Name, "discover") || strings.Contains(tool.Name, "notify")) {
			t.Fatalf("watchdog must not be exposed over MCP: %s", tool.Name)
		}
	}
}

// Privacy invariant: tb_bus_join over MCP never reads private wake files.
func TestBusMCPJoinIgnoresWakeFile(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, _ := busChannel(t)
	priv, err := bus.PrivateDir(root)
	if err != nil {
		t.Fatal(err)
	}
	wakePath := filepath.Join(priv, "wake", "fx", "claude-main.yaml")
	if err := os.MkdirAll(filepath.Dir(wakePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wakePath, []byte("adapter: notify\nnotify:\n  backend: terminal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "cwd": root})
	if !strings.Contains(out, `"wake": "manual"`) {
		t.Fatalf("MCP join must default to manual and ignore private wake files: %s", out)
	}
}

// Coordination parity over MCP: deps, paths, overlaps, tb_bus_release (own only),
// tb_bus_tasks (read-only, zero secrets/payloads), and no channel-close tool.
func TestBusMCPCoordinationAndSafety(t *testing.T) {
	ResetBusSessions()
	t.Cleanup(ResetBusSessions)
	root, ownerCode, workerCode := busChannel(t)

	for _, tool := range Default().List() {
		if strings.HasPrefix(tool.Name, "tb_bus_") && strings.Contains(tool.Name, "close") {
			t.Fatalf("channel close must stay CLI-only: %s", tool.Name)
		}
	}

	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": ownerCode, "name": "claude-main", "cwd": root})
	mustBus(t, "tb_bus_send", map[string]any{
		"to": "role:worker", "type": "task.assign", "thread": "T-1",
		"paths": []any{"internal/bus/**"}, "payload": map[string]any{"secret_note": "mcp-payload-secret"},
	})
	out := mustBus(t, "tb_bus_send", map[string]any{
		"to": "role:worker", "type": "task.assign", "thread": "T-2",
		"deps": []any{"T-1"}, "paths": []any{"internal/bus/store.go"},
	})
	if !strings.Contains(out, `"overlaps"`) || !strings.Contains(out, `"T-1"`) {
		t.Fatalf("send overlap warning missing: %s", out)
	}
	mustBus(t, "tb_bus_claim", map[string]any{"thread": "T-1"})
	ownerSessions := busState.sessions

	// Worker sees tasks without payloads/secrets, cannot claim blocked T-2, cannot release owner's T-1.
	ResetBusSessions()
	mustBus(t, "tb_bus_join", map[string]any{"channel": "fx", "invite": workerCode, "name": "grok-1", "role": "worker", "cwd": root})
	tasksOut := mustBus(t, "tb_bus_tasks", map[string]any{"state": "blocked"})
	if !strings.Contains(tasksOut, `"T-2"`) || strings.Contains(tasksOut, "mcp-payload-secret") || strings.Contains(tasksOut, ownerCode) {
		t.Fatalf("tb_bus_tasks output: %s", tasksOut)
	}
	failBus(t, "tb_bus_claim", map[string]any{"thread": "T-2"}, "deps_blocked")
	failBus(t, "tb_bus_claim", map[string]any{"thread": "RES-1", "paths": []any{"internal/bus/lease.go"}}, "path_conflict")
	failBus(t, "tb_bus_release", map[string]any{"thread": "T-1"}, "lease_lost")

	// Owner releases T-1 manually, then re-claims and completes T-1 to unblock T-2.
	busState.mu.Lock()
	busState.sessions = ownerSessions
	busState.mu.Unlock()
	mustBus(t, "tb_bus_release", map[string]any{"thread": "T-1", "reason": "handoff"})
	c1 := mustBus(t, "tb_bus_claim", map[string]any{"thread": "T-1"})
	if !strings.Contains(c1, `"epoch": 2`) {
		t.Fatalf("reclaim after release: %s", c1)
	}
	comp := mustBus(t, "tb_bus_complete", map[string]any{"thread": "T-1", "epoch": 2, "result": map[string]any{"ok": true}})
	if !strings.Contains(comp, `"unblocked"`) || !strings.Contains(comp, `"T-2"`) {
		t.Fatalf("complete should report unblocked T-2: %s", comp)
	}
}
