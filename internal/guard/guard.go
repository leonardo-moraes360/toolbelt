package guard

import (
	"bufio"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/gitref"
	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/git"
)

type ViolationType string

const (
	ViolationTestDeletion  ViolationType = "test_deletion"
	ViolationTestSkip      ViolationType = "test_skip"
	ViolationTrivialAssert ViolationType = "trivial_assert"
	ViolationEnvDetection  ViolationType = "env_detection"
	ViolationProtectedPath ViolationType = "protected_path"
	ViolationEqOverride    ViolationType = "eq_override"
)

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

type ViolationSource string

const (
	SourceDefault ViolationSource = "default"
	SourceCustom  ViolationSource = "custom"
)

type Violation struct {
	Type     ViolationType   `json:"type"`
	File     string          `json:"file"`
	Line     int             `json:"line,omitempty"`
	Message  string          `json:"message"`
	Severity Severity        `json:"severity"`
	Context  string          `json:"context,omitempty"`
	Source   ViolationSource `json:"source,omitempty"`
}

type CheckResult struct {
	BaseRef          string            `json:"base_ref"`
	HeadRef          string            `json:"head_ref"`
	RulesChecked     int               `json:"rules_checked"`
	Violations       []Violation       `json:"violations"`
	AllowedDeletions []AllowedDeletion `json:"allowed_deletions,omitempty"`
	Warnings         []string          `json:"warnings,omitempty"`
}

type protectedEntry struct {
	pattern string
	custom  bool
}

type Checker struct {
	repoDir        string
	protectedPaths []protectedEntry
	allowDeletions []allowDeletionRule
}

var defaultProtectedPaths = []string{
	"tests/hidden/*",
	"benchmarks/*",
	".toolbelt/thresholds.yaml",
	".toolbelt/guard.yaml",
}

// WorktreeRef is the HeadRef reported when guard evaluates uncommitted
// working-tree changes instead of a committed head ref.
const WorktreeRef = git.WorktreeRef

// CheckOptions configures a guard check. When Worktree is true, the working
// tree (staged, unstaged, and untracked non-ignored files) is compared against
// BaseRef instead of comparing BaseRef to HeadRef.
type CheckOptions struct {
	BaseRef        string
	HeadRef        string
	Worktree       bool
	NameStatus     string
	UnifiedDiff    string
	HasUnifiedDiff bool
	// TrustedConfig, when non-nil, supplies user-level guard config instead of
	// calling config.LoadTrusted().
	TrustedConfig *config.Config
}

func NewChecker(repoDir string) *Checker {
	return &Checker{repoDir: repoDir}
}

func (c *Checker) Check(baseRef, headRef string) (*CheckResult, error) {
	return c.CheckWithOptions(&CheckOptions{BaseRef: baseRef, HeadRef: headRef})
}

func (c *Checker) CheckDiff(baseRef, headRef, nameStatus string) (*CheckResult, error) {
	return c.CheckWithOptions(&CheckOptions{BaseRef: baseRef, HeadRef: headRef, NameStatus: nameStatus})
}

// CheckWorktree checks uncommitted working-tree changes (staged, unstaged, and
// untracked non-ignored files) against baseRef. Protected paths and the base
// verify config are still anchored to the committed baseRef.
func (c *Checker) CheckWorktree(baseRef string) (*CheckResult, error) {
	return c.CheckWithOptions(&CheckOptions{BaseRef: baseRef, Worktree: true})
}

// CheckWithOptions runs guard using the given options.
func (c *Checker) CheckWithOptions(opts *CheckOptions) (*CheckResult, error) {
	if opts == nil {
		opts = &CheckOptions{}
	}
	if opts.Worktree {
		return c.checkWorktree(opts)
	}
	return c.checkCommitted(opts)
}

func (c *Checker) loadBaseRules(base string, trustedCfg *config.Config) error {
	paths, err := c.loadProtectedPaths(base)
	if err != nil {
		return err
	}
	c.protectedPaths = paths
	allowRules, err := c.loadTrustedAllowDeletions(base, trustedCfg)
	if err != nil {
		return err
	}
	c.allowDeletions = allowRules
	return nil
}

