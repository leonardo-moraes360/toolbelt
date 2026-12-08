package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/git"
)

// ViolationVerifyConfigChanged flags a change to the verify: section of the
// repo config. Verify reads its commands from the base ref (R0), so an edit
// here is the change trying to rewrite the gate that judges it.
const ViolationVerifyConfigChanged ViolationType = "verify_config_changed"

// ViolationVerifyConfigUnreadable is a warning: the base file is malformed,
// so verify_config_changed cannot be evaluated (verify itself aborts on it).
const ViolationVerifyConfigUnreadable ViolationType = "verify_config_unreadable"

const repoConfigPath = ".toolbelt/config.yaml"

// checkVerifyConfig compares the verify: section at base and head by reading
// both blobs directly, so it holds even when the caller supplies its own
// name-status diff. A malformed head file is a finding (fail-closed: an
// unparsable section cannot be shown unchanged); a malformed base file is a
// warning finding, so guard and verify -c runs keep working. A symlink at
// either ref is compared by its target text: any change is a finding.
func (c *Checker) checkVerifyConfig(base, head string) ([]Violation, error) {
	if v, handled, err := c.checkVerifyConfigSymlink(base, head); handled || err != nil {
		return v, err
	}
	baseSec, baseOK, err := c.verifySection(base)
	if err != nil {
		var pe *verifyParseError
		if !errors.As(err, &pe) {
			return nil, err
		}
		return []Violation{{
			Type: ViolationVerifyConfigUnreadable, File: repoConfigPath, Severity: SeverityWarning,
			Message: "verify config unreadable at base (malformed YAML); verify_config_changed not evaluated",
			Context: "verify",
		}}, nil
	}
	headSec, headOK, err := c.verifySection(head)
	if err != nil {
		var pe *verifyParseError
		if !errors.As(err, &pe) {
			return nil, err
		}
		return []Violation{{
			Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
			Message: "verify config unreadable at head (malformed YAML): verify",
			Context: "verify",
		}}, nil
	}
	if !baseOK && !headOK {
		return nil, nil
	}
	keys := changedVerifyKeys(baseSec, headSec, baseOK, headOK)
	if len(keys) == 0 {
		return nil, nil
	}
	list := strings.Join(keys, ", ")
	return []Violation{{
		Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
		Message: "verify config changed: " + list,
		Context: list,
	}}, nil
}

// checkVerifyConfigSymlink handles a symlinked config at base or head; handled
// is false when neither ref has one.
func (c *Checker) checkVerifyConfigSymlink(base, head string) (v []Violation, handled bool, err error) {
	baseTarget, baseLink, err := c.symlinkTarget(base)
	if err != nil {
		return nil, false, err
	}
	headTarget, headLink, err := c.symlinkTarget(head)
	if err != nil {
		return nil, false, err
	}
	if !baseLink && !headLink {
		return nil, false, nil
	}
	if baseLink && headLink && baseTarget == headTarget {
		return nil, true, nil
	}
	return []Violation{{
		Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
		Message: "verify config symlink changed (cannot parse): verify",
		Context: "verify",
	}}, true, nil
}

// symlinkTarget returns the link target text when the config is a symlink
// at ref.
func (c *Checker) symlinkTarget(ref string) (target string, ok bool, err error) {
	mode, err := git.TreeMode(c.repoDir, ref, repoConfigPath)
	if err != nil {
		return "", false, fmt.Errorf("reading %s mode at %s: %w", repoConfigPath, ref, err)
	}
	if mode != git.ModeSymlink {
		return "", false, nil
	}
	target, err = c.gitShow(ref, repoConfigPath)
	if err != nil {
		return "", false, fmt.Errorf("reading %s from %s: %w", repoConfigPath, ref, err)
	}
	return target, true, nil
}

type verifyParseError struct{ err error }

func (e *verifyParseError) Error() string { return e.err.Error() }

func (e *verifyParseError) Unwrap() error { return e.err }

