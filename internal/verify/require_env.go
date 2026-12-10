package verify

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

var requireEnvNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateRequireEnv checks that every verify.require_env entry has a valid
// environment variable name (no values, '=' or control characters) and a known
// kind (empty/nonempty, path, or exec).
func ValidateRequireEnv(specs []config.RequireEnvSpec) error {
	for _, spec := range specs {
		name := strings.TrimSpace(spec.Name)
		if !requireEnvNameRe.MatchString(name) {
			return fmt.Errorf("verify.require_env: invalid name %q: want [A-Za-z_][A-Za-z0-9_]*", spec.Name)
		}
		if !validRequireEnvKind(spec.EffectiveKind()) {
			return fmt.Errorf("verify.require_env: %s: invalid kind %q: want nonempty, path or exec", name, spec.Kind)
		}
	}
	return nil
}

func validRequireEnvKind(k config.RequireEnvKind) bool {
	switch k {
	case config.RequireEnvNonEmpty, config.RequireEnvPath, config.RequireEnvExec:
		return true
	default:
		return false
	}
}

func requireEnvKindRank(k config.RequireEnvKind) int {
	switch k {
	case config.RequireEnvExec:
		return 3
	case config.RequireEnvPath:
		return 2
	default:
		return 1
	}
}

// RequireEnvReport classifies every configured verify.require_env variable by
// presence, allowlist reachability, and optional path/exec validation.
// Variable values are never stored or formatted.
type RequireEnvReport struct {
	Present       []string
	Missing       []string
	Filtered      []string
	BlockedSecret []string
	InvalidPath   []string
	InvalidExec   []string
	// Hints maps unsatisfied variable names to redacted operator hints.
	Hints map[string]string
}

// OK reports whether every required variable is set, reaches child commands,
// and satisfies its configured kind check.
func (r *RequireEnvReport) OK() bool {
	return len(r.Missing) == 0 &&
		len(r.Filtered) == 0 &&
		len(r.BlockedSecret) == 0 &&
		len(r.InvalidPath) == 0 &&
		len(r.InvalidExec) == 0
}

// Unsatisfied returns the sorted, deduplicated names of all required variables
// that failed any requirement check.
func (r *RequireEnvReport) Unsatisfied() []string {
	total := len(r.Missing) + len(r.Filtered) + len(r.BlockedSecret) + len(r.InvalidPath) + len(r.InvalidExec)
	if total == 0 {
		return nil
	}
	out := make([]string, 0, total)
	out = append(out, r.Missing...)
	out = append(out, r.Filtered...)
	out = append(out, r.BlockedSecret...)
	out = append(out, r.InvalidPath...)
	out = append(out, r.InvalidExec...)
	sort.Strings(out)
	return slices.Compact(out)
}

// FormatHints returns sorted, redacted hints for unsatisfied variables, or "".
func (r *RequireEnvReport) FormatHints() string {
	if len(r.Hints) == 0 {
		return ""
	}
	names := make([]string, 0, len(r.Hints))
	for k := range r.Hints {
		names = append(names, k)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s: %s", name, r.Hints[name]))
	}
	return redactText(strings.Join(parts, "; "))
}

// FormatError returns an actionable diagnostic naming only variable names
// (never values), plus redacted hints when configured, or "" when satisfied.
func (r *RequireEnvReport) FormatError() string {
	if r.OK() {
		return ""
	}
	var parts []string
	if len(r.Missing) > 0 {
		parts = append(parts, fmt.Sprintf("missing %s (export before running tb verify)", strings.Join(r.Missing, ", ")))
	}
	if len(r.Filtered) > 0 {
		parts = append(parts, fmt.Sprintf("filtered by env allowlist: %s (add to env.allow or pass --env)", strings.Join(r.Filtered, ", ")))
	}
	if len(r.BlockedSecret) > 0 {
		parts = append(parts, fmt.Sprintf("secret blocked: %s (add to env.pass or pass --pass-env)", strings.Join(r.BlockedSecret, ", ")))
	}
	if len(r.InvalidPath) > 0 {
		parts = append(parts, fmt.Sprintf("path does not exist: %s", strings.Join(r.InvalidPath, ", ")))
	}
	if len(r.InvalidExec) > 0 {
		parts = append(parts, fmt.Sprintf("not an executable file: %s", strings.Join(r.InvalidExec, ", ")))
	}
	if hints := r.FormatHints(); hints != "" {
		parts = append(parts, "hint: "+hints)
	}
	return redactText("verify.require_env: " + strings.Join(parts, "; "))
}

