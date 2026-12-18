package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadinessRequest configures an on-demand `tb stack` run.
type ReadinessRequest struct {
	Ops      []string `json:"ops,omitempty"`
	Worktree bool     `json:"worktree"`
	Rulers   string   `json:"rulers,omitempty"`
}

// ReadinessSnapshot is returned by GET /api/readiness and POST /api/readiness/run.
type ReadinessSnapshot struct {
	HasRun    bool            `json:"has_run"`
	Verdict   string          `json:"verdict"`
	ExitCode  int             `json:"exit_code"`
	HasTicket bool            `json:"has_ticket"`
	BaseRef   string          `json:"base_ref,omitempty"`
	Markdown  string          `json:"markdown"`
	StackJSON json.RawMessage `json:"stack_json,omitempty"`
	RawOutput string          `json:"raw_output,omitempty"`
	Command   *CommandEntry   `json:"command,omitempty"`
}

// RunReadiness executes `tb stack ... --json` through Runner and generates a
// PR-ready Markdown checklist from the result.
func RunReadiness(ctx context.Context, runner *Runner, req ReadinessRequest) ReadinessSnapshot {
	hasTicket := fileExists(filepath.Join(runner.WorkDir, "rd.md"))
	ops := sanitizeStackOps(req.Ops, hasTicket)

	args := append([]string{"stack"}, ops...)
	if req.Worktree {
		args = append(args, "--worktree")
	}
	if r := sanitizeRulers(req.Rulers); r != "" {
		args = append(args, "--ruler", r)
	}
	args = append(args, "--json")

	res := runner.Run(ctx, args...)
	snap := ReadinessSnapshot{
		HasRun:    true,
		ExitCode:  res.ExitCode,
		HasTicket: hasTicket,
		Command:   &res.Entry,
	}

	trimmed := strings.TrimSpace(res.Stdout)
	if json.Valid([]byte(trimmed)) {
		snap.StackJSON = json.RawMessage(trimmed)
		snap.Verdict, snap.BaseRef = extractStackSummary(trimmed, res.ExitCode)
	} else {
		snap.RawOutput = firstNonEmpty(trimmed, strings.TrimSpace(res.Stderr))
		if res.ExitCode == 0 {
			snap.Verdict = "PASS"
		} else {
			snap.Verdict = "FAIL"
		}
	}
	snap.Markdown = buildPRMarkdown(&snap, ops)
	return snap
}

func sanitizeStackOps(requested []string, hasTicket bool) []string {
	allowed := map[string]bool{
		"verify": true,
		"guard":  true,
		"review": true,
		"drift":  true,
		"egm":    true,
	}
	var out []string
	seen := map[string]bool{}
	for _, op := range requested {
		op = strings.ToLower(strings.TrimSpace(op))
		if allowed[op] && !seen[op] {
			seen[op] = true
			out = append(out, op)
		}
	}
	if len(out) > 0 {
		return out
	}
	if hasTicket {
		return []string{"verify", "guard", "drift"}
	}
	return []string{"verify", "guard"}
}

func sanitizeRulers(raw string) string {
	allowed := map[string]bool{
		"tests":    true,
		"coverage": true,
		"visual":   true,
	}
	var parts []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if allowed[p] {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ",")
}

type stackSummaryPayload struct {
	OK      *bool  `json:"ok"`
	Warn    bool   `json:"warn"`
	Verdict string `json:"verdict"`
	Base    string `json:"base"`
}

func extractStackSummary(rawJSON string, exitCode int) (verdict, baseRef string) {
	var p stackSummaryPayload
	if err := json.Unmarshal([]byte(rawJSON), &p); err != nil {
		if exitCode == 0 {
			return "PASS", ""
		}
		return "FAIL", ""
	}
	baseRef = p.Base
	switch {
	case p.Verdict != "":
		verdict = strings.ToUpper(p.Verdict)
	case p.OK != nil && *p.OK && p.Warn:
		verdict = "WARN"
	case p.OK != nil && *p.OK:
		verdict = "PASS"
	case p.OK != nil && !*p.OK:
		verdict = "FAIL"
	case exitCode == 0:
		verdict = "PASS"
	default:
		verdict = "FAIL"
	}
	return verdict, baseRef
}

func buildPRMarkdown(snap *ReadinessSnapshot, ops []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Toolbelt Readiness · %s\n\n", snap.Verdict)
	check := "x"
	if snap.Verdict != "PASS" {
		check = " "
	}
	fmt.Fprintf(&b, "- [%s] Stack verdict: **%s** (`tb stack %s`)\n", check, snap.Verdict, strings.Join(ops, " "))
	if snap.BaseRef != "" {
		fmt.Fprintf(&b, "- [x] Base ref anchor: `%s`\n", snap.BaseRef)
	}
	if snap.HasTicket {
		b.WriteString("- [x] Ticket scope file: `rd.md` present\n")
	} else {
		b.WriteString("- [ ] Ticket scope file: `rd.md` not yet created (add for drift/review gates)\n")
	}
	if snap.Command != nil {
		fmt.Fprintf(&b, "- [x] Duration: `%dms` · exit `%d` · secrets redacted\n", snap.Command.DurationMS, snap.Command.ExitCode)
	}
	b.WriteString("\n> Generated locally by Toolbelt Studio over Layer-1 `tb` CLI (zero network).\n")
	return b.String()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
