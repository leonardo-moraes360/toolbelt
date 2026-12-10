package merge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

// ErrVerify is returned (wrapped) when --verify fails before advancing refs.
var ErrVerify = errors.New("merge verification failed")

// VerifyOutcome records the outcome of pre-advance verification (--verify)
// run in an isolated temporary worktree against the base ref's trusted config.
type VerifyOutcome struct {
	Verdict         string               `json:"verdict"`
	Passed          bool                 `json:"passed"`
	DurationMS      int64                `json:"duration_ms"`
	BuildRan        bool                 `json:"build_ran,omitempty"`
	BuildPassed     bool                 `json:"build_passed,omitempty"`
	TypecheckRan    bool                 `json:"typecheck_ran,omitempty"`
	TypecheckPassed *bool                `json:"typecheck_passed,omitempty"`
	LintRan         bool                 `json:"lint_ran,omitempty"`
	LintPassed      bool                 `json:"lint_passed,omitempty"`
	Checks          []verify.CheckResult `json:"checks,omitempty"`
	VisiblePassed   bool                 `json:"visible_passed,omitempty"`
	GuardAborted    bool                 `json:"guard_aborted,omitempty"`
	ConfigSource    string               `json:"config_source,omitempty"`
	Reason          string               `json:"reason,omitempty"`
	Warnings        []string             `json:"warnings,omitempty"`
}

// runMergeVerify materializes headSHA into a fresh temporary detached worktree,
// anchors verify to the committed config at startSHA (plus the trusted user
// config), runs gates and visible tests (never hidden tests), and always cleans
// up the worktree via defer. Any error or non-PASS verdict fails closed.
func runMergeVerify(r runner, top string, opts *Options, startSHA, headSHA string) *VerifyOutcome {
	start := time.Now()
	fail := func(reason string) *VerifyOutcome {
		redacted, _ := secrets.Redact(reason)
		return &VerifyOutcome{
			Verdict:    string(verify.VerdictFail),
			Passed:     false,
			DurationMS: time.Since(start).Milliseconds(),
			Reason:     redacted,
		}
	}

	userCfg, err := config.LoadUser(opts.Config)
	if err != nil {
		return fail("loading user config: " + err.Error())
	}

	verifyWT, cleanup, err := addTempWorktree(r, top, headSHA)
	if err != nil {
		return fail("creating temporary verification worktree: " + err.Error())
	}
	defer cleanup()

	vcfg := verify.DefaultConfig(verifyWT)
	vcfg.BaseRef = startSHA
	vcfg.HeadRef = headSHA
	vcfg.MaxIterations = 1
	vcfg.TrustedConfig = userCfg
	vcfg.ExplicitConfig = opts.Config != ""
	vcfg.ExplicitConfigPath = opts.Config
	vcfg.TrustedEnvPassOnly = true
	vcfg.DisableHidden = true
	vcfg.EnvAllow = append(vcfg.EnvAllow, opts.EnvAllow...)
	vcfg.EnvPass = append(vcfg.EnvPass, opts.EnvPass...)

	res, runErr := verify.Run(context.Background(), &vcfg)
	if runErr != nil && res == nil {
		return fail(runErr.Error())
	}
	return buildVerifyOutcome(res, runErr, time.Since(start))
}

func buildVerifyOutcome(res *verify.Result, runErr error, elapsed time.Duration) *VerifyOutcome {
	out := &VerifyOutcome{
		Verdict:    string(verify.VerdictFail),
		DurationMS: elapsed.Milliseconds(),
	}
	if res == nil {
		if runErr != nil {
			out.Reason, _ = secrets.Redact(runErr.Error())
		}
		return out
	}
	out.Verdict = string(res.Verdict)
	out.Passed = runErr == nil && res.Verdict == verify.VerdictPass
	out.BuildRan = res.BuildRan
	out.BuildPassed = res.BuildPassed
	out.TypecheckRan = res.TypecheckRan
	out.TypecheckPassed = res.TypecheckPassed
	out.LintRan = res.LintRan
	out.LintPassed = res.LintPassed
	out.VisiblePassed = res.VisiblePassed
	out.ConfigSource = res.ConfigSource
	out.GuardAborted = res.Guard != nil && strings.HasPrefix(res.Reason, "guard aborted verify")

	if len(res.Checks) > 0 {
		out.Checks = make([]verify.CheckResult, len(res.Checks))
		for i, c := range res.Checks {
			c.Reason, _ = secrets.Redact(c.Reason)
			out.Checks[i] = c
		}
	}
	if len(res.Warnings) > 0 {
		out.Warnings = make([]string, len(res.Warnings))
		for i, w := range res.Warnings {
			out.Warnings[i], _ = secrets.Redact(w)
		}
	}
	reason := res.Reason
	if reason == "" && runErr != nil {
		reason = runErr.Error()
	}
	if reason == "" && !out.Passed {
		reason = fmt.Sprintf("verification verdict %s", out.Verdict)
	}
	if reason != "" {
		out.Reason, _ = secrets.Redact(reason)
	}
	return out
}

func verifyFailedErr(v *VerifyOutcome) error {
	reason := "verification did not pass"
	if v != nil && v.Reason != "" {
		reason = v.Reason
	}
	return fmt.Errorf("%w: %s; no ref was changed", ErrVerify, reason)
}