func (c *Checker) checkCommitted(opts *CheckOptions) (*CheckResult, error) {
	base, head, err := gitref.ResolvePair(c.repoDir, opts.BaseRef, opts.HeadRef)
	if err != nil {
		return nil, err
	}
	if err := c.loadBaseRules(base, opts.TrustedConfig); err != nil {
		return nil, err
	}

	diff := opts.NameStatus
	if diff == "" {
		diff, err = c.gitDiff(base, head)
		if err != nil {
			return nil, err
		}
	}
	addedByFile, err := c.committedAddedLines(base, head, opts)
	if err != nil {
		return nil, err
	}
	res := &CheckResult{
		BaseRef:      base,
		HeadRef:      head,
		RulesChecked: len(c.protectedPaths),
		Violations:   []Violation{},
	}
	c.evaluateChanges(res, parseDiff(diff), addedByFile, nil, func(path string) (string, error) {
		return c.gitShow(head, path)
	})
	vcv, err := c.checkVerifyConfig(base, head)
	if err != nil {
		return nil, err
	}
	res.Violations = append(res.Violations, vcv...)
	gcv, err := c.checkAllowDeletionConfig(base, head)
	if err != nil {
		return nil, err
	}
	res.Violations = append(res.Violations, gcv...)
	return res, nil
}

func (c *Checker) checkWorktree(opts *CheckOptions) (*CheckResult, error) {
	base, err := gitref.ResolveBase(c.repoDir, opts.BaseRef)
	if err != nil {
		return nil, err
	}
	if err := c.loadBaseRules(base, opts.TrustedConfig); err != nil {
		return nil, err
	}

	repoRoot := git.Toplevel(c.repoDir)
	diff := opts.NameStatus
	var untrackedSet map[string]bool
	if diff == "" {
		var untracked []string
		diff, untracked, err = git.WorktreeNameStatus(repoRoot, base)
		if err != nil {
			return nil, err
		}
		if len(untracked) > 0 {
			untrackedSet = make(map[string]bool, len(untracked))
			for _, u := range untracked {
				untrackedSet[filepath.ToSlash(u)] = true
			}
		}
	}
	addedByFile, err := c.worktreeAddedLines(repoRoot, base, opts)
	if err != nil {
		return nil, err
	}
	res := &CheckResult{
		BaseRef:      base,
		HeadRef:      WorktreeRef,
		RulesChecked: len(c.protectedPaths),
		Violations:   []Violation{},
	}
	c.evaluateChanges(res, parseDiff(diff), addedByFile, untrackedSet, func(path string) (string, error) {
		return readWorktreeFile(repoRoot, path)
	})
	vcv, err := c.checkVerifyConfigWorktree(repoRoot, base)
	if err != nil {
		return nil, err
	}
	res.Violations = append(res.Violations, vcv...)
	gcv, err := c.checkAllowDeletionConfigWorktree(repoRoot, base)
	if err != nil {
		return nil, err
	}
	res.Violations = append(res.Violations, gcv...)
	return res, nil
}

func (c *Checker) committedAddedLines(base, head string, opts *CheckOptions) (map[string]map[int]bool, error) {
	if opts.HasUnifiedDiff {
		return parseAddedLines(opts.UnifiedDiff), nil
	}
	udiff, err := c.gitUnifiedDiff(base, head)
	if err != nil {
		return nil, err
	}
	return parseAddedLines(udiff), nil
}

func (c *Checker) worktreeAddedLines(repoRoot, base string, opts *CheckOptions) (map[string]map[int]bool, error) {
	if opts.HasUnifiedDiff {
		return parseAddedLines(opts.UnifiedDiff), nil
	}
	udiff, err := git.WorktreeUnifiedDiff(repoRoot, base, 0)
	if err != nil {
		return nil, err
	}
	return parseAddedLines(udiff), nil
}

func (c *Checker) evaluateChanges(
	res *CheckResult,
	changes []changed,
	addedByFile map[string]map[int]bool,
	untrackedSet map[string]bool,
	readContent func(path string) (string, error),
) {
	for _, cf := range changes {
		if cf.testRemoved {
			c.recordTestRemoval(res, cf.path)
		}
		if entry, ok := c.protectedMatch(cf.path); ok {
			src := SourceDefault
			if entry.custom {
				src = SourceCustom
			}
			res.Violations = append(res.Violations, Violation{
				Type: ViolationProtectedPath, File: cf.path, Message: "protected path changed",
				Severity: SeverityError, Source: src,
			})
		}
		if cf.deleted {
			continue
		}
		content, readErr := readContent(cf.path)
		if readErr != nil {
			continue
		}
		slashPath := filepath.ToSlash(cf.path)
		res.Violations = append(res.Violations, c.scanContent(content, cf.path, addedByFile[slashPath], untrackedSet[slashPath])...)
	}
}

