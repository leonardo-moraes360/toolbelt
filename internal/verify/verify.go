package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
	"github.com/leonardo-moraes360/toolbelt/internal/git"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
)

type Verdict string

const (
	VerdictPass     Verdict = "PASS"
	VerdictFail     Verdict = "FAIL"
	VerdictEscalate Verdict = "ESCALATE"
	VerdictSkipped  Verdict = "SKIPPED"
)

const DefaultHiddenTestCmd = "go test ./tests/hidden/..."

const errMissingCmdFmt = "command not found: %s — adjust %s"

type Config struct {
	RepoDir        string
	BaseRef        string
	HeadRef        string
	VisibleTest    string
	HiddenTest     string
	BuildCmd       string
	LintCmd        string
	MaxIterations  int
	Timeout        time.Duration
	Scope          []string
	TicketPath     string
	NameStatusDiff string
	UnifiedDiff    string
	HasUnifiedDiff bool
	Worktree       bool
	DryRun         bool
	EnvAllow       []string
	EnvPass        []string
	RequireEnv     []config.RequireEnvSpec
	// TypecheckCmd and Checks are gate steps after build (R2, R3).
	TypecheckCmd string
	Checks       []config.VerifyCheck
	// CoverageCmd and CoveragePattern feed the coverage ruler (R4); empty
	// CoverageCmd means the Go default when go.mod exists. MinCoverage is the
	// caller's floor, which can only raise the base ref's threshold.
	CoverageCmd     string
	CoveragePattern string
	MinCoverage     *float64
	// TrustedConfig enables R0 in Run/RunRulers: verify's commands and env
	// allow/pass come from this config (-c alone, or the global config under
	// the repository file committed at the base ref; never the working tree),
	// then Overrides apply. Nil keeps the commands already in Config.
	TrustedConfig *config.Config
	Overrides     *FlagOverrides
	// AppliedOverrides is set by MergeFlags: the override names that changed
	// what the file config set (see Result.Overrides).
	AppliedOverrides []string
	// Visual configures the visual ruler; nil uses its defaults.
	Visual *VisualConfig
	// Sandbox, when non-nil, runs every verify child command (gates, checks,
	// visible/hidden tests, coverage) inside the fail-closed Landlock sandbox
	// (used by MCP tb_verify_run and tb_stack, M8ven finding 8).
	Sandbox *SandboxOptions
	// TrustedEnvPassOnly prevents base-ref .toolbelt/config.yaml from overlaying
	// env.pass; only TrustedConfig's env.pass (global or -c) applies.
	TrustedEnvPassOnly bool
	// ExplicitConfig marks TrustedConfig as an explicit (-c) user config so R0
	// skips the repository's .toolbelt/config.yaml without relying on package
	// global config.File(). ExplicitConfigPath records its path for guard checks.
	ExplicitConfig     bool
	ExplicitConfigPath string
	// DisableHidden skips hidden test detection and execution (used by tb merge --verify).
	DisableHidden bool
}

