package graph

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/mdparse"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	skillSourceSkills = "skills"
	skillSourcePolicy = "agent-policy"

	maxSkillDescRunes = 240
	maxGitignoreBytes = 256 * 1024
)

var (
	skillRoots      = []string{".agents/skills", ".claude/skills"}
	agentPolicyDocs = []string{"AGENTS.md", "CLAUDE.md", "AI_POLICY.md"}
)

// skillsEnabled reports whether human skills / agent policy indexing should
// run (ADR-011 §5). Enabled whenever "skills" or "markdown" is configured so
// existing configs with docs: [markdown, ...] discover project skills.
func skillsEnabled(opts *BuildOptions) bool {
	return containsFold(opts.Docs, "skills") || containsFold(opts.Docs, "markdown")
}

// isSkillSourcePath reports whether a repo-relative slash path is a local
// skill definition or root agent policy document.
func isSkillSourcePath(slash string) bool {
	for _, doc := range agentPolicyDocs {
		if slash == doc {
			return true
		}
	}
	if !strings.EqualFold(path.Base(slash), "SKILL.md") {
		return false
	}
	for _, prefix := range skillRoots {
		if strings.HasPrefix(slash, prefix+"/") {
			return true
		}
	}
	return false
}

type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// indexSkills discovers local human skills (.agents/skills/**/SKILL.md,
// .claude/skills/**/SKILL.md) and root agent policy files (AGENTS.md,
// CLAUDE.md, AI_POLICY.md), respecting .gitignore, symlink containment inside
// root, and secret redaction, and emits NodeSkill nodes into the graph.
func indexSkills(root string, opts *BuildOptions, nodes map[string]Node, edges *[]Edge) {
	ig := opts.gitignore
	if ig == nil {
		ig = loadSkillIgnore(root)
	}
	paths := discoverSkillFiles(root, opts.MaxFileBytes, ig)
	if len(paths) == 0 {
		return
	}
	osRoot, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer osRoot.Close()

	for _, slash := range paths {
		raw, err := readRegularFile(osRoot, slash, opts.MaxFileBytes)
		if err != nil {
			continue
		}
		indexOneSkill(slash, string(raw), nodes, edges)
	}
}

func indexOneSkill(slash, src string, nodes map[string]Node, edges *[]Edge) {
	name, desc, body := parseSkillDoc(slash, src)
	skillID := "skill:" + slash
	var meta *ConceptMeta
	if desc != "" {
		meta = &ConceptMeta{Description: desc}
	}
	nodes[skillID] = Node{
		ID:          skillID,
		Type:        NodeSkill,
		Path:        slash,
		Title:       name,
		Package:     skillPackage(slash),
		Source:      "extracted",
		Confidence:  0.95,
		ConceptMeta: meta,
	}
	if _, hasFile := nodes["file:"+slash]; hasFile {
		*edges = append(*edges, Edge{
			SourceID: "file:" + slash, TargetID: skillID,
			Type: EdgeDefines, Source: "extracted", Confidence: 0.95,
		})
	}
	headings := mdparse.Headings(src)
	ranges := markdownSectionRanges(headings, len(mdparse.Lines(src)))
	for i, h := range headings {
		secID := "section:" + slash + "#" + slugify(h.Text)
		if _, exists := nodes[secID]; !exists {
			nodes[secID] = Node{
				ID: secID, Type: NodeSection, Path: slash,
				StartLine: ranges[i][0], EndLine: ranges[i][1],
				Title: h.Text, Source: "extracted", Confidence: 0.9,
			}
		}
		*edges = append(*edges, Edge{
			SourceID: skillID, TargetID: secID,
			Type: EdgeDefines, Source: "extracted", Confidence: 0.9,
		})
	}
	*edges = append(*edges, docLinkEdges(skillID, slash, collectMDLinks(body))...)
	*edges = append(*edges, docMentionEdges(skillID, body)...)
}

func parseSkillDoc(slash, src string) (name, desc, body string) {
	body = src
	var fm skillFrontmatter
	if parsed, ok, err := mdparse.SplitFrontmatter(src); ok && err == nil {
		_ = yaml.Unmarshal([]byte(parsed.YAML), &fm)
		lines := mdparse.Lines(src)
		if parsed.EndLine < len(lines) {
			body = strings.Join(lines[parsed.EndLine:], "\n")
		} else {
			body = ""
		}
	}
	name = strings.TrimSpace(fm.Name)
	if name == "" {
		name = fallbackSkillName(slash)
	}
	desc = strings.TrimSpace(fm.Description)
	if desc == "" {
		desc = extractBodySummary(body)
	}
	name = sanitizeSkillField(name, 120)
	desc = sanitizeSkillField(desc, maxSkillDescRunes)
	return name, desc, body
}

func fallbackSkillName(slash string) string {
	if strings.EqualFold(path.Base(slash), "SKILL.md") {
		dir := path.Base(path.Dir(slash))
		if dir != "" && dir != "." && dir != "/" {
			return dir
		}
	}
	return path.Base(slash)
}

