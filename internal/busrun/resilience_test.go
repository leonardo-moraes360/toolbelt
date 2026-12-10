package busrun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

// Shared test helpers keep resilience tests concise and duplication-free.

func parseAuditEvents(t *testing.T, e *env) []Event {
	t.Helper()
	raw := strings.TrimSpace(readAudit(t, e))
	if raw == "" {
		return nil
	}
	var out []Event
	for _, line := range strings.Split(raw, "\n") {
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid audit line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

func findAuditEvents(events []Event, name string) []Event {
	var matched []Event
	for _, ev := range events {
		if ev.Event == name {
			matched = append(matched, ev)
		}
	}
	return matched
}

func openResilienceHarness(t *testing.T, e *env, a Adapter, attempts int) *Harness {
	t.Helper()
	h, err := Open(&Options{
		Root:             e.root,
		Channel:          "ch",
		Name:             "w",
		Adapter:          a,
		Poll:             10 * time.Millisecond,
		Backoff:          5 * time.Millisecond,
		Attempts:         attempts,
		AllowUnsandboxed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func streamHarnessYAML(cmd, harnessExtra, topExtra string) string {
	return "adapter: harness\nharness:\n  vendor: claude\n  command: " + cmd + "\n  stream_json: true\n" + harnessExtra +
		"coalesce:\n  debounce: 30ms\n  max_delay: 500ms\n" + topExtra
}

func TestResilienceConfigValidation(t *testing.T) {
	e := newEnv(t)
	badCases := map[string]string{
		"adapter: harness\nharness:\n  vendor: claude\n  stream_json: true\n  permission_mode: bypassPermissions\n": "bypassPermissions",
		"adapter: exec\nexec:\n  argv: [/bin/true]\nsilence_timeout: -1s\n":                                         "silence_timeout",
		"adapter: exec\nexec:\n  argv: [/bin/true]\nquota:\n  cooldown: 2m\n  max_cooldown: 1m\n":                   "quota",
		"adapter: exec\nexec:\n  argv: [/bin/true]\nrest_review:\n  max_identical_stops: -1\n":                      "rest_review",
		"adapter: harness\nharness:\n  vendor: claude\n  stream_json: true\nrouter_tasks:\n  from: router\n":        "router_tasks",
	}
	for body, want := range badCases {
		p := e.writeConfig(t, body)
		if _, err := LoadConfig(p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err=%v, want substring %q", body, err, want)
		}
	}

	// Configuring rest_review.cooldown defaults max_identical_stops to 3.
	p := e.writeConfig(t, "adapter: exec\nexec:\n  argv: [/bin/true]\nrest_review:\n  cooldown: 5m\n")
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RestReview.MaxIdenticalStops != 3 || cfg.RestReview.Cooldown != 5*time.Minute {
		t.Fatalf("rest_review defaults: %+v", cfg.RestReview)
	}
	if cfg.Quota.Cooldown != time.Minute || cfg.Quota.MaxCooldown != 30*time.Minute {
		t.Fatalf("quota defaults: %+v", cfg.Quota)
	}
}

func TestStreamJSONCheckRefusesFailClosedSandbox(t *testing.T) {
	e := newEnv(t)
	script := writeScript(t, t.TempDir(), "claude", "exit 0\n")
	e.writeConfig(t, streamHarnessYAML(script, "", ""))
	t.Cleanup(sandbox.OverrideLandlockProbe(func() (bool, int, error) {
		return false, 0, errors.New("simulated: no Landlock")
	}))
	h, err := Open(&Options{Root: e.root, Channel: "ch", Name: "w", NoLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Check(); err == nil || !strings.Contains(err.Error(), "--allow-unsandboxed") {
		t.Fatalf("expected fail-closed sandbox refusal in stream_json mode, got: %v", err)
	}
}

func TestStreamJSONIdleNeverSpawns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	marker := filepath.Join(e.root, "spawned.log")
	script := writeScript(t, t.TempDir(), "claude", "echo $$ >> "+marker+"\n")
	e.writeConfig(t, streamHarnessYAML(script, "", ""))
	h := openResilienceHarness(t, e, nil, 2)
	runFor(t, h, 200*time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("persistent stream_json child must not spawn while idle")
	}
}

func TestStreamJSONMultiWakeReuseAndRespawn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	spawnLog := filepath.Join(e.root, "spawns.log")
	argvLog := filepath.Join(e.root, "argv.log")
	turnLog := filepath.Join(e.root, "turns.log")

	// Fake persistent claude: handles up to 2 NDJSON user turns per process,
	// then exits so the 3rd wake exercises transparent respawn with --resume.
	script := writeScript(t, t.TempDir(), "claude", `
echo "$$" >> `+spawnLog+`
echo "$*" >> `+argvLog+`
n=0
while IFS= read -r line; do
  n=$((n + 1))
  echo "$$:$n" >> `+turnLog+`
  echo '{"type":"system","subtype":"init","session_id":"stream-s1","mcp_servers":[{"name":"toolbelt","status":"connected"}]}'
  echo '{"type":"user","message":{"content":[{"type":"tool_result","content":"TOP_SECRET_PAYLOAD"}]}}'
  echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"stream-s1","result":"saw TOP_SECRET_PAYLOAD"}'
  if [ "$n" -ge 2 ]; then
    exit 0
  fi
done
`)
	e.writeConfig(t, streamHarnessYAML(script, "", ""))
	h := openResilienceHarness(t, e, nil, 2)

	for i := 1; i <= 3; i++ {
		e.send(t, bus.TypeQuery, `{"secret":"TOP_SECRET_PAYLOAD"}`)
		runUntilAudit(t, h, e, "wake_ok", i)
	}
	h.Close()

	assertStreamReuseAndRespawnLogs(t, e, turnLog, argvLog)
}

func assertStreamReuseAndRespawnLogs(t *testing.T, e *env, turnLog, argvLog string) {
	t.Helper()
	turnsRaw, err := os.ReadFile(turnLog)
	if err != nil {
		t.Fatalf("turns log missing: %v\naudit:\n%s", err, readAudit(t, e))
	}
	turns := strings.Split(strings.TrimSpace(string(turnsRaw)), "\n")
	if len(turns) != 3 {
		t.Fatalf("expected 3 turns, got %v\naudit:\n%s", turns, readAudit(t, e))
	}
	pid1, _, _ := strings.Cut(turns[0], ":")
	pid2, _, _ := strings.Cut(turns[1], ":")
	pid3, _, _ := strings.Cut(turns[2], ":")
	if pid1 != pid2 || pid3 == pid1 {
		t.Fatalf("expected wake 1+2 to share PID and wake 3 to respawn: %v", turns)
	}

	argvRaw, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	argvLines := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	if len(argvLines) != 2 {
		t.Fatalf("expected 2 spawns, got %d: %v", len(argvLines), argvLines)
	}
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--strict-mcp-config", "--permission-mode default"} {
		if !strings.Contains(argvLines[0], want) {
			t.Errorf("spawn 1 argv missing %q: %s", want, argvLines[0])
		}
	}
	if strings.Contains(string(argvRaw), "bypassPermissions") || strings.Contains(string(argvRaw), "dangerously-skip-permissions") {
		t.Fatalf("forbidden permission flag in argv: %s", argvRaw)
	}
	if !strings.Contains(argvLines[1], "--resume stream-s1") {
		t.Fatalf("respawned child missing --resume stream-s1: %s", argvLines[1])
	}
	audit := readAudit(t, e)
	if strings.Contains(audit, "TOP_SECRET_PAYLOAD") {
		t.Fatalf("payload leaked into audit: %s", audit)
	}
	if got := len(findAuditEvents(parseAuditEvents(t, e), "wake_ok")); got != 3 {
		t.Fatalf("expected 3 wake_ok events, got %d", got)
	}
}

func TestStreamJSONSessionResetAndToolbeltFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	// Session reset on "No conversation found" when spawning with --resume.
	e := newEnv(t)
	script := writeScript(t, t.TempDir(), "claude", `
case "$*" in
  *"--resume stale-sess"*)
    IFS= read -r _
    echo "No conversation found with session ID: stale-sess" >&2
    exit 1
    ;;
esac
while IFS= read -r _; do
  echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"fresh-s2"}'
done
`)
	e.writeConfig(t, streamHarnessYAML(script, "  session: stale-sess\n", ""))
	e.send(t, bus.TypeQuery, "")
	h := openResilienceHarness(t, e, nil, 1)
	if err := h.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if h.st.Session != "fresh-s2" {
		t.Fatalf("expected fresh-s2 session after reset, got %q", h.st.Session)
	}
	if len(findAuditEvents(parseAuditEvents(t, e), "session_reset")) != 1 {
		t.Fatalf("expected session_reset audit event: %s", readAudit(t, e))
	}

	// Toolbelt MCP server failed in init event.
	e2 := newEnv(t)
	badScript := writeScript(t, t.TempDir(), "claude", `
IFS= read -r _
echo '{"type":"system","subtype":"init","mcp_servers":[{"name":"toolbelt","status":"failed"}]}'
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"s1"}'
`)
	e2.writeConfig(t, streamHarnessYAML(badScript, "", ""))
	h2 := openResilienceHarness(t, e2, nil, 1)
	out, err := h2.adapter.Wake(context.Background(), &Packet{Channel: "ch", Agent: "w"}, &State{})
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode == 0 || !strings.Contains(out.Output, "session_in_use") {
		t.Fatalf("expected session_in_use failure, got %+v", out)
	}
}

func TestParseRateLimitEvent(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	cases := []struct {
		name      string
		line      string
		wantLimit bool
		wantMin   time.Duration
		wantSub   string
	}{
		{
			name:      "allowed_ignored",
			line:      `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","resetsAt":1700000120}}`,
			wantLimit: false,
		},
		{
			name:      "allowed_warning_ignored",
			line:      `{"type":"rate_limit_event","status":"allowed_warning","rateLimitType":"five_hour"}`,
			wantLimit: false,
		},
		{
			name:      "nested_rejected_unix_sec",
			line:      `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1700000045}}`,
			wantLimit: true,
			wantMin:   44 * time.Second,
			wantSub:   "type=five_hour",
		},
		{
			name:      "top_level_retry_after_duration",
			line:      `{"type":"rate_limit_event","status":"rate_limited","retry_after":"250ms"}`,
			wantLimit: true,
			wantMin:   200 * time.Millisecond,
			wantSub:   "status=rate_limited",
		},
		{
			name:      "error_event_rate_limit",
			line:      `{"type":"error","error":{"type":"rate_limit_error"},"retry_after":12}`,
			wantLimit: true,
			wantMin:   11 * time.Second,
			wantSub:   "source=error_event",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sig := parseRateLimitEvent([]byte(tc.line), now)
			if sig.Limited != tc.wantLimit {
				t.Fatalf("Limited=%v want %v (%+v)", sig.Limited, tc.wantLimit, sig)
			}
			if tc.wantLimit {
				if sig.RetryAfter < tc.wantMin {
					t.Fatalf("RetryAfter=%s want >= %s", sig.RetryAfter, tc.wantMin)
				}
				if !strings.Contains(sig.Detail, tc.wantSub) {
					t.Fatalf("Detail=%q missing %q", sig.Detail, tc.wantSub)
				}
			}
		})
	}

	txtSig := detectTextRateLimit("HTTP 429 Too Many Requests; retry-after: 15 (secret=sk-ant-secret123456)", "stderr")
	if !txtSig.Limited || txtSig.RetryAfter != 15*time.Second || strings.Contains(txtSig.Detail, "sk-ant") {
		t.Fatalf("unexpected text rate limit signal: %+v", txtSig)
	}
}

func TestQuotaGuardStreamJSONBackoffAndRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	countFile := filepath.Join(e.root, "calls.txt")
	// Turn 1 emits a rejected rate_limit_event with a short retry_after (180ms);
	// Turn 2 succeeds cleanly. Also injects a secret into error text to verify zero leak.
	script := writeScript(t, t.TempDir(), "claude", `
n=0
while IFS= read -r _; do
  n=$((n + 1))
  echo "$n" >> `+countFile+`
  if [ "$n" -eq 1 ]; then
    echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","retry_after":"180ms"}}'
    echo '{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":0,"result":"quota hit with sk-ant-SECRETVALUE1234567890"}'
  else
    echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"rl-ok"}'
  fi
done
`)
	e.writeConfig(t, streamHarnessYAML(script, "", "quota:\n  cooldown: 150ms\n  max_cooldown: 1s\n"))
	e.send(t, bus.TypeQuery, `{"payload":"DO_NOT_LEAK"}`)
	h := openResilienceHarness(t, e, nil, 4)

	// Run until recovery succeeds: turn 1 hits rate_limit and pauses without burning
	// retries; after the 180ms cooldown elapses, turn 2 wakes and succeeds.
	runUntilAudit(t, h, e, "wake_ok", 1)
	events := parseAuditEvents(t, e)
	rlEvents := findAuditEvents(events, "rate_limited")
	if len(rlEvents) != 1 {
		t.Fatalf("expected 1 rate_limited event, got %d\naudit:\n%s", len(rlEvents), readAudit(t, e))
	}
	if len(findAuditEvents(events, "wake_failed")) != 0 || len(findAuditEvents(events, "wake_attempt_failed")) != 0 {
		t.Fatalf("rate_limit must pause cleanly without retry-burn or wake_failed:\n%s", readAudit(t, e))
	}
	if strings.Contains(readAudit(t, e), "SECRETVALUE") || strings.Contains(readAudit(t, e), "DO_NOT_LEAK") {
		t.Fatalf("secret/payload leaked into audit:\n%s", readAudit(t, e))
	}
	if !strings.Contains(rlEvents[0].Detail, "type=five_hour") || !strings.Contains(rlEvents[0].Detail, "status=rejected") {
		t.Fatalf("unexpected rate_limited detail: %q", rlEvents[0].Detail)
	}
	wakeStarts := findAuditEvents(events, "wake_start")
	if len(wakeStarts) != 2 {
		t.Fatalf("expected 2 wake_start events (1 rate-limited + 1 recovered), got %d:\n%s", len(wakeStarts), readAudit(t, e))
	}
	if gap := wakeStarts[1].Time.Sub(rlEvents[0].Time); gap < 150*time.Millisecond {
		t.Fatalf("recovery woke too early (%s after rate_limited, want >= 150ms):\n%s", gap, readAudit(t, e))
	}
	if len(findAuditEvents(events, "wake_ok")) != 1 {
		t.Fatalf("expected recovery wake_ok after cooldown:\n%s", readAudit(t, e))
	}
	rawCalls, _ := os.ReadFile(countFile)
	if got := len(strings.Split(strings.TrimSpace(string(rawCalls)), "\n")); got != 2 {
		t.Fatalf("expected exactly 2 child turns (1 rate-limited + 1 recovered), got %d", got)
	}
}

func TestQuotaGuardOneShotClaudeBackoff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	script := writeScript(t, t.TempDir(), "claude", `
echo '{"type":"rate_limit_event","status":"rejected","rateLimitType":"seven_day","retry_after":"10s"}'
echo '{"type":"result","subtype":"error","is_error":true,"num_turns":0,"result":"rate limited"}'
exit 1
`)
	e.writeConfig(t, "adapter: harness\nharness:\n  vendor: claude\n  command: "+script+"\ncoalesce:\n  debounce: 20ms\n  max_delay: 200ms\n")
	e.send(t, bus.TypeQuery, "")
	h := openResilienceHarness(t, e, nil, 4)
	runUntilAudit(t, h, e, "rate_limited", 1)
	runFor(t, h, 150*time.Millisecond)

	events := parseAuditEvents(t, e)
	if len(findAuditEvents(events, "rate_limited")) != 1 {
		t.Fatalf("expected 1 rate_limited event in one-shot mode:\n%s", readAudit(t, e))
	}
	if len(findAuditEvents(events, "wake_start")) != 1 {
		t.Fatalf("must not retry immediately while rate-limited:\n%s", readAudit(t, e))
	}
}

