package router

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	// AlertWasteLoop is an advisory-only alert emitted when a worker repeats
	// the same normalized tool/command/search invocation >= threshold times
	// without intervening progress (ADR-011 §4). It never blocks or kills work.
	AlertWasteLoop = "waste_loop"

	// DefaultWasteThreshold is the default consecutive repetition threshold
	// before emitting an advisory waste_loop alert.
	DefaultWasteThreshold = 3

	maxWastePreviewBytes = 160
)

// WasteEvent describes one tool, command, or search invocation observed for a
// worker/ticket pair. DiffHash is an optional progress token (e.g. git diff
// digest); changing it resets repetition counters for that worker/ticket.
type WasteEvent struct {
	Worker   string
	Ticket   string
	Kind     string // tool | command | search | test | graph (defaults to "tool")
	Action   string // raw command, query, or tool signature
	DiffHash string // optional git diff/progress marker
}

type wasteKey struct {
	worker string
	ticket string
}

type wasteState struct {
	lastDiffHash string
	counts       map[string]int
	alerted      map[string]bool
}

// WasteWatchdog tracks repetitive tool/command/search invocations per
// worker/ticket and emits advisory, secret-redacted waste_loop alerts without
// ever blocking or canceling worker execution. All methods are goroutine-safe.
type WasteWatchdog struct {
	mu        sync.Mutex
	threshold int
	now       func() time.Time
	emit      func(*Alert)
	states    map[wasteKey]*wasteState
}

// NewWasteWatchdog creates a WasteWatchdog with the given repetition threshold.
// Values <= 0 use DefaultWasteThreshold.
func NewWasteWatchdog(threshold int) *WasteWatchdog {
	if threshold <= 0 {
		threshold = DefaultWasteThreshold
	}
	return &WasteWatchdog{
		threshold: threshold,
		now:       time.Now,
		states:    map[wasteKey]*wasteState{},
	}
}

// Threshold returns the active repetition threshold.
func (w *WasteWatchdog) Threshold() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.threshold
}

// SetClock sets the clock used for emitted alerts (nil resets to time.Now).
func (w *WasteWatchdog) SetClock(fn func() time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if fn == nil {
		w.now = time.Now
		return
	}
	w.now = fn
}

// SetEmitter installs an optional callback invoked for every emitted alert.
// The callback is always invoked without holding w's internal mutex.
func (w *WasteWatchdog) SetEmitter(fn func(*Alert)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.emit = fn
}

// Record registers one tool/command/search invocation. If the normalized
// invocation reaches the repetition threshold without intervening progress,
// it emits a secret-redacted advisory waste_loop alert (ActionNone) and
// returns it.
func (w *WasteWatchdog) Record(ev *WasteEvent) (*Alert, bool) {
	if w == nil || ev == nil {
		return nil, false
	}
	kind := normalizeWasteKind(ev.Kind)
	normAction := normalizeWasteAction(kind, ev.Action)
	if normAction == "" {
		return nil, false
	}

	alert, emitFn := w.recordLocked(ev, kind, normAction)
	if alert == nil {
		return nil, false
	}
	if emitFn != nil {
		emitFn(alert)
	}
	return alert, true
}

func (w *WasteWatchdog) recordLocked(ev *WasteEvent, kind, normAction string) (alert *Alert, emitFn func(*Alert)) {
	w.mu.Lock()
	defer w.mu.Unlock()

	key := wasteKey{worker: strings.TrimSpace(ev.Worker), ticket: strings.TrimSpace(ev.Ticket)}
	st := w.states[key]
	if st == nil {
		st = &wasteState{counts: map[string]int{}, alerted: map[string]bool{}}
		w.states[key] = st
	}

	diffHash := strings.TrimSpace(ev.DiffHash)
	if diffHash != "" {
		if st.lastDiffHash != "" && st.lastDiffHash != diffHash {
			st.counts = map[string]int{}
			st.alerted = map[string]bool{}
		}
		st.lastDiffHash = diffHash
	}

	sig := kind + ":" + normAction
	st.counts[sig]++
	count := st.counts[sig]
	if count < w.threshold || st.alerted[sig] {
		return nil, nil
	}
	st.alerted[sig] = true

	preview := redactWastePreview(ev.Action)
	msg := fmt.Sprintf("possible waste loop (%s repeated %dx without progress): %s", kind, count, preview)
	a := &Alert{
		Time:     w.now().UTC(),
		Kind:     AlertWasteLoop,
		Severity: SevWarn,
		Worker:   key.worker,
		Ticket:   key.ticket,
		Message:  msg,
		Action:   ActionNone,
	}
	return a, w.emit
}

// RecordProgress marks intervening workspace progress (such as a git diff
// change or file edit) for a worker/ticket pair, resetting its repetition
// counters so legitimate iterative work does not trigger false alerts.
func (w *WasteWatchdog) RecordProgress(worker, ticketID, diffHash string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	key := wasteKey{worker: strings.TrimSpace(worker), ticket: strings.TrimSpace(ticketID)}
	st := w.states[key]
	if st == nil {
		if h := strings.TrimSpace(diffHash); h != "" {
			w.states[key] = &wasteState{
				lastDiffHash: h,
				counts:       map[string]int{},
				alerted:      map[string]bool{},
			}
		}
		return
	}
	st.counts = map[string]int{}
	st.alerted = map[string]bool{}
	if h := strings.TrimSpace(diffHash); h != "" {
		st.lastDiffHash = h
	}
}

