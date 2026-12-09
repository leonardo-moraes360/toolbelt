package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
	"github.com/leonardo-moraes360/toolbelt/internal/busrun"
)

func runBus(t *testing.T, tbBin, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(tbBin, append([]string{"--json", "bus"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("tb bus %v: %v\n%s%s", args, err, out, stderr)
	}
	return out
}

type mcpClient struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func (c *mcpClient) call(tool string, args map[string]any) (string, bool) {
	c.t.Helper()
	c.id++
	req := map[string]any{"jsonrpc": "2.0", "id": c.id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}}
	b, _ := json.Marshal(req)
	if _, err := fmt.Fprintf(c.in, "%s\n", b); err != nil {
		c.t.Fatal(err)
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("lendo resposta MCP: %v", err)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &resp); err != nil || len(resp.Result.Content) == 0 {
		c.t.Fatalf("resposta MCP inválida: %s (%v)", line, err)
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func (c *mcpClient) must(tool string, args map[string]any) string {
	c.t.Helper()
	out, isErr := c.call(tool, args)
	if isErr {
		c.t.Fatalf("%s: %s", tool, out)
	}
	return out
}

func unmarshalOut(t *testing.T, out []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(out, v); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, out)
	}
}

// busCLISetup creates channel fx via the CLI, joins the owner and returns the worker's invite.
func busCLISetup(t *testing.T, tbBin, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	var created struct {
		Invite struct{ Code string } `json:"invite"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "channel", "create", "fx", "--owner", "claude-main", "--ttl", "1h"), &created)
	var workerInv struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker"), &workerInv)
	joinOut := runBus(t, tbBin, dir, "join", "fx", "--invite", created.Invite.Code, "--name", "claude-main", "--vendor", "anthropic")
	agentDir, err := bus.AgentDir(dir, "fx", "claude-main")
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(filepath.Join(agentDir, "token"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(joinOut), strings.TrimSpace(string(token))) {
		t.Fatal("join imprimiu o token de sessão")
	}
	return workerInv.Code
}

func startMCP(t *testing.T, tbBin, dir string, args ...string) *mcpClient {
	t.Helper()
	mcp := exec.Command(tbBin, append([]string{"mcp"}, args...)...)
	mcp.Dir = dir
	in, err := mcp.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outPipe, err := mcp.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := mcp.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = mcp.Wait() })
	return &mcpClient{t: t, in: in, out: bufio.NewReader(outPipe)}
}

type busEnvelopeOut struct {
	Params struct {
		Type string `json:"type"`
		From string `json:"from"`
	} `json:"params"`
}

// Owner via CLI (one process per command) and worker via `tb mcp` (long-lived
// stdio process) exchange messages through the same store.
func TestBusCLIToMCPEndToEnd(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	workerCode := busCLISetup(t, tbBin, dir)
	c := startMCP(t, tbBin, dir)
	c.must("tb_bus_join", map[string]any{"channel": "fx", "invite": workerCode, "name": "grok-1", "vendor": "xai", "wake": "notify"})

	// Worker long-polls; the owner sends from another process while it waits.
	done := make(chan string, 1)
	go func() {
		out, isErr := c.call("tb_bus_recv", map[string]any{"wait": "10s"})
		if isErr {
			out = "ERRO: " + out
		}
		done <- out
	}()
	time.Sleep(300 * time.Millisecond)
	runBus(t, tbBin, dir, "send", "--channel", "fx", "--as", "claude-main", "--to", "agent:grok-1",
		"--type", "task.assign", "--thread", "TKT-001", "--payload", `{"ticket":"TKT-001"}`)
	var got string
	select {
	case got = <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("long-poll do MCP não recebeu a mensagem da CLI")
	}
	if !strings.Contains(got, `"task.assign"`) || !strings.Contains(got, `"agent:claude-main"`) {
		t.Fatalf("recv MCP: %s", got)
	}

	c.must("tb_bus_claim", map[string]any{"thread": "TKT-001"})
	c.must("tb_bus_complete", map[string]any{"thread": "TKT-001", "epoch": 1, "result": map[string]any{"verdict": "PASS", "commit": "a1b2c3d"}})

	var envs []busEnvelopeOut
	unmarshalOut(t, runBus(t, tbBin, dir, "recv", "--channel", "fx", "--as", "claude-main"), &envs)
	if len(envs) != 1 || envs[0].Params.Type != "task.result" || envs[0].Params.From != "agent:grok-1" {
		t.Fatalf("dono deveria receber task.result do worker: %+v", envs)
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "log", "fx"), &envs)
	if len(envs) != 2 {
		t.Fatalf("log: %+v", envs)
	}
}

func TestBusChannelExtendCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	var ch struct {
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "channel", "extend", "fx", "--ttl", "1h"), &ch)
	if ch.Name != "fx" || ch.ExpiresAt == nil || time.Until(*ch.ExpiresAt) < 50*time.Minute {
		t.Fatalf("extend 1h: %+v", ch)
	}
	ch.ExpiresAt = nil
	unmarshalOut(t, runBus(t, tbBin, dir, "channel", "extend", "fx", "--ttl", "0"), &ch)
	if ch.Name != "fx" {
		t.Fatalf("extend 0: %+v", ch)
	}
	if ch.ExpiresAt != nil {
		t.Fatalf("extend 0 deveria remover expiração: %+v", ch)
	}
	cmd := exec.Command(tbBin, "bus", "channel", "extend", "fx")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "--ttl is required") {
		t.Fatalf("sem --ttl: %v %s", err, out)
	}
}

// AC12: channel show (JSON and text) and watchdog output carry no Agent
// Card session, token, invite code or payload.
func TestBusStatusNoSecretsCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	workerCode := busCLISetup(t, tbBin, dir)
	runBus(t, tbBin, dir, "join", "fx", "--invite", workerCode, "--name", "grok-1", "--role", "worker", "--session", "resume-handle-xyz")
	runBus(t, tbBin, dir, "send", "--channel", "fx", "--as", "claude-main", "--to", "agent:grok-1", "--type", "query", "--payload", `{"secret":"payload-xyz"}`)
	runBus(t, tbBin, dir, "claim", "T1", "--channel", "fx", "--as", "grok-1")
	agentDir, err := bus.AgentDir(dir, "fx", "grok-1")
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(filepath.Join(agentDir, "token"))
	if err != nil {
		t.Fatal(err)
	}
	text := exec.Command(tbBin, "bus", "channel", "show", "fx")
	text.Dir = dir
	textOut, err := text.Output()
	if err != nil {
		t.Fatal(err)
	}
	outs := map[string][]byte{
		"show --json":     runBus(t, tbBin, dir, "channel", "show", "fx"),
		"show":            textOut,
		"watchdog --json": runBus(t, tbBin, dir, "watchdog", "fx", "--dry-run"),
	}
	for name, out := range outs {
		for _, secret := range []string{strings.TrimSpace(string(token)), workerCode, "resume-handle-xyz", "payload-xyz"} {
			if strings.Contains(string(out), secret) {
				t.Fatalf("%s leaks a secret:\n%s", name, out)
			}
		}
	}
	if !strings.Contains(string(outs["show --json"]), `"T1"`) {
		t.Fatalf("show lacks the claim:\n%s", outs["show --json"])
	}
}

// AC12 (bus-notify-discover): a GUI agent joined from the CLI and bound with
// tb mcp --bus-as reads over MCP, and tb_bus_join on that connection fails
// without replacing the token the harness uses.
func TestBusGUIOnboardingBusAs(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	workerCode := busCLISetup(t, tbBin, dir)
	agentDir, err := bus.AgentDir(dir, "fx", "claude-main")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(agentDir, "token"))
	if err != nil {
		t.Fatal(err)
	}
	c := startMCP(t, tbBin, dir, "--bus-as", "fx/claude-main", "--bus-root", dir)
	c.must("tb_bus_recv", map[string]any{})
	for _, args := range []map[string]any{
		{"channel": "fx", "invite": workerCode, "name": "claude-main", "cwd": dir},
		{"channel": "fx", "invite": workerCode, "name": "other", "cwd": dir},
	} {
		if out, isErr := c.call("tb_bus_join", args); !isErr || !strings.Contains(out, "already in channel") {
			t.Fatalf("tb_bus_join on a bound connection must answer \"already in channel\": %v %s", isErr, out)
		}
	}
	after, err := os.ReadFile(filepath.Join(agentDir, "token"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("the CLI session token changed")
	}
	c.must("tb_bus_recv", map[string]any{})
}

// AC13 (bus-notify-discover): discover lists known CLIs and runs none.
func TestBusDiscoverCLI(t *testing.T) {
	tbBin := buildTB(t)
	bin, home := t.TempDir(), t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho x > "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tbBin, "--json", "bus", "discover")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+bin, "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	var cat struct {
		V    string `json:"v"`
		CLIs []struct {
			Name string `json:"name"`
		} `json:"clis"`
	}
	unmarshalOut(t, out, &cat)
	if cat.V != "bus-discover/0.1" || len(cat.CLIs) != 1 || cat.CLIs[0].Name != "claude" {
		t.Fatalf("catalog: %s", out)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("discover executed a CLI")
	}
}

// AC8 (bus-notify-discover): --check with notify on a card that says
// manual prints one warning and exits 0.
func TestBusRunNotifyWakeMismatchCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	cfg := filepath.Join(t.TempDir(), "wake.yaml")
	if err := os.WriteFile(cfg, []byte("adapter: notify\nnotify:\n  backend: terminal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "claude-main", "--config", cfg, "--check")
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil {
		t.Fatalf("--check: %v\n%s%s", err, out, stderr.String())
	}
	if n := strings.Count(stderr.String(), "warning: wake_mismatch (card says manual, wake file says notify)"); n != 1 {
		t.Fatalf("stderr:\n%s", stderr.String())
	}
	for _, fix := range []string{"tb bus invite fx --role supervisor --name claude-main", "tb bus join fx --invite <code> --name claude-main --wake notify", "change adapter in " + cfg} {
		if !strings.Contains(stderr.String(), fix) {
			t.Fatalf("wake_mismatch does not say how to fix it (%q missing):\n%s", fix, stderr.String())
		}
	}
}

func TestFormatTreeAlignsAndIndents(t *testing.T) {
	got := formatTree([]bus.TreeNode{
		{Thread: "TKT-001", State: "claimed", Owner: "agent:claude-main", Epoch: 1, OpenChildren: 1},
		{Thread: "TKT-001/api", Parent: "TKT-001", Depth: 1, State: "completed", Owner: "agent:codex-1", Epoch: 1},
		{Thread: "TKT-001/ui", Parent: "TKT-001", Depth: 1, State: "assigned"},
	})
	want := "TKT-001        claimed    agent:claude-main  epoch 1  open 1\n" +
		"  TKT-001/api  completed  agent:codex-1      epoch 1\n" +
		"  TKT-001/ui   assigned\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	sub := formatTree([]bus.TreeNode{{Thread: "A/b", Parent: "A", Depth: 1, State: "assigned"}})
	if strings.HasPrefix(sub, " ") {
		t.Fatalf("a --thread subtree starts at column 0: %q", sub)
	}
}

// send --parent, tree (text and JSON) and the complete warning, through the CLI.
func TestBusCLIDelegationTree(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	send := func(args ...string) {
		runBus(t, tbBin, dir, append([]string{"send", "--channel", "fx", "--as", "claude-main", "--to", "role:worker", "--type", "task.assign"}, args...)...)
	}
	send("--thread", "TKT-001", "--payload", `{"note":"CLI-SECRET"}`)
	runBus(t, tbBin, dir, "claim", "--channel", "fx", "--as", "claude-main", "TKT-001")
	send("--thread", "TKT-001/api", "--parent", "TKT-001")

	text := exec.Command(tbBin, "bus", "tree", "fx")
	text.Dir = dir
	out, err := text.CombinedOutput()
	if err != nil {
		t.Fatalf("bus tree: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "TKT-001") || !strings.Contains(string(out), "  TKT-001/api") || strings.Contains(string(out), "CLI-SECRET") {
		t.Fatalf("tree text:\n%s", out)
	}
	var tr bus.TreeResult
	unmarshalOut(t, runBus(t, tbBin, dir, "tree", "fx", "--thread", "TKT-001"), &tr)
	if len(tr.Nodes) != 2 || tr.Nodes[1].Parent != "TKT-001" || tr.Nodes[0].OpenChildren != 1 {
		t.Fatalf("tree json: %+v", tr)
	}

	bad := exec.Command(tbBin, "bus", "send", "--channel", "fx", "--as", "claude-main", "--to", "role:worker",
		"--type", "task.assign", "--thread", "X", "--parent", "NOPE")
	bad.Dir = dir
	if out, err := bad.CombinedOutput(); err == nil || !strings.Contains(string(out), "parent_unknown") {
		t.Fatalf("unknown parent: %v\n%s", err, out)
	}

	done := exec.Command(tbBin, "bus", "complete", "--channel", "fx", "--as", "claude-main", "--epoch", "1", "TKT-001")
	done.Dir = dir
	var stderr bytes.Buffer
	done.Stderr = &stderr
	if err := done.Run(); err != nil {
		t.Fatalf("complete: %v\n%s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning: TKT-001 completed with 1 open children (TKT-001/api)") {
		t.Fatalf("stderr: %q", stderr.String())
	}
}

// One live client per bus identity: a second `tb mcp --bus-as`, a `tb bus run`
// and a re-join with a bound invite are all refused while the first is up.
func TestBusIdentityHeldByOneClient(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	first := exec.Command(tbBin, "mcp", "--bus-as", "fx/claude-main", "--bus-root", dir)
	first.Dir = dir
	in, err := first.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outPipe, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	c := &mcpClient{t: t, in: in, out: bufio.NewReader(outPipe)}
	c.must("tb_bus_recv", map[string]any{})
	pid := fmt.Sprintf("pid %d", first.Process.Pid)

	refused := func(name string, cmd *exec.Cmd) {
		t.Helper()
		cmd.Dir = dir
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("%s: want an exit error, got %v", name, err)
		}
		if ee.ExitCode() != 2 {
			t.Fatalf("%s: exit %d, want 2\n%s", name, ee.ExitCode(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "session_in_use") || !strings.Contains(stderr.String(), pid) {
			t.Fatalf("%s: stderr must name session_in_use and %q:\n%s", name, pid, stderr.String())
		}
	}
	refused("second mcp", exec.Command(tbBin, "mcp", "--bus-as", "fx/claude-main", "--bus-root", dir))
	refused("one-shot send", exec.Command(tbBin, "bus", "send", "--channel", "fx", "--as", "claude-main", "--to", "topic:x", "--type", "query"))
	// recv --peek reads without moving the cursor: allowed while a client holds the identity.
	runBus(t, tbBin, dir, "recv", "--channel", "fx", "--as", "claude-main", "--peek")
	refused("one-shot recv", exec.Command(tbBin, "bus", "recv", "--channel", "fx", "--as", "claude-main"))
	var inv struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "supervisor", "--name", "claude-main"), &inv)
	refused("re-join", exec.Command(tbBin, "bus", "join", "fx", "--invite", inv.Code, "--name", "claude-main"))

	// A crashed holder leaves the identity free.
	_ = first.Process.Kill()
	_ = first.Wait()
	second := startMCP(t, tbBin, dir, "--bus-as", "fx/claude-main", "--bus-root", dir)
	second.must("tb_bus_recv", map[string]any{})
}

func runBusErr(tbBin, dir string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.Command(tbBin, append([]string{"--json", "bus"}, args...)...)
	cmd.Dir = dir
	var so, se strings.Builder
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	return so.String(), se.String(), err
}

// 17 sends with one idempotency key store one message; the second answers duplicate.
func TestBusSendIdempotencyKeyCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	send := func() (dup bool) {
		var out struct {
			Duplicate bool `json:"duplicate"`
		}
		unmarshalOut(t, runBus(t, tbBin, dir, "send", "--channel", "fx", "--as", "claude-main",
			"--to", "topic:board", "--type", "query", "--idempotency-key", "k-17", "--payload", `{"n":17}`), &out)
		return out.Duplicate
	}
	if send() {
		t.Fatal("first send reported duplicate")
	}
	if !send() {
		t.Fatal("second send with the same key must be a duplicate")
	}
	var msgs []json.RawMessage
	unmarshalOut(t, runBus(t, tbBin, dir, "log", "fx"), &msgs)
	n := 0
	for _, m := range msgs {
		if strings.Contains(string(m), `"n":17`) || strings.Contains(string(m), `"n": 17`) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("stored %d messages for one idempotency key, want 1", n)
	}
}

func TestBusSendToAgentNotInChannelCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	_, stderr, err := runBusErr(tbBin, dir, "send", "--channel", "fx", "--as", "claude-main", "--to", "agent:ghost", "--type", "query")
	if err == nil || !strings.Contains(stderr, "ghost") || !strings.Contains(stderr, "is not in channel") {
		t.Fatalf("want an error naming ghost: %v\n%s", err, stderr)
	}
}

func TestBusSendWarnsOnUnenforcedDependenciesCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	for _, key := range []string{"deps", "dependencies"} {
		_, stderr, err := runBusErr(tbBin, dir, "send", "--channel", "fx", "--as", "claude-main",
			"--to", "role:worker", "--type", "task.assign", "--thread", "T-"+key, "--payload", `{"`+key+`":["T-0"]}`)
		if err != nil {
			t.Fatalf("send: %v\n%s", err, stderr)
		}
		if !strings.Contains(stderr, "warning: the bus does not enforce") {
			t.Fatalf("%s: no warning:\n%s", key, stderr)
		}
	}
	_, stderr, err := runBusErr(tbBin, dir, "send", "--channel", "fx", "--as", "claude-main",
		"--to", "role:worker", "--type", "task.assign", "--thread", "T-plain", "--payload", `{"ticket":"TKT-1"}`)
	if err != nil || strings.Contains(stderr, "warning") {
		t.Fatalf("plain payload: %v\n%s", err, stderr)
	}
}

func TestBusInviteExpiryPrintsDateCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	cmd := exec.Command(tbBin, "bus", "invite", "fx", "--role", "worker")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`expires \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`).Match(out) {
		t.Fatalf("expiry without a date: %s", out)
	}
}

// Notify onboarding (docs/bus-notify-discover.md): the GUI client's
// `tb mcp --bus-as` runs next to `tb bus run` with adapter notify; two
// harnesses for one agent are still refused.
func TestBusNotifyHarnessAlongsideMCPClient(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)
	cfg := filepath.Join(t.TempDir(), "wake.yaml")
	if err := os.WriteFile(cfg, []byte("adapter: notify\nnotify:\n  backend: terminal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "claude-main", "--config", cfg)
	run.Dir = dir
	var runErr strings.Builder
	run.Stderr = &runErr
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = run.Process.Kill(); _ = run.Wait() })
	holderPID := fmt.Sprintf("pid %d", run.Process.Pid)

	// --check takes no lock: it reports the holder once the harness is up.
	deadline := time.Now().Add(10 * time.Second)
	for {
		check := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "claude-main", "--config", cfg, "--check")
		check.Dir = dir
		var ce strings.Builder
		check.Stderr = &ce
		if err := check.Run(); err != nil {
			t.Fatalf("--check must not fail on a holder: %v\n%s", err, ce.String())
		}
		if strings.Contains(ce.String(), "warning: session_in_use") && strings.Contains(ce.String(), holderPID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first harness never took its lock\n%s", runErr.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	second := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "claude-main", "--config", cfg)
	second.Dir = dir
	var se strings.Builder
	second.Stderr = &se
	if err := second.Run(); err == nil || !strings.Contains(se.String(), "session_in_use") || !strings.Contains(se.String(), holderPID) {
		t.Fatalf("second harness: %v\n%s", err, se.String())
	}

	c := startMCP(t, tbBin, dir, "--bus-as", "fx/claude-main", "--bus-root", dir)
	c.must("tb_bus_recv", map[string]any{})
}

// Dogfood #63: tb bus invite --name prints the bound agent in text output,
// and tb bus join can omit --name when using a bound invite (while failing
// closed on mismatch or unbound invites without spending the invite).
func TestBusInviteBoundNameCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)

	// Unbound invite text output keeps the existing format (no "name ").
	unboundCmd := exec.Command(tbBin, "bus", "invite", "fx", "--role", "worker")
	unboundCmd.Dir = dir
	unboundOut, err := unboundCmd.Output()
	if err != nil {
		t.Fatalf("unbound invite: %v", err)
	}
	if strings.Contains(string(unboundOut), ", name ") {
		t.Fatalf("unbound invite should not print a bound name: %s", unboundOut)
	}

	// Bound invite text output names the bound agent.
	boundCmd := exec.Command(tbBin, "bus", "invite", "fx", "--role", "worker", "--name", "cursor-1")
	boundCmd.Dir = dir
	boundOut, err := boundCmd.Output()
	if err != nil {
		t.Fatalf("bound invite: %v", err)
	}
	if !strings.Contains(string(boundOut), "channel fx, role worker, name cursor-1, single-use") {
		t.Fatalf("bound invite output missing bound name: %s", boundOut)
	}

	// JSON output carries name when bound and omits it when unbound.
	var boundInv, unboundInv struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-2"), &boundInv)
	if boundInv.Name != "cursor-2" {
		t.Fatalf("bound invite JSON missing name: %+v", boundInv)
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker"), &unboundInv)
	if unboundInv.Name != "" {
		t.Fatalf("unbound invite JSON should omit name: %+v", unboundInv)
	}

	// Mismatched --name on a bound invite fails closed without consuming it.
	if _, stderr, err := runBusErr(tbBin, dir, "join", "fx", "--invite", boundInv.Code, "--name", "wrong"); err == nil || !strings.Contains(stderr, "invalid or expired invite") {
		t.Fatalf("mismatched name: err=%v stderr=%s", err, stderr)
	}

	// Omitting --name on a bound invite defaults to the bound name.
	var sess struct {
		Name    string `json:"name"`
		AgentID string `json:"agent_id"`
		Role    string `json:"role"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", boundInv.Code), &sess)
	if sess.Name != "cursor-2" || sess.AgentID != "agent:cursor-2" || sess.Role != "worker" {
		t.Fatalf("join without --name on bound invite: %+v", sess)
	}

	// Omitting --name on an unbound invite fails closed without consuming it.
	if _, stderr, err := runBusErr(tbBin, dir, "join", "fx", "--invite", unboundInv.Code); err == nil || !strings.Contains(stderr, "invalid agent name") {
		t.Fatalf("unbound join without --name: err=%v stderr=%s", err, stderr)
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", unboundInv.Code, "--name", "worker-u"), &sess)
	if sess.Name != "worker-u" {
		t.Fatalf("unbound join after retry: %+v", sess)
	}
}

func writeBusWakeFile(t *testing.T, dir, channel, name, content string, mode os.FileMode) string {
	t.Helper()
	p, err := busrun.ConfigPath(dir, channel, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// Dogfood #64: tb bus join without --wake auto-detects an existing wake file
// for the channel/agent under $XDG_STATE_HOME/toolbelt/bus/, and tb bus run
// --invite validates the wake file and records its adapter before spending
// the single-use invite.
func TestBusJoinAutoDetectsWakeFileCLI(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)

	notifyYAML := "adapter: notify\nnotify:\n  backend: terminal\n"
	writeBusWakeFile(t, dir, "fx", "cursor-1", notifyYAML, 0o600)

	// Bound invite + no --name + no --wake picks up name and wake from the wake file.
	var inv1 struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-1"), &inv1)
	var sess struct {
		Name string `json:"name"`
		Card struct {
			Wake string `json:"wake"`
		} `json:"card"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", inv1.Code), &sess)
	if sess.Name != "cursor-1" || sess.Card.Wake != "notify" {
		t.Fatalf("auto-detected join: %+v", sess)
	}

	// tb bus run --check produces zero wake_mismatch warnings.
	checkCmd := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "cursor-1", "--check")
	checkCmd.Dir = dir
	var checkStderr strings.Builder
	checkCmd.Stderr = &checkStderr
	if out, err := checkCmd.Output(); err != nil {
		t.Fatalf("--check failed: %v\n%s%s", err, out, checkStderr.String())
	}
	if strings.Contains(checkStderr.String(), "wake_mismatch") {
		t.Fatalf("unexpected wake_mismatch after auto-detect join:\n%s", checkStderr.String())
	}

	// Explicit --wake overrides an existing wake file.
	writeBusWakeFile(t, dir, "fx", "cursor-2", notifyYAML, 0o600)
	var inv2 struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-2"), &inv2)
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", inv2.Code, "--name", "cursor-2", "--wake", "manual"), &sess)
	if sess.Card.Wake != "manual" {
		t.Fatalf("explicit --wake manual should override wake file: %+v", sess)
	}

	// Card file wake field is honored when --wake is not passed.
	writeBusWakeFile(t, dir, "fx", "cursor-3", notifyYAML, 0o600)
	cardPath := filepath.Join(t.TempDir(), "card.json")
	if err := os.WriteFile(cardPath, []byte(`{"name":"cursor-3","wake":"exec"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var inv3 struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-3"), &inv3)
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", inv3.Code, "--card", cardPath), &sess)
	if sess.Card.Wake != "exec" {
		t.Fatalf("card.json wake should not be overwritten: %+v", sess)
	}

	// Loose-permission wake file fails closed BEFORE burning the single-use invite.
	loosePath := writeBusWakeFile(t, dir, "fx", "cursor-4", notifyYAML, 0o644)
	var inv4 struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-4"), &inv4)
	if _, stderr, err := runBusErr(tbBin, dir, "join", "fx", "--invite", inv4.Code, "--name", "cursor-4"); err == nil || !strings.Contains(stderr, "chmod 600") {
		t.Fatalf("loose wake file should fail closed: err=%v stderr=%s", err, stderr)
	}
	if err := os.Chmod(loosePath, 0o600); err != nil {
		t.Fatal(err)
	}
	// Same invite is still unspent and now succeeds with wake: notify.
	unmarshalOut(t, runBus(t, tbBin, dir, "join", "fx", "--invite", inv4.Code, "--name", "cursor-4"), &sess)
	if sess.Card.Wake != "notify" {
		t.Fatalf("retry after chmod 600: %+v", sess)
	}

	// tb bus run --invite also validates the wake file before spending the invite
	// and records the wake file's adapter (no wake_mismatch).
	var inv5 struct{ Code string }
	unmarshalOut(t, runBus(t, tbBin, dir, "invite", "fx", "--role", "worker", "--name", "cursor-5"), &inv5)
	badRun := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "cursor-5", "--invite", inv5.Code, "--check")
	badRun.Dir = dir
	if out, err := badRun.CombinedOutput(); err == nil {
		t.Fatalf("tb bus run --invite without wake file should fail: %s", out)
	}
	// Invite was not spent; after writing the wake file, run --invite --check joins cleanly.
	writeBusWakeFile(t, dir, "fx", "cursor-5", notifyYAML, 0o600)
	okRun := exec.Command(tbBin, "bus", "run", "--channel", "fx", "--as", "cursor-5", "--invite", inv5.Code, "--check")
	okRun.Dir = dir
	var okStderr strings.Builder
	okRun.Stderr = &okStderr
	if out, err := okRun.Output(); err != nil {
		t.Fatalf("tb bus run --invite after wake file: %v\n%s%s", err, out, okStderr.String())
	}
	if strings.Contains(okStderr.String(), "wake_mismatch") {
		t.Fatalf("unexpected wake_mismatch on tb bus run --invite:\n%s", okStderr.String())
	}
}

func runBusText(t *testing.T, tbBin, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(tbBin, append([]string{"bus"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tb bus %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func assertBusErrContains(t *testing.T, tbBin, dir, want string, args ...string) {
	t.Helper()
	if _, stderr, err := runBusErr(tbBin, dir, args...); err == nil || !strings.Contains(stderr, want) {
		t.Fatalf("tb bus %v: want err containing %q, got err=%v stderr=%s", args, want, err, stderr)
	}
}

func TestBusCoordinationCLIEndToEnd(t *testing.T) {
	tbBin := buildTB(t)
	dir := t.TempDir()
	workerCode := busCLISetup(t, tbBin, dir)
	runBus(t, tbBin, dir, "join", "fx", "--invite", workerCode, "--name", "grok-1", "--role", "worker")
	runBus(t, tbBin, dir, "channel", "create", "open-ch", "--owner", "claude-main")

	// Send T-1 and T-2 (--dep T-1, overlapping --path) -> overlap warning on stderr.
	runBus(t, tbBin, dir, "send", "--channel", "fx", "--as", "claude-main", "--to", "role:worker",
		"--type", "task.assign", "--thread", "T-1", "--path", "internal/bus/**", "--payload", `{"secret":"CLI-TASKS-SECRET"}`)
	_, stderr, err := runBusErr(tbBin, dir, "send", "--channel", "fx", "--as", "claude-main", "--to", "role:worker",
		"--type", "task.assign", "--thread", "T-2", "--dep", "T-1", "--path", "internal/bus/store.go")
	if err != nil || !strings.Contains(stderr, "warning: path overlap on T-2 with T-1") {
		t.Fatalf("overlap warning: err=%v stderr=%s", err, stderr)
	}

	assertBusErrContains(t, tbBin, dir, "deps_blocked", "claim", "T-2", "--channel", "fx", "--as", "grok-1")
	runBus(t, tbBin, dir, "claim", "T-1", "--channel", "fx", "--as", "grok-1")
	assertTasksCLI(t, tbBin, dir)

	// Path conflict on another owner's standalone claim; --force overrides; release frees paths.
	assertBusErrContains(t, tbBin, dir, "path_conflict", "claim", "RES-1", "--channel", "fx", "--as", "claude-main", "--path", "internal/bus/lease.go")
	runBus(t, tbBin, dir, "claim", "RES-1", "--channel", "fx", "--as", "claude-main", "--path", "internal/bus/lease.go", "--force")
	runBus(t, tbBin, dir, "release", "RES-1", "--channel", "fx", "--as", "claude-main", "--reason", "done_early")

	// Complete T-1 unblocks T-2; supervisor force-releases T-2 after grok-1 claims it.
	var comp struct {
		Unblocked []string `json:"unblocked"`
	}
	unmarshalOut(t, runBus(t, tbBin, dir, "complete", "T-1", "--channel", "fx", "--as", "grok-1", "--epoch", "1"), &comp)
	if len(comp.Unblocked) != 1 || comp.Unblocked[0] != "T-2" {
		t.Fatalf("complete unblocked: %+v", comp)
	}
	runBus(t, tbBin, dir, "claim", "T-2", "--channel", "fx", "--as", "grok-1")
	runBus(t, tbBin, dir, "release", "T-2", "--channel", "fx", "--as", "claude-main", "--force", "--reason", "reassign")

	// Channel close refuses new sends while keeping tasks/show readable; list --open hides closed channel.
	runBus(t, tbBin, dir, "channel", "close", "fx")
	assertBusErrContains(t, tbBin, dir, "channel_closed", "send", "--channel", "fx", "--as", "claude-main", "--to", "topic:board", "--type", "query")
	runBus(t, tbBin, dir, "tasks", "fx")
	runBus(t, tbBin, dir, "channel", "show", "fx")
	var openChs []bus.Channel
	unmarshalOut(t, runBus(t, tbBin, dir, "channel", "list", "--open"), &openChs)
	if len(openChs) != 1 || openChs[0].Name != "open-ch" {
		t.Fatalf("channel list --open: %+v", openChs)
	}
}

func assertTasksCLI(t *testing.T, tbBin, dir string) {
	t.Helper()
	tasksText := runBusText(t, tbBin, dir, "tasks", "fx")
	if !strings.Contains(tasksText, "T-1") || !strings.Contains(tasksText, "blocked_by=T-1") || strings.Contains(tasksText, "CLI-TASKS-SECRET") {
		t.Fatalf("tasks text:\n%s", tasksText)
	}
	var tasksJSON bus.TasksResult
	unmarshalOut(t, runBus(t, tbBin, dir, "tasks", "fx", "--state", "blocked"), &tasksJSON)
	if len(tasksJSON.Tasks) != 1 || tasksJSON.Tasks[0].Thread != "T-2" {
		t.Fatalf("tasks json blocked: %+v", tasksJSON)
	}
}
