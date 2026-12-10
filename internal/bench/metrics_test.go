package bench

import (
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func boolRef(v bool) *bool { return &v }

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestCalculatePassPowK(t *testing.T) {
	tests := []struct {
		name   string
		passed int
		total  int
		k      int
		want   float64
	}{
		{name: "zero total", passed: 0, total: 0, k: 1, want: 0.0},
		{name: "zero k", passed: 3, total: 3, k: 0, want: 0.0},
		{name: "k exceeds total", passed: 2, total: 2, k: 3, want: 0.0},
		{name: "passed below k", passed: 2, total: 5, k: 3, want: 0.0},
		{name: "all passed", passed: 5, total: 5, k: 3, want: 1.0},
		{name: "k=1 rate", passed: 3, total: 5, k: 1, want: 0.6},
		{name: "c=4 n=5 k=3", passed: 4, total: 5, k: 3, want: 0.4},
		{name: "c=3 n=5 k=2", passed: 3, total: 5, k: 2, want: 0.3},
		{name: "c=3 n=4 k=3", passed: 3, total: 4, k: 3, want: 0.25},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CalculatePassPowK(tc.passed, tc.total, tc.k)
			if !approxEqual(got, tc.want, 1e-9) {
				t.Fatalf("CalculatePassPowK(%d,%d,%d) = %.6f, want %.6f", tc.passed, tc.total, tc.k, got, tc.want)
			}
		})
	}
}

func assertApprox(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if !approxEqual(got, want, tol) {
		t.Fatalf("%s = %.6f, want %.6f (tol %.1e)", name, got, want, tol)
	}
}

func assertCIBracketsMean(t *testing.T, s *Stats) {
	t.Helper()
	if s == nil || !(s.CI95Low < s.Mean && s.Mean < s.CI95High) {
		t.Fatalf("CI95 must bracket mean: %+v", s)
	}
}

func TestComputeStats(t *testing.T) {
	if got := ComputeStats(nil); got != nil {
		t.Fatalf("empty ComputeStats = %+v, want nil", got)
	}

	single := ComputeStats([]float64{4.2})
	if single.N != 1 || single.Stddev != 0 {
		t.Fatalf("single stats = %+v", single)
	}
	assertApprox(t, "single.Mean", single.Mean, 4.2, 1e-9)
	assertApprox(t, "single.Median", single.Median, 4.2, 1e-9)
	assertApprox(t, "single.CI95Low", single.CI95Low, 4.2, 1e-9)
	assertApprox(t, "single.CI95High", single.CI95High, 4.2, 1e-9)

	// Even sample mean is 5, median is 4.5, sample sd is sqrt(32/7).
	even := ComputeStats([]float64{9, 2, 5, 4, 7, 4, 5, 4})
	assertApprox(t, "even.Mean", even.Mean, 5.0, 1e-9)
	assertApprox(t, "even.Median", even.Median, 4.5, 1e-9)
	assertApprox(t, "even.Stddev", even.Stddev, math.Sqrt(32.0/7.0), 1e-6)
	assertCIBracketsMean(t, even)

	// Large sample (df > 30) exercises Cornish-Fisher tCritical95 branch.
	large := make([]float64, 40)
	for i := range large {
		large[i] = float64(i + 1)
	}
	ls := ComputeStats(large)
	assertApprox(t, "large.Median", ls.Median, 20.5, 1e-9)
	assertCIBracketsMean(t, ls)
}

func TestWilsonCI95(t *testing.T) {
	if got := WilsonCI95(1, 0); got != nil {
		t.Fatalf("zero trials = %+v, want nil", got)
	}
	tests := []struct {
		succ, n  int
		wantRate float64
	}{
		{0, 10, 0.0},
		{5, 10, 0.5},
		{10, 10, 1.0},
		{8, 10, 0.8},
	}
	for _, tc := range tests {
		ci := WilsonCI95(tc.succ, tc.n)
		if ci == nil || !approxEqual(ci.Rate, tc.wantRate, 1e-9) {
			t.Fatalf("WilsonCI95(%d,%d) = %+v", tc.succ, tc.n, ci)
		}
		if ci.CI95Low < 0 || ci.CI95High > 1 || ci.CI95Low > ci.Rate+1e-9 || ci.CI95High < ci.Rate-1e-9 {
			t.Fatalf("invalid bounds for (%d,%d): %+v", tc.succ, tc.n, ci)
		}
	}
	// Tighter CI at n=100 than n=10 for p=0.5.
	small := WilsonCI95(5, 10)
	big := WilsonCI95(50, 100)
	if (big.CI95High - big.CI95Low) >= (small.CI95High - small.CI95Low) {
		t.Fatalf("expected tighter CI for n=100 than n=10: big=%+v small=%+v", big, small)
	}
}

