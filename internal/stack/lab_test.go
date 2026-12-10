package stack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
)

func seedStackLabRepo(t *testing.T, classes ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range classes {
		if _, err := lab.Scaffold(dir, "lab-"+c, c, ""); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestParseOpLab(t *testing.T) {
	op, err := ParseOp("lab")
	if err != nil || op != OpLab {
		t.Fatalf("ParseOp(lab) = %v, %v", op, err)
	}
	if !isParallelOp(OpLab) {
		t.Error("lab should be a parallel (read-only) op")
	}
}

func TestRunLabEmptyRepoPasses(t *testing.T) {
	dir := seedStackLabRepo(t)
	step, err := runLab(context.Background(), &Options{}, &Shared{RepoDir: dir})
	if err != nil {
		t.Fatalf("runLab: %v", err)
	}
	if !step.OK || step.ExitCode != 0 {
		t.Fatalf("empty repo should pass: %+v", step)
	}
	rep := step.Result.(*LabReport)
	if rep.Total != 0 || len(rep.Entries) != 0 {
		t.Fatalf("expected empty report, got %+v", rep)
	}
}

func TestRunLabPassesAndSkipsPodman(t *testing.T) {
	if !lab.ProbeSandbox().Available {
		t.Skip("sandbox tier unavailable on this host")
	}
	dir := seedStackLabRepo(t, "sql-injection", "xss")
	podmanDir := filepath.Join(dir, "labs", "topo")
	if err := os.MkdirAll(podmanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	podmanYAML := "name: topo\nclass: ssrf\ntier: podman\nnetwork:\n  egress: deny\n  internal: true\nnodes:\n  target:\n    build: builtin:ssrf\n"
	if err := os.WriteFile(filepath.Join(podmanDir, "lab.yaml"), []byte(podmanYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	step, err := runLab(context.Background(), &Options{}, &Shared{RepoDir: dir})
	if err != nil {
		t.Fatalf("runLab: %v", err)
	}
	if !step.OK || step.ExitCode != 0 {
		t.Fatalf("expected PASS, got %+v", step)
	}
	rep := step.Result.(*LabReport)
	if rep.Total != 3 || rep.Ran != 2 || rep.Passed != 2 || rep.Skipped != 1 || rep.Missed != 0 || rep.Failed != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestRunLabDefenseMissedAndWarnOnly(t *testing.T) {
	dir := seedStackLabRepo(t, "xss")

	prevProbe := labSandboxProbe
	prevRunner := labRunner
	labSandboxProbe = func() lab.Availability { return lab.Availability{Tier: lab.TierSandbox, Available: true} }
	labRunner = func(l *lab.Lab) (*lab.Verdict, error) {
		return &lab.Verdict{
			Lab: l.Name, Class: l.Class, Tier: lab.TierSandbox,
			Attack: scenario.AttackReproduced, Defense: lab.DefenseMissed,
			Detail: "missed by blue check", Observable: "raw sink",
		}, nil
	}
	t.Cleanup(func() {
		labSandboxProbe = prevProbe
		labRunner = prevRunner
	})

	step, err := runLab(context.Background(), &Options{}, &Shared{RepoDir: dir})
	if err != nil {
		t.Fatalf("runLab: %v", err)
	}
	if step.OK || step.ExitCode != 1 {
		t.Fatalf("defense=missed must fail step: %+v", step)
	}

	warnStep, err := runLab(context.Background(), &Options{WarnOnly: true}, &Shared{RepoDir: dir})
	if err != nil {
		t.Fatalf("runLab warn-only: %v", err)
	}
	if !warnStep.OK || warnStep.ExitCode != 0 || !warnStep.Warn {
		t.Fatalf("--warn-only should pass with warn=true: %+v", warnStep)
	}
}

func TestRunLabFailsClosedWithoutLandlockEvenWithWarnOnly(t *testing.T) {
	dir := seedStackLabRepo(t, "sql-injection")
	prev := labSandboxProbe
	labSandboxProbe = func() lab.Availability {
		return lab.Availability{Tier: lab.TierSandbox, Available: false, Remediation: "simulated: no Landlock"}
	}
	t.Cleanup(func() { labSandboxProbe = prev })

	if _, err := runLab(context.Background(), &Options{WarnOnly: true}, &Shared{RepoDir: dir}); err == nil || !strings.Contains(err.Error(), "sandbox tier unavailable") {
		t.Fatalf("runLab must fail closed without Landlock even with --warn-only, got %v", err)
	}
}
