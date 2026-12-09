package registry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

// runShellScript runs the tb_run command as `sh -c` in dir. $1 is the
// directory and $2 the command, so neither is ever spliced into shell text.
const runShellScript = `cd -- "$1" || exit 1; exec sh -c "$2"`

// runInSandbox runs an MCP tb_run command under Landlock (M8ven review,
// finding 8). The child can write only to the repository root, its own temp
// dir and the toolchain caches; it can read the system dirs, PATH, GOROOT and
// whatever the human lists in the global config's sandbox.read/write. $HOME, /tmp and the
// rest of the filesystem stay closed. Without Landlock it fails closed unless
// config sets sandbox.allow_unsandboxed.
func runInSandbox(ctx context.Context, command, cwdArg string, timeout time.Duration, envOpts execenv.Options) (map[string]any, error) {
	// Sandbox knobs come only from config the child cannot write: the
	// repository (and its .toolbelt/config.yaml) is writable inside the sandbox.
	cfg, err := config.LoadTrusted()
	if err != nil {
		return nil, err
	}

	root, dir, err := runDirs(cwdArg)
	if err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "tb-run-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	env := sandbox.SetTempEnv(execenv.Environ(envOpts), tmp)

	paths, err := sandbox.RepoAllowedPaths(root, sandbox.RepoPathsOptions{
		Read:  cfg.Sandbox.Read,
		Write: cfg.Sandbox.Write,
		Env:   env,
	})
	if err != nil {
		return nil, err
	}
	paths = append(paths, sandbox.PathAccess{Path: tmp})

	sb, err := sandbox.New(sandbox.Config{
		WorkDir:          root,
		AllowedPaths:     paths,
		Timeout:          timeout,
		AllowUnsandboxed: cfg.Sandbox.AllowUnsandboxed,
		Env:              env,
		ProcessGroup:     true,
	})
	if err != nil {
		return nil, fmt.Errorf("tb_run refused: %w (over MCP, opt out with sandbox.allow_unsandboxed: true in the global toolbelt config)", err)
	}
	res, err := sb.Run(ctx, "sh", "-c", runShellScript, "tb-run", dir, command)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"exit_code": res.ExitCode,
		"output":    res.Output,
		"timeout":   res.TimedOut,
		"sandboxed": res.Sandboxed,
	}, nil
}

// runDirs returns the sandbox root (the repository holding .toolbelt, or the
// server's working directory) and the directory to run in, which must be the
// root or below it.
func runDirs(cwdArg string) (root, dir string, err error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	root, err = sandbox.RealPath(ticket.FindRoot(wd))
	if err != nil {
		return "", "", err
	}
	if cwdArg == "" {
		cwdArg = wd
	} else if !filepath.IsAbs(cwdArg) {
		cwdArg = filepath.Join(wd, cwdArg)
	}
	dir, err = sandbox.RealPath(cwdArg)
	if err != nil {
		return "", "", fmt.Errorf("cwd: %w", err)
	}
	if dir != root && !within(dir, root) {
		return "", "", fmt.Errorf("cwd %s is outside the repository %s: tb_run only runs inside it", dir, root)
	}
	return root, dir, nil
}

// within reports whether path is strictly below base.
func within(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
