package verify

import (
	"context"
	"time"
)

// CheckResult is one named check (R3) in the tests ruler's JSON.
type CheckResult struct {
	Name       string      `json:"name"`
	Passed     bool        `json:"passed"`
	DurationMs int64       `json:"duration_ms"`
	Counts     *TestCounts `json:"counts,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

// StepOutcome records execution timing, structured test counts, and status for
// one executed verify sub-step (build, typecheck, lint, check:<name>, visible,
// hidden).
type StepOutcome struct {
	Name       string      `json:"name"`
	Ran        bool        `json:"ran"`
	Passed     bool        `json:"passed"`
	DurationMs int64       `json:"duration_ms"`
	Counts     *TestCounts `json:"counts,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

// gate is a step that runs once per verify run and is cached across
// iterations; its failure is deterministic, so verify ends with ESCALATE.
type gate struct {
	stepName string
	// label prefixes the failure reason ("typecheck failed: …").
	label string
	// key names the config key in a missing-command error.
	key    string
	cmd    string
	done   bool
	ok     bool
	record func(res *Result, ok bool, durationMs int64, counts *TestCounts, reason string)
}

// sequentialGates run in order and stop at the first failure: build,
// typecheck, lint. Build and lint keep their config key as label so their
// reasons stay byte-identical to the pre-ruler output.
func sequentialGates(cfg *Config) []*gate {
	var gates []*gate
	if cfg.BuildCmd != "" {
		gates = append(gates, &gate{stepName: "build", label: "verify.build_cmd", key: "verify.build_cmd", cmd: cfg.BuildCmd,
			record: func(res *Result, ok bool, _ int64, _ *TestCounts, _ string) { res.BuildRan, res.BuildPassed = true, ok }})
	}
	if cfg.TypecheckCmd != "" {
		gates = append(gates, &gate{stepName: "typecheck", label: "typecheck", key: "verify.typecheck_cmd", cmd: cfg.TypecheckCmd,
			record: func(res *Result, ok bool, _ int64, _ *TestCounts, _ string) {
				res.TypecheckRan, res.TypecheckPassed = true, boolPtr(ok)
			}})
	}
	if cfg.LintCmd != "" {
		gates = append(gates, &gate{stepName: "lint", label: "verify.lint_cmd", key: "verify.lint_cmd", cmd: cfg.LintCmd,
			record: func(res *Result, ok bool, _ int64, _ *TestCounts, _ string) { res.LintRan, res.LintPassed = true, ok }})
	}
	return gates
}

// checkGates all run, even after one fails, so the report lists every check.
func checkGates(cfg *Config) []*gate {
	gates := make([]*gate, 0, len(cfg.Checks))
	for _, c := range cfg.Checks {
		name := c.Name
		gates = append(gates, &gate{stepName: "check:" + name, label: "check " + name, key: "verify.checks." + name, cmd: c.Cmd,
			record: func(res *Result, ok bool, durationMs int64, counts *TestCounts, reason string) {
				res.Checks = append(res.Checks, CheckResult{
					Name:       name,
					Passed:     ok,
					DurationMs: durationMs,
					Counts:     counts,
					Reason:     redactText(reason),
				})
			}})
	}
	return gates
}

func runGates(ctx context.Context, cfg *Config, res *Result, cache *cmdCache) (bool, error) {
	for _, g := range cache.gates {
		ok, err := runGate(ctx, cfg, res, g)
		if err != nil || !ok {
			return false, err
		}
	}
	allOK := true
	failReasonText := ""
	for _, g := range cache.checks {
		ok, err := runGate(ctx, cfg, res, g)
		if err != nil {
			return false, err
		}
		if !ok && allOK {
			allOK = false
			failReasonText = res.Reason
		}
	}
	if !allOK {
		setFailure(res, "verify.checks", failReasonText)
	}
	return allOK, nil
}

// runGate records the step only on its first run: res persists across
// iterations, so a cached gate already shows its outcome.
func runGate(ctx context.Context, cfg *Config, res *Result, g *gate) (bool, error) {
	if g.done {
		return g.ok, nil
	}
	start := time.Now()
	ok, out, runErr := runConfiguredCmd(ctx, cfg, g.cmd, g.key)
	durationMs := time.Since(start).Milliseconds()
	g.done = true
	g.ok = ok && runErr == nil
	counts := ParseTestCounts(out)
	reason := ""
	switch {
	case runErr != nil:
		reason = redactText(runErr.Error())
	case !ok:
		reason = failReason(g.label, out)
	}
	g.record(res, g.ok, durationMs, counts, reason)
	recordStep(res, StepOutcome{
		Name:       g.stepName,
		Ran:        true,
		Passed:     g.ok,
		DurationMs: durationMs,
		Counts:     counts,
		Reason:     reason,
	})
	if reason != "" {
		setFailure(res, g.key, reason)
	}
	return g.ok, runErr
}

// recordStep appends or updates a step outcome by Name, preserving order and
// redacting any secret-like substrings from Reason.
func recordStep(res *Result, step StepOutcome) {
	step.Reason = redactText(step.Reason)
	for i := range res.Steps {
		if res.Steps[i].Name == step.Name {
			res.Steps[i] = step
			return
		}
	}
	res.Steps = append(res.Steps, step)
}