func TestSilenceWatchdogTerminatesAndRecovers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	cases := []struct {
		name     string
		yamlFn   func(script string) string
		scriptFn func(stateFile string) string
	}{
		{
			name: "exec_oneshot",
			yamlFn: func(script string) string {
				return "adapter: exec\nexec:\n  argv: [" + script + "]\ntimeout: 5s\nsilence_timeout: 120ms\ncoalesce:\n  debounce: 20ms\n  max_delay: 200ms\n"
			},
			scriptFn: func(stateFile string) string {
				return `
if [ ! -f "` + stateFile + `" ]; then
  echo 1 > "` + stateFile + `"
  sleep 10
fi
echo "recovered"
`
			},
		},
		{
			name: "claude_stream_json",
			yamlFn: func(script string) string {
				return streamHarnessYAML(script, "", "timeout: 5s\nsilence_timeout: 120ms\n")
			},
			scriptFn: func(stateFile string) string {
				return `
IFS= read -r _
if [ ! -f "` + stateFile + `" ]; then
  echo 1 > "` + stateFile + `"
  sleep 10
fi
echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"after-silence"}'
`
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			stateFile := filepath.Join(e.root, "attempt.flag")
			script := writeScript(t, t.TempDir(), "child", tc.scriptFn(stateFile))
			e.writeConfig(t, tc.yamlFn(script))
			e.send(t, bus.TypeQuery, "")
			h := openResilienceHarness(t, e, nil, 3)

			start := time.Now()
			if err := h.Run(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			if elapsed > 3*time.Second {
				t.Fatalf("silence watchdog took too long (%s); expected termination well under 5s timeout", elapsed)
			}
			events := parseAuditEvents(t, e)
			if len(findAuditEvents(events, "silence_timeout")) != 1 {
				t.Fatalf("expected 1 silence_timeout event:\n%s", readAudit(t, e))
			}
			if len(findAuditEvents(events, "wake_ok")) != 1 {
				t.Fatalf("expected recovery wake_ok after silence_timeout:\n%s", readAudit(t, e))
			}
		})
	}
}

func TestSilenceWatchdogAllowsActiveChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	// Sleeps 6 x 60ms = 360ms total (> 250ms silence_timeout), emitting output
	// each step so the silence watchdog resets and never kills it.
	script := writeScript(t, t.TempDir(), "chatty", `
for i in 1 2 3 4 5 6; do
  echo "tick $i"
  sleep 0.06
done
`)
	e.writeConfig(t, "adapter: exec\nexec:\n  argv: ["+script+"]\ntimeout: 5s\nsilence_timeout: 250ms\n")
	e.send(t, bus.TypeQuery, "")
	h := openResilienceHarness(t, e, nil, 1)
	if err := h.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	events := parseAuditEvents(t, e)
	if len(findAuditEvents(events, "silence_timeout")) != 0 {
		t.Fatalf("active child should not trip silence_timeout:\n%s", readAudit(t, e))
	}
	if len(findAuditEvents(events, "wake_ok")) != 1 {
		t.Fatalf("expected wake_ok:\n%s", readAudit(t, e))
	}
}

func TestSilenceWatchdogAllowsBusProgressWithoutOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	// Child sleeps 350ms silently (> 200ms silence_timeout), while bus progress
	// keeps ticking until h.Run finishes so the silence watchdog resets.
	script := writeScript(t, t.TempDir(), "silent-worker", "sleep 0.35\n")
	e.writeConfig(t, "adapter: exec\nexec:\n  argv: ["+script+"]\ntimeout: 5s\nsilence_timeout: 200ms\n")
	e.send(t, bus.TypeQuery, "")
	h := openResilienceHarness(t, e, nil, 1)

	stopCtx, stopSend := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopCtx.Done():
				return
			case <-ticker.C:
				_, _ = e.store.Send(e.worker, &bus.SendInput{To: "agent:boss", Type: bus.TypeTaskStatus})
			}
		}
	}()
	runErr := h.Run(context.Background(), true)
	stopSend()
	<-done
	if runErr != nil {
		t.Fatal(runErr)
	}
	events := parseAuditEvents(t, e)
	if len(findAuditEvents(events, "silence_timeout")) != 0 {
		t.Fatalf("bus progress should keep silence watchdog alive:\n%s", readAudit(t, e))
	}
	if len(findAuditEvents(events, "wake_ok")) != 1 {
		t.Fatalf("expected wake_ok:\n%s", readAudit(t, e))
	}
}

