package stack

import (
	"context"
	"fmt"

	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

// labSandboxProbe and labRunner are seams for unit testing fail-closed and
// defense=missed paths without modifying internal/lab/probe.go.
var (
	labSandboxProbe = lab.ProbeSandbox
	labRunner       = lab.RunSandbox
)

// LabEntry records the outcome of one discovered lab in a `tb stack lab` step.
type LabEntry struct {
	Name         string       `json:"name"`
	Class        string       `json:"class,omitempty"`
	ResolvedTier lab.Tier     `json:"resolved_tier,omitempty"`
	Skipped      bool         `json:"skipped,omitempty"`
	SkipReason   string       `json:"skip_reason,omitempty"`
	Verdict      *lab.Verdict `json:"verdict,omitempty"`
	Error        string       `json:"error,omitempty"`
}

// LabReport is the structured result of OpLab (`tb stack lab`).
type LabReport struct {
	Root    string     `json:"root"`
	Total   int        `json:"total"`
	Ran     int        `json:"ran"`
	Passed  int        `json:"passed"`
	Missed  int        `json:"missed"`
	Failed  int        `json:"failed"`
	Skipped int        `json:"skipped"`
	Entries []LabEntry `json:"entries"`
}

// runLab discovers sandbox-tier labs in the repository and executes them
// fail-closed. Non-sandbox manifests are skipped rather than downgraded; if
// Landlock is unavailable when sandbox labs exist, the step fails closed even
// under --warn-only.
func runLab(ctx context.Context, opts *Options, shared *Shared) (StepResult, error) {
	if err := ctx.Err(); err != nil {
		return StepResult{}, err
	}
	root := secCheckRoot(shared.RepoDir)
	names, err := lab.List(root)
	if err != nil {
		return StepResult{}, err
	}
	report := &LabReport{
		Root:    root,
		Total:   len(names),
		Entries: make([]LabEntry, 0, len(names)),
	}
	if len(names) == 0 {
		return StepResult{Op: string(OpLab), OK: true, ExitCode: 0, Result: report}, nil
	}

	sandboxLabs := classifyRepoLabs(root, names, report)
	if len(sandboxLabs) > 0 {
		if avail := labSandboxProbe(); !avail.Available {
			return StepResult{}, fmt.Errorf("sandbox tier unavailable: %s", avail.Remediation)
		}
		if err := executeSandboxLabs(ctx, sandboxLabs, report); err != nil {
			return StepResult{}, err
		}
	}

	return buildLabStepResult(report, opts.WarnOnly), nil
}

func classifyRepoLabs(root string, names []string, report *LabReport) []*lab.Lab {
	var runnable []*lab.Lab
	for _, name := range names {
		l, err := lab.Load(root, name)
		if err != nil {
			msg, _ := secrets.Redact(err.Error())
			report.Entries = append(report.Entries, LabEntry{Name: name, Error: msg})
			report.Failed++
			continue
		}
		tier, err := lab.ResolveTier(l, "")
		if err != nil {
			msg, _ := secrets.Redact(err.Error())
			report.Entries = append(report.Entries, LabEntry{Name: name, Class: l.Class, Error: msg})
			report.Failed++
			continue
		}
		if tier != lab.TierSandbox {
			report.Entries = append(report.Entries, LabEntry{
				Name:         l.Name,
				Class:        l.Class,
				ResolvedTier: tier,
				Skipped:      true,
				SkipReason:   fmt.Sprintf("non-sandbox tier (%s)", tier),
			})
			report.Skipped++
			continue
		}
		runnable = append(runnable, l)
	}
	return runnable
}

func executeSandboxLabs(ctx context.Context, labs []*lab.Lab, report *LabReport) error {
	for _, l := range labs {
		if err := ctx.Err(); err != nil {
			return err
		}
		v, err := labRunner(l)
		if err != nil {
			msg, _ := secrets.Redact(err.Error())
			report.Entries = append(report.Entries, LabEntry{
				Name:         l.Name,
				Class:        l.Class,
				ResolvedTier: lab.TierSandbox,
				Error:        msg,
			})
			report.Failed++
			continue
		}
		cp := *v
		cp.Detail, _ = secrets.Redact(cp.Detail)
		cp.Observable, _ = secrets.Redact(cp.Observable)
		report.Entries = append(report.Entries, LabEntry{
			Name:         l.Name,
			Class:        l.Class,
			ResolvedTier: lab.TierSandbox,
			Verdict:      &cp,
		})
		report.Ran++
		classifyVerdict(&cp, report)
	}
	return nil
}

func classifyVerdict(v *lab.Verdict, report *LabReport) {
	switch {
	case v.Defense == lab.DefenseMissed:
		report.Missed++
	case v.Attack != scenario.AttackReproduced:
		report.Failed++
	default:
		report.Passed++
	}
}

func buildLabStepResult(report *LabReport, warnOnly bool) StepResult {
	step := StepResult{
		Op:     string(OpLab),
		OK:     true,
		Result: report,
	}
	if report.Failed > 0 {
		step.OK = false
		step.ExitCode = 1
		step.Reason = fmt.Sprintf("%d lab(s) failed", report.Failed)
		step.Error = step.Reason
		return step
	}
	if report.Missed > 0 {
		if warnOnly {
			step.Warn = true
			step.Reason = fmt.Sprintf("%d lab(s) missed defense (warn-only)", report.Missed)
			return step
		}
		step.OK = false
		step.ExitCode = 1
		step.Reason = fmt.Sprintf("%d lab(s) missed defense", report.Missed)
		step.Error = step.Reason
	}
	return step
}