// Reset removes all tracked repetition state for a completed worker/ticket.
func (w *WasteWatchdog) Reset(worker, ticketID string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.states, wasteKey{worker: strings.TrimSpace(worker), ticket: strings.TrimSpace(ticketID)})
}

// ObserveOutput scans worker stdout/stderr lines for structured tool_use JSON
// events or traced shell commands and feeds them through Record. File edit
// events automatically count as progress and reset repetition counters.
func (w *WasteWatchdog) ObserveOutput(worker, ticketID, output string) []Alert {
	if w == nil || strings.TrimSpace(output) == "" {
		return nil
	}
	var alerts []Alert
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		ev, isProgress, ok := parseWasteOutputLine(line)
		if !ok {
			continue
		}
		if isProgress {
			w.RecordProgress(worker, ticketID, ev.DiffHash)
			continue
		}
		ev.Worker = worker
		ev.Ticket = ticketID
		if a, emitted := w.Record(&ev); emitted {
			alerts = append(alerts, *a)
		}
	}
	return alerts
}

type rawWasteLine struct {
	Type     string         `json:"type"`
	Name     string         `json:"name"`
	Tool     string         `json:"tool"`
	Kind     string         `json:"kind"`
	Command  string         `json:"command"`
	Query    string         `json:"query"`
	Action   string         `json:"action"`
	DiffHash string         `json:"diff_hash"`
	Input    map[string]any `json:"input"`
}

func parseWasteOutputLine(line string) (ev WasteEvent, isProgress, ok bool) {
	if len(line) >= 2 && line[0] == '{' && line[len(line)-1] == '}' {
		return parseWasteJSONLine(line)
	}
	for _, prefix := range []string{"$ ", "+ ", "RUN: "} {
		if cmd, found := strings.CutPrefix(line, prefix); found {
			cmd = strings.TrimSpace(cmd)
			if cmd == "" {
				return WasteEvent{}, false, false
			}
			return WasteEvent{Kind: classifyCommandKind(cmd), Action: cmd}, false, true
		}
	}
	return WasteEvent{}, false, false
}

func parseWasteJSONLine(line string) (ev WasteEvent, isProgress, ok bool) {
	var raw rawWasteLine
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return WasteEvent{}, false, false
	}
	if strings.EqualFold(raw.Type, "progress") {
		return WasteEvent{DiffHash: raw.DiffHash}, true, true
	}
	toolName := firstNonEmpty(raw.Name, raw.Tool)
	if isProgressToolName(toolName) {
		return WasteEvent{DiffHash: raw.DiffHash}, true, true
	}
	if raw.Command != "" {
		return WasteEvent{Kind: classifyCommandKind(raw.Command), Action: raw.Command, DiffHash: raw.DiffHash}, false, true
	}
	if raw.Query != "" {
		return WasteEvent{Kind: firstNonEmpty(raw.Kind, "search"), Action: raw.Query, DiffHash: raw.DiffHash}, false, true
	}
	if raw.Action != "" {
		return WasteEvent{Kind: firstNonEmpty(raw.Kind, "tool"), Action: raw.Action, DiffHash: raw.DiffHash}, false, true
	}
	if toolName != "" && (strings.EqualFold(raw.Type, "tool_use") || len(raw.Input) > 0) {
		sig := formatToolSignature(toolName, raw.Input)
		return WasteEvent{Kind: classifyToolKind(toolName), Action: sig, DiffHash: raw.DiffHash}, false, true
	}
	return WasteEvent{}, false, false
}

func isProgressToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "edit", "write", "multiedit", "apply_patch", "patch", "write_file", "edit_file", "replace_file_content":
		return true
	default:
		return false
	}
}

func classifyCommandKind(cmd string) string {
	low := strings.ToLower(strings.TrimSpace(cmd))
	switch {
	case strings.Contains(low, "go test") || strings.Contains(low, "pytest") || strings.Contains(low, "npm test") || strings.Contains(low, "cargo test"):
		return "test"
	case strings.HasPrefix(low, "tb graph ") || strings.Contains(low, "tb_graph_"):
		return "graph"
	case strings.HasPrefix(low, "grep ") || strings.HasPrefix(low, "rg ") || strings.HasPrefix(low, "git grep"):
		return "search"
	default:
		return "command"
	}
}

func classifyToolKind(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasPrefix(low, "tb_graph_"):
		return "graph"
	case strings.Contains(low, "search") || strings.Contains(low, "grep") || strings.Contains(low, "find"):
		return "search"
	case low == "bash" || low == "shell" || low == "run_command" || low == "tb_run":
		return "command"
	default:
		return "tool"
	}
}

func formatToolSignature(name string, input map[string]any) string {
	if len(input) == 0 {
		return strings.TrimSpace(name)
	}
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, input[k]))
	}
	return strings.TrimSpace(name) + " " + strings.Join(parts, " ")
}

func normalizeWasteKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return "tool"
	}
	return k
}

func normalizeWasteAction(kind, action string) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(action)), " ")
	if collapsed == "" {
		return ""
	}
	if kind == "search" || kind == "graph" {
		return strings.ToLower(collapsed)
	}
	return collapsed
}

// redactWastePreview redacts secrets BEFORE normalizing control characters and
// truncating, so a truncation boundary can never split a secret token.
func redactWastePreview(raw string) string {
	redacted, _ := secrets.Redact(raw)
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(redacted)), " ")
	return cleanText(collapsed, maxWastePreviewBytes)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
