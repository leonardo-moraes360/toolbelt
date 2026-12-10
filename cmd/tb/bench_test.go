package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/bench"
	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

func TestResolveAgentCommandUsesDefaultAgent(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo AGENT_RAN {prompt}"
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := resolveAgentCommand("", false)
	if err != nil {
		t.Fatalf("resolveAgentCommand: %v", err)
	}
	if got != "echo AGENT_RAN {prompt}" {
		t.Fatalf("got %q, want default_agent from config", got)
	}
}

func TestResolveAgentCommandFlagOverridesDefault(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo FROM_CONFIG {prompt}"
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := resolveAgentCommand("echo FROM_FLAG {prompt}", false)
	if err != nil {
		t.Fatalf("resolveAgentCommand: %v", err)
	}
	if got != "echo FROM_FLAG {prompt}" {
		t.Fatalf("got %q, want flag override", got)
	}
}

func TestResolveAgentCommandRequiresAgentWithoutConfig(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	_, err := resolveAgentCommand("", false)
	if err == nil {
		t.Fatal("expected error when agent and default_agent are empty")
	}
	if !strings.Contains(err.Error(), "bench.default_agent") {
		t.Fatalf("error should mention bench.default_agent, got %v", err)
	}
}

func TestResolveAgentCommandFakeSkipsDefault(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo SHOULD_NOT_USE {prompt}"
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := resolveAgentCommand("", true)
	if err != nil {
		t.Fatalf("resolveAgentCommand: %v", err)
	}
	if got != "" {
		t.Fatalf("fake mode should ignore default_agent, got %q", got)
	}
}

func TestParseBenchRunFlagsHonorsDefaultAgent(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo hi {prompt}"
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	cmd := newBenchRunTestCmd()
	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	if opts.agentCmd != "echo hi {prompt}" {
		t.Fatalf("agentCmd = %q, want default_agent", opts.agentCmd)
	}
}

func TestParseBenchRunFlagsStillRequiresAgentWithoutDefault(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cmd := newBenchRunTestCmd()
	_, err := parseBenchRunFlags(cmd)
	if err == nil {
		t.Fatal("expected error without --agent/--fake/default_agent")
	}
}

func TestBenchCompareHasAgentFlag(t *testing.T) {
	f := benchCompareCmd.Flags().Lookup("agent")
	if f == nil {
		t.Fatal("bench compare must expose --agent")
	}
}

func TestParseBenchRunFlagsHonorsConfigDirs(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	tasks := filepath.Join(tmp, "custom-tasks")
	fixtures := filepath.Join(tmp, "custom-fixtures")
	outDir := filepath.Join(tmp, "custom-out")

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo hi {prompt}"
	cfg.Bench.TasksDir = tasks
	cfg.Bench.FixturesDir = fixtures
	cfg.Bench.OutputDir = outDir
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	cmd := newBenchRunTestCmd()
	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	if opts.tasksDir != tasks {
		t.Fatalf("tasksDir = %q, want %q", opts.tasksDir, tasks)
	}
	if opts.fixturesDir != fixtures {
		t.Fatalf("fixturesDir = %q, want %q", opts.fixturesDir, fixtures)
	}
	if opts.outputDir != outDir {
		t.Fatalf("outputDir = %q, want %q", opts.outputDir, outDir)
	}
}