func TestStopFingerprintDeterministicAndSecretFree(t *testing.T) {
	fp1 := computeStopFingerprint("exit:1", "nonzero_exit", false)
	fp2 := computeStopFingerprint("exit:1", "nonzero_exit", false)
	fp3 := computeStopFingerprint("exit:2", "nonzero_exit", false)
	fp4 := computeStopFingerprint("exit:1", "timeout", false)
	if fp1 != fp2 || len(fp1) != 64 {
		t.Fatalf("fingerprint not deterministic SHA-256 hex: %q vs %q", fp1, fp2)
	}
	if fp1 == fp3 || fp1 == fp4 {
		t.Fatalf("distinct exit/reason must produce distinct fingerprints: %q %q %q", fp1, fp3, fp4)
	}
	// Secrets in Output must never change normalized stop reason or leak into it.
	rA := normalizeStopReason(&Outcome{ExitCode: 1, Output: "boom token=ghp_111111111111"}, nil)
	rB := normalizeStopReason(&Outcome{ExitCode: 1, Output: "boom token=ghp_222222222222"}, nil)
	if rA != rB || strings.Contains(rA, "ghp_") {
		t.Fatalf("stop reason must be normalized and secret-free: %q vs %q", rA, rB)
	}
}

type scriptedAdapter struct {
	mu    sync.Mutex
	calls int
	fn    func(call int, p *Packet) (Outcome, error)
}

