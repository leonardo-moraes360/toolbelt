package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

var verifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Adversarial verification with pluggable rulers",
}

var verifyRunCmd = &cobra.Command{
	Use:   "run",
	Short: "Runs the verification loop",
	RunE:  runVerify,
}

func init() {
	verifyRunCmd.Flags().String("base", "", "base ref")
	verifyRunCmd.Flags().String("head", "", "head ref")
	verifyRunCmd.Flags().Bool("worktree", false, "evaluate uncommitted working-tree changes (staged, unstaged, and untracked) against --base instead of --head")
	verifyRunCmd.Flags().String("ticket", "", "ticket with Scope (exception to custom protected_paths in guard.yaml)")
	verifyRunCmd.Flags().String("test-cmd", "", "visible tests command line")
	verifyRunCmd.Flags().String("hidden-test-cmd", "", "hidden tests command line (runs even without tests/hidden/; if the dir exists and the cmd is empty: detects the toolchain or marks N/A)")
	verifyRunCmd.Flags().String("build-cmd", "", "build command (empty + explicit flag or --no-build to skip)")
	verifyRunCmd.Flags().String("lint-cmd", "", "lint command (empty + explicit flag or --no-lint to skip)")
	verifyRunCmd.Flags().Bool("no-build", false, "skips build_cmd (config and default)")
	verifyRunCmd.Flags().Bool("no-lint", false, "skips lint_cmd (config and default)")
	verifyRunCmd.Flags().Bool("dry-run", false, "shows the plan (cmds and directory) without executing")
	verifyRunCmd.Flags().Int("max-iter", 0, "maximum iterations")
	verifyRunCmd.Flags().String("timeout", "10m", "timeout")
	verifyRunCmd.Flags().StringP("output", "o", "", "JSON file")
	verifyRunCmd.Flags().String("ruler", "tests", "rulers, comma-separated: tests|coverage|visual (composable; unknown names exit 2)")
	addVisualFlags(verifyRunCmd, "")
	verifyCmd.AddCommand(verifyRunCmd)
}

func init() {
	verifyRunCmd.Flags().String("typecheck-cmd", "", "typecheck command (empty + explicit flag or --no-typecheck to skip)")
	verifyRunCmd.Flags().Bool("no-typecheck", false, "skips typecheck_cmd (config)")
	verifyRunCmd.Flags().StringArray("check", nil, "named check name=cmd (repeatable; adds one or overrides its cmd)")
	addSkipCheckFlags(verifyRunCmd, "")
	verifyRunCmd.Flags().Bool("no-checks", false, "skips every verify.checks entry")
	addCoverageFlags(verifyRunCmd, "")
}

// addSkipCheckFlags registers --skip-check (repeatable) and its hidden
// deprecated spelling --no-check, kept until 2.0 because it sat one letter
// away from the boolean --no-checks.
func addSkipCheckFlags(c *cobra.Command, prefix string) {
	c.Flags().StringArray("skip-check", nil, prefix+"skips the named check (repeatable)")
	c.Flags().StringArray("no-check", nil, prefix+"skips the named check (repeatable)")
	_ = c.Flags().MarkDeprecated("no-check", "use --skip-check")
}

// addCoverageFlags registers the coverage ruler's flags (R4) on tb verify
// run and tb stack; prefix labels the stack's help text.
func addCoverageFlags(c *cobra.Command, prefix string) {
	c.Flags().String("coverage-cmd", "", prefix+"coverage command (default with go.mod: go test -coverprofile)")
	c.Flags().String("coverage-pattern", "", prefix+"regexp with one capture group; its last match in coverage-cmd's output is the percentage")
	c.Flags().Float64("min-coverage", 0, prefix+"coverage floor in [0, 100]; only raises the base ref's .toolbelt/thresholds.yaml")
}

// addVisualFlags registers the visual ruler's flags on tb verify run and tb stack.
func addVisualFlags(c *cobra.Command, prefix string) {
	c.Flags().String("manifest", "", prefix+"screens manifest (.toolbelt/screens.yaml)")
	c.Flags().String("determinism", "", prefix+"visual determinism config (.toolbelt/determinism.yaml or .toolbelt/visual/determinism.yaml)")
	c.Flags().Float64("threshold", 0.95, prefix+"visual similarity threshold")
	c.Flags().Bool("skip-unavailable", true, prefix+"graceful skip (SKIPPED verdict) if browser/refs/screens are unavailable")
}