func skillPackage(slash string) string {
	if strings.EqualFold(path.Base(slash), "SKILL.md") {
		return skillSourceSkills
	}
	return skillSourcePolicy
}

func extractBodySummary(body string) string {
	inFence := false
	for _, raw := range mdparse.Lines(body) {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if h := strings.TrimSpace(strings.TrimLeft(line, "#")); h != "" {
				return h
			}
			continue
		}
		return line
	}
	return ""
}

// sanitizeSkillField redacts secrets BEFORE stripping control characters and
// truncating, so truncation can never split a secret token.
func sanitizeSkillField(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	redacted, _ := secrets.Redact(s)
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, redacted)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	if maxRunes <= 0 {
		return collapsed
	}
	rs := []rune(collapsed)
	if len(rs) <= maxRunes {
		return collapsed
	}
	return string(rs[:maxRunes])
}

func discoverSkillFiles(root string, maxBytes int64, ig *skillIgnore) []string {
	seen := map[string]bool{}
	var out []string
	add := func(slash string) {
		if seen[slash] || (ig != nil && ig.ignored(slash)) {
			return
		}
		seen[slash] = true
		out = append(out, slash)
	}

	for _, name := range agentPolicyDocs {
		fi, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxBytes {
			continue
		}
		add(name)
	}
	for _, relDir := range skillRoots {
		walkSkillDir(root, relDir, maxBytes, add)
	}
	sort.Strings(out)
	return out
}

func walkSkillDir(root, relDir string, maxBytes int64, add func(string)) {
	if !safeSkillDir(root, relDir) {
		return
	}
	base := filepath.Join(root, filepath.FromSlash(relDir))
	_ = filepath.Walk(base, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() || !info.Mode().IsRegular() || info.Size() > maxBytes {
			return nil
		}
		if !strings.EqualFold(info.Name(), "SKILL.md") {
			return nil
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			add(filepath.ToSlash(rel))
		}
		return nil
	})
}

// safeSkillDir verifies every component of relDir under root is a real
// directory (never a symlink) before walking it.
func safeSkillDir(root, relDir string) bool {
	parts := strings.Split(relDir, "/")
	cur := root
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return false
		}
	}
	return true
}

func (fw *fpWalker) addSkills(root string) {
	for _, slash := range discoverSkillFiles(root, fw.opts.MaxFileBytes, fw.gitignore) {
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(slash)))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		fw.lines = append(fw.lines, fmt.Sprintf("skill:%s|%d|%d", slash, fi.ModTime().UnixNano(), fi.Size()))
	}
}

type gitignoreRule struct {
	prefix   string
	pattern  string
	dirOnly  bool
	anchored bool
	negate   bool
}

type skillIgnore struct {
	rules []gitignoreRule
}

func loadSkillIgnore(root string) *skillIgnore {
	osRoot, err := os.OpenRoot(root)
	if err != nil {
		return &skillIgnore{}
	}
	defer osRoot.Close()

	ig := &skillIgnore{}
	for _, entry := range []struct {
		file   string
		prefix string
	}{
		{".gitignore", ""},
		{".agents/.gitignore", ".agents/"},
		{".claude/.gitignore", ".claude/"},
	} {
		data, err := readRegularFile(osRoot, entry.file, maxGitignoreBytes)
		if err != nil {
			continue
		}
		ig.rules = append(ig.rules, parseGitignoreRules(string(data), entry.prefix)...)
	}
	return ig
}

func parseGitignoreRules(content, prefix string) []gitignoreRule {
	var out []gitignoreRule
	for _, raw := range mdparse.Lines(content) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := gitignoreRule{prefix: prefix}
		if strings.HasPrefix(line, "!") {
			r.negate = true
			line = strings.TrimPrefix(line, "!")
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			r.anchored = true
			line = strings.TrimPrefix(line, "/")
		} else if strings.Contains(line, "/") {
			r.anchored = true
		}
		if line == "" {
			continue
		}
		r.pattern = line
		out = append(out, r)
	}
	return out
}

func (ig *skillIgnore) ignored(slash string) bool {
	if ig == nil || len(ig.rules) == 0 {
		return false
	}
	matched := false
	for i := range ig.rules {
		if ig.rules[i].matches(slash) {
			matched = !ig.rules[i].negate
		}
	}
	return matched
}

func (r *gitignoreRule) matches(slash string) bool {
	sub := slash
	if r.prefix != "" {
		if !strings.HasPrefix(slash, r.prefix) {
			return false
		}
		sub = strings.TrimPrefix(slash, r.prefix)
	}
	if sub == "" {
		return false
	}
	parts := strings.Split(sub, "/")
	// Check ancestor directories (always eligible for both dirOnly and general rules).
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		if r.matchCandidate(dir) {
			return true
		}
	}
	if r.dirOnly {
		return false
	}
	return r.matchCandidate(sub)
}

func (r *gitignoreRule) matchCandidate(cand string) bool {
	if r.anchored {
		return secrets.MatchGlob(r.pattern, cand)
	}
	return secrets.MatchGlob(r.pattern, path.Base(cand)) || secrets.MatchGlob(r.pattern, cand)
}