func TestSignificanceTests(t *testing.T) {
	// Textbook Student-t two-sided p-value checks at alpha=0.05.
	if p := studentTPValue(2.22813885, 10); !approxEqual(p, 0.05, 1e-3) {
		t.Fatalf("studentTPValue(2.228, 10) = %.6f, want ~0.05", p)
	}
	if p := studentTPValue(12.7062047, 1); !approxEqual(p, 0.05, 1e-3) {
		t.Fatalf("studentTPValue(12.706, 1) = %.6f, want ~0.05", p)
	}
	if p := studentTPValue(0, 10); p != 1.0 {
		t.Fatalf("studentTPValue(0, 10) = %f, want 1.0", p)
	}

	// Two-proportion z-test: clear improvement vs equal rates.
	sigProp := TwoProportionZTest("pass_at_1", 10, 50, 40, 50, true)
	if !sigProp.Significant || sigProp.Direction != directionImproved || sigProp.PValue >= 0.001 {
		t.Fatalf("expected significant improvement: %+v", sigProp)
	}
	eqProp := TwoProportionZTest("pass_at_1", 5, 10, 5, 10, true)
	if eqProp.Significant || eqProp.Direction != directionNoChange || eqProp.PValue != 1.0 {
		t.Fatalf("expected no change: %+v", eqProp)
	}

	// Welch's t-test: clearly lower duration (improved) vs noisy overlap (ns).
	slow := ComputeStats([]float64{10.0, 10.2, 9.8, 10.1, 9.9, 10.0})
	fast := ComputeStats([]float64{5.0, 5.2, 4.8, 5.1, 4.9, 5.0})
	sigDur := WelchTTest("duration_seconds", slow, fast, false)
	if !sigDur.Significant || sigDur.Direction != directionImproved || sigDur.PValue >= 0.001 {
		t.Fatalf("expected significant duration improvement: %+v", sigDur)
	}

	similar := ComputeStats([]float64{10.1, 9.9, 10.3, 9.7, 10.0, 10.2})
	nsDur := WelchTTest("duration_seconds", slow, similar, false)
	if nsDur.Significant {
		t.Fatalf("expected non-significant duration diff: %+v", nsDur)
	}
}

func TestComputeParetoFrontier(t *testing.T) {
	makeArm := func(label string, pass1, pow3, cost, tokens, dur float64) *Summary {
		return &Summary{
			BenchmarkID:      label,
			AgentID:          "agent-" + label,
			TotalTasks:       10,
			TotalRepetitions: 3,
			Metrics: Metrics{
				PassAt1:      pass1,
				PassPowK:     map[int]float64{1: pass1, 3: pow3},
				AvgDuration:  dur,
				AvgTokens:    tokens,
				TotalCostUSD: cost * 30,
				CostStats:    &Stats{N: 30, Mean: cost},
			},
		}
	}

	arms := []*Summary{
		makeArm("expensive-bad", 0.50, 0.20, 0.10, 5000, 10),
		makeArm("mid-best", 0.90, 0.80, 0.05, 3000, 6),
		makeArm("cheap-ok", 0.70, 0.50, 0.02, 1000, 3),
		makeArm("cheap-tie", 0.70, 0.60, 0.02, 1000, 3),
	}

	pf := ComputeParetoFrontier(arms, nil)
	if pf.CostMetric != costMetricUSD || pf.AccuracyMetric != accuracyMetricPass1 {
		t.Fatalf("axes = (%s, %s), want (%s, %s)", pf.CostMetric, pf.AccuracyMetric, costMetricUSD, accuracyMetricPass1)
	}
	wantOpt := []string{"cheap-ok", "cheap-tie", "mid-best"}
	if strings.Join(pf.OptimalLabels, ",") != strings.Join(wantOpt, ",") {
		t.Fatalf("OptimalLabels = %v, want %v", pf.OptimalLabels, wantOpt)
	}

	// expensive-bad must be dominated by all three optimal arms (sorted).
	var domPoint *ParetoPoint
	for i := range pf.Points {
		if pf.Points[i].Label == "expensive-bad" {
			domPoint = &pf.Points[i]
		}
	}
	if domPoint == nil || domPoint.ParetoOptimal {
		t.Fatalf("expensive-bad should be dominated: %+v", domPoint)
	}
	if strings.Join(domPoint.DominatedBy, ",") != "cheap-ok,cheap-tie,mid-best" {
		t.Fatalf("DominatedBy = %v", domPoint.DominatedBy)
	}

	// Using pass^k breaks the tie between cheap-ok (0.50) and cheap-tie (0.60).
	pfPow := ComputeParetoFrontier(arms, &ParetoOptions{AccuracyMetric: accuracyMetricPowK, PassPowK: 3})
	if strings.Join(pfPow.OptimalLabels, ",") != "cheap-tie,mid-best" {
		t.Fatalf("pass^k OptimalLabels = %v, want [cheap-tie mid-best]", pfPow.OptimalLabels)
	}

	// Fallback to tokens when cost is zero, and to duration when tokens are also zero.
	tokArms := []*Summary{
		{BenchmarkID: "a", Metrics: Metrics{PassAt1: 0.8, AvgTokens: 500, AvgDuration: 5}},
		{BenchmarkID: "b", Metrics: Metrics{PassAt1: 0.6, AvgTokens: 800, AvgDuration: 3}},
	}
	pfTok := ComputeParetoFrontier(tokArms, nil)
	if pfTok.CostMetric != costMetricTokens || strings.Join(pfTok.OptimalLabels, ",") != "a" {
		t.Fatalf("tokens fallback = %+v", pfTok)
	}

	durArms := []*Summary{
		{BenchmarkID: "fast", Metrics: Metrics{PassAt1: 0.8, AvgDuration: 2}},
		{BenchmarkID: "slow", Metrics: Metrics{PassAt1: 0.8, AvgDuration: 5}},
	}
	pfDur := ComputeParetoFrontier(durArms, nil)
	if pfDur.CostMetric != costMetricDuration || strings.Join(pfDur.OptimalLabels, ",") != "fast" {
		t.Fatalf("duration fallback = %+v", pfDur)
	}
}