func runVerify(cmd *cobra.Command, args []string) error {
	ruler, _ := cmd.Flags().GetString("ruler")
	names, err := verify.ParseRulers(ruler)
	if err != nil {
		return err
	}
	cfg, err := verifyRunConfig(cmd)
	if err != nil {
		return err
	}
	multi, err := verify.RunRulers(context.Background(), &cfg, names)
	if err != nil {
		return err
	}
	return emitRulersResult(cmd, multi)
}

// verifyRunConfig builds the run config: R0 (verify section from the base
// ref over the trusted config) and the flags are applied inside RunRulers.
func verifyRunConfig(cmd *cobra.Command) (verify.Config, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return verify.Config{}, err
	}
	cfg := verify.DefaultConfig(cwd)
	trusted, err := config.LoadTrusted()
	if err != nil {
		return cfg, err
	}
	cfg.TrustedConfig = trusted
	cfg.EnvAllow = append(cfg.EnvAllow, envAllow...)
	cfg.EnvPass = append(cfg.EnvPass, envPass...)
	if v, _ := cmd.Flags().GetString("base"); v != "" {
		cfg.BaseRef = v
	}
	if v, _ := cmd.Flags().GetString("head"); v != "" {
		cfg.HeadRef = v
	}
	if worktree, _ := cmd.Flags().GetBool("worktree"); worktree {
		if cmd.Flags().Changed("head") {
			return cfg, &verify.UsageError{Msg: "--worktree cannot be combined with --head"}
		}
		cfg.Worktree = true
		if !cmd.Flags().Changed("base") {
			cfg.BaseRef = "HEAD"
		}
	}
	if v, _ := cmd.Flags().GetString("ticket"); v != "" {
		cfg.TicketPath = v
	}
	overrides, err := verifyFlagOverrides(cmd)
	if err != nil {
		return cfg, err
	}
	cfg.Overrides = overrides
	if v, _ := cmd.Flags().GetInt("max-iter"); v > 0 {
		cfg.MaxIterations = v
	}
	cfg.DryRun, _ = cmd.Flags().GetBool("dry-run")
	timeout, _ := time.ParseDuration(mustStringFlag(cmd, "timeout", "10m"))
	cfg.Timeout = timeout
	manifest, _ := cmd.Flags().GetString("manifest")
	determinism, _ := cmd.Flags().GetString("determinism")
	threshold, _ := cmd.Flags().GetFloat64("threshold")
	skipOK, _ := cmd.Flags().GetBool("skip-unavailable")
	cfg.Visual = &verify.VisualConfig{Manifest: manifest, Determinism: determinism, Threshold: threshold, SkipOK: skipOK}
	return cfg, nil
}

// verifyFlagOverrides reads the command flags shared by tb verify run and
// tb stack: an explicit empty build/lint/typecheck flag disables that step.
func verifyFlagOverrides(cmd *cobra.Command) (*verify.FlagOverrides, error) {
	flags := cmd.Flags()
	str := func(name string) verify.CmdOverride {
		v, _ := flags.GetString(name)
		return verify.CmdOverride{Cmd: v, Set: flags.Changed(name)}
	}
	o := &verify.FlagOverrides{
		TestCmd:         str("test-cmd"),
		HiddenTestCmd:   str("hidden-test-cmd"),
		BuildCmd:        str("build-cmd"),
		LintCmd:         str("lint-cmd"),
		TypecheckCmd:    str("typecheck-cmd"),
		CoverageCmd:     str("coverage-cmd"),
		CoveragePattern: str("coverage-pattern"),
	}
	if flags.Changed("min-coverage") {
		v, _ := flags.GetFloat64("min-coverage")
		o.MinCoverage = &v
	}
	o.NoBuild, _ = flags.GetBool("no-build")
	o.NoLint, _ = flags.GetBool("no-lint")
	o.NoTypecheck, _ = flags.GetBool("no-typecheck")
	o.NoChecks, _ = flags.GetBool("no-checks")
	o.SkipChecks, _ = flags.GetStringArray("skip-check")
	legacySkip, _ := flags.GetStringArray("no-check")
	o.SkipChecks = append(o.SkipChecks, legacySkip...)
	specs, _ := flags.GetStringArray("check")
	checks, err := parseCheckFlags(specs)
	if err != nil {
		return nil, err
	}
	o.Checks = checks
	return o, nil
}

// parseCheckFlags splits each --check name=cmd at the first '='.
func parseCheckFlags(specs []string) ([]config.VerifyCheck, error) {
	checks := make([]config.VerifyCheck, 0, len(specs))
	for _, spec := range specs {
		name, cmdLine, ok := strings.Cut(spec, "=")
		name, cmdLine = strings.TrimSpace(name), strings.TrimSpace(cmdLine)
		if !ok || name == "" || cmdLine == "" {
			return nil, &verify.UsageError{Msg: fmt.Sprintf("invalid --check %q: want name=cmd", spec)}
		}
		checks = append(checks, config.VerifyCheck{Name: name, Cmd: cmdLine})
	}
	return checks, nil
}