func (s *scriptedAdapter) Wake(_ context.Context, p *Packet, _ *State) (Outcome, error) {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.mu.Unlock()
	return s.fn(n, p)
}

func (s *scriptedAdapter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestRestReviewTriggersCooldownOnIdenticalNoProgressStops(t *testing.T) {
	e := newEnv(t)
	e.writeConfig(t, fastCfg+"rest_review:\n  max_identical_stops: 3\n  cooldown: 5s\n")
	e.send(t, bus.TypeQuery, "")

	a := &scriptedAdapter{fn: func(_ int, _ *Packet) (Outcome, error) {
		return Outcome{ExitCode: 1, Output: "failed without progress"}, nil
	}}
	// Attempts=5, but rest_review threshold=3 must pause on attempt 3 without burning 4 & 5.
	h := openResilienceHarness(t, e, a, 5)
	runUntilAudit(t, h, e, "rest_review", 1)

	if got := a.count(); got != 3 {
		t.Fatalf("expected rest_review to halt at 3 identical no-progress stops, got %d calls", got)
	}
	events := parseAuditEvents(t, e)
	rr := findAuditEvents(events, "rest_review")
	if len(rr) != 1 {
		t.Fatalf("expected 1 rest_review event, got %d:\n%s", len(rr), readAudit(t, e))
	}
	for _, want := range []string{"fingerprint=", "consecutive_stops=3", "exit_class=exit:1", "cooldown=5s"} {
		if !strings.Contains(rr[0].Detail, want) {
			t.Errorf("rest_review detail missing %q: %q", want, rr[0].Detail)
		}
	}
	// New message during rest cooldown must not wake early.
	e.send(t, bus.TypeUrgent, "")
	runFor(t, h, 150*time.Millisecond)
	if got := a.count(); got != 3 {
		t.Fatalf("woke during rest_review cooldown: calls=%d", got)
	}
}

func TestRestReviewResetsOnBusProgress(t *testing.T) {
	e := newEnv(t)
	e.writeConfig(t, "adapter: exec\nexec:\n  argv: [/bin/true]\ncoalesce:\n  debounce: 20ms\n  max_delay: 100ms\nbudget:\n  max_wakes: 20\n  per: 1h\nrest_review:\n  max_identical_stops: 3\n  cooldown: 500ms\n")

	a := &scriptedAdapter{fn: func(call int, _ *Packet) (Outcome, error) {
		// On call 3, make genuine bus progress (recv), resetting identical stop counter.
		if call == 3 {
			_, _ = e.store.Recv(context.Background(), e.worker, bus.RecvOptions{})
		}
		return Outcome{ExitCode: 0, StopReason: "result:success"}, nil
	}}
	h := openResilienceHarness(t, e, a, 2)

	// Calls 1 & 2: no progress (count 1, 2); Call 3: progress (reset to 0);
	// Calls 4 & 5: no progress (count 1, 2) — still no rest_review.
	for i := 1; i <= 5; i++ {
		e.send(t, bus.TypeQuery, "")
		if err := h.Run(context.Background(), true); err != nil {
			t.Fatal(err)
		}
	}
	if len(findAuditEvents(parseAuditEvents(t, e), "rest_review")) != 0 {
		t.Fatalf("progress on call 3 should have reset rest_review counter:\n%s", readAudit(t, e))
	}
	if h.st.IdenticalStops != 2 {
		t.Fatalf("expected IdenticalStops=2, got %d", h.st.IdenticalStops)
	}

	// Call 6: 3rd consecutive identical no-progress stop -> triggers rest_review!
	e.send(t, bus.TypeQuery, "")
	if err := h.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(findAuditEvents(parseAuditEvents(t, e), "rest_review")) != 1 {
		t.Fatalf("expected rest_review on 6th turn (3rd consecutive no-progress):\n%s", readAudit(t, e))
	}
}

func TestStreamJSONFloodedStdoutDoesNotDeadlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	floodLoop := "i=0; while [ $i -lt 100 ]; do i=$((i+1)); echo '{\"type\":\"assistant\",\"n\":'$i'}'; done\n"

	t.Run("toolbelt_failed_flood", func(t *testing.T) {
		e := newEnv(t)
		script := writeScript(t, t.TempDir(), "claude",
			"IFS= read -r _\n"+
				`echo '{"type":"system","subtype":"init","mcp_servers":[{"name":"toolbelt","status":"failed"}]}'`+"\n"+
				floodLoop+"sleep 10\n")
		e.writeConfig(t, streamHarnessYAML(script, "", ""))
		h := openResilienceHarness(t, e, nil, 1)
		ctx, cancel := context.WithTimeout(context.Background(), testWaitTimeout)
		defer cancel()
		out, err := h.adapter.Wake(ctx, &Packet{Channel: "ch", Agent: "w"}, &State{})
		if err != nil {
			t.Fatal(err)
		}
		if out.ExitCode == 0 || !strings.Contains(out.Output, "session_in_use") {
			t.Fatalf("expected session_in_use without deadlock, got %+v", out)
		}
	})

	t.Run("cancel_with_flood", func(t *testing.T) {
		e := newEnv(t)
		script := writeScript(t, t.TempDir(), "claude", "IFS= read -r _\n"+floodLoop+"sleep 10\n")
		e.writeConfig(t, streamHarnessYAML(script, "", ""))
		h := openResilienceHarness(t, e, nil, 1)
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = h.adapter.Wake(ctx, &Packet{Channel: "ch", Agent: "w"}, &State{})
			h.Close()
		}()
		select {
		case <-done:
		case <-time.After(testWaitTimeout):
			t.Fatal("deadlocked canceling/closing flooded stream-json child")
		}
	})
}

