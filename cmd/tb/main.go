package main

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	_ "github.com/leonardo-moraes360/toolbelt/internal/registry"
	"github.com/leonardo-moraes360/toolbelt/internal/vault"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
)

var (
	cfgFile    string
	jsonOutput bool
	verbose    bool
	envAllow   []string
	envPass    []string
)

func main() {
	applyTiers(rootCmd)
	rejectUnknownSubcommands(rootCmd)
	if err := rootCmd.Execute(); err != nil {
		code := exitCodeFor(err)
		reportError(err, code, os.Args[1:])
		os.Exit(code)
	}
}

var rootCmd = &cobra.Command{
	Use:   "tb",
	Short: "Toolbelt - Toolkit for AI coding agents",
	Long: `Toolbelt (tb) is a toolkit for improving AI coding agents.

Includes a secure sandbox, adversarial verification, persistent memory,
dependency graph, multi-agent routing and benchmark.

Example:
  tb init                    Initializes local configuration
  tb bench run               Runs baseline benchmark
  tb version                 Shows version
  tb --version               Shows version (global flag)`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		markRunStarted()
		cmd.SilenceUsage = true

		log.Init(jsonOutput)

		config.SetFile(cfgFile)

		if cmd.Name() != "init" && cmd.Name() != "doctor" && cmd.Name() != "version" && cmd.Name() != "help" && !isEgmCommand(cmd) {
			_, err := config.Load()
			if err != nil {
				log.Debug("config not loaded", "error", err)
			}
		}

		return nil
	},
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", "", "configuration file")
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "JSON output")
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().StringArrayVar(&envAllow, "env", nil, "allows an environment variable in the child (repeatable; does not bypass secret blocking)")
	rootCmd.PersistentFlags().StringArrayVar(&envPass, "pass-env", nil, "explicit opt-in to pass a secret (*TOKEN*/SECRET/KEY/PASSWORD) to the child")

	rootCmd.Version = version.Get().String()
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	rootCmd.InitDefaultVersionFlag()

	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(doctorCmd)
	rootCmd.AddCommand(benchCmd)

	rootCmd.AddCommand(sandboxCmd)
	rootCmd.AddCommand(workspaceCmd)
	rootCmd.AddCommand(guardCmd)
	rootCmd.AddCommand(verifyCmd)
	rootCmd.AddCommand(memCmd)
	rootCmd.AddCommand(graphCmd)
	rootCmd.AddCommand(reviewCmd)
	rootCmd.AddCommand(driftCmd)
	rootCmd.AddCommand(stackCmd)
	rootCmd.AddCommand(ticketCmd)
	rootCmd.AddCommand(boardCmd)
	rootCmd.AddCommand(routerCmd)
	rootCmd.AddCommand(watchdogCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(toolsCmd)
}

func rejectUnknownSubcommands(cmd *cobra.Command) {
	for _, c := range cmd.Commands() {
		if c.HasSubCommands() {
			c.SilenceUsage = true
			if !c.Runnable() && c.Args == nil {
				c.Args = cobra.NoArgs
				c.RunE = parentHelpRunE
			}
		}
		rejectUnknownSubcommands(c)
	}
}

