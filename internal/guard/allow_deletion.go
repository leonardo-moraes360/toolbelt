package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/git"
)

// ViolationGuardConfigChanged flags an attempt to add or loosen
// guard.allow_test_deletion rules in the diff or working tree being checked.
const ViolationGuardConfigChanged ViolationType = "guard_config_changed"

const (
	guardConfigPath     = ".toolbelt/guard.yaml"
	allowDeletionSource = "base"
	allowDeletionUser   = "user"
)

// AllowedDeletion records a test deletion or rename permitted by a trusted
// guard.allow_test_deletion rule (from the committed base ref or user config).
type AllowedDeletion struct {
	File    string `json:"file"`
	Pattern string `json:"pattern"`
	Reason  string `json:"reason"`
	Source  string `json:"source"`
}

type allowDeletionRule struct {
	pattern string
	reason  string
	source  string
}

type rawAllowRule struct {
	Pattern string `yaml:"pattern"`
	Reason  string `yaml:"reason"`
}

func (c *Checker) loadTrustedAllowDeletions(baseRef string, trustedCfg *config.Config) ([]allowDeletionRule, error) {
	var rules []allowDeletionRule
	baseRules, err := c.loadBaseAllowDeletions(baseRef)
	if err != nil {
		return nil, err
	}
	rules = append(rules, baseRules...)

	guardRules, err := c.loadBaseGuardYAMLAllowDeletions(baseRef)
	if err != nil {
		return nil, err
	}
	rules = append(rules, guardRules...)

	userRules := loadUserAllowDeletions(trustedCfg)
	rules = append(rules, userRules...)
	return rules, nil
}