// emitRulersResult prints the payload (single ruler: its own shape) and
// exits with the composed code. Text mode keeps each ruler's old summary;
// a missing command prints only the error, as before.
func emitRulersResult(cmd *cobra.Command, multi *verify.MultiResult) error {
	outPath, _ := cmd.Flags().GetString("output")
	if err := writeVerifyPayload(outPath, multi.Payload()); err != nil {
		return err
	}
	if !jsonOutput {
		printVerifyNotices(multi.Warnings, multi.Overrides)
		for _, rr := range multi.Results {
			printRulerText(rr)
		}
	}
	if code := multi.ExitCode(); code != 0 {
		os.Exit(code)
	}
	return nil
}

// printVerifyNotices prints R0 warnings and the applied overrides to stderr,
// for tb verify run and tb stack in text mode.
func printVerifyNotices(warnings, overrides []string) {
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if len(overrides) > 0 {
		fmt.Fprintf(os.Stderr, "Warning: overrides applied: %s\n", strings.Join(overrides, ", "))
	}
}

func printRulerText(rr *verify.RulerResult) {
	switch p := rr.Payload.(type) {
	case *verify.VisualReport:
		printVisualReport(p)
	case *verify.CoverageReport:
		printCoverageSummary(p)
	case *verify.Result:
		if rr.ExitCode == 127 {
			fmt.Fprintf(os.Stderr, "Error: %s\n", p.Error)
			return
		}
		printTestsSummary(p)
	}
}

func printCoverageSummary(rep *verify.CoverageReport) {
	if rep.DryRun && rep.Plan != nil {
		fmt.Printf("Dry-run (coverage): dir=%s\n", rep.Plan.Dir)
		for step, cmd := range rep.Plan.Commands {
			fmt.Printf("  %s: %s\n", step, cmd)
		}
		return
	}
	fmt.Printf("Coverage verdict: %s\n", rep.Verdict)
	if c := rep.Coverage; c != nil {
		if c.Percent != nil {
			fmt.Printf("Coverage: %.2f%% (%s), threshold %.2f%% (%s)\n", *c.Percent, c.Metric, c.Threshold, c.ThresholdSource)
		} else {
			fmt.Printf("Coverage threshold: %.2f%% (%s)\n", c.Threshold, c.ThresholdSource)
		}
	}
	if rep.Reason != "" && rep.Verdict != verify.VerdictPass {
		fmt.Printf("Reason: %s\n", rep.Reason)
	}
}

func verifyShouldFail(verdict verify.Verdict) bool {
	return verdict != verify.VerdictPass && verdict != verify.VerdictSkipped
}

func writeVerifyPayload(outPath string, payload any) error {
	if outPath == "" && !jsonOutput {
		return nil
	}
	return emitJSONOrFile(envelope.Verify, payload, outPath)
}

func printTestsSummary(payload any) {
	if jsonOutput {
		return
	}
	res, ok := payload.(*verify.Result)
	if !ok {
		return
	}
	if res.DryRun && res.Plan != nil {
		fmt.Printf("Dry-run: dir=%s\n", res.Plan.Dir)
		for step, cmd := range res.Plan.Commands {
			fmt.Printf("  %s: %s\n", step, cmd)
		}
		return
	}
	fmt.Printf("Verdict: %s (iterations: %d)\n", res.Verdict, res.Iterations)
	if res.HeadSHA != "" {
		fmt.Printf("Head: %s\n", res.HeadSHA)
	}
	if res.WorkDir != "" {
		fmt.Printf("Workdir: %s\n", res.WorkDir)
	}
	printVerifyGatesSummary(res)
	hidden := "n/a"
	if res.HiddenPassed != nil {
		hidden = fmt.Sprintf("%v", *res.HiddenPassed)
	}
	fmt.Printf("Visible: %v%s  Hidden: %s%s (available: %v)\n",
		res.VisiblePassed, formatStepMeta(findStep(res.Steps, "visible")),
		hidden, formatStepMeta(findStep(res.Steps, "hidden")),
		res.HiddenAvailable)
	if res.Reason != "" && res.Verdict != verify.VerdictPass {
		fmt.Printf("Reason: %s\n", res.Reason)
	}
}