func parentHelpRunE(cmd *cobra.Command, args []string) error {
	return cmd.Help()
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Shows the toolbelt version",
	Run: func(cmd *cobra.Command, args []string) {
		info := version.Get()
		if jsonOutput {
			if err := emitJSON(envelope.Version, info); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(exitFail)
			}
		} else {
			fmt.Println(info.String())
		}
	},
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initializes local toolbelt configuration",
	Long: `Creates the .toolbelt/ directory and a config.yaml file in the current directory.

Detects the repository toolchain (go.mod, package.json + lockfiles
pnpm/npm/yarn/bun, pyproject/uv, Cargo.toml, Makefile) and fills in
verify.test_cmd; when there are clear markers it also fills verify.build_cmd,
verify.typecheck_cmd and verify.lint_cmd (build/lint scripts, golangci, ruff,
cargo build/clippy, make targets; typecheck: a Node typecheck script or
tsconfig.json with a local tsc, mypy/pyright configured and on PATH). Without a test marker, test_cmd stays
empty with a warning — it never assumes go test without go.mod.

If AGENTS.md or CLAUDE.md exist at the repository root, init reads these
files, records their paths in .toolbelt/agent_docs.yaml and extracts short
run hints (ignores long code fences; never overwrites). The
verify.test_cmd binary is checked on PATH with a fallback (e.g. uv → pytest).
Use --write-agents to seed a minimal AGENTS.md that cites the detected
toolchain (verify.test_cmd and, if present, build_cmd/lint_cmd) when the
file does not exist yet.

Named checks (verify.checks) are suggested, never added silently: govulncheck
for Go (when on PATH) and clippy for Rust (when cargo clippy -V works). Use
--write-checks to write them into a new config.yaml.

Use --register-mcp to create or update .mcp.json at the repository root with
the toolbelt stdio MCP server (preserving existing keys and other servers,
without enabling TB_GRAPH=on by default).

Use --import-agents to parse explicit imperative rules from AGENTS.md,
CLAUDE.md and AI_POLICY.md (secret-redacted and deduplicated) and import them
into .toolbelt/invariants.yaml (idempotent; cannot be combined with --global).

Use --claude-hook to generate .claude/hooks/ensure-tb.sh (0755, verifying
SHA-256 checksums with go install fallback) and merge the SessionStart hook
into .claude/settings.json (preserving existing hooks; cannot be combined with
--global).

Example:
  tb init                  Creates a basic configuration
  tb init --write-agents   Also seeds AGENTS.md if missing
  tb init --write-checks   Also writes the suggested verify.checks
  tb init --register-mcp   Also registers toolbelt in .mcp.json
  tb init --import-agents  Also imports explicit rules into invariants.yaml
  tb init --claude-hook    Also installs the Claude Code SessionStart hook
  tb init --global         Creates global configuration in ~/.config/toolbelt`,
	RunE: runInitCmd,
}

type initFlags struct {
	global       bool
	writeAgents  bool
	writeChecks  bool
	registerMCP  bool
	importAgents bool
	claudeHook   bool
}

type initRepoExtras struct {
	docs          *config.AgentDocsResult
	excludePath   string
	vaultInit     initVault
	mcpRes        *config.MCPRegisterResult
	importRes     *mem.ImportAgentsResult
	claudeHookRes *config.ClaudeHookResult
}

func runInitCmd(cmd *cobra.Command, _ []string) error {
	fl := readInitFlags(cmd)
	if err := validateInitFlags(fl); err != nil {
		return err
	}
	dir, repoRoot, err := resolveInitDirs(fl.global)
	if err != nil {
		return err
	}
	initRes, err := config.InitWithOptions(dir, config.InitOptions{WriteChecks: fl.writeChecks})
	if err != nil {
		return fmt.Errorf("initializing config: %w", err)
	}
	extras, err := runInitRepoExtras(fl, repoRoot, dir)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitInitJSON(dir, initRes, extras)
	}
	logInitSummary(dir, repoRoot, fl.writeAgents, initRes, extras)
	return nil
}

func readInitFlags(cmd *cobra.Command) initFlags {
	f := cmd.Flags()
	fl := initFlags{}
	fl.global, _ = f.GetBool("global")
	fl.writeAgents, _ = f.GetBool("write-agents")
	fl.writeChecks, _ = f.GetBool("write-checks")
	fl.registerMCP, _ = f.GetBool("register-mcp")
	fl.importAgents, _ = f.GetBool("import-agents")
	fl.claudeHook, _ = f.GetBool("claude-hook")
	return fl
}

func validateInitFlags(fl initFlags) error {
	if fl.global && fl.registerMCP {
		return fmt.Errorf("--register-mcp cannot be used with --global (writes %s at the repository root)", config.MCPConfigFile)
	}
	if err := validateInitImportAgents(fl.global, fl.importAgents); err != nil {
		return err
	}
	return validateInitClaudeHook(fl.global, fl.claudeHook)
}

func resolveInitDirs(global bool) (dir, repoRoot string, err error) {
	if global {
		homeDir, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", "", fmt.Errorf("getting home directory: %w", homeErr)
		}
		return filepath.Join(homeDir, ".config", "toolbelt"), "", nil
	}
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		return "", "", fmt.Errorf("getting current directory: %w", cwdErr)
	}
	return filepath.Join(cwd, config.DefaultConfigDir), cwd, nil
}