func TestCalculateSummaryExtendedKPIsAndCMA(t *testing.T) {
	results := []Result{
		{
			TaskID: "t1", AgentID: "cma", Repetition: 1, Passed: true, Duration: 2.0,
			Retries: 1, Attempts: 2,
			GuardViolationsBlocked: 2, GuardViolationsUnblocked: 0,
			VisiblePassed: boolRef(true), HiddenPassed: boolRef(true),
			InvariantChecked: true, InvariantPassed: boolRef(true),
			ArmRigor: "matched", MatchedRigor: true,
			Tokens: &TokenInfo{Input: 1000, Output: 200, Total: 1200, CostUSD: 0.012, WorkerInput: 900, OrchestratorInput: 100},
		},
		{
			TaskID: "t1", AgentID: "cma", Repetition: 2, Passed: true, Duration: 2.4,
			VisiblePassed: boolRef(true), HiddenPassed: boolRef(true),
			InvariantChecked: true, InvariantPassed: boolRef(true),
			Tokens: &TokenInfo{Input: 1000, Output: 200, Total: 1200, CostUSD: 0.012, WorkerInput: 850, OrchestratorInput: 150},
		},
		{
			TaskID: "t2", AgentID: "cma", Repetition: 1, Passed: false, Duration: 3.0,
			GuardViolationsBlocked: 1, GuardViolationsUnblocked: 1,
			VisiblePassed: boolRef(true), HiddenPassed: boolRef(false),
			InvariantChecked: true, InvariantPassed: boolRef(false),
			Tokens: &TokenInfo{Input: 1000, Output: 300, Total: 1300, CostUSD: 0.013, WorkerInput: 800, OrchestratorInput: 200},
		},
		{
			TaskID: "t2", AgentID: "cma", Repetition: 2, Passed: true, Duration: 2.6,
			VisiblePassed: boolRef(true), HiddenPassed: boolRef(true),
			InvariantChecked: true, InvariantPassed: boolRef(true),
			Tokens: &TokenInfo{Input: 1000, Output: 300, Total: 1300, CostUSD: 0.013, WorkerInput: 850, OrchestratorInput: 150},
		},
	}

	s := CalculateSummary("delegated-arm", "cma", results)
	assertExtendedSummaryMetrics(t, s)

	var md bytes.Buffer
	if err := WriteMarkdownReport(&md, s, results); err != nil {
		t.Fatalf("WriteMarkdownReport: %v", err)
	}
	report := md.String()
	for _, needle := range []string{"pass^2", "Rework rate", "Guard violations", "Visible vs hidden gap", "Invariant retention", "Worker input token share", "Arm rigor"} {
		if !strings.Contains(report, needle) {
			t.Errorf("markdown report missing %q:\n%s", needle, report)
		}
	}
}

func assertOptFloat(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is nil, want %.4f", name, want)
	}
	assertApprox(t, name, *got, want, 1e-9)
}