func printVerifyGatesSummary(res *verify.Result) {
	if res.BuildRan {
		fmt.Printf("Build: %v%s\n", res.BuildPassed, formatStepMeta(findStep(res.Steps, "build")))
	}
	if res.TypecheckRan && res.TypecheckPassed != nil {
		fmt.Printf("Typecheck: %v%s\n", *res.TypecheckPassed, formatStepMeta(findStep(res.Steps, "typecheck")))
	}
	if res.LintRan {
		fmt.Printf("Lint: %v%s\n", res.LintPassed, formatStepMeta(findStep(res.Steps, "lint")))
	}
	for i := range res.Checks {
		c := &res.Checks[i]
		fmt.Printf("Check %s: %v%s\n", c.Name, c.Passed, formatDurationCounts(c.DurationMs, c.Counts))
	}
}

func findStep(steps []verify.StepOutcome, name string) *verify.StepOutcome {
	for i := range steps {
		if steps[i].Name == name {
			return &steps[i]
		}
	}
	return nil
}

func formatStepMeta(step *verify.StepOutcome) string {
	if step == nil {
		return ""
	}
	return formatDurationCounts(step.DurationMs, step.Counts)
}

func formatDurationCounts(ms int64, counts *verify.TestCounts) string {
	if counts == nil {
		return fmt.Sprintf(" (%dms)", ms)
	}
	return fmt.Sprintf(" (%dms, %s)", ms, formatTestCounts(counts))
}

func formatTestCounts(c *verify.TestCounts) string {
	if c.Total == 0 {
		return "0 tests"
	}
	parts := make([]string, 0, 3)
	if c.Passed > 0 {
		parts = append(parts, fmt.Sprintf("%d passed", c.Passed))
	}
	if c.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", c.Failed))
	}
	if c.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", c.Skipped))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d total", c.Total)
	}
	return strings.Join(parts, ", ")
}

func printVisualReport(rep *verify.VisualReport) {
	if rep.DryRun && rep.Plan != nil {
		printVisualDryRun(rep.Plan)
		return
	}
	fmt.Println("═══════════════════════════════════════════════════════════")
	fmt.Println(" VISUAL VERIFICATION")
	fmt.Println("═══════════════════════════════════════════════════════════")
	if rep.Skipped {
		fmt.Printf("Graceful skip: %s\n", rep.SkipReason)
		if len(rep.Screens) == 0 && len(rep.Findings) == 0 {
			fmt.Printf("Verdict: %s\n", rep.Verdict)
			return
		}
	}
	printVisualHeader(rep)
	for i := range rep.Screens {
		printVisualScreenLine(&rep.Screens[i])
	}
	for i := range rep.Findings {
		f := &rep.Findings[i]
		fmt.Printf("  [%s] %s: %s\n", strings.ToUpper(f.Severity), f.Type, f.Message)
	}
	if rep.Reason != "" && rep.Verdict != verify.VerdictPass && len(rep.Findings) == 0 {
		fmt.Printf("Reason: %s\n", rep.Reason)
	}
	fmt.Printf("Verdict: %s\n", rep.Verdict)
}

func printVisualDryRun(plan *verify.Plan) {
	fmt.Printf("Dry-run (visual): dir=%s\n", plan.Dir)
	for step, val := range plan.Commands {
		fmt.Printf("  %s: %s\n", step, val)
	}
}

func printVisualHeader(rep *verify.VisualReport) {
	if rep.Browser != "" {
		fmt.Printf("Browser: %s\n", rep.Browser)
	}
	if rep.Determinism != nil {
		fmt.Printf("Determinism: %s (source=%s dpr=%.2g)\n", rep.Determinism.Path, rep.Determinism.Source, rep.Determinism.DPR)
	}
	fmt.Printf("Threshold: %.0f%%\n", rep.Threshold*100)
}

func printVisualScreenLine(s *verify.ScreenResult) {
	status := "FAIL"
	switch {
	case s.Skipped:
		status = "SKIP"
	case s.Passed:
		status = "PASS"
	}
	fmt.Printf("  [%s] %s/%s similarity=%.1f%% size_match=%v", status, s.Screen, s.Mode, s.Similarity*100, s.SizeMatch)
	if s.MaskedPixels > 0 {
		fmt.Printf(" masked=%.1f%%", s.MaskCoverage*100)
	}
	if len(s.WCAGViolations) > 0 {
		fmt.Printf(" wcag_violations=%d", len(s.WCAGViolations))
	}
	if s.SkipReason != "" {
		fmt.Printf(" (%s)", s.SkipReason)
	}
	fmt.Println()
}