func runInitRepoExtras(fl initFlags, repoRoot, dir string) (*initRepoExtras, error) {
	extras := &initRepoExtras{}
	if fl.global || repoRoot == "" {
		return extras, nil
	}
	var err error
	if extras.vaultInit, err = ensureInitVault(repoRoot, dir); err != nil {
		return nil, err
	}
	if extras.excludePath, err = config.EnsureLocalGitExclude(repoRoot, extras.vaultInit.exclude...); err != nil {
		return nil, fmt.Errorf("updating .git/info/exclude: %w", err)
	}
	extras.vaultInit.gitignored = vaultGitignored(repoRoot, extras.vaultInit.path)
	if extras.docs, err = config.HandleAgentDocs(repoRoot, dir, fl.writeAgents); err != nil {
		return nil, fmt.Errorf("processing AGENTS.md/CLAUDE.md: %w", err)
	}
	if fl.registerMCP {
		if extras.mcpRes, err = config.RegisterMCP(repoRoot); err != nil {
			return nil, fmt.Errorf("registering MCP in %s: %w", config.MCPConfigFile, err)
		}
	}
	if fl.importAgents {
		if extras.importRes, err = runInitImportAgents(repoRoot, dir); err != nil {
			return nil, err
		}
	}
	if fl.claudeHook {
		if extras.claudeHookRes, err = runInitClaudeHook(repoRoot); err != nil {
			return nil, err
		}
	}
	return extras, nil
}

func emitInitJSON(dir string, initRes config.InitResult, extras *initRepoExtras) error {
	payload := buildInitJSON(dir, initRes.Test, extras.docs)
	if suggested := unwrittenChecks(initRes); len(suggested) > 0 {
		payload["suggested_checks"] = suggested
	}
	if extras.vaultInit.gitignored {
		payload["vault_gitignored"] = extras.vaultInit.path
	}
	if extras.mcpRes != nil {
		payload["mcp"] = extras.mcpRes
	}
	if extras.importRes != nil {
		payload["imported_rules"] = extras.importRes
	}
	if extras.claudeHookRes != nil {
		payload["claude_hook"] = extras.claudeHookRes
	}
	return emitJSONIndent(envelope.Init, payload)
}

func logInitSummary(dir, repoRoot string, writeAgents bool, initRes config.InitResult, extras *initRepoExtras) {
	detected := initRes.Test
	log.Info("configuration initialized", "path", dir)
	if detected.Cmd != "" {
		log.Info("toolchain detected", "test_cmd", detected.Cmd)
	}
	if detected.Warning != "" {
		log.Warn(detected.Warning)
	}
	logInitChecks(initRes)

	if extras.excludePath != "" {
		log.Info("local state ignored via .git/info/exclude",
			"path", extras.excludePath,
			"patterns", strings.Join(append(append([]string{}, config.LocalCacheExcludePatterns...), extras.vaultInit.exclude...), ","))
	}
	if extras.vaultInit.gitignored {
		log.Warn("vault_gitignored: an ignore rule (.gitignore, info/exclude or a global excludes file) ignores the vault, so notes are not versioned; remove it to share them",
			"vault", extras.vaultInit.path)
	}
	if extras.mcpRes != nil {
		log.Info("MCP server config processed", "path", extras.mcpRes.Path, "server", extras.mcpRes.Server, "status", extras.mcpRes.Status)
	}
	logInitImportAgents(extras.importRes)
	logInitClaudeHook(extras.claudeHookRes)
	logInitAgentDocs(repoRoot, writeAgents, extras.docs)
}

func logInitAgentDocs(repoRoot string, writeAgents bool, docs *config.AgentDocsResult) {
	if docs == nil {
		return
	}
	if docs.Seeded {
		log.Info("AGENTS.md seeded", "path", filepath.Join(repoRoot, config.AgentsMDName))
	}
	if len(docs.Sources) > 0 {
		log.Info("agent documentation found",
			"sources", strings.Join(docs.Sources, ","),
			"record", docs.Record)
		if len(docs.Hints) > 0 {
			log.Info("run hints in AGENTS.md/CLAUDE.md",
				"hints", strings.Join(docs.Hints, " | "))
		}
		return
	}
	if writeAgents {
		log.Info("no AGENTS.md/CLAUDE.md after seed")
		return
	}
	log.Info("no AGENTS.md/CLAUDE.md at the root; use --write-agents to seed")
}

func buildInitJSON(dir string, detected config.DetectedCmd, docs *config.AgentDocsResult) map[string]any {
	payload := map[string]any{
		"path": dir,
	}
	if fileCfg, err := config.LoadFile(filepath.Join(dir, config.DefaultConfigFile)); err == nil {
		addInitVerifyJSON(payload, &fileCfg.Verify)
	} else if detected.Cmd != "" {
		payload["test_cmd"] = detected.Cmd
	}
	if detected.Warning != "" {
		payload["warning"] = detected.Warning
	}
	if docs != nil {
		sources := docs.Sources
		if sources == nil {
			sources = []string{}
		}
		agents := map[string]any{
			"seeded":  docs.Seeded,
			"sources": sources,
		}
		if len(docs.Hints) > 0 {
			agents["hints"] = docs.Hints
		}
		if docs.Record != "" {
			agents["record"] = docs.Record
		}
		payload["agents"] = agents
	}
	return payload
}

