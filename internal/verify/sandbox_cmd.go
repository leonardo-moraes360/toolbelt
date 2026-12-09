package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
	"github.com/leonardo-moraes360/toolbelt/internal/git"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

// verifyShellScript runs a verify command as `sh -c` in dir. $1 is the
// directory and $2 the command, so neither is ever spliced into shell text.
const verifyShellScript = `cd -- "$1" || exit 1; exec sh -c "$2"`

// landlockTrampolineErrPrefix matches internal/sandbox/landlock_linux.go init()
// output so a Landlock application failure is reported as a sandbox error
// instead of being mistaken for a missing command (exit 127).
const landlockTrampolineErrPrefix = "tb sandbox: failed to apply Landlock:"

// SandboxOptions configures fail-closed Landlock isolation for verify child
// commands (used by MCP tb_verify_run and tb_stack, M8ven finding 8).
type SandboxOptions struct {
	Read             []string
	Write            []string
	AllowUnsandboxed bool
	// ToolName prefixes fail-closed refusal errors (e.g. "tb_verify_run", "tb_stack").
	ToolName string
}

// SandboxError marks a fail-closed sandbox refusal or configuration failure.
type SandboxError struct {
	Err error
}

func (e *SandboxError) Error() string { return e.Err.Error() }
func (e *SandboxError) Unwrap() error { return e.Err }

// IsSandboxError reports whether err is a fail-closed sandbox refusal.
func IsSandboxError(err error) bool {
	var e *SandboxError
	return errors.As(err, &e)
}

func sandboxRefusalErr(opts *SandboxOptions, err error) error {
	tool := "tb_verify_run"
	if opts != nil && opts.ToolName != "" {
		tool = opts.ToolName
	}
	return &SandboxError{
		Err: fmt.Errorf("%s refused: %w (over MCP, opt out with sandbox.allow_unsandboxed: true in the global toolbelt config)", tool, err),
	}
}

// ValidateSandbox checks that the sandbox configuration (extra paths and
// Landlock availability, unless AllowUnsandboxed) is valid before any verify
// commands run. Fails closed when Landlock is unavailable.
func ValidateSandbox(repoDir string, opts *SandboxOptions) error {
	if opts == nil {
		return nil
	}
	root, _, err := sandboxRootAndDir(repoDir)
	if err != nil {
		return &SandboxError{Err: err}
	}
	if _, err := sandbox.RepoAllowedPaths(root, sandbox.RepoPathsOptions{
		Read:  opts.Read,
		Write: opts.Write,
	}); err != nil {
		return &SandboxError{Err: err}
	}
	if _, err := sandbox.New(sandbox.Config{
		WorkDir:          root,
		AllowUnsandboxed: opts.AllowUnsandboxed,
	}); err != nil {
		return sandboxRefusalErr(opts, err)
	}
	return nil
}

