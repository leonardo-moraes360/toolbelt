package egm

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Living / append-only documents (dogfood #39): logs such as
// docs/campo/dogfood.md or CHANGELOG.md grow continuously and must not force
// perpetual STALE verdicts or false drift on every spec that cites them, while
// specs, ADRs and code sources keep full hash/drift coverage.
const (
	livingReason      = "living_doc"
	livingMarker      = "<!-- tb:egm-living -->"
	appendOnlyMarker  = "<!-- tb:egm-append-only -->"
	livingHeaderBytes = 4096
	livingHeaderLines = 10
	livingFrontLines  = 64
)

func isMarkdownPath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return ext == ".md" || ext == ".mdx"
}

// isLivingPath reports whether rel matches the user-configured egm.living_docs
// globs. The reviewed document itself and gated documents are never living
// sources.
func isLivingPath(rel, doc string, set *Settings) bool {
	if rel == doc || set == nil || len(set.LivingDocs) == 0 || IsGated(set.DocGlobs, rel) {
		return false
	}
	return MatchAny(set.LivingDocs, rel)
}

// isLivingMarkdown reports whether a non-gated Markdown source declares itself
// as a living/append-only log via YAML frontmatter (egm: living|append-only,
// egm_policy: living|append-only, egm_living: true, living_log: true,
// append_only: true) or a header HTML marker (<!-- tb:egm-living --> or
// <!-- tb:egm-append-only -->) within its first 10 lines.
// Code files and gated documents are never matched.
func isLivingMarkdown(rel, doc string, gated []string, raw []byte) bool {
	if rel == doc || !isMarkdownPath(rel) || IsGated(gated, rel) || len(raw) == 0 {
		return false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	if hasLivingFrontmatter(text) {
		return true
	}
	return hasLivingHeaderMarker(text)
}

func isLivingPolicyValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "living", "append-only", "append_only":
		return true
	}
	return false
}

func hasLivingFrontmatter(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return false
	}
	end := -1
	limit := min(len(lines), livingFrontLines)
	for i := 1; i < limit; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return false
	}
	var fm struct {
		Egm        string `yaml:"egm"`
		EgmPolicy  string `yaml:"egm_policy"`
		EgmLiving  bool   `yaml:"egm_living"`
		LivingLog  bool   `yaml:"living_log"`
		AppendOnly bool   `yaml:"append_only"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &fm); err != nil {
		return false
	}
	return fm.EgmLiving || fm.LivingLog || fm.AppendOnly ||
		isLivingPolicyValue(fm.Egm) || isLivingPolicyValue(fm.EgmPolicy)
}

func hasLivingHeaderMarker(text string) bool {
	lines := strings.SplitN(text, "\n", livingHeaderLines+1)
	limit := min(len(lines), livingHeaderLines)
	for i := 0; i < limit; i++ {
		if strings.Contains(lines[i], livingMarker) || strings.Contains(lines[i], appendOnlyMarker) {
			return true
		}
	}
	return false
}

// isLivingWorktreeFile reads up to livingHeaderBytes of a validated regular
// Markdown file in the worktree to check for a living-log header declaration.
func isLivingWorktreeFile(root, rel, doc string, gated []string) bool {
	if rel == doc || !isMarkdownPath(rel) || IsGated(gated, rel) {
		return false
	}
	p := filepath.Join(root, filepath.FromSlash(rel))
	b, err := readRegularPrefix(p, livingHeaderBytes)
	if err != nil {
		return false
	}
	return isLivingMarkdown(rel, doc, gated, b)
}

func readRegularPrefix(p string, limit int64) ([]byte, error) {
	li, err := os.Lstat(p)
	if err != nil || !li.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(p) //nolint:gosec // callers validated the path via lstatChain
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil || bytes.ContainsRune(b, 0) {
		return nil, os.ErrInvalid
	}
	return b, nil
}
