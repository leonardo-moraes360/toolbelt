package busrun

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

// streamResultEvent models the terminal "result" event in Claude stream-json.
type streamResultEvent struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype"`
	IsError        bool   `json:"is_error"`
	Turns          int    `json:"num_turns"`
	SessionID      string `json:"session_id"`
	TerminalReason string `json:"terminal_reason"`
	Result         string `json:"result"`
}

func formatResultSummary(res *streamResultEvent, red func(string) string) string {
	summary := fmt.Sprintf("result subtype=%s is_error=%t turns=%d", res.Subtype, res.IsError, res.Turns)
	if res.IsError && res.Turns <= 1 && res.Result != "" {
		// Error before the model ran (auth, network, quota): the text is the
		// CLI's message, not message content.
		summary += ": " + truncate(red(res.Result), 300)
	}
	return summary
}

func resultStopReason(res *streamResultEvent) string {
	if res.TerminalReason != "" {
		return "result:" + sanitizeToken(res.TerminalReason, "unknown")
	}
	if res.IsError {
		return "result:error:" + sanitizeToken(res.Subtype, "error")
	}
	return "result:" + sanitizeToken(res.Subtype, "success")
}

func buildResultOutcome(res *streamResultEvent, sessionID string, rl rateLimitSignal, red func(string) string) Outcome {
	if res.SessionID != "" {
		sessionID = res.SessionID
	}
	if !rl.Limited && res.IsError && res.Turns <= 1 {
		rl = detectTextRateLimit(res.Result, "result_error")
	}
	out := Outcome{
		Session:    sessionID,
		Output:     formatResultSummary(res, red),
		StopReason: resultStopReason(res),
	}
	if rl.Limited {
		out.RateLimited = true
		out.RetryAfter = rl.RetryAfter
		out.RateLimitDetail = rl.Detail
		out.StopReason = "rate_limited"
		out.ExitCode = 1
		return out
	}
	if res.IsError {
		out.ExitCode = 1
	}
	return out
}

type streamInputMsg struct {
	Type    string          `json:"type"`
	Message streamInputBody `json:"message"`
}

type streamInputBody struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// claudeStreamAdapter keeps one sandboxed `claude -p --input-format stream-json
// --output-format stream-json` process alive across wakes. It spawns lazily on
// the first wake (zero processes and zero tokens while idle), writes one NDJSON
// user line per wake, and respawns cleanly if the child exits or stalls.
type claudeStreamAdapter struct {
	h    *Harness
	mu   sync.Mutex
	proc *streamProcess
}

type streamProcess struct {
	child      *sandbox.Process
	lines      chan string
	stopRead   chan struct{}
	stopOnce   sync.Once
	readDone   chan struct{}
	onActivity atomic.Pointer[func()]
}

func newClaudeStreamAdapter(h *Harness) *claudeStreamAdapter {
	return &claudeStreamAdapter{h: h}
}