func TestStreamJSONReusedChildImmediateEOFRespawns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	e := newEnv(t)
	argvLog := filepath.Join(e.root, "eof-argv.log")
	// First spawn answers turn 1, then sleeps briefly without reading turn 2
	// and exits 0 so turn 2's stdin write hits the kernel buffer and then EOF.
	script := writeScript(t, t.TempDir(), "claude", `
echo "$*" >> `+argvLog+`
case "$*" in
  *"--resume eof-s1"*)
    while IFS= read -r _; do
      echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"eof-s2"}'
    done
    ;;
  *)
    IFS= read -r _
    echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"session_id":"eof-s1"}'
    sleep 0.08
    exit 0
    ;;
esac
`)
	e.writeConfig(t, streamHarnessYAML(script, "", ""))
	h := openResilienceHarness(t, e, nil, 1) // Attempts=1: must respawn transparently without failing!

	e.send(t, bus.TypeQuery, "")
	if err := h.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	// Trigger turn 2 immediately while spawn 1 is still alive in sleep 0.08.
	e.send(t, bus.TypeQuery, "")
	if err := h.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	h.Close()

	if h.st.Session != "eof-s2" {
		t.Fatalf("expected respawned session eof-s2, got %q\naudit:\n%s", h.st.Session, readAudit(t, e))
	}
	events := parseAuditEvents(t, e)
	if got := len(findAuditEvents(events, "wake_ok")); got != 2 {
		t.Fatalf("expected 2 wake_ok events, got %d:\n%s", got, readAudit(t, e))
	}
	if got := len(findAuditEvents(events, "wake_attempt_failed")); got != 0 {
		t.Fatalf("expected 0 failed attempts on reused-child EOF respawn, got %d:\n%s", got, readAudit(t, e))
	}
	rawArgv, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawArgv), "--resume eof-s1") {
		t.Fatalf("expected respawn with --resume eof-s1, got:\n%s", rawArgv)
	}
}