func (c *Checker) loadBaseAllowDeletions(baseRef string) ([]allowDeletionRule, error) {
	_, isLink, err := c.symlinkTarget(baseRef)
	if err != nil {
		return nil, err
	}
	if isLink {
		return nil, nil
	}
	raw, ok, err := c.readGuardAllowDeletionAtRef(baseRef)
	if err != nil {
		var pe *verifyParseError
		var ge *guardSectionError
		if errors.As(err, &pe) || errors.As(err, &ge) {
			// Malformed base config stays fail-closed (0 rules trusted from base).
			return nil, nil
		}
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return filterValidAllowRules(raw, allowDeletionSource), nil
}

func (c *Checker) loadBaseGuardYAMLAllowDeletions(baseRef string) ([]allowDeletionRule, error) {
	mode, err := git.TreeMode(c.repoDir, baseRef, guardConfigPath)
	if err != nil || mode == git.ModeSymlink {
		return nil, nil
	}
	data, err := c.gitShow(baseRef, guardConfigPath)
	if err != nil {
		return nil, nil
	}
	var doc struct {
		AllowTestDeletion []rawAllowRule `yaml:"allow_test_deletion"`
	}
	if yaml.Unmarshal([]byte(data), &doc) != nil {
		return nil, nil
	}
	return filterValidAllowRules(doc.AllowTestDeletion, allowDeletionSource), nil
}

func loadUserAllowDeletions(trustedCfg *config.Config) []allowDeletionRule {
	if trustedCfg == nil {
		loaded, err := config.LoadTrusted()
		if err != nil || loaded == nil {
			return nil
		}
		trustedCfg = loaded
	}
	raw := make([]rawAllowRule, 0, len(trustedCfg.Guard.AllowTestDeletion))
	for _, r := range trustedCfg.Guard.AllowTestDeletion {
		raw = append(raw, rawAllowRule{Pattern: r.Pattern, Reason: r.Reason})
	}
	return filterValidAllowRules(raw, allowDeletionUser)
}

func filterValidAllowRules(raw []rawAllowRule, source string) []allowDeletionRule {
	var out []allowDeletionRule
	for _, r := range raw {
		pat := filepath.ToSlash(strings.TrimSpace(r.Pattern))
		reason := strings.TrimSpace(r.Reason)
		if reason == "" || !validAllowDeletionPattern(pat) {
			continue
		}
		out = append(out, allowDeletionRule{pattern: pat, reason: reason, source: source})
	}
	return out
}

// validAllowDeletionPattern rejects blanket wildcards, absolute paths,
// parent/dot traversal segments, and tests/hidden paths. A valid rule must be
// anchored by a concrete literal filename at root or a literal leading
// directory segment before any glob wildcard.
func validAllowDeletionPattern(pat string) bool {
	if pat == "" || !validProtectedPattern(pat) || isHiddenTestPath(pat) {
		return false
	}
	if strings.HasPrefix(pat, "/") || filepath.IsAbs(pat) || hasDrivePrefix(pat) {
		return false
	}
	trimmed := strings.TrimSuffix(pat, "/")
	if trimmed == "" {
		return false
	}
	segs := strings.Split(trimmed, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return !hasGlobMeta(segs[0])
}

func hasGlobMeta(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

func hasDrivePrefix(s string) bool {
	return len(s) >= 2 && s[1] == ':'
}

func (c *Checker) matchAllowTestDeletion(path string) (allowDeletionRule, bool) {
	if isHiddenTestPath(path) {
		return allowDeletionRule{}, false
	}
	for _, rule := range c.allowDeletions {
		if matchProtectedPattern(rule.pattern, path) {
			return rule, true
		}
	}
	return allowDeletionRule{}, false
}

// isHiddenTestPath returns true for any path inside tests/hidden/ (defense in
// depth: tests/hidden/** can never be exempted by allow_test_deletion).
func isHiddenTestPath(path string) bool {
	p := filepath.ToSlash(strings.ToLower(strings.TrimSpace(path)))
	p = strings.TrimPrefix(p, "./")
	return p == "tests/hidden" ||
		strings.HasPrefix(p, "tests/hidden/") ||
		strings.Contains(p, "/tests/hidden/") ||
		strings.HasSuffix(p, "/tests/hidden")
}

func (c *Checker) checkAllowDeletionConfig(base, head string) ([]Violation, error) {
	baseRules, _, err := c.readGuardAllowDeletionAtRef(base)
	if err != nil {
		// Unreadable base YAML: fail-closed (no base rules trusted).
		baseRules = nil
	}
	headRules, headHasField, headErr := c.readGuardAllowDeletionAtRef(head)
	return evalAllowDeletionConfigDiff(baseRules, headRules, headHasField, headErr, "diff")
}

func (c *Checker) checkAllowDeletionConfigWorktree(repoRoot, base string) ([]Violation, error) {
	baseRules, _, err := c.readGuardAllowDeletionAtRef(base)
	if err != nil {
		baseRules = nil
	}
	wtRules, wtHasField, wtErr := readGuardAllowDeletionWorktree(repoRoot)
	return evalAllowDeletionConfigDiff(baseRules, wtRules, wtHasField, wtErr, "worktree")
}

func evalAllowDeletionConfigDiff(baseRules, targetRules []rawAllowRule, targetHasField bool, targetErr error, where string) ([]Violation, error) {
	if targetErr != nil {
		var ge *guardSectionError
		if errors.As(targetErr, &ge) {
			return []Violation{{
				Type:     ViolationGuardConfigChanged,
				File:     repoConfigPath,
				Severity: SeverityError,
				Message:  fmt.Sprintf("guard.allow_test_deletion invalid in %s (ignored; rules must be committed in base ref or user config)", where),
				Context:  "guard.allow_test_deletion",
			}}, nil
		}
		var pe *verifyParseError
		if errors.As(targetErr, &pe) {
			// Generic YAML syntax errors are already reported by checkVerifyConfig.
			return nil, nil
		}
		return nil, targetErr
	}
	if !targetHasField {
		return nil, nil
	}
	if hasAddedOrLoosenedAllowRule(baseRules, targetRules) {
		return []Violation{{
			Type:     ViolationGuardConfigChanged,
			File:     repoConfigPath,
			Severity: SeverityError,
			Message:  fmt.Sprintf("guard.allow_test_deletion added or modified in %s (ignored; rules must be committed in base ref or user config)", where),
			Context:  "guard.allow_test_deletion",
		}}, nil
	}
	return nil, nil
}

func hasAddedOrLoosenedAllowRule(baseRules, targetRules []rawAllowRule) bool {
	allowed := make(map[string]struct{}, len(baseRules))
	for _, r := range baseRules {
		key := canonicalAllowRuleKey(r)
		allowed[key] = struct{}{}
	}
	for _, r := range targetRules {
		if _, ok := allowed[canonicalAllowRuleKey(r)]; !ok {
			return true
		}
	}
	return false
}

func canonicalAllowRuleKey(r rawAllowRule) string {
	return filepath.ToSlash(strings.TrimSpace(r.Pattern)) + "\x00" + strings.TrimSpace(r.Reason)
}

type guardSectionError struct{ err error }

func (e *guardSectionError) Error() string { return e.err.Error() }

func (e *guardSectionError) Unwrap() error { return e.err }

func (c *Checker) readGuardAllowDeletionAtRef(ref string) (rules []rawAllowRule, hasField bool, err error) {
	_, isLink, linkErr := c.symlinkTarget(ref)
	if linkErr != nil {
		return nil, false, linkErr
	}
	if isLink {
		return nil, false, nil
	}
	data, err := c.gitShow(ref, repoConfigPath)
	if err != nil {
		if isMissingGitObject(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return parseGuardAllowDeletion([]byte(data))
}

func readGuardAllowDeletionWorktree(repoRoot string) (rules []rawAllowRule, hasField bool, err error) {
	_, isLink, linkErr := worktreeSymlinkTarget(repoRoot)
	if linkErr != nil {
		return nil, false, linkErr
	}
	if isLink {
		return nil, false, nil
	}
	abs := filepath.Join(repoRoot, filepath.FromSlash(repoConfigPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return parseGuardAllowDeletion(data)
}

func parseGuardAllowDeletion(data []byte) (rules []rawAllowRule, hasField bool, err error) {
	var raw map[string]yaml.Node
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, false, &verifyParseError{err: err}
	}
	guardNode, ok := raw["guard"]
	if !ok || guardNode.Kind == 0 || guardNode.Tag == "!!null" {
		return nil, false, nil
	}
	if guardNode.Kind != yaml.MappingNode {
		return nil, true, &guardSectionError{err: fmt.Errorf("guard section must be a mapping")}
	}
	allowNode := findMappingValue(&guardNode, "allow_test_deletion")
	if allowNode == nil || allowNode.Tag == "!!null" {
		return nil, false, nil
	}
	if allowNode.Kind != yaml.SequenceNode {
		return nil, true, &guardSectionError{err: fmt.Errorf("guard.allow_test_deletion must be a list")}
	}
	if err := allowNode.Decode(&rules); err != nil {
		return nil, true, &guardSectionError{err: err}
	}
	return rules, true, nil
}

func findMappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
