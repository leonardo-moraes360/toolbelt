package studio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	defaultCmdTimeout = 60 * time.Second
	maxOutputBytes    = 4 << 20 // 4 MiB cap on captured stdout/stderr
	maxAuditEntries   = 50
)

// CommandEntry records a redacted invocation of the Layer-1 tb CLI.
type CommandEntry struct {
	Timestamp  time.Time `json:"timestamp"`
	Command    string    `json:"command"`
	Args       []string  `json:"args"`
	DurationMS int64     `json:"duration_ms"`
	ExitCode   int       `json:"exit_code"`
	Redacted   bool      `json:"redacted,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// RunResult holds the redacted output of a single tb CLI invocation.
type RunResult struct {
	Stdout     string       `json:"stdout"`
	Stderr     string       `json:"stderr"`
	ExitCode   int          `json:"exit_code"`
	DurationMS int64        `json:"duration_ms"`
	Redacted   bool         `json:"redacted,omitempty"`
	Entry      CommandEntry `json:"entry"`
}

// Runner invokes the local tb binary and keeps a redacted audit trail.
// It reimplements zero core logic; all state queries and verified mutations
// flow through tb's stable CLI contract.
type Runner struct {
	TBBin   string
	WorkDir string
	Timeout time.Duration

	mu      sync.RWMutex
	history []CommandEntry
}

// NewRunner creates a Runner targeting workDir with the given tb binary path.
func NewRunner(tbBin, workDir string) *Runner {
	if strings.TrimSpace(tbBin) == "" {
		tbBin = "tb"
	}
	return &Runner{
		TBBin:   tbBin,
		WorkDir: workDir,
		Timeout: defaultCmdTimeout,
	}
}

// Run executes `tb <args...>` without enabling the code graph.
func (r *Runner) Run(ctx context.Context, args ...string) RunResult {
	return r.runWithEnv(ctx, nil, args...)
}

// RunWithGraph executes `tb <args...>` with TB_GRAPH=on explicitly set
// for on-demand graph queries (ADR-011).
func (r *Runner) RunWithGraph(ctx context.Context, args ...string) RunResult {
	return r.runWithEnv(ctx, []string{"TB_GRAPH=on"}, args...)
}

func (r *Runner) runWithEnv(ctx context.Context, extraEnv []string, args ...string) RunResult {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = defaultCmdTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(runCtx, r.TBBin, args...) // #nosec G204 -- user-configured tb binary with explicit arg slice
	cmd.Dir = r.WorkDir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}

	var stdoutBuf, stderrBuf limitedBuffer
	stdoutBuf.limit = maxOutputBytes
	stderrBuf.limit = maxOutputBytes
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	dur := time.Since(start).Milliseconds()
	exitCode := extractExitCode(err)

	outStr, outRedacted := secrets.Redact(stdoutBuf.String())
	errStr, errRedacted := secrets.Redact(stderrBuf.String())
	cmdLabel, cmdRedacted := secrets.Redact(formatCommandLabel(extraEnv, args))
	safeArgs := make([]string, len(args))
	argsRedacted := false
	for i, a := range args {
		red, found := secrets.Redact(a)
		safeArgs[i] = red
		argsRedacted = argsRedacted || found
	}
	redacted := outRedacted || errRedacted || cmdRedacted || argsRedacted

	entry := CommandEntry{
		Timestamp:  start.UTC(),
		Command:    cmdLabel,
		Args:       safeArgs,
		DurationMS: dur,
		ExitCode:   exitCode,
		Redacted:   redacted,
	}
	if err != nil {
		msg, msgRedacted := secrets.Redact(err.Error())
		entry.Error = msg
		entry.Redacted = entry.Redacted || msgRedacted
	}
	r.record(&entry)

	return RunResult{
		Stdout:     outStr,
		Stderr:     errStr,
		ExitCode:   exitCode,
		DurationMS: dur,
		Redacted:   entry.Redacted,
		Entry:      entry,
	}
}

// History returns a copy of recent command executions (newest first).
func (r *Runner) History() []CommandEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CommandEntry, len(r.history))
	for i := range r.history {
		out[i] = r.history[len(r.history)-1-i]
	}
	return out
}

func (r *Runner) record(entry *CommandEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.history = append(r.history, *entry)
	if len(r.history) > maxAuditEntries {
		r.history = r.history[len(r.history)-maxAuditEntries:]
	}
}

func extractExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func formatCommandLabel(extraEnv, args []string) string {
	var parts []string
	parts = append(parts, extraEnv...)
	parts = append(parts, "tb")
	for _, a := range args {
		if strings.ContainsAny(a, " \t\n") {
			parts = append(parts, fmt.Sprintf("%q", a))
		} else {
			parts = append(parts, a)
		}
	}
	return "$ " + strings.Join(parts, " ")
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return origLen, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.buf.Write(p)
	return origLen, nil
}

func (b *limitedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + "\n[output truncated]"
	}
	return b.buf.String()
}