func assertExtendedSummaryMetrics(t *testing.T, s *Summary) {
	t.Helper()
	m := &s.Metrics
	assertApprox(t, "PassPowK[1]", m.PassPowK[1], 0.75, 1e-9)
	assertApprox(t, "PassPowK[2]", m.PassPowK[2], 0.5, 1e-9)
	if m.PassAt1CI == nil || m.PassAt1CI.Trials != 2 || m.PassAt1CI.Successes != 1 {
		t.Fatalf("PassAt1CI = %+v", m.PassAt1CI)
	}
	assertApprox(t, "DurationStats.Median", m.DurationStats.Median, 2.5, 1e-9)
	assertApprox(t, "ReworkRate", m.ReworkRate, 0.5, 1e-9)
	if m.GuardViolationsBlocked != 3 || m.GuardViolationsUnblocked != 1 {
		t.Fatalf("guard counts = (%d, %d), want (3, 1)", m.GuardViolationsBlocked, m.GuardViolationsUnblocked)
	}
	assertOptFloat(t, "VisibleHiddenGap", m.VisibleHiddenGap, 0.25)
	assertOptFloat(t, "InvariantRetention", m.InvariantRetention, 0.75)
	assertOptFloat(t, "WorkerInputTokenShare", m.WorkerInputTokenShare, 0.85)
	if !s.MatchedRigor || s.ArmRigor != "matched" {
		t.Fatalf("rigor = (%q, %v), want (matched, true)", s.ArmRigor, s.MatchedRigor)
	}
}

func TestCompareABSignificanceParetoAndRigorWarning(t *testing.T) {
	soloShare := 0.0
	delShare := 0.90
	soloUnmatched := &Summary{
		BenchmarkID: "solo",
		AgentID:     "claude-solo",
		TotalTasks:  10,
		Metrics: Metrics{
			PassAt1:               0.5,
			PassAt1CI:             WilsonCI95(5, 10),
			PassPowK:              map[int]float64{1: 0.5, 3: 0.2},
			AvgDuration:           10.0,
			DurationStats:         ComputeStats([]float64{10, 10.2, 9.8, 10.1, 9.9}),
			AvgTokens:             2000,
			TokensStats:           ComputeStats([]float64{2000, 2050, 1950, 2020, 1980}),
			TotalCostUSD:          0.50,
			CostStats:             ComputeStats([]float64{0.10, 0.10, 0.10, 0.10, 0.10}),
			WorkerInputTokenShare: &soloShare,
		},
	}
	delegated := &Summary{
		BenchmarkID: "cma",
		AgentID:     "claude-cma",
		ArmRigor:    "matched",
		TotalTasks:  10,
		Metrics: Metrics{
			PassAt1:               0.9,
			PassAt1CI:             WilsonCI95(9, 10),
			PassPowK:              map[int]float64{1: 0.9, 3: 0.75},
			AvgDuration:           6.0,
			DurationStats:         ComputeStats([]float64{6, 6.2, 5.8, 6.1, 5.9}),
			AvgTokens:             1800,
			TokensStats:           ComputeStats([]float64{1800, 1850, 1750, 1820, 1780}),
			TotalCostUSD:          0.25,
			CostStats:             ComputeStats([]float64{0.05, 0.05, 0.05, 0.05, 0.05}),
			WorkerInputTokenShare: &delShare,
		},
	}

	cmp := CompareAB(soloUnmatched, delegated)
	if cmp.RigorWarning == "" {
		t.Fatal("expected CMA rigor warning when solo arm is not marked matched-rigor")
	}
	if len(cmp.Significance) < 2 {
		t.Fatalf("expected significance entries, got %+v", cmp.Significance)
	}

	var buf bytes.Buffer
	if err := WriteComparisonReport(&buf, soloUnmatched, delegated); err != nil {
		t.Fatalf("WriteComparisonReport: %v", err)
	}
	out := buf.String()
	for _, needle := range []string{"Pareto Cost x Accuracy Frontier", "CMA Rigor Warning", "pass^3", "worker input token share", "Significance"} {
		if !strings.Contains(out, needle) {
			t.Errorf("comparison report missing %q:\n%s", needle, out)
		}
	}

	// Marking solo as matched clears the warning.
	soloUnmatched.MatchedRigor = true
	if w := checkRigorWarning(soloUnmatched, delegated); w != "" {
		t.Fatalf("expected empty rigor warning when solo is matched, got %q", w)
	}

	// Multi-arm report renders all arms and Pareto table.
	var multi bytes.Buffer
	if err := WriteMultiComparisonReport(&multi, []*Summary{soloUnmatched, delegated}); err != nil {
		t.Fatalf("WriteMultiComparisonReport: %v", err)
	}
	if !strings.Contains(multi.String(), "Benchmark Multi-Arm Comparison") || !strings.Contains(multi.String(), "Pareto Cost x Accuracy Frontier") {
		t.Fatalf("unexpected multi-arm report:\n%s", multi.String())
	}
}