func init() {
	initCmd.Flags().Bool("global", false, "initializes global configuration")
	initCmd.Flags().Bool("write-agents", false, "seeds a minimal AGENTS.md if missing (never overwrites)")
	initCmd.Flags().Bool("write-checks", false, "writes the suggested verify.checks (govulncheck, clippy) into a new config.yaml")
	initCmd.Flags().Bool("register-mcp", false, "creates or updates .mcp.json at the repository root to register toolbelt MCP")
}

// addInitVerifyJSON copies the verify commands init wrote; empty ones are omitted
// except test_cmd, which is always present.
func addInitVerifyJSON(payload map[string]any, v *config.VerifyConfig) {
	payload["test_cmd"] = v.TestCmd
	for key, val := range map[string]string{
		"build_cmd":       v.BuildCmd,
		"typecheck_cmd":   v.TypecheckCmd,
		"lint_cmd":        v.LintCmd,
		"hidden_test_cmd": v.HiddenTestCmd,
	} {
		if val != "" {
			payload[key] = val
		}
	}
	if len(v.Checks) > 0 {
		payload["checks"] = initChecksJSON(v.Checks)
	}
}

// unwrittenChecks are the detected checks init only suggests: all of them
// without --write-checks, or when config.yaml already existed.
func unwrittenChecks(res config.InitResult) []map[string]string {
	if res.ChecksWritten {
		return nil
	}
	return initChecksJSON(res.SuggestedChecks)
}

func initChecksJSON(checks []config.VerifyCheck) []map[string]string {
	if len(checks) == 0 {
		return nil
	}
	out := make([]map[string]string, 0, len(checks))
	for _, c := range checks {
		out = append(out, map[string]string{"name": c.Name, "cmd": c.Cmd})
	}
	return out
}

func logInitChecks(res config.InitResult) {
	for _, c := range res.SuggestedChecks {
		switch {
		case res.ChecksWritten:
			log.Info("check written", "name", c.Name, "cmd", c.Cmd)
		case res.Created:
			log.Info("suggested check (use --write-checks to add it)", "name", c.Name, "cmd", c.Cmd)
		default:
			log.Info("suggested check (config.yaml exists; add it under verify.checks)", "name", c.Name, "cmd", c.Cmd)
		}
	}
}

// initVault is what tb init does for the vault (docs/specs/vault.md, R2).
type initVault struct {
	path       string
	exclude    []string
	gitignored bool
}

// ensureInitVault reads vault.path from the repository config tb init just
// wrote or found, creates a non-default vault directory, and returns the
// .obsidian/ exclude for it. An invalid vault.path is reported and skipped.
func ensureInitVault(repoRoot, dir string) (initVault, error) {
	cfg, err := config.LoadFile(filepath.Join(dir, config.DefaultConfigFile))
	if err != nil {
		log.Warn("vault config ignored: config unreadable", "error", err)
		return initVault{}, nil
	}
	v := cfg.Vault
	if err := v.Validate(); err != nil {
		log.Warn("vault config ignored", "error", err)
		return initVault{}, nil
	}
	// One component at a time, refusing symlinks: a cloned repository
	// cannot make tb init create the vault outside it.
	if err := vault.EnsureDir(repoRoot, v.Path); err != nil {
		return initVault{}, fmt.Errorf("creating vault %s: %w", v.Path, err)
	}
	return initVault{path: filepath.ToSlash(filepath.Clean(v.Path)), exclude: []string{config.VaultExcludePattern(v.Path)}}, nil
}

// vaultGitignored reports whether git ignores a note in the vault: after
// tb init's exclude no longer lists the vault, that is a .gitignore (or
// global excludes) rule. Without git, it reports false.
func vaultGitignored(repoRoot, vaultPath string) bool {
	if vaultPath == "" {
		return false
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	probe := path.Join(vaultPath, "tb-probe-note.md")
	cmd := exec.Command(gitBin, "-C", repoRoot, "check-ignore", "-q", "--no-index", "--", probe) //nolint:gosec // fixed git subcommand, probe path from validated config
	return cmd.Run() == nil
}