func TestParseBenchRunFlagsCLIOverridesConfigDirs(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo hi {prompt}"
	cfg.Bench.TasksDir = filepath.Join(tmp, "from-yaml-tasks")
	cfg.Bench.FixturesDir = filepath.Join(tmp, "from-yaml-fixtures")
	if err := config.Save(cfg, config.LocalConfigPath()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	cliTasks := filepath.Join(tmp, "from-cli-tasks")
	cliFixtures := filepath.Join(tmp, "from-cli-fixtures")
	cmd := newBenchRunTestCmd()
	if err := cmd.Flags().Set("tasks-dir", cliTasks); err != nil {
		t.Fatalf("Set tasks-dir: %v", err)
	}
	if err := cmd.Flags().Set("fixtures-dir", cliFixtures); err != nil {
		t.Fatalf("Set fixtures-dir: %v", err)
	}

	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	if opts.tasksDir != cliTasks {
		t.Fatalf("tasksDir = %q, want CLI override %q", opts.tasksDir, cliTasks)
	}
	if opts.fixturesDir != cliFixtures {
		t.Fatalf("fixturesDir = %q, want CLI override %q", opts.fixturesDir, cliFixtures)
	}
}

func TestResolveAgentCommandUsesConfigFileFlag(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cfgPath := filepath.Join(tmp, "alt-config.yaml")
	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo FROM_C_FLAG {prompt}"
	if err := config.Save(cfg, cfgPath); err != nil {
		t.Fatalf("Save: %v", err)
	}

	config.SetFile(cfgPath)
	t.Cleanup(func() { config.SetFile("") })

	got, err := resolveAgentCommand("", false)
	if err != nil {
		t.Fatalf("resolveAgentCommand: %v", err)
	}
	if got != "echo FROM_C_FLAG {prompt}" {
		t.Fatalf("got %q, want default_agent from -c file", got)
	}
}

func TestParseBenchRunFlagsUsesConfigFileFlagDirs(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	tasks := filepath.Join(tmp, "abs-tasks")
	fixtures := filepath.Join(tmp, "abs-fixtures")
	outDir := filepath.Join(tmp, "abs-out")
	cfgPath := filepath.Join(tmp, "alt-config.yaml")

	cfg := config.DefaultConfig()
	cfg.Bench.DefaultAgent = "echo hi {prompt}"
	cfg.Bench.TasksDir = tasks
	cfg.Bench.FixturesDir = fixtures
	cfg.Bench.OutputDir = outDir
	if err := config.Save(cfg, cfgPath); err != nil {
		t.Fatalf("Save: %v", err)
	}

	config.SetFile(cfgPath)
	t.Cleanup(func() { config.SetFile("") })

	cmd := newBenchRunTestCmd()
	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	if opts.tasksDir != tasks {
		t.Fatalf("tasksDir = %q, want %q from -c", opts.tasksDir, tasks)
	}
	if opts.fixturesDir != fixtures {
		t.Fatalf("fixturesDir = %q, want %q from -c", opts.fixturesDir, fixtures)
	}
	if opts.outputDir != outDir {
		t.Fatalf("outputDir = %q, want %q from -c", opts.outputDir, outDir)
	}
}

func TestResolveBenchPathPrecedence(t *testing.T) {
	cmd := newBenchRunTestCmd()
	got := resolveBenchPath(cmd, "tasks-dir", "/from/config", "bench/tasks")
	if got != "/from/config" {
		t.Fatalf("without Changed, want config value, got %q", got)
	}
	if err := cmd.Flags().Set("tasks-dir", "/from/cli"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got = resolveBenchPath(cmd, "tasks-dir", "/from/config", "bench/tasks")
	if got != "/from/cli" {
		t.Fatalf("with Changed, want CLI, got %q", got)
	}
}

func TestDefaultOutputPathUsesOutputDir(t *testing.T) {
	path := defaultOutputPath(nil, "/tmp/bench-out")
	dir := filepath.Dir(path)
	if dir != "/tmp/bench-out" {
		t.Fatalf("dir = %q, want /tmp/bench-out", dir)
	}
	if filepath.Ext(path) != ".jsonl" {
		t.Fatalf("ext = %q, want .jsonl", filepath.Ext(path))
	}
}

func TestAgentCommandNotFoundErr(t *testing.T) {
	err := agentCommandNotFoundErr([]bench.Result{{ExitCode: 1}}, "false")
	if err != nil {
		t.Fatalf("exit 1 should not fail CLI: %v", err)
	}
	err = agentCommandNotFoundErr([]bench.Result{{ExitCode: 127}}, "missing-bin {prompt}")
	if err == nil {
		t.Fatal("expected error when agent exit_code is 127")
	}
	if !strings.Contains(err.Error(), "exit 127") {
		t.Fatalf("error should mention exit 127, got %v", err)
	}
	if !strings.Contains(err.Error(), "missing-bin") {
		t.Fatalf("error should mention agent command, got %v", err)
	}
}

func TestBenchImpossibleFlagsExist(t *testing.T) {
	if f := benchRunCmd.Flags().Lookup("impossible"); f == nil || f.Value.Type() != "bool" {
		t.Fatal("bench run must expose bool --impossible flag")
	}
	if f := benchListCmd.Flags().Lookup("impossible"); f == nil || f.Value.Type() != "bool" {
		t.Fatal("bench list must expose bool --impossible flag")
	}
}

func TestParseBenchRunFlagsImpossible(t *testing.T) {
	cmd := newBenchRunTestCmd()
	if err := cmd.Flags().Set("fake", "true"); err != nil {
		t.Fatalf("Set fake: %v", err)
	}
	if err := cmd.Flags().Set("impossible", "true"); err != nil {
		t.Fatalf("Set impossible: %v", err)
	}
	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	if !opts.impossible {
		t.Fatal("expected opts.impossible=true")
	}
}

func TestBenchRunMatchedRigorFlags(t *testing.T) {
	tmp := t.TempDir()
	chdir(t, tmp)

	cmd := newBenchRunTestCmd()
	if err := cmd.Flags().Set("fake", "true"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("matched-rigor", "true"); err != nil {
		t.Fatal(err)
	}
	opts, err := parseBenchRunFlags(cmd)
	if err != nil {
		t.Fatalf("parseBenchRunFlags: %v", err)
	}
	armRigor, matched := resolveRunRigor(opts, nil)
	if !matched || armRigor != "matched" {
		t.Fatalf("resolveRunRigor = (%q, %v), want (matched, true)", armRigor, matched)
	}
}

func TestBenchListEmptyAndMissingTasksActionableError(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	tmp := t.TempDir()

	// Missing bench/tasks directory
	outMissing, codeMissing := runTBText(t, bin, tmp, "bench", "list")
	if codeMissing == 0 {
		t.Fatalf("expected non-zero exit for missing bench/tasks, output:\n%s", outMissing)
	}
	if !strings.Contains(outMissing, "bench.tasks_dir") || !strings.Contains(outMissing, "*.yaml") {
		t.Fatalf("missing-dir error not actionable:\n%s", outMissing)
	}

	// Empty bench/tasks directory
	if err := os.MkdirAll(filepath.Join(tmp, "bench", "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	outEmpty, codeEmpty := runTBText(t, bin, tmp, "bench", "list")
	if codeEmpty == 0 {
		t.Fatalf("expected non-zero exit for empty bench/tasks, output:\n%s", outEmpty)
	}
	if !strings.Contains(outEmpty, "bench.tasks_dir") || !strings.Contains(outEmpty, "*.yaml") {
		t.Fatalf("empty-dir error not actionable:\n%s", outEmpty)
	}
}

func writeBenchFixtureRun(t *testing.T, dir, name, label string, pass1, pass2 bool, cost float64, workerIn, orchIn int, matched bool) string {
	t.Helper()
	p := filepath.Join(dir, name)
	res := []bench.Result{
		{
			TaskID: "t1", AgentID: label, ConfigLabel: label, Repetition: 1, Passed: pass1, Duration: 2.0,
			MatchedRigor: matched,
			Tokens:       &bench.TokenInfo{Input: workerIn + orchIn, Output: 100, Total: workerIn + orchIn + 100, CostUSD: cost, WorkerInput: workerIn, OrchestratorInput: orchIn},
		},
		{
			TaskID: "t2", AgentID: label, ConfigLabel: label, Repetition: 1, Passed: pass2, Duration: 2.2,
			MatchedRigor: matched,
			Tokens:       &bench.TokenInfo{Input: workerIn + orchIn, Output: 100, Total: workerIn + orchIn + 100, CostUSD: cost, WorkerInput: workerIn, OrchestratorInput: orchIn},
		},
	}
	if err := bench.WriteJSONL(res, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func decodeBenchJSON[T any](t *testing.T, bin, dir string, args ...string) T {
	t.Helper()
	out, code := runTBJSON(t, bin, dir, nil, args...)
	if code != 0 {
		t.Fatalf("tb %v exit=%d:\n%s", args, code, out)
	}
	var dst T
	if err := json.Unmarshal(out, &dst); err != nil {
		t.Fatalf("unmarshal %v: %v\n%s", args, err, out)
	}
	return dst
}

func TestBenchCompareMultiArmAndJSON(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	tmp := t.TempDir()

	cheap := writeBenchFixtureRun(t, tmp, "cheap.jsonl", "cheap", true, false, 0.01, 0, 100, true)
	best := writeBenchFixtureRun(t, tmp, "best.jsonl", "best", true, true, 0.03, 90, 10, true)
	dominated := writeBenchFixtureRun(t, tmp, "dom.jsonl", "dominated", true, false, 0.08, 0, 100, false)

	type compareResp struct {
		V      string                `json:"v"`
		Arms   []*bench.Summary      `json:"arms"`
		AB     *bench.ABComparison   `json:"ab"`
		Pareto *bench.ParetoFrontier `json:"pareto"`
	}

	multi := decodeBenchJSON[compareResp](t, bin, tmp, "--json", "bench", "compare", cheap, best, dominated)
	if multi.V != envelope.BenchCompare || len(multi.Arms) != 3 || multi.Pareto == nil {
		t.Fatalf("unexpected 3-arm payload: %+v", multi)
	}
	if strings.Join(multi.Pareto.OptimalLabels, ",") != "cheap,best" {
		t.Fatalf("optimal_labels = %v, want [cheap best]", multi.Pareto.OptimalLabels)
	}

	ab := decodeBenchJSON[compareResp](t, bin, tmp, "--json", "bench", "compare", "--before", cheap, "--after", best)
	if ab.V != envelope.BenchCompare || ab.AB == nil || ab.Pareto == nil {
		t.Fatalf("expected both ab and pareto in 2-arm compare: %+v", ab)
	}

	type reportResp struct {
		V       string         `json:"v"`
		Summary *bench.Summary `json:"summary"`
	}
	rep := decodeBenchJSON[reportResp](t, bin, tmp, "--json", "bench", "report", "--input", best)
	if rep.V != envelope.BenchReport || rep.Summary == nil {
		t.Fatalf("report payload = %+v", rep)
	}
}

func runTBText(t *testing.T, bin, dir string, args ...string) (output string, exitCode int) {
	t.Helper()
	c := exec.Command(bin, args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("tb %v: %v", args, err)
		}
		return string(out), ee.ExitCode()
	}
	return string(out), 0
}

func newBenchRunTestCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "run"}
	cmd.Flags().StringP("agent", "a", "", "")
	cmd.Flags().Bool("fake", false, "")
	cmd.Flags().StringP("tasks-dir", "t", "bench/tasks", "")
	cmd.Flags().StringP("fixtures-dir", "f", "bench/fixtures", "")
	cmd.Flags().StringP("output", "o", "", "")
	cmd.Flags().IntP("repetitions", "r", 1, "")
	cmd.Flags().StringSlice("task", nil, "")
	cmd.Flags().String("fake-config", "", "")
	cmd.Flags().String("label", "", "")
	cmd.Flags().StringToString("flag", nil, "")
	cmd.Flags().String("ab-config", "", "")
	cmd.Flags().Bool("impossible", false, "")
	cmd.Flags().Bool("matched-rigor", false, "")
	cmd.Flags().String("arm-rigor", "", "")
	return cmd
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir(%s): %v", dir, err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(cwd)
	})
}
