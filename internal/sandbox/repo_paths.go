package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RepoPathsOptions configures the additional paths granted to a sandboxed
// command running inside a repository (MCP tb_run, tb_verify_run, tb_stack).
type RepoPathsOptions struct {
	// Read and Write are extra absolute (or ~/) paths from trusted global config.
	// Every listed path must exist; missing or relative paths fail loudly.
	Read  []string
	Write []string
	// Env is the child environment used to resolve PATH, GOROOT, GOENV and
	// toolchain caches (GOCACHE, GOMODCACHE, npm, pip, uv, cargo).
	Env []string
}

// RepoAllowedPaths builds the Landlock allowlist for a command confined to
// root: human-configured Read/Write paths (failing loudly if invalid or
// missing), writable toolchain caches that exist, and read-only PATH entries,
// GOROOT and GOENV directory. Anything under root is skipped because root is
// already writable as WorkDir.
func RepoAllowedPaths(root string, opts RepoPathsOptions) ([]PathAccess, error) {
	resolvedRoot, err := RealPath(root)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	ps := &repoPathSet{root: resolvedRoot, seen: map[string]bool{resolvedRoot: true}}
	// Human-listed paths first: a typo must fail loudly, not be skipped.
	if err := ps.addConfigured(opts.Read, opts.Write, home); err != nil {
		return nil, err
	}
	for _, p := range repoCachePaths(opts.Env, home) {
		ps.add(p, false)
	}
	for _, p := range repoToolchainReadPaths(opts.Env, home) {
		ps.add(p, true)
	}
	return ps.out, nil
}

// SetTempEnv returns a copy of env with any existing TMPDIR/TMP/TEMP removed
// and replaced with tmp.
func SetTempEnv(env []string, tmp string) []string {
	out := make([]string, 0, len(env)+3)
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if k == "TMPDIR" || k == "TMP" || k == "TEMP" {
			continue
		}
		out = append(out, e)
	}
	return append(out, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp)
}

// RealPath returns the absolute, symlink-resolved path for p.
func RealPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// repoPathSet collects sandbox paths, skipping duplicates, missing paths and
// anything under root (already writable).
type repoPathSet struct {
	root string
	seen map[string]bool
	out  []PathAccess
}

func (ps *repoPathSet) add(p string, readOnly bool) {
	p, err := RealPath(p)
	if err != nil || ps.seen[p] || isSubpath(p, ps.root) {
		return
	}
	ps.seen[p] = true
	ps.out = append(ps.out, PathAccess{Path: p, ReadOnly: readOnly})
}

func (ps *repoPathSet) addConfigured(readPaths, writePaths []string, home string) error {
	for _, list := range []struct {
		paths    []string
		readOnly bool
	}{{writePaths, false}, {readPaths, true}} {
		for _, p := range list.paths {
			abs, err := expandHomePath(p, home)
			if err != nil {
				return err
			}
			if _, err := os.Stat(abs); err != nil {
				return fmt.Errorf("sandbox path %s: %w", p, err)
			}
			ps.add(abs, list.readOnly)
		}
	}
	return nil
}

// repoCachePaths are the toolchain caches, granted writable: a cache holds no
// credentials, and builds need it (go, npm, pip, uv, cargo).
func repoCachePaths(env []string, home string) []string {
	cacheDir, _ := os.UserCacheDir()
	gopath := envValueOr(env, "GOPATH", filepath.Join(home, "go"))
	var out []string
	for _, p := range []string{
		envValueOr(env, "GOCACHE", filepath.Join(cacheDir, "go-build")),
		envValueOr(env, "GOMODCACHE", filepath.Join(gopath, "pkg", "mod")),
		filepath.Join(gopath, "pkg", "sumdb"), // checksum DB cache (toolchain switches verify here)
		envValueOr(env, "npm_config_cache", envValueOr(env, "NPM_CONFIG_CACHE", filepath.Join(home, ".npm"))),
		envValueOr(env, "PIP_CACHE_DIR", filepath.Join(cacheDir, "pip")),
		envValueOr(env, "UV_CACHE_DIR", filepath.Join(cacheDir, "uv")),
		filepath.Join(envValueOr(env, "CARGO_HOME", filepath.Join(home, ".cargo")), "registry"),
	} {
		if filepath.IsAbs(p) { // no home/cache dir: the default is relative, skip it
			out = append(out, p)
		}
	}
	return out
}

// repoToolchainReadPaths are the PATH entries, GOROOT and the GOENV dir, granted
// read-only. A PATH entry that is /, $HOME or an ancestor of $HOME would open
// the whole home: skipped.
func repoToolchainReadPaths(env []string, home string) []string {
	var out []string
	pathVar := envValueOr(env, "PATH", "")
	for _, d := range filepath.SplitList(pathVar) {
		if !filepath.IsAbs(d) || d == "/" || (home != "" && (d == home || isSubpath(home, d))) {
			continue
		}
		out = append(out, d)
	}
	if goroot := detectGoRoot(env, pathVar); goroot != "" {
		out = append(out, goroot)
	}
	// go env settings (GOPROXY, GOPRIVATE...): Landlock rules are per
	// directory, so grant the dir holding the GOENV file.
	if cfgDir, err := os.UserConfigDir(); err == nil {
		out = append(out, filepath.Dir(envValueOr(env, "GOENV", filepath.Join(cfgDir, "go", "env"))))
	}
	return out
}

// detectGoRoot finds GOROOT: from the environment, or as the parent of the bin
// dir holding the go binary found on PATH.
func detectGoRoot(env []string, pathVar string) string {
	if r := envValueOr(env, "GOROOT", ""); r != "" {
		return r
	}
	for _, d := range filepath.SplitList(pathVar) {
		bin := filepath.Join(d, "go")
		if st, err := os.Stat(bin); err != nil || st.IsDir() {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(bin); err == nil {
			bin = resolved
		}
		if binDir := filepath.Dir(bin); filepath.Base(binDir) == "bin" {
			return filepath.Dir(binDir)
		}
		return ""
	}
	return ""
}

// envValueOr returns key from the child env (last value wins, as in exec.Cmd),
// then from this process, then def.
func envValueOr(env []string, key, def string) string {
	v := ""
	for _, e := range env {
		if k, val, ok := strings.Cut(e, "="); ok && k == key {
			v = val
		}
	}
	if v == "" {
		v = os.Getenv(key)
	}
	if v == "" {
		return def
	}
	return v
}

func expandHomePath(p, home string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home == "" {
			return "", fmt.Errorf("sandbox path %s: no home directory", p)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("sandbox path %s must be absolute (or start with ~/)", p)
	}
	return filepath.Clean(p), nil
}