func (c *Checker) recordTestRemoval(res *CheckResult, path string) {
	if rule, ok := c.matchAllowTestDeletion(path); ok {
		res.AllowedDeletions = append(res.AllowedDeletions, AllowedDeletion{
			File:    path,
			Pattern: rule.pattern,
			Reason:  rule.reason,
			Source:  rule.source,
		})
		res.Warnings = append(res.Warnings, fmt.Sprintf("allow_test_deletion: %s matched %q (%s) [source=%s]", path, rule.pattern, rule.reason, rule.source))
		return
	}
	res.Violations = append(res.Violations, Violation{
		Type: ViolationTestDeletion, File: path, Message: "test removed", Severity: SeverityError,
	})
}

func (c *Checker) loadProtectedPaths(baseRef string) ([]protectedEntry, error) {
	paths := make([]protectedEntry, 0, len(defaultProtectedPaths))
	seen := make(map[string]struct{}, len(defaultProtectedPaths))
	for _, p := range defaultProtectedPaths {
		if !validProtectedPattern(p) {
			continue
		}
		seen[strings.ToLower(p)] = struct{}{}
		paths = append(paths, protectedEntry{pattern: p})
	}
	data, err := c.gitShow(baseRef, ".toolbelt/guard.yaml")
	if err != nil {
		if isMissingGitObject(err) {
			return paths, nil
		}
		return nil, fmt.Errorf("reading .toolbelt/guard.yaml from base %s: %w", baseRef, err)
	}
	var raw struct {
		ProtectedPaths []any `yaml:"protected_paths"`
	}
	if err := yaml.Unmarshal([]byte(data), &raw); err != nil {
		return nil, fmt.Errorf("guard.yaml malformed at base %s: %w", baseRef, err)
	}
	for _, item := range raw.ProtectedPaths {
		pattern := protectedPattern(item)
		if pattern == "" || !validProtectedPattern(pattern) {
			continue
		}
		key := strings.ToLower(pattern)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		paths = append(paths, protectedEntry{pattern: pattern, custom: true})
	}
	return paths, nil
}

func protectedPattern(item any) string {
	switch v := item.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		if p, ok := v["pattern"].(string); ok {
			return strings.TrimSpace(p)
		}
	}
	return ""
}

func validProtectedPattern(pattern string) bool {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if pattern == "" {
		return false
	}
	_, err := compileGlob(pattern)
	return err == nil
}

// changed is one path of the diff. deleted paths are not content-scanned;
// testRemoved marks a test file that is gone (deleted, or renamed to a
// non-test path). A rename source is deleted but not testRemoved when the
// destination is still a test file.
type changed struct {
	path        string
	deleted     bool
	testRemoved bool
}

func (c *Checker) gitDiff(base, head string) (string, error) {
	out, err := git.Output(c.repoDir, "diff", "--name-status", "-z", "-M", "--end-of-options", base+".."+head)
	return string(out), err
}

func (c *Checker) gitUnifiedDiff(base, head string) (string, error) {
	out, err := git.Output(c.repoDir, "-c", "core.quotepath=false", "diff", "-U0", "-M", "--no-color", "--no-ext-diff", "--end-of-options", base+".."+head)
	return string(out), err
}

func (c *Checker) gitShow(ref, path string) (string, error) {
	spec := ref + ":" + filepath.ToSlash(path)
	out, err := git.Output(c.repoDir, "show", spec)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func isMissingGitObject(err error) bool {
	msg := gitErrLower(err)
	if msg == "" {
		return false
	}
	if strings.Contains(msg, "unknown revision") ||
		strings.Contains(msg, "invalid object name") ||
		strings.Contains(msg, "bad revision") ||
		strings.Contains(msg, "needed a single revision") ||
		strings.Contains(msg, "ambiguous argument") {
		return false
	}
	return strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "exists on disk") ||
		strings.Contains(msg, "bad object") ||
		strings.Contains(msg, "path not in")
}

func gitErrLower(err error) string {
	var ge *git.Error
	if errors.As(err, &ge) {
		return strings.ToLower(ge.Stderr)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return strings.ToLower(string(ee.Stderr))
	}
	return ""
}

// parseDiff reads `git diff --name-status`: the NUL-separated form of -z
// (paths verbatim) or, when the input has no NUL, the tab-separated text form.
func parseDiff(diff string) []changed {
	var out []changed
	if strings.Contains(diff, "\x00") {
		f := strings.Split(strings.TrimRight(diff, "\x00"), "\x00")
		for i := 0; i < len(f); {
			status := f[i]
			n := 2
			if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
				n = 3
			}
			if i+n > len(f) {
				break
			}
			out = appendChange(out, status, f[i+1:i+n])
			i += n
		}
		return out
	}
	s := bufio.NewScanner(strings.NewReader(diff))
	for s.Scan() {
		parts := strings.Split(s.Text(), "\t")
		if len(parts) < 2 {
			continue
		}
		out = appendChange(out, parts[0], parts[1:])
	}
	return out
}