func runConfiguredCmdInSandbox(ctx context.Context, cfg *Config, command, configKey string, extraWrite ...string) (ok bool, output string, err error) {
	root, dir, err := sandboxRootAndDir(cfg.RepoDir)
	if err != nil {
		return false, "", &SandboxError{Err: err}
	}

	tmp, err := os.MkdirTemp("", "tb-verify-tmp-")
	if err != nil {
		return false, "", &SandboxError{Err: err}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	resolvedTmp, err := sandbox.RealPath(tmp)
	if err != nil {
		return false, "", &SandboxError{Err: err}
	}

	env := withNoColor(execenv.Environ(execenv.Options{Allow: cfg.EnvAllow, Pass: cfg.EnvPass}))
	env = sandbox.SetTempEnv(env, resolvedTmp)

	paths, err := buildVerifySandboxPaths(root, dir, resolvedTmp, cfg.Sandbox, env, extraWrite)
	if err != nil {
		return false, "", &SandboxError{Err: err}
	}

	sb, err := sandbox.New(sandbox.Config{
		WorkDir:          root,
		AllowedPaths:     paths,
		Timeout:          cfg.Timeout,
		AllowUnsandboxed: cfg.Sandbox.AllowUnsandboxed,
		Env:              env,
		ProcessGroup:     true,
	})
	if err != nil {
		return false, "", sandboxRefusalErr(cfg.Sandbox, err)
	}

	res, runErr := sb.Run(ctx, "sh", "-c", verifyShellScript, "tb-verify", dir, command)
	return classifySandboxRun(ctx, cfg, command, configKey, res, runErr)
}

func buildVerifySandboxPaths(root, dir, resolvedTmp string, sbCfg *SandboxOptions, env, extraWrite []string) ([]sandbox.PathAccess, error) {
	paths, err := sandbox.RepoAllowedPaths(root, sandbox.RepoPathsOptions{
		Read:  sbCfg.Read,
		Write: sbCfg.Write,
		Env:   env,
	})
	if err != nil {
		return nil, err
	}
	paths = append(paths, sandbox.PathAccess{Path: resolvedTmp})
	for _, w := range extraWrite {
		if w == "" {
			continue
		}
		rw, rerr := sandbox.RealPath(w)
		if rerr != nil {
			return nil, rerr
		}
		if rw != root && !isBelow(rw, root) {
			paths = append(paths, sandbox.PathAccess{Path: rw})
		}
	}
	return append(paths, worktreeGitReadPaths(root, dir)...), nil
}

func classifySandboxRun(ctx context.Context, cfg *Config, command, configKey string, res *sandbox.Result, runErr error) (ok bool, output string, err error) {
	if runErr != nil {
		if errors.Is(runErr, sandbox.ErrCommand) {
			return false, "", &MissingCommandError{Command: command, ConfigKey: configKey}
		}
		return false, "", &SandboxError{Err: runErr}
	}
	output = res.Output
	if res.TimedOut && ctx.Err() == nil {
		return false, timeoutMarker + fmt.Sprintf("%s timed out after %s", configKey, cfg.Timeout) + "\n" + output, nil
	}
	if res.ExitCode == 0 && !res.TimedOut && !res.Canceled {
		return true, output, nil
	}
	if strings.Contains(output, landlockTrampolineErrPrefix) {
		return false, output, &SandboxError{Err: fmt.Errorf("sandbox failed: %s", strings.TrimSpace(output))}
	}
	if res.ExitCode == 126 || res.ExitCode == 127 {
		return false, output, &MissingCommandError{Command: command, ConfigKey: configKey}
	}
	log.Debug("test failed", "output", output, "exit_code", res.ExitCode)
	return false, output, nil
}

// sandboxRootAndDir resolves the writable worktree root and the command working
// directory (root or a subdirectory of root). Never permits "/" as root.
func sandboxRootAndDir(repoDir string) (root, dir string, err error) {
	dir, err = sandbox.RealPath(repoDir)
	if err != nil {
		return "", "", fmt.Errorf("workdir: %w", err)
	}
	root = dir
	if top, topErr := sandbox.RealPath(repoToplevel(dir)); topErr == nil {
		if dir == top || isBelow(dir, top) {
			root = top
		}
	}
	if root == string(filepath.Separator) {
		return "", "", fmt.Errorf("refusing to open filesystem root %s as sandbox workdir", root)
	}
	return root, dir, nil
}

// worktreeGitReadPaths grants read-only access to the git common/meta directory
// when dir is a linked or detached git worktree whose .git points outside root
// (needed for `go build`/`go test` VCS stamping and git-using tests).
func worktreeGitReadPaths(root, dir string) []sandbox.PathAccess {
	var out []sandbox.PathAccess
	var granted []string
	for _, flag := range []string{"--git-common-dir", "--git-dir"} {
		raw, err := git.Output(dir, "rev-parse", flag)
		if err != nil {
			continue
		}
		p := strings.TrimSpace(string(raw))
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		resolved, err := sandbox.RealPath(p)
		if err != nil || resolved == string(filepath.Separator) || resolved == root || isBelow(resolved, root) {
			continue
		}
		alreadyCovered := false
		for _, g := range granted {
			if resolved == g || isBelow(resolved, g) {
				alreadyCovered = true
				break
			}
		}
		if alreadyCovered {
			continue
		}
		granted = append(granted, resolved)
		out = append(out, sandbox.PathAccess{Path: resolved, ReadOnly: true})
	}
	return out
}

// isBelow reports whether path is strictly below base.
func isBelow(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