type Result struct {
	Verdict     Verdict            `json:"verdict"`
	Iterations  int                `json:"iterations"`
	Guard       *guard.CheckResult `json:"guard,omitempty"`
	BuildRan    bool               `json:"build_ran"`
	BuildPassed bool               `json:"build_passed"`
	LintRan     bool               `json:"lint_ran"`
	LintPassed  bool               `json:"lint_passed"`
	// Typecheck keys are omitempty, unlike lint_ran, so a run without a
	// typecheck_cmd keeps the pre-ruler JSON keys.
	TypecheckRan    bool              `json:"typecheck_ran,omitempty"`
	TypecheckPassed *bool             `json:"typecheck_passed,omitempty"`
	Checks          []CheckResult     `json:"checks,omitempty"`
	Steps           []StepOutcome     `json:"steps,omitempty"`
	VisiblePassed   bool              `json:"visible_passed"`
	HiddenPassed    *bool             `json:"hidden_passed"`
	HiddenAvailable bool              `json:"hidden_available"`
	Reason          string            `json:"reason,omitempty"`
	Error           string            `json:"error,omitempty"`
	HeadSHA         string            `json:"head_sha,omitempty"`
	WorkDir         string            `json:"workdir,omitempty"`
	Metrics         map[string]string `json:"metrics,omitempty"`
	DryRun          bool              `json:"dry_run,omitempty"`
	Plan            *Plan             `json:"plan,omitempty"`
	// FilteredEnv lists the variable names (never values) the env allowlist
	// removed from the child commands; set only when the verdict is not PASS.
	FilteredEnv []string `json:"filtered_env,omitempty"`
	// MissingEnv lists required environment variable names (never values) from
	// verify.require_env that were unset or blocked before build/test ran.
	MissingEnv []string `json:"missing_env,omitempty"`
	// ConfigSource is "none" when R0 found no repository config at the base
	// ref; omitted in the normal case.
	ConfigSource string   `json:"config_source,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	// Overrides lists, sorted, every verify key a flag or MCP argument set to
	// a value other than the trusted config's (e.g. "test_cmd"), and every
	// skip toggle that disabled a configured step ("no_typecheck",
	// "skip_checks:<name>", "no_checks").
	Overrides []string `json:"overrides,omitempty"`
	SkipKind  SkipKind `json:"skip_kind,omitempty"`
}

type Plan struct {
	Dir      string            `json:"dir"`
	Commands map[string]string `json:"commands"`
}

type cmdCache struct {
	gates  []*gate
	checks []*gate
	// lastFailSig is the failure signature of the previous iteration's tests;
	// an identical signature means a deterministic failure, so stop retrying.
	lastFailSig string
}

type MissingCommandError struct {
	Command   string
	ConfigKey string
}

func (e *MissingCommandError) Error() string {
	return fmt.Sprintf(errMissingCmdFmt, e.Command, e.ConfigKey)
}

func (e *MissingCommandError) ExitCode() int {
	return 127
}

func IsMissingCommand(err error) bool {
	var e *MissingCommandError
	return errors.As(err, &e)
}

func DefaultConfig(repo string) Config {
	return Config{
		RepoDir:       repo,
		BaseRef:       "HEAD~1",
		HeadRef:       "HEAD",
		VisibleTest:   "go test ./...",
		HiddenTest:    "",
		MaxIterations: 3,
		Timeout:       10 * time.Minute,
	}
}

// Run runs the tests ruler alone; its payload and errors are those of
// RunRulers(ctx, cfg, []string{"tests"}).
func Run(ctx context.Context, cfg *Config) (*Result, error) {
	ctx, st, cleanup, err := prepareRun(ctx, cfg, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return runTests(ctx, st)
}

func runTests(ctx context.Context, st *RunState) (*Result, error) {
	cfg := st.Config
	res := &Result{
		Verdict: VerdictFail, WorkDir: st.WorkDir, HeadSHA: st.HeadSHA, Guard: st.Guard,
		ConfigSource: st.ConfigSource, Warnings: st.Warnings, Overrides: st.Overrides,
	}
	if st.GuardAborted {
		res.Reason = st.GuardReason
		res.Error = res.Reason
		return res, nil
	}
	execCfg := *cfg
	execCfg.RepoDir = st.WorkDir
	res.HiddenAvailable = resolveHiddenAvailable(&execCfg)

	if cfg.DryRun {
		return dryRunResult(res, &execCfg), nil
	}
	if len(execCfg.RequireEnv) > 0 {
		envRep := CheckRequireEnv(execCfg.RequireEnv, os.Environ(), execenv.Options{Allow: cfg.EnvAllow, Pass: cfg.EnvPass})
		if !envRep.OK() {
			res.Verdict = VerdictFail
			res.MissingEnv = envRep.Unsatisfied()
			setFailure(res, "verify.require_env", envRep.FormatError())
			res.FilteredEnv = execenv.Dropped(os.Environ(), execenv.Options{Allow: cfg.EnvAllow, Pass: cfg.EnvPass})
			return res, nil
		}
	}
	out, runErr := runVerifyLoops(ctx, &execCfg, res)
	if out != nil && out.Verdict != VerdictPass {
		out.FilteredEnv = execenv.Dropped(os.Environ(), execenv.Options{Allow: cfg.EnvAllow, Pass: cfg.EnvPass})
	}
	return out, runErr
}

func dryRunResult(res *Result, execCfg *Config) *Result {
	res.DryRun = true
	res.Plan = BuildPlan(execCfg)
	res.Verdict = VerdictSkipped
	res.Reason = "dry-run: plan generated without executing"
	return res
}

func runVerifyLoops(ctx context.Context, cfg *Config, res *Result) (*Result, error) {
	cache := &cmdCache{gates: sequentialGates(cfg), checks: checkGates(cfg)}
	for i := 1; i <= cfg.MaxIterations; i++ {
		res.Iterations = i
		passed, stopIter, iterErr := runVerifyIteration(ctx, cfg, res, cache)
		if iterErr != nil {
			if IsMissingCommand(iterErr) {
				res.Verdict = VerdictFail
				if res.Reason == "" {
					res.Reason = iterErr.Error()
				}
				res.Error = iterErr.Error()
				return res, iterErr
			}
			if res.Reason == "" {
				res.Reason = iterErr.Error()
				res.Error = res.Reason
			}
			return nil, iterErr
		}
		if passed {
			res.Verdict = VerdictPass
			res.Reason = ""
			res.Error = ""
			return res, nil
		}
		if stopIter {
			res.Verdict = VerdictEscalate
			return res, nil
		}
	}
	res.Verdict = VerdictEscalate
	if res.Reason == "" {
		res.Reason = fmt.Sprintf("ESCALATE after %d iterations without PASS", res.Iterations)
		res.Error = res.Reason
	}
	return res, nil
}

func BuildPlan(cfg *Config) *Plan {
	_ = resolveHiddenAvailable(cfg)
	cmds := map[string]string{}
	if cfg.BuildCmd != "" {
		cmds["build"] = cfg.BuildCmd
	}
	if cfg.TypecheckCmd != "" {
		cmds["typecheck"] = cfg.TypecheckCmd
	}
	if cfg.LintCmd != "" {
		cmds["lint"] = cfg.LintCmd
	}
	for _, c := range cfg.Checks {
		cmds["check:"+c.Name] = c.Cmd
	}
	if cfg.VisibleTest != "" {
		cmds["test"] = cfg.VisibleTest
	}
	if cfg.HiddenTest != "" {
		cmds["hidden"] = cfg.HiddenTest
	}
	return &Plan{Dir: cfg.RepoDir, Commands: cmds}
}

// applyGuard runs guard and reports whether a blocking finding aborts
// verify, with the reason to report.
func applyGuard(cfg *Config) (gr *guard.CheckResult, abort bool, reason string, err error) {
	chk := guard.NewChecker(cfg.RepoDir)
	gr, err = chk.CheckWithOptions(&guard.CheckOptions{
		BaseRef:        cfg.BaseRef,
		HeadRef:        cfg.HeadRef,
		Worktree:       cfg.Worktree,
		NameStatus:     cfg.NameStatusDiff,
		UnifiedDiff:    cfg.UnifiedDiff,
		HasUnifiedDiff: cfg.HasUnifiedDiff,
	})
	if err != nil {
		return nil, false, "", err
	}
	scope := resolveVerifyScope(cfg)
	reason = "guard aborted verify (protected path)"
	// A -c file outside the repository means the repository config is never
	// read, so a change to its verify: section cannot affect the run; guard
	// still reports it. A -c file inside the repository can be edited by the
	// change itself, so it keeps the abort.
	cfgPath := cfg.ExplicitConfigPath
	if cfgPath == "" {
		cfgPath = config.File()
	}
	ignoreConfigChange := cfg.TrustedConfig != nil && configOutsideRepo(cfg.RepoDir, cfgPath)
	for i := range gr.Violations {
		if ignoreConfigChange && gr.Violations[i].Type == violationVerifyConfigChanged {
			continue
		}
		if !guardBlocksVerify(&gr.Violations[i], scope) {
			continue
		}
		abort = true
		if gr.Violations[i].Type == violationVerifyConfigChanged {
			reason = "guard aborted verify (verify_config_changed: " + gr.Violations[i].Message + ")"
		}
	}
	if !abort {
		return gr, false, "", nil
	}
	return gr, true, reason, nil
}

// configOutsideRepo reports whether the -c file lies outside the repository
// top level once symlinks are resolved; any error counts as inside.
func configOutsideRepo(repoDir, file string) bool {
	if file == "" {
		return false
	}
	out, err := git.Output(repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	top, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false
	}
	return !insideDir(top, resolved)
}

// insideDir walks up from file's directory and reports whether any ancestor
// is the same directory as top (os.SameFile, so case-insensitive filesystems
// cannot fool it). Errors count as inside.
func insideDir(top, file string) bool {
	topInfo, err := os.Stat(top)
	if err != nil {
		return true
	}
	for dir := filepath.Dir(file); ; {
		info, err := os.Stat(dir)
		if err != nil || os.SameFile(topInfo, info) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// violationVerifyConfigChanged is guard's R0 rule; named here by value so
// verify does not depend on guard exporting it.
const violationVerifyConfigChanged guard.ViolationType = "verify_config_changed"

func resolveVerifyScope(cfg *Config) []string {
	if len(cfg.Scope) > 0 {
		return cfg.Scope
	}
	if cfg.TicketPath == "" {
		return nil
	}
	ticket, err := review.LoadTicket(cfg.TicketPath)
	if err != nil || ticket == nil {
		return nil
	}
	return ticket.Scope
}

func guardBlocksVerify(v *guard.Violation, scope []string) bool {
	if v.Severity != guard.SeverityError {
		return false
	}
	if v.Type != guard.ViolationProtectedPath {
		return true
	}
	if v.Source != guard.SourceCustom {
		return true
	}
	if len(scope) > 0 && !review.PathInScope(v.File, scope) {
		return true
	}
	v.Severity = guard.SeverityWarning
	if len(scope) > 0 {
		v.Message = "protected path (guard.yaml) in ticket Scope — verify continues"
	} else {
		v.Message = "protected path (guard.yaml) — verify reports and continues (default anti-cheat still aborts)"
	}
	return false
}

func resolveHiddenAvailable(cfg *Config) bool {
	if cfg.DisableHidden {
		return false
	}
	hiddenDir := filepath.Join(cfg.RepoDir, "tests", "hidden")
	_, dirErr := os.Stat(hiddenDir)
	dirExists := dirErr == nil
	if cfg.HiddenTest != "" {
		return true
	}
	if !dirExists {
		return false
	}
	cmd := detectHiddenTestCmd(cfg.RepoDir, hiddenDir)
	if cmd == "" {
		return false
	}
	cfg.HiddenTest = cmd
	return true
}

func detectHiddenTestCmd(repoDir, hiddenDir string) string {
	entries, err := os.ReadDir(hiddenDir)
	if err != nil {
		return ""
	}
	hasGo, hasPy, hasJS := false, false, false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".go":
			hasGo = true
		case ".py":
			hasPy = true
		case ".js", ".mjs", ".cjs", ".ts", ".tsx":
			hasJS = true
		}
	}
	if hasGo {
		if fileExists(filepath.Join(repoDir, "go.mod")) {
			return DefaultHiddenTestCmd
		}
		return ""
	}
	if hasPy {
		return "pytest tests/hidden"
	}
	if hasJS {
		return "node --test tests/hidden"
	}
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func runVerifyIteration(ctx context.Context, cfg *Config, res *Result, cache *cmdCache) (passed, stop bool, err error) {
	preOK, preErr := runGates(ctx, cfg, res, cache)
	if preErr != nil {
		return false, true, preErr
	}
	if !preOK {
		log.Info("verify iteration failed", "n", res.Iterations, "step", "gate")
		return false, true, nil
	}
	visibleOK, failSig, err := runTestStep(ctx, cfg, res, "visible", cfg.VisibleTest, "verify.test_cmd", "test\x00")
	if err != nil {
		return false, true, err
	}
	res.VisiblePassed = visibleOK
	hiddenOK, hiddenSig, err := runHiddenStep(ctx, cfg, res)
	if err != nil {
		return false, true, err
	}
	failSig += hiddenSig
	if visibleOK && hiddenOK {
		return true, false, nil
	}
	log.Info("verify iteration failed", "n", res.Iterations)
	if failSig != "" && failSig == cache.lastFailSig {
		res.Reason = redactText("deterministic failure (identical across iterations " + fmt.Sprint(res.Iterations-1) + " and " + fmt.Sprint(res.Iterations) + "): " + res.Reason)
		res.Error = res.Reason
		return false, true, nil
	}
	cache.lastFailSig = failSig
	return false, false, nil
}

func runHiddenStep(ctx context.Context, cfg *Config, res *Result) (ok bool, sig string, err error) {
	if !res.HiddenAvailable {
		res.HiddenPassed = nil
		return true, "", nil
	}
	ok, sig, err = runTestStep(ctx, cfg, res, "hidden", cfg.HiddenTest, "verify.hidden_test_cmd", "\x00hidden\x00")
	if err != nil {
		return false, "", err
	}
	res.HiddenPassed = boolPtr(ok)
	return ok, sig, nil
}

func runTestStep(ctx context.Context, cfg *Config, res *Result, stepName, command, configKey, sigPrefix string) (ok bool, sig string, err error) {
	start := time.Now()
	ok, out, err := runConfiguredCmd(ctx, cfg, command, configKey)
	durationMs := time.Since(start).Milliseconds()
	counts := ParseTestCounts(out)
	reason := ""
	switch {
	case err != nil:
		reason = redactText(err.Error())
	case !ok:
		reason = failReason(configKey, out)
	}
	recordStep(res, StepOutcome{
		Name:       stepName,
		Ran:        true,
		Passed:     ok && err == nil,
		DurationMs: durationMs,
		Counts:     counts,
		Reason:     reason,
	})
	if err != nil {
		setFailure(res, configKey, reason)
		return false, "", err
	}
	if !ok {
		setFailure(res, configKey, reason)
		if s := failureSignature(out); s != "" {
			sig = sigPrefix + s
		}
	}
	return ok, sig, nil
}

func setFailure(res *Result, step, reason string) {
	if reason == "" {
		reason = step + " failed"
	}
	reason = redactText(reason)
	res.Reason = reason
	res.Error = reason
}

const failReasonMax = 1024

func failReason(step, output string) string {
	if rest, ok := strings.CutPrefix(output, timeoutMarker); ok {
		head, tail, _ := strings.Cut(rest, "\n")
		if tail = strings.TrimSpace(stripANSI(tail)); tail != "" {
			return redactText(head + ": " + excerpt(tail, failReasonMax))
		}
		return redactText(head)
	}
	out := strings.TrimSpace(stripANSI(output))
	if out == "" {
		return step + " failed"
	}
	return redactText(step + " failed: " + excerpt(out, failReasonMax))
}

const (
	// cmdWaitDelay bounds how long Wait blocks on output pipes held open by
	// orphaned children once the command was killed.
	cmdWaitDelay = 5 * time.Second
	// maxCapturedOutput caps what is kept of a command's output (the tail).
	maxCapturedOutput = 4 << 20

	timeoutMarker = "\x00timeout\x00"
)

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max     int
	buf     []byte
	dropped bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= t.max {
		p = p[len(p)-t.max:]
		t.buf = t.buf[:0]
		t.dropped = true
	}
	if over := len(t.buf) + len(p) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.dropped = true
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

func (t *tailBuffer) String() string {
	s := string(t.buf)
	if t.dropped {
		// The cut may split a rune.
		for s != "" && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	return s
}

func runConfiguredCmd(ctx context.Context, cfg *Config, command, configKey string) (ok bool, output string, err error) {
	return runConfiguredCmdWithWrite(ctx, cfg, command, configKey)
}

func runConfiguredCmdWithWrite(ctx context.Context, cfg *Config, command, configKey string, extraWrite ...string) (ok bool, output string, err error) {
	if cfg.Sandbox != nil {
		return runConfiguredCmdInSandbox(ctx, cfg, command, configKey, extraWrite...)
	}
	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "sh", "-c", command) //nolint:gosec // operator-configured ruler
	cmd.Dir = cfg.RepoDir
	cmd.Env = withNoColor(execenv.Environ(execenv.Options{Allow: cfg.EnvAllow, Pass: cfg.EnvPass}))
	setProcessGroup(cmd)
	cmd.WaitDelay = cmdWaitDelay
	out := &tailBuffer{max: maxCapturedOutput}
	cmd.Stdout, cmd.Stderr = out, out
	runErr := cmd.Run()
	output = out.String()
	if runErr == nil {
		return true, output, nil
	}
	if runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		return false, timeoutMarker + fmt.Sprintf("%s timed out after %s", configKey, cfg.Timeout) + "\n" + output, nil
	}
	if isCommandMissing(runErr) {
		return false, output, &MissingCommandError{Command: command, ConfigKey: configKey}
	}
	log.Debug("test failed", "output", output, "error", runErr)
	return false, output, nil
}

func isCommandMissing(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		return code == 126 || code == 127
	}
	return false
}

func (r *Result) JSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func LoadHiddenSuite(repo string) bool {
	_, err := os.Stat(filepath.Join(repo, "tests", "hidden"))
	return err == nil
}

func ApplyCmdOverrides(cfg *Config, buildCmd string, buildSet, noBuild bool, lintCmd string, lintSet, noLint bool) {
	if noBuild || (buildSet && buildCmd == "") {
		cfg.BuildCmd = ""
	} else if buildSet {
		cfg.BuildCmd = buildCmd
	}
	if noLint || (lintSet && lintCmd == "") {
		cfg.LintCmd = ""
	} else if lintSet {
		cfg.LintCmd = lintCmd
	}
}

func boolPtr(v bool) *bool {
	return &v
}
