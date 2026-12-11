package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
	"github.com/leonardo-moraes360/toolbelt/internal/git"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
)

// Status classifies an individual check and the overall doctor report.
type Status string

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
)

const maxMCPBytes = 4 << 20

// Options configures a local diagnostic run. All fields have sensible defaults.
type Options struct {
	WorkDir        string
	ConfigFile     string   // optional -c/--config override
	EnvAllow       []string // extra CLI --env keys
	EnvPass        []string // extra CLI --pass-env keys
	Environ        []string // defaults to os.Environ()
	LookPath       func(string) (string, error)
	CheckLL        func() (bool, int, error) // defaults to sandbox.CheckLandlockSupport
	CurrentVersion string                    // defaults to version.Get().Short()
}

// Check is one diagnostic check in a doctor report.
type Check struct {
	Name    string         `json:"name"`
	Status  Status         `json:"status"`
	Summary string         `json:"summary"`
	Hint    string         `json:"hint,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

// Report is the structured output of tb doctor.
type Report struct {
	OK       bool    `json:"ok"`
	Status   Status  `json:"status"`
	WorkDir  string  `json:"work_dir"`
	RepoRoot string  `json:"repo_root,omitempty"`
	Checks   []Check `json:"checks"`
}

// Run executes all local doctor checks without making any network calls and
// without ever recording environment variable values.
func Run(opts *Options) *Report {
	o := normalizeOptions(opts)
	rep := &Report{WorkDir: o.WorkDir}

	gitCheck, repoRoot := checkGit(o.WorkDir)
	rep.RepoRoot = repoRoot
	rep.Checks = append(rep.Checks, gitCheck)

	baseDir := repoRoot
	if baseDir == "" {
		baseDir = o.WorkDir
	}

	cfgCheck, cfg := checkConfig(baseDir, o.ConfigFile)
	rep.Checks = append(rep.Checks,
		cfgCheck,
		checkVersion(cfg, o.CurrentVersion),
		checkVerifyToolchain(baseDir, cfg, o.LookPath),
		checkVerifyEnv(cfg, &o),
		checkInvariants(baseDir),
		checkSandbox(o.CheckLL),
		checkMCP(baseDir, o.LookPath),
	)

	rep.OK, rep.Status = summarize(rep.Checks)
	return rep
}

func normalizeOptions(opts *Options) Options {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.WorkDir == "" {
		o.WorkDir, _ = os.Getwd()
	}
	if o.Environ == nil {
		o.Environ = os.Environ()
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.CheckLL == nil {
		o.CheckLL = sandbox.CheckLandlockSupport
	}
	if o.CurrentVersion == "" {
		o.CurrentVersion = version.Get().Short()
	}
	return o
}

func summarize(checks []Check) (ok bool, status Status) {
	status = StatusOK
	for i := range checks {
		switch checks[i].Status {
		case StatusFail:
			return false, StatusFail
		case StatusWarn:
			status = StatusWarn
		}
	}
	return true, status
}

func checkGit(workDir string) (check Check, root string) {
	out, err := git.Output(workDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Check{
			Name:    "git",
			Status:  StatusFail,
			Summary: "not inside a git repository",
			Hint:    "run `git init` or run `tb doctor` inside a git repository",
		}, ""
	}
	root = strings.TrimSpace(string(out))

	branchOut, headErr := git.Output(root, "rev-parse", "--abbrev-ref", "HEAD")
	if headErr != nil {
		return Check{
			Name:    "git",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("%s (no commits yet)", root),
			Hint:    "create an initial commit before running `tb verify` or `tb guard`",
			Details: map[string]any{"repo_root": root, "has_commits": false},
		}, root
	}
	branch := strings.TrimSpace(string(branchOut))

	dirty := false
	if statusOut, err := git.Output(root, "status", "--porcelain"); err == nil {
		dirty = strings.TrimSpace(string(statusOut)) != ""
	}
	state := "clean"
	if dirty {
		state = "dirty"
	}
	return Check{
		Name:    "git",
		Status:  StatusOK,
		Summary: fmt.Sprintf("%s (branch %s, %s)", root, branch, state),
		Details: map[string]any{
			"repo_root":   root,
			"branch":      branch,
			"dirty":       dirty,
			"has_commits": true,
		},
	}, root
}

func checkConfig(baseDir, explicitFile string) (Check, *config.Config) {
	cfgPath := explicitFile
	explicit := cfgPath != ""
	if !explicit {
		cfgPath = filepath.Join(baseDir, config.LocalConfigPath())
	}

	info, err := os.Lstat(cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		if explicit {
			return Check{
				Name:    "config",
				Status:  StatusFail,
				Summary: fmt.Sprintf("config file not found: %s", cfgPath),
				Hint:    "check the path passed to -c/--config",
				Details: map[string]any{"path": cfgPath, "exists": false},
			}, config.DefaultConfig()
		}
		return Check{
			Name:    "config",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("%s not found (using defaults)", config.LocalConfigPath()),
			Hint:    "run `tb init` to create .toolbelt/config.yaml",
			Details: map[string]any{"path": cfgPath, "exists": false},
		}, config.DefaultConfig()
	}
	if err != nil {
		return Check{
			Name:    "config",
			Status:  StatusFail,
			Summary: fmt.Sprintf("cannot inspect %s: %v", cfgPath, err),
			Details: map[string]any{"path": cfgPath},
		}, config.DefaultConfig()
	}

	isSymlink := info.Mode()&fs.ModeSymlink != 0
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return Check{
			Name:    "config",
			Status:  StatusFail,
			Summary: fmt.Sprintf("cannot read %s: %v", cfgPath, err),
			Details: map[string]any{"path": cfgPath},
		}, config.DefaultConfig()
	}

	cfg := config.DefaultConfig()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return Check{
			Name:    "config",
			Status:  StatusFail,
			Summary: fmt.Sprintf("invalid YAML in %s: %v", cfgPath, err),
			Hint:    "fix YAML syntax errors in the config file",
			Details: map[string]any{"path": cfgPath, "exists": true},
		}, config.DefaultConfig()
	}

	if err := validateConfigSections(cfg); err != nil {
		return Check{
			Name:    "config",
			Status:  StatusFail,
			Summary: fmt.Sprintf("invalid config in %s: %v", cfgPath, err),
			Hint:    "fix the invalid setting in .toolbelt/config.yaml",
			Details: map[string]any{"path": cfgPath, "exists": true},
		}, cfg
	}

	unknown := config.UnknownKeys(data)
	missingBench := missingBenchDirs(baseDir, data, &cfg.Bench)
	return buildConfigCheck(cfgPath, isSymlink, unknown, missingBench), cfg
}

func validateConfigSections(cfg *config.Config) error {
	if err := cfg.ValidateMinVersion(); err != nil {
		return err
	}
	return validateVerifySection(&cfg.Verify)
}

func validateVerifySection(vc *config.VerifyConfig) error {
	if err := verify.ValidateChecks(vc.Checks); err != nil {
		return err
	}
	if err := verify.ValidateRequireEnv(vc.RequireEnv); err != nil {
		return err
	}
	return verify.ValidateCoveragePattern(vc.CoveragePattern)
}

func buildConfigCheck(cfgPath string, isSymlink bool, unknown, missingBench []string) Check {
	details := map[string]any{"path": cfgPath, "exists": true}
	var warnings []string
	var hints []string

	if isSymlink {
		warnings = append(warnings, "config file is a symlink (tb verify does not follow symlinked repo config)")
		hints = append(hints, "replace the symlink with a regular .toolbelt/config.yaml file")
		details["symlink"] = true
	}
	if len(unknown) > 0 {
		warnings = append(warnings, fmt.Sprintf("unknown keys: %s", strings.Join(unknown, ", ")))
		hints = append(hints, "remove unknown keys from .toolbelt/config.yaml (see docs/cli.md#configuration)")
		details["unknown_keys"] = unknown
	}
	if len(missingBench) > 0 {
		warnings = append(warnings, fmt.Sprintf("missing bench directories: %s", strings.Join(missingBench, ", ")))
		hints = append(hints, "create the bench directories or remove the unused bench: section")
		details["missing_bench_dirs"] = missingBench
	}

	if len(warnings) > 0 {
		return Check{
			Name:    "config",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("%s loaded with warnings: %s", cfgPath, strings.Join(warnings, "; ")),
			Hint:    strings.Join(hints, "; "),
			Details: details,
		}
	}
	return Check{
		Name:    "config",
		Status:  StatusOK,
		Summary: fmt.Sprintf("%s valid", cfgPath),
		Details: details,
	}
}

// missingBenchDirs checks dogfood #68: when bench: is explicitly configured in
// config.yaml, warn if bench.tasks_dir or bench.fixtures_dir points at a
// directory that does not exist.
func missingBenchDirs(baseDir string, data []byte, bc *config.BenchConfig) []string {
	var raw map[string]any
	if yaml.Unmarshal(data, &raw) != nil {
		return nil
	}
	benchMap, ok := raw["bench"].(map[string]any)
	if !ok || len(benchMap) == 0 {
		return nil
	}
	var missing []string
	for _, item := range []struct {
		key string
		val string
	}{
		{"tasks_dir", bc.TasksDir},
		{"fixtures_dir", bc.FixturesDir},
	} {
		if _, set := benchMap[item.key]; !set || strings.TrimSpace(item.val) == "" {
			continue
		}
		p := item.val
		if !filepath.IsAbs(p) {
			p = filepath.Join(baseDir, p)
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			missing = append(missing, fmt.Sprintf("bench.%s=%s", item.key, item.val))
		}
	}
	return missing
}

type verifyCmdSpec struct {
	key string
	cmd string
}

func configuredVerifySpecs(vc *config.VerifyConfig) []verifyCmdSpec {
	specs := []verifyCmdSpec{
		{key: "verify.test_cmd", cmd: vc.TestCmd},
		{key: "verify.build_cmd", cmd: vc.BuildCmd},
		{key: "verify.typecheck_cmd", cmd: vc.TypecheckCmd},
		{key: "verify.lint_cmd", cmd: vc.LintCmd},
		{key: "verify.hidden_test_cmd", cmd: vc.HiddenTestCmd},
	}
	for _, c := range vc.Checks {
		specs = append(specs, verifyCmdSpec{key: "verify.checks." + c.Name, cmd: c.Cmd})
	}
	return specs
}

func checkVerifyToolchain(baseDir string, cfg *config.Config, lookPath func(string) (string, error)) Check {
	if strings.TrimSpace(cfg.Verify.TestCmd) == "" {
		return Check{
			Name:    "verify_toolchain",
			Status:  StatusWarn,
			Summary: "verify.test_cmd is empty",
			Hint:    "set verify.test_cmd in .toolbelt/config.yaml or run `tb init`",
		}
	}

	var foundBins []string
	var missing []string
	seenFound := map[string]bool{}
	checked := []map[string]any{}

	for _, spec := range configuredVerifySpecs(&cfg.Verify) {
		if strings.TrimSpace(spec.cmd) == "" {
			continue
		}
		for _, bin := range extractCommandBinaries(spec.cmd) {
			path, ok := resolveBinary(bin, baseDir, lookPath)
			entry := map[string]any{"key": spec.key, "binary": bin, "found": ok}
			if path != "" {
				entry["path"] = path
			}
			checked = append(checked, entry)
			if !ok {
				missing = append(missing, fmt.Sprintf("%s (%s)", bin, spec.key))
				continue
			}
			if !seenFound[bin] {
				seenFound[bin] = true
				foundBins = append(foundBins, bin)
			}
		}
	}

	sort.Strings(foundBins)
	details := map[string]any{"binaries": checked}
	if len(missing) > 0 {
		details["missing"] = missing
		return Check{
			Name:    "verify_toolchain",
			Status:  StatusFail,
			Summary: fmt.Sprintf("missing verify binaries: %s", strings.Join(missing, ", ")),
			Hint:    "install the missing tools on PATH or update verify.* in .toolbelt/config.yaml",
			Details: details,
		}
	}
	summary := "all configured verify binaries found"
	if len(foundBins) > 0 {
		summary += fmt.Sprintf(" (%s)", strings.Join(foundBins, ", "))
	}
	return Check{
		Name:    "verify_toolchain",
		Status:  StatusOK,
		Summary: summary,
		Details: details,
	}
}

func checkVerifyEnv(cfg *config.Config, o *Options) Check {
	if len(cfg.Verify.RequireEnv) == 0 {
		return Check{
			Name:    "verify_env",
			Status:  StatusOK,
			Summary: "no verify.require_env variables configured",
		}
	}
	allow := append(append([]string(nil), cfg.Env.Allow...), o.EnvAllow...)
	pass := append(append([]string(nil), cfg.Env.Pass...), o.EnvPass...)
	rep := verify.CheckRequireEnv(cfg.Verify.RequireEnv, o.Environ, execenv.Options{Allow: allow, Pass: pass})

	details := map[string]any{}
	if len(rep.Present) > 0 {
		details["present"] = rep.Present
	}
	if len(rep.Missing) > 0 {
		details["missing"] = rep.Missing
	}
	if len(rep.Filtered) > 0 {
		details["filtered"] = rep.Filtered
	}
	if len(rep.BlockedSecret) > 0 {
		details["blocked_secret"] = rep.BlockedSecret
	}
	if len(rep.InvalidPath) > 0 {
		details["invalid_path"] = rep.InvalidPath
	}
	if len(rep.InvalidExec) > 0 {
		details["invalid_exec"] = rep.InvalidExec
	}
	if len(rep.Hints) > 0 {
		details["hints"] = rep.Hints
	}

	if !rep.OK() {
		hint := "export missing variables, verify path/exec targets, and ensure non-secrets are in env.allow (or secrets in env.pass)"
		if custom := rep.FormatHints(); custom != "" {
			hint = custom
		}
		return Check{
			Name:    "verify_env",
			Status:  StatusFail,
			Summary: rep.FormatError(),
			Hint:    hint,
			Details: details,
		}
	}
	return Check{
		Name:    "verify_env",
		Status:  StatusOK,
		Summary: fmt.Sprintf("all %d required env var(s) set and allowed: %s", len(rep.Present), strings.Join(rep.Present, ", ")),
		Details: details,
	}
}

func checkInvariants(baseDir string) Check {
	tbDir := mem.LocateRepoToolbeltDir(baseDir)
	store := mem.NewStore(tbDir)
	invPath := store.Path()

	if _, err := os.Stat(invPath); errors.Is(err, fs.ErrNotExist) {
		return Check{
			Name:    "invariants",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("%s not found", invPath),
			Hint:    "run `tb mem init` to create default anti-cheat invariants",
			Details: map[string]any{"path": invPath, "exists": false},
		}
	}

	list, err := store.List("", false)
	if err != nil {
		return Check{
			Name:    "invariants",
			Status:  StatusFail,
			Summary: fmt.Sprintf("invariants unreadable: %v", err),
			Hint:    "fix .toolbelt/invariants.yaml or run `tb mem check`",
			Details: map[string]any{"path": invPath, "exists": true},
		}
	}
	ids := make([]string, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	rep, err := store.Check("", ids, false)
	if err != nil || rep == nil || !rep.CompactSafe {
		summary := "invariants integrity check failed"
		if err != nil {
			summary = fmt.Sprintf("invariants integrity check failed: %v", err)
		}
		return Check{
			Name:    "invariants",
			Status:  StatusFail,
			Summary: summary,
			Hint:    "inspect .toolbelt/invariants.yaml with `tb mem check`",
			Details: map[string]any{"path": invPath, "exists": true},
		}
	}
	return Check{
		Name:    "invariants",
		Status:  StatusOK,
		Summary: fmt.Sprintf("%d active invariants intact (retention %.2f)", rep.Count, rep.Retention),
		Details: map[string]any{
			"path":      rep.Path,
			"count":     rep.Count,
			"sha256":    rep.SHA256,
			"retention": rep.Retention,
		},
	}
}

func checkSandbox(checkLL func() (bool, int, error)) Check {
	ok, ver, err := checkLL()
	details := map[string]any{
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
		"landlock": ok,
		"abi":      ver,
	}
	if ok {
		return Check{
			Name:    "sandbox",
			Status:  StatusOK,
			Summary: fmt.Sprintf("Landlock available (ABI v%d)", ver),
			Details: details,
		}
	}
	reason := "unavailable"
	if err != nil {
		reason = err.Error()
		details["error"] = reason
	}
	return Check{
		Name:    "sandbox",
		Status:  StatusWarn,
		Summary: fmt.Sprintf("Landlock unavailable (%s)", reason),
		Hint:    "sandboxed commands fail closed without Landlock; pass --allow-unsandboxed only when explicitly acceptable",
		Details: details,
	}
}

func checkMCP(baseDir string, lookPath func(string) (string, error)) Check {
	mcpPath := filepath.Join(baseDir, config.MCPConfigFile)
	info, err := os.Lstat(mcpPath)
	if errors.Is(err, fs.ErrNotExist) {
		return Check{
			Name:    "mcp",
			Status:  StatusWarn,
			Summary: ".mcp.json not found (optional)",
			Hint:    "run `tb init --register-mcp` to register the toolbelt stdio MCP server",
			Details: map[string]any{"path": mcpPath, "exists": false, "registered": false},
		}
	}
	if err != nil || info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxMCPBytes {
		return Check{
			Name:    "mcp",
			Status:  StatusFail,
			Summary: fmt.Sprintf("%s is unreadable, symlinked, or invalid", mcpPath),
			Hint:    "ensure .mcp.json is a regular readable JSON file",
			Details: map[string]any{"path": mcpPath},
		}
	}

	raw, err := os.ReadFile(mcpPath)
	if err != nil {
		return Check{
			Name:    "mcp",
			Status:  StatusFail,
			Summary: fmt.Sprintf("cannot read %s: %v", mcpPath, err),
			Details: map[string]any{"path": mcpPath},
		}
	}

	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Check{
			Name:    "mcp",
			Status:  StatusFail,
			Summary: fmt.Sprintf("invalid JSON in %s", mcpPath),
			Hint:    "fix JSON syntax in .mcp.json",
			Details: map[string]any{"path": mcpPath, "exists": true, "valid_json": false},
		}
	}

	serverName, cmdPath, others := findToolbeltMCPServer(doc.MCPServers)
	details := map[string]any{
		"path":          mcpPath,
		"exists":        true,
		"registered":    serverName != "",
		"other_servers": others,
	}
	if serverName == "" {
		return Check{
			Name:    "mcp",
			Status:  StatusWarn,
			Summary: ".mcp.json exists, but no `tb mcp` server is registered",
			Hint:    "run `tb init --register-mcp` to add toolbelt to .mcp.json",
			Details: details,
		}
	}
	details["server"] = serverName
	details["command"] = cmdPath
	if _, ok := resolveBinary(cmdPath, baseDir, lookPath); !ok {
		return Check{
			Name:    "mcp",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("%s registered in .mcp.json, but %q was not found on PATH", serverName, cmdPath),
			Hint:    "ensure `tb` is installed on PATH so MCP clients can launch it",
			Details: details,
		}
	}
	return Check{
		Name:    "mcp",
		Status:  StatusOK,
		Summary: fmt.Sprintf("%s registered in .mcp.json (%s mcp)", serverName, cmdPath),
		Details: details,
	}
}

func findToolbeltMCPServer(servers map[string]json.RawMessage) (serverName, cmd string, others int) {
	keys := make([]string, 0, len(servers))
	for k := range servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var entry struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}
		if json.Unmarshal(servers[k], &entry) == nil && isTBMCP(&entry.Command, entry.Args) {
			if serverName == "" {
				serverName, cmd = k, entry.Command
				continue
			}
		}
		others++
	}
	return serverName, cmd, others
}

func isTBMCP(cmd *string, args []string) bool {
	if len(args) == 0 || args[0] != "mcp" {
		return false
	}
	return *cmd == "tb" || (filepath.IsAbs(*cmd) && filepath.Base(*cmd) == "tb")
}
