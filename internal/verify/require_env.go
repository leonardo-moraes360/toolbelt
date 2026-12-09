package verify

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
)

var requireEnvNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateRequireEnv checks that every verify.require_env entry is a valid
// environment variable name (no values, '=' or control characters).
func ValidateRequireEnv(names []string) error {
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if !requireEnvNameRe.MatchString(name) {
			return fmt.Errorf("verify.require_env: invalid name %q: want [A-Za-z_][A-Za-z0-9_]*", raw)
		}
	}
	return nil
}

// RequireEnvReport classifies every configured verify.require_env variable by
// presence and allowlist reachability. Values are never stored or formatted.
type RequireEnvReport struct {
	Present       []string
	Missing       []string
	Filtered      []string
	BlockedSecret []string
}

// OK reports whether every required variable is set and reaches child commands.
func (r *RequireEnvReport) OK() bool {
	return len(r.Missing) == 0 && len(r.Filtered) == 0 && len(r.BlockedSecret) == 0
}

// Unsatisfied returns the sorted, deduplicated names of all required variables
// that are either missing or blocked from reaching child commands.
func (r *RequireEnvReport) Unsatisfied() []string {
	total := len(r.Missing) + len(r.Filtered) + len(r.BlockedSecret)
	if total == 0 {
		return nil
	}
	out := make([]string, 0, total)
	out = append(out, r.Missing...)
	out = append(out, r.Filtered...)
	out = append(out, r.BlockedSecret...)
	sort.Strings(out)
	return slices.Compact(out)
}

// FormatError returns an actionable diagnostic naming only variable names
// (never values), or "" when all requirements are satisfied.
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
	return "verify.require_env: " + strings.Join(parts, "; ")
}

// CheckRequireEnv checks required variable names against environ and the
// execenv allowlist/pass options without ever exposing variable values.
func CheckRequireEnv(required, environ []string, opts execenv.Options) RequireEnvReport {
	var rep RequireEnvReport
	if len(required) == 0 {
		return rep
	}
	hostSet := nonEmptyEnvKeys(environ)
	childSet := nonEmptyEnvKeys(execenv.Filter(environ, opts))

	seen := make(map[string]struct{}, len(required))
	for _, raw := range required {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		switch {
		case !hostSet[name]:
			rep.Missing = append(rep.Missing, name)
		case childSet[name]:
			rep.Present = append(rep.Present, name)
		case execenv.IsSecret(name):
			rep.BlockedSecret = append(rep.BlockedSecret, name)
		default:
			rep.Filtered = append(rep.Filtered, name)
		}
	}
	sort.Strings(rep.Present)
	sort.Strings(rep.Missing)
	sort.Strings(rep.Filtered)
	sort.Strings(rep.BlockedSecret)
	return rep
}

func nonEmptyEnvKeys(environ []string) map[string]bool {
	out := make(map[string]bool, len(environ))
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" || v == "" {
			continue
		}
		out[k] = true
	}
	return out
}