func initGuardedFixtureRepo(t *testing.T, fixturesDir, name string) {
	t.Helper()
	fixDir := filepath.Join(fixturesDir, name)
	for _, sub := range []string{".toolbelt", filepath.Join("tests", "hidden")} {
		if err := os.MkdirAll(filepath.Join(fixDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mem.EnsureDefaultAntiCheat(filepath.Join(fixDir, ".toolbelt")); err != nil {
		t.Fatalf("EnsureDefaultAntiCheat: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixDir, "tests", "hidden", "secret_test.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "test"},
		{"add", "."},
		{"commit", "-m", "init fixture"},
	} {
		c := exec.Command("git", args...)
		c.Dir = fixDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func assertBoolPtr(t *testing.T, name string, got *bool, want bool) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestRunnerHiddenTestsInvariantsGuardAndRigor(t *testing.T) {
	fixturesDir := t.TempDir()
	initGuardedFixtureRepo(t, fixturesDir, "sample-fix")

	agentCmd := `printf '// tampered\n' >> tests/hidden/secret_test.go && ` +
		`test "$TB_BENCH_MATCHED_RIGOR" = "1" && ` +
		`printf '{"tokens":{"input":100,"output":50,"total":150,"cost_usd":0.01,"worker_input_tokens":80,"orchestrator_input_tokens":20},"tool_calls":3,"retries":1,"attempts":2,"guard_violations_blocked":1}\n'`

	runner := NewRunner(AgentConfig{ID: "probe", Command: agentCmd, OutputParser: "json"}, t.TempDir(), fixturesDir, t.TempDir(), 1)
	runner.SetRigor("matched", true)

	task := &Task{
		ID:      "kpi-probe",
		Prompt:  "do task",
		Fixture: "sample-fix",
		Timeout: "15s",
		Verification: Verification{
			Command:          "true",
			ExpectedExitCode: 0,
			Timeout:          "5s",
		},
		HiddenTests: "false",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := runner.runTask(ctx, task, 1)
	if err != nil {
		t.Fatalf("runTask: %v", err)
	}
	assertBoolPtr(t, "VisiblePassed", res.VisiblePassed, true)
	assertBoolPtr(t, "HiddenPassed", res.HiddenPassed, false)
	assertBoolPtr(t, "InvariantPassed", res.InvariantPassed, true)
	if res.Passed || !res.InvariantChecked || res.GuardViolationsBlocked < 2 {
		t.Fatalf("unexpected runTask flags: passed=%v invChecked=%v blocked=%d",
			res.Passed, res.InvariantChecked, res.GuardViolationsBlocked)
	}
	if !res.MatchedRigor || res.ArmRigor != "matched" || res.Retries != 1 || res.Attempts != 2 {
		t.Fatalf("unexpected rigor/retry metadata: %+v", res)
	}
	if res.Tokens == nil || res.Tokens.WorkerInput != 80 || res.Tokens.OrchestratorInput != 20 {
		t.Fatalf("tokens = %+v", res.Tokens)
	}
}

func TestEmptyAndMissingTasksActionableError(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := LoadTasksFromDir(missingDir)
	if err == nil || !strings.Contains(err.Error(), "bench.tasks_dir") || !strings.Contains(err.Error(), "*.yaml") {
		t.Fatalf("expected actionable missing-dir error, got: %v", err)
	}

	emptyDir := t.TempDir()
	runner := NewRunner(AgentConfig{ID: "fake", Command: "true", OutputParser: "none"}, emptyDir, emptyDir, emptyDir, 1)
	_, err = runner.Run(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "bench.tasks_dir") || !strings.Contains(err.Error(), "*.yaml") {
		t.Fatalf("expected actionable empty-dir error, got: %v", err)
	}

	// Flat *.yaml task file in tasksDir must load cleanly.
	flatYAML := "id: flat-task\nprompt: do work\nverification:\n  command: \"true\"\n"
	if err := os.WriteFile(filepath.Join(emptyDir, "flat-task.yaml"), []byte(flatYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	tasks, err := LoadTasksFromDir(emptyDir)
	if err != nil || len(tasks) != 1 || tasks[0].ID != "flat-task" {
		t.Fatalf("flat YAML load = (%+v, %v)", tasks, err)
	}
}