func (a *claudeStreamAdapter) argv(session, mcpConfig string) []string {
	hc := a.h.cfg.Harness
	cmd := hc.Command
	if cmd == "" {
		cmd = "claude"
	}
	argv := []string{cmd, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	if session != "" {
		argv = append(argv, "--resume", session)
	}
	argv = append(argv,
		"--mcp-config", mcpConfig, "--strict-mcp-config",
		"--permission-mode", hc.PermissionMode,
		"--allowedTools", strings.Join(hc.AllowedTools, ","))
	if hc.Model != "" {
		argv = append(argv, "--model", hc.Model)
	}
	return argv
}

func (a *claudeStreamAdapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropProcLocked()
	return nil
}

func (a *claudeStreamAdapter) Wake(ctx context.Context, p *Packet, _ *State) (Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.wakeLocked(ctx, p, a.h.session(), true)
}

func (a *claudeStreamAdapter) wakeLocked(ctx context.Context, p *Packet, session string, allowReset bool) (Outcome, error) {
	sp, reused, err := a.ensureProcLocked(p, session)
	if err != nil {
		return Outcome{}, err
	}
	line, err := encodeStreamPrompt(p)
	if err != nil {
		return Outcome{}, err
	}
	if _, err := sp.child.Stdin.Write(line); err != nil {
		if !reused {
			a.dropProcLocked()
			return Outcome{ExitCode: 1, StopReason: "write_failed", Output: "stream stdin write failed"}, nil
		}
		// Child exited while idle between wakes: respawn cleanly once.
		a.dropProcLocked()
		sp, _, err = a.ensureProcLocked(p, session)
		if err != nil {
			return Outcome{}, err
		}
		reused = false
		if _, err := sp.child.Stdin.Write(line); err != nil {
			a.dropProcLocked()
			return Outcome{ExitCode: 1, StopReason: "write_failed", Output: "stream stdin write failed"}, nil
		}
	}
	return a.readTurnLocked(ctx, sp, p, session, reused, allowReset)
}

func encodeStreamPrompt(p *Packet) ([]byte, error) {
	b, err := json.Marshal(streamInputMsg{
		Type:    "user",
		Message: streamInputBody{Role: "user", Content: Prompt(p)},
	})
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func (a *claudeStreamAdapter) ensureProcLocked(p *Packet, session string) (*streamProcess, bool, error) {
	if a.proc != nil {
		if !a.proc.exited() {
			return a.proc, true, nil
		}
		a.dropProcLocked()
	}
	sp, err := a.spawnLocked(p, session)
	if err != nil {
		return nil, false, err
	}
	a.proc = sp
	return sp, false, nil
}

func (a *claudeStreamAdapter) spawnLocked(p *Packet, session string) (*streamProcess, error) {
	// Only probe/prepare when spawning a fresh child; a running child owns the client lock itself.
	launch, err := a.h.prepareClaudeLaunch(p)
	if err != nil {
		return nil, err
	}
	argv := a.argv(session, launch.mcpConfig)
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("adapter binary: %w", err)
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return nil, err
	}

	sp := &streamProcess{
		lines:    make(chan string, 32),
		stopRead: make(chan struct{}),
		readDone: make(chan struct{}),
	}
	sbCfg := sandbox.Config{
		WorkDir:          launch.workdir,
		AllowedPaths:     sandboxPaths(a.h.cfg, []string{bin, launch.tbBin}, []string{a.h.agentDir}, []string{launch.tmp, launch.clientLock}),
		AllowUnsandboxed: a.h.opts.AllowUnsandboxed,
		Env:              launch.env,
		ProcessGroup:     true,
		OnOutput: func() {
			if fn := sp.onActivity.Load(); fn != nil && *fn != nil {
				(*fn)()
			}
		},
	}
	sb, err := sandbox.New(sbCfg)
	if err != nil {
		return nil, err
	}
	child, err := sb.Start(context.Background(), bin, argv[1:]...)
	if err != nil {
		return nil, err
	}
	sp.child = child
	go sp.readLoop()
	return sp, nil
}

func (sp *streamProcess) readLoop() {
	defer close(sp.lines)
	defer close(sp.readDone)
	sc := bufio.NewScanner(sp.child.Stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		select {
		case sp.lines <- sc.Text():
		case <-sp.stopRead:
			return
		}
	}
}

func (sp *streamProcess) stopReader() {
	sp.stopOnce.Do(func() { close(sp.stopRead) })
}

func (sp *streamProcess) exited() bool {
	select {
	case <-sp.child.Done():
		return true
	default:
		return false
	}
}

func (a *claudeStreamAdapter) dropProcLocked() {
	if a.proc == nil {
		return
	}
	sp := a.proc
	a.proc = nil
	sp.onActivity.Store(nil)
	sp.stopReader()
	_ = sp.child.Close()
	<-sp.readDone
}

func (a *claudeStreamAdapter) finishExitedLocked() (*sandbox.Result, error) {
	if a.proc == nil {
		return nil, nil
	}
	sp := a.proc
	a.proc = nil
	sp.onActivity.Store(nil)
	sp.stopReader()
	res, err := sp.child.Wait()
	_ = sp.child.Close()
	<-sp.readDone
	return res, err
}

type streamTurnState struct {
	sawLine   bool
	sessionID string
	rl        rateLimitSignal
	nonJSON   []string
}

func (a *claudeStreamAdapter) readTurnLocked(
	ctx context.Context,
	sp *streamProcess,
	p *Packet,
	session string,
	reused, allowReset bool,
) (Outcome, error) {
	turnTimer := time.NewTimer(a.h.cfg.Timeout)
	defer turnTimer.Stop()

	_, wd := startSilenceWatchdog(ctx, a.h.cfg.SilenceTimeout, a.h.newBusActivityPoller(a.h.snapshotProgress()))
	defer wd.Stop()
	if wd != nil {
		touch := wd.Touch
		sp.onActivity.Store(&touch)
		defer sp.onActivity.Store(nil)
	}

	var st streamTurnState
	for {
		select {
		case <-ctx.Done():
			a.dropProcLocked()
			return Outcome{ExitCode: -1, StopReason: "canceled"}, nil
		case <-turnTimer.C:
			a.dropProcLocked()
			return Outcome{ExitCode: -1, TimedOut: true, StopReason: "timeout", Output: "turn timed out"}, nil
		case <-wd.TrippedCh():
			a.dropProcLocked()
			return Outcome{
				ExitCode:      -1,
				TimedOut:      true,
				SilentTimeout: true,
				StopReason:    "silence_timeout",
				Output:        fmt.Sprintf("child silent for %s", a.h.cfg.SilenceTimeout),
			}, nil
		case line, ok := <-sp.lines:
			if !ok {
				return a.handleStreamEOF(ctx, &st, p, session, reused, allowReset)
			}
			wd.Touch()
			if out, done := a.processStreamLine(line, &st); done {
				return out, nil
			}
		}
	}
}

func (a *claudeStreamAdapter) processStreamLine(line string, st *streamTurnState) (Outcome, bool) {
	t := strings.TrimSpace(line)
	if t == "" {
		return Outcome{}, false
	}
	st.sawLine = true
	if !strings.HasPrefix(t, "{") || !json.Valid([]byte(t)) {
		if len(st.nonJSON) < 32 {
			st.nonJSON = append(st.nonJSON, t)
		}
		return Outcome{}, false
	}
	var hdr struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal([]byte(t), &hdr) != nil {
		return Outcome{}, false
	}
	if hdr.SessionID != "" {
		st.sessionID = hdr.SessionID
	}
	if hdr.Type == "system" && hdr.Subtype == "init" {
		if msg := toolbeltServerFailure(t); msg != "" {
			a.dropProcLocked()
			return Outcome{ExitCode: 1, StopReason: "session_in_use", Output: msg}, true
		}
		return Outcome{}, false
	}
	if sig := parseRateLimitEvent([]byte(t), a.h.now()); sig.Limited {
		st.rl = sig
		return Outcome{}, false
	}
	if hdr.Type == "result" {
		var resEv streamResultEvent
		if json.Unmarshal([]byte(t), &resEv) == nil {
			return buildResultOutcome(&resEv, st.sessionID, st.rl, a.h.redactor.redact), true
		}
	}
	return Outcome{}, false
}

func (a *claudeStreamAdapter) handleStreamEOF(
	ctx context.Context,
	st *streamTurnState,
	p *Packet,
	session string,
	reused, allowReset bool,
) (Outcome, error) {
	res, err := a.finishExitedLocked()
	if err != nil {
		return Outcome{}, err
	}
	exitCode := 1
	var stderr string
	if res != nil {
		stderr = res.Output
		if res.ExitCode != 0 {
			exitCode = res.ExitCode
		}
	}
	combined := strings.Join(append(st.nonJSON, stderr), "\n")
	if reused && !st.sawLine && !st.rl.Limited && len(st.nonJSON) == 0 && !detectTextRateLimit(stderr, "stderr").Limited {
		// Reused child exited right after the liveness check while the wake
		// line was buffered in the kernel pipe: respawn cleanly once.
		return a.wakeLocked(ctx, p, session, allowReset)
	}
	if !reused && allowReset && session != "" && strings.Contains(combined, "No conversation found") {
		a.h.audit(&Event{Event: "session_reset", FirstSeq: p.FirstSeq, LastSeq: p.LastSeq})
		return a.wakeLocked(ctx, p, "", false)
	}
	rl := st.rl
	if !rl.Limited {
		rl = detectTextRateLimit(combined, "stderr")
	}
	out := Outcome{
		ExitCode:   exitCode,
		Session:    st.sessionID,
		Output:     fmt.Sprintf("no result event (exit %d): %s", exitCode, plainTail(combined, 1024, a.h.redactor.redact)),
		StopReason: "no_result",
	}
	if rl.Limited {
		out.RateLimited = true
		out.RetryAfter = rl.RetryAfter
		out.RateLimitDetail = rl.Detail
		out.StopReason = "rate_limited"
	}
	return out, nil
}