// CheckRequireEnv checks required variable specs against environ and the
// execenv allowlist/pass options without ever exposing variable values.
func CheckRequireEnv(required []config.RequireEnvSpec, environ []string, opts execenv.Options) RequireEnvReport {
	var rep RequireEnvReport
	if len(required) == 0 {
		return rep
	}
	hostVals := nonEmptyEnvValues(environ)
	childVals := nonEmptyEnvValues(execenv.Filter(environ, opts))

	for _, spec := range mergeRequireEnvSpecs(required) {
		classifyRequireEnvSpec(&rep, spec, hostVals, childVals)
	}
	sort.Strings(rep.Present)
	sort.Strings(rep.Missing)
	sort.Strings(rep.Filtered)
	sort.Strings(rep.BlockedSecret)
	sort.Strings(rep.InvalidPath)
	sort.Strings(rep.InvalidExec)
	return rep
}

// mergeRequireEnvSpecs deduplicates specs by variable name, keeping the
// strictest kind (exec > path > nonempty) and the latest non-empty hint.
func mergeRequireEnvSpecs(specs []config.RequireEnvSpec) []config.RequireEnvSpec {
	order := make([]string, 0, len(specs))
	byName := make(map[string]config.RequireEnvSpec, len(specs))
	for _, raw := range specs {
		name := strings.TrimSpace(raw.Name)
		if name == "" {
			continue
		}
		cur, exists := byName[name]
		if !exists {
			order = append(order, name)
			byName[name] = config.RequireEnvSpec{
				Name: name,
				Kind: raw.EffectiveKind(),
				Hint: strings.TrimSpace(raw.Hint),
			}
			continue
		}
		if requireEnvKindRank(raw.EffectiveKind()) > requireEnvKindRank(cur.EffectiveKind()) {
			cur.Kind = raw.EffectiveKind()
		}
		if h := strings.TrimSpace(raw.Hint); h != "" {
			cur.Hint = h
		}
		byName[name] = cur
	}
	out := make([]config.RequireEnvSpec, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}

func classifyRequireEnvSpec(rep *RequireEnvReport, spec config.RequireEnvSpec, hostVals, childVals map[string]string) {
	name := spec.Name
	if _, ok := hostVals[name]; !ok {
		rep.Missing = append(rep.Missing, name)
		recordEnvHint(rep, name, spec.Hint)
		return
	}
	val, allowed := childVals[name]
	if !allowed {
		if execenv.IsSecret(name) {
			rep.BlockedSecret = append(rep.BlockedSecret, name)
		} else {
			rep.Filtered = append(rep.Filtered, name)
		}
		recordEnvHint(rep, name, spec.Hint)
		return
	}
	switch spec.EffectiveKind() {
	case config.RequireEnvPath:
		if !envPathExists(val) {
			rep.InvalidPath = append(rep.InvalidPath, name)
			recordEnvHint(rep, name, spec.Hint)
			return
		}
	case config.RequireEnvExec:
		if !envPathExecutable(val) {
			rep.InvalidExec = append(rep.InvalidExec, name)
			recordEnvHint(rep, name, spec.Hint)
			return
		}
	}
	rep.Present = append(rep.Present, name)
}

func recordEnvHint(rep *RequireEnvReport, name, hint string) {
	cleaned := sanitizeHint(hint)
	if cleaned == "" {
		return
	}
	if rep.Hints == nil {
		rep.Hints = make(map[string]string)
	}
	rep.Hints[name] = cleaned
}

func sanitizeHint(hint string) string {
	fields := strings.Fields(hint)
	if len(fields) == 0 {
		return ""
	}
	return redactText(strings.Join(fields, " "))
}

func envPathExists(val string) bool {
	_, err := os.Stat(val)
	return err == nil
}

func envPathExecutable(val string) bool {
	info, err := os.Stat(val)
	if err != nil {
		return false
	}
	return isExecutableFile(val, info)
}

func nonEmptyEnvValues(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" || v == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func redactText(s string) string {
	if s == "" {
		return ""
	}
	out, _ := secrets.Redact(s)
	return out
}