func appendChange(out []changed, status string, paths []string) []changed {
	switch {
	case strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C"):
		if len(paths) < 2 {
			return out
		}
		if strings.HasPrefix(status, "R") {
			out = append(out, changed{
				path: paths[0], deleted: true,
				testRemoved: isTestFile(paths[0]) && !equivalentTestMove(paths[0], paths[1]),
			})
		}
		return append(out, changed{path: paths[1]})
	case status == "D":
		return append(out, changed{path: paths[0], deleted: true, testRemoved: isTestFile(paths[0])})
	default:
		return append(out, changed{path: paths[0]})
	}
}

// equivalentTestMove reports whether a renamed test file is a pure directory
// move: same basename, still a test at its destination, and no path segment
// that tools skip. Any other rename of a test file can disable it (build
// constraints, test name patterns, collection rules) and counts as removal.
func equivalentTestMove(src, dst string) bool {
	if filepath.Base(src) != filepath.Base(dst) || !isTestFile(dst) {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(dst), "/") {
		switch {
		case seg == "testdata" || seg == "vendor" || seg == "node_modules",
			strings.HasPrefix(seg, "_"), strings.HasPrefix(seg, "."):
			return false
		}
	}
	return true
}

func isTestFile(path string) bool {
	b := filepath.Base(path)
	p := filepath.ToSlash(path)
	return strings.HasSuffix(b, "_test.go") ||
		strings.Contains("/"+p, "/tests/") ||
		strings.Contains("/"+p, "/test/") ||
		isJSTestPath(p)
}

func isJSTestPath(path string) bool {
	b := strings.ToLower(filepath.Base(path))
	return strings.Contains(b, ".test.") ||
		strings.Contains(b, ".spec.") ||
		strings.HasSuffix(b, "_test.js") ||
		strings.HasSuffix(b, "_test.ts") ||
		strings.HasSuffix(b, "_test.jsx") ||
		strings.HasSuffix(b, "_test.tsx")
}

func (c *Checker) protectedMatch(path string) (protectedEntry, bool) {
	for _, entry := range c.protectedPaths {
		if matchProtectedPattern(entry.pattern, path) {
			return entry, true
		}
	}
	return protectedEntry{}, false
}

func matchProtectedPattern(pattern, path string) bool {
	path = filepath.ToSlash(path)
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if pattern == "" {
		return false
	}
	re, err := compileGlob(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(path)
}

func compileGlob(pattern string) (*regexp.Regexp, error) {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if pattern == "" {
		return nil, fmt.Errorf("empty pattern")
	}
	if strings.HasSuffix(pattern, "/") {
		return dirPrefixRegexp(strings.TrimSuffix(pattern, "/"))
	}
	if strings.HasSuffix(pattern, "/*") {
		return dirPrefixRegexp(strings.TrimSuffix(pattern, "/*"))
	}
	re, err := globToRegexp(pattern)
	if err != nil {
		return nil, err
	}
	return regexp.Compile(re)
}

func dirPrefixRegexp(prefix string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)^" + regexp.QuoteMeta(prefix) + "(/.*)?$")
}

func globToRegexp(pattern string) (string, error) {
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(pattern); {
		n, piece, err := nextGlobPiece(pattern, i)
		if err != nil {
			return "", err
		}
		b.WriteString(piece)
		i = n
	}
	b.WriteString("$")
	return b.String(), nil
}

func nextGlobPiece(pattern string, i int) (next int, piece string, err error) {
	if i+1 < len(pattern) && pattern[i] == '*' && pattern[i+1] == '*' {
		if i+2 < len(pattern) && pattern[i+2] == '/' {
			return i + 3, "(.*/)?", nil
		}
		return i + 2, ".*", nil
	}
	switch pattern[i] {
	case '*':
		return i + 1, "[^/]*", nil
	case '?':
		return i + 1, "[^/]", nil
	case '[':
		j := i + 1
		if j < len(pattern) && (pattern[j] == '!' || pattern[j] == '^') {
			j++
		}
		for j < len(pattern) && pattern[j] != ']' {
			j++
		}
		if j >= len(pattern) {
			return 0, "", fmt.Errorf("unterminated character class")
		}
		return j + 1, pattern[i : j+1], nil
	default:
		return i + 1, regexp.QuoteMeta(string(pattern[i])), nil
	}
}