// checkVerifyConfigWorktree compares the verify: section at the committed base
// ref against the working-tree file on disk. The base ref remains the sole
// trust anchor; any working-tree edit, symlink change, removal, or malformed
// YAML in .toolbelt/config.yaml is reported as verify_config_changed.
func (c *Checker) checkVerifyConfigWorktree(repoRoot, base string) ([]Violation, error) {
	if v, handled, err := c.checkVerifyConfigWorktreeSymlink(repoRoot, base); handled || err != nil {
		return v, err
	}
	baseSec, baseOK, err := c.verifySection(base)
	if err != nil {
		var pe *verifyParseError
		if !errors.As(err, &pe) {
			return nil, err
		}
		return []Violation{{
			Type: ViolationVerifyConfigUnreadable, File: repoConfigPath, Severity: SeverityWarning,
			Message: "verify config unreadable at base (malformed YAML); verify_config_changed not evaluated",
			Context: "verify",
		}}, nil
	}
	wtSec, wtOK, err := worktreeVerifySection(repoRoot)
	if err != nil {
		var pe *verifyParseError
		if !errors.As(err, &pe) {
			return nil, err
		}
		return []Violation{{
			Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
			Message: "verify config unreadable in worktree (malformed YAML): verify",
			Context: "verify",
		}}, nil
	}
	if !baseOK && !wtOK {
		return nil, nil
	}
	keys := changedVerifyKeys(baseSec, wtSec, baseOK, wtOK)
	if len(keys) == 0 {
		return nil, nil
	}
	list := strings.Join(keys, ", ")
	return []Violation{{
		Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
		Message: "verify config changed: " + list,
		Context: list,
	}}, nil
}

func (c *Checker) checkVerifyConfigWorktreeSymlink(repoRoot, base string) (v []Violation, handled bool, err error) {
	baseTarget, baseLink, err := c.symlinkTarget(base)
	if err != nil {
		return nil, false, err
	}
	wtTarget, wtLink, err := worktreeSymlinkTarget(repoRoot)
	if err != nil {
		return nil, false, err
	}
	if !baseLink && !wtLink {
		return nil, false, nil
	}
	if baseLink && wtLink && baseTarget == wtTarget {
		return nil, true, nil
	}
	return []Violation{{
		Type: ViolationVerifyConfigChanged, File: repoConfigPath, Severity: SeverityError,
		Message: "verify config symlink changed (cannot parse): verify",
		Context: "verify",
	}}, true, nil
}

func worktreeSymlinkTarget(repoRoot string) (target string, ok bool, err error) {
	abs := filepath.Join(repoRoot, filepath.FromSlash(repoConfigPath))
	info, err := os.Lstat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("reading %s mode in worktree: %w", repoConfigPath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	target, err = os.Readlink(abs)
	if err != nil {
		return "", false, fmt.Errorf("reading %s symlink in worktree: %w", repoConfigPath, err)
	}
	return target, true, nil
}

func worktreeVerifySection(repoRoot string) (sec map[string]any, ok bool, err error) {
	abs := filepath.Join(repoRoot, filepath.FromSlash(repoConfigPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, &verifyParseError{err: err}
	}
	return parseVerifySection(data)
}

func parseVerifySection(data []byte) (sec map[string]any, ok bool, err error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, false, &verifyParseError{err: err}
	}
	v, present := raw["verify"]
	if !present || v == nil {
		return nil, false, nil
	}
	m, isMap := v.(map[string]any)
	if !isMap {
		// A scalar or list where a mapping belongs is still a section; keep it
		// under a sentinel key so any change to it is reported.
		return map[string]any{"": v}, true, nil
	}
	return m, true, nil
}

// verifySection returns the verify: mapping at ref; ok is false when the file
// or the section is absent. A null section counts as absent.
func (c *Checker) verifySection(ref string) (sec map[string]any, ok bool, err error) {
	data, err := c.gitShow(ref, repoConfigPath)
	if err != nil {
		if isMissingGitObject(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("reading %s from %s: %w", repoConfigPath, ref, err)
	}
	return parseVerifySection([]byte(data))
}

// changedVerifyKeys lists dotted top-level keys under verify: whose values
// differ. Adding or removing a whole section reports its keys, or "verify"
// when the section is empty.
func changedVerifyKeys(base, head map[string]any, baseOK, headOK bool) []string {
	seen := map[string]struct{}{}
	for k := range base {
		seen[k] = struct{}{}
	}
	for k := range head {
		seen[k] = struct{}{}
	}
	var keys []string
	for k := range seen {
		bv, bok := base[k]
		hv, hok := head[k]
		if bok == hok && reflect.DeepEqual(bv, hv) {
			continue
		}
		if k == "" {
			keys = append(keys, "verify")
			continue
		}
		keys = append(keys, "verify."+k)
	}
	sort.Strings(keys)
	if len(keys) == 0 && baseOK != headOK {
		keys = []string{"verify"}
	}
	return keys
}