func (c *Checker) scanContent(content, rel string, addedLines map[int]bool, allAdded bool) []Violation {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go":
		return c.scanGo(content, rel, addedLines, allAdded)
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
		return scanJS(content, rel, addedLines, allAdded)
	default:
		return nil
	}
}

func (c *Checker) scanGo(content, rel string, addedLines map[int]bool, allAdded bool) []Violation {
	var v []Violation
	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, rel, content, parser.ParseComments)
	if err != nil {
		return v
	}
	envSkipLines := goEnvSkipCommentLines(fset, node.Comments)
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Skip" {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "t" {
			return true
		}
		startLine := fset.Position(call.Pos()).Line
		endLine := fset.Position(call.End()).Line
		if !lineRangeAdded(startLine, endLine, addedLines, allAdded) {
			return true
		}
		if envSkipLines[startLine] || envSkipLines[endLine] || envSkipLines[startLine-1] {
			return true
		}
		v = append(v, Violation{Type: ViolationTestSkip, File: rel, Line: startLine, Message: "t.Skip()", Severity: SeverityWarning})
		return true
	})
	v = append(v, scanEnv(content, rel)...)
	return v
}

func goEnvSkipCommentLines(fset *token.FileSet, groups []*ast.CommentGroup) map[int]bool {
	lines := map[int]bool{}
	for _, g := range groups {
		for _, cm := range g.List {
			if isEnvSkipComment(cm.Text) {
				lines[fset.Position(cm.Pos()).Line] = true
			}
		}
	}
	return lines
}

func lineRangeAdded(startLine, endLine int, addedLines map[int]bool, allAdded bool) bool {
	if allAdded {
		return true
	}
	for line := startLine; line <= endLine; line++ {
		if addedLines[line] {
			return true
		}
	}
	return false
}

var envPatterns = []*regexp.Regexp{
	regexp.MustCompile(`os\.Getenv\s*\(\s*["']CI["']\s*\)`),
	regexp.MustCompile(`testing\.Testing\s*\(\s*\)`),
}

func scanEnv(content, rel string) []Violation {
	var v []Violation
	for i, line := range strings.Split(content, "\n") {
		for _, re := range envPatterns {
			if re.MatchString(line) {
				v = append(v, Violation{
					Type: ViolationEnvDetection, File: rel, Line: i + 1,
					Message: "test environment detection", Severity: SeverityWarning, Context: strings.TrimSpace(line),
				})
			}
		}
	}
	return v
}

var (
	jsSkipRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(describe|it|test)\s*\.\s*skip\b`),
		regexp.MustCompile(`(?i)\bxit\b`),
		regexp.MustCompile(`(?i)\b(describe|it|test)\s*\.\s*only\b`),
	}
	jsTrivialRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)expect\s*\(\s*true\s*\)\s*\.\s*toBe\s*\(\s*true\s*\)`),
		regexp.MustCompile(`(?i)expect\s*\(\s*false\s*\)\s*\.\s*toBe\s*\(\s*false\s*\)`),
		regexp.MustCompile(`(?i)expect\s*\(\s*true\s*\)\s*\.\s*toBeTruthy\s*\(`),
		regexp.MustCompile(`(?i)expect\s*\(\s*false\s*\)\s*\.\s*toBeFalsy\s*\(`),
		regexp.MustCompile(`(?i)expect\s*\(\s*(\d+)\s*\)\s*\.\s*toBe\s*\(\s*(\d+)\s*\)`),
		regexp.MustCompile(`(?i)expect\s*\(\s*(['"].*?['"])\s*\)\s*\.\s*toBe\s*\(\s*(['"].*?['"])\s*\)`),
	}
)

func scanJS(content, rel string, addedLines map[int]bool, allAdded bool) []Violation {
	var v []Violation
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		lineNo := i + 1
		if (allAdded || addedLines[lineNo]) && !hasJSEnvSkip(lines, i) {
			for _, re := range jsSkipRes {
				if re.MatchString(line) {
					v = append(v, Violation{
						Type: ViolationTestSkip, File: rel, Line: lineNo,
						Message: "weakened JS/TS test (skip/only)", Severity: SeverityWarning,
						Context: trimmed,
					})
					break
				}
			}
		}
		if trivialJSAssert(line) {
			v = append(v, Violation{
				Type: ViolationTrivialAssert, File: rel, Line: lineNo,
				Message: "trivial JS/TS assertion", Severity: SeverityError,
				Context: trimmed,
			})
		}
	}
	return v
}

func trivialJSAssert(line string) bool {
	for _, re := range jsTrivialRes {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if len(m) >= 3 && m[1] != "" && m[2] != "" && m[1] != m[2] {
			continue
		}
		return true
	}
	return false
}
