package vault

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// RefMatch is one note whose frontmatter refs match at least one queried path.
type RefMatch struct {
	Note        NoteInfo `json:"note"`
	MatchedRefs []string `json:"matched_refs"`
}

// RefsResult is tb vault refs.
type RefsResult struct {
	Paths   []string   `json:"paths"`
	Matches []RefMatch `json:"matches"`
}

// cleanRef validates and normalizes a repository-relative ref path.
// It rejects empty paths, surrounding whitespace, control characters,
// backslashes, colons, absolute paths, and any "." or ".." segments.
func cleanRef(raw string) (string, bool) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", false
	}
	if strings.ContainsAny(raw, "\\:") || strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) {
		return "", false
	}
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed == "" {
		return "", false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	if !filepath.IsLocal(filepath.FromSlash(trimmed)) {
		return "", false
	}
	return trimmed, true
}

// cleanQueryPath normalizes a user-supplied repo-relative path for refs queries,
// stripping leading "./" prefixes while enforcing the same safety rules as cleanRef.
func cleanQueryPath(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	return cleanRef(s)
}

func normalizeQueryPaths(paths []string, strict bool) ([]string, error) {
	cleanPaths := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, p := range paths {
		c, ok := cleanQueryPath(p)
		if !ok {
			if strict {
				return nil, errorf(ExitError, "bad_ref", "path %q must be a clean repository-relative path", Redact(p))
			}
			continue
		}
		if !seen[c] {
			seen[c] = true
			cleanPaths = append(cleanPaths, c)
		}
	}
	return cleanPaths, nil
}

// refMatchesPath reports whether a clean note ref matches a clean query path
// by exact equality or directory-segment prefix in either direction.
func refMatchesPath(ref, query string) bool {
	return ref == query || strings.HasPrefix(query, ref+"/") || strings.HasPrefix(ref, query+"/")
}

func matchedRefsFor(refs, queries []string) []string {
	var matched []string
	for _, r := range refs {
		for _, q := range queries {
			if refMatchesPath(r, q) {
				matched = append(matched, r)
				break
			}
		}
	}
	sort.Strings(matched)
	return matched
}

func (v *Vault) matchNotes(cleanPaths []string, keep func(*Note) bool) ([]RefMatch, error) {
	sc, err := v.scan()
	if err != nil {
		return nil, err
	}
	matches := make([]RefMatch, 0)
	for _, n := range sc.notes {
		if len(n.Refs) == 0 || !keep(n) {
			continue
		}
		if matched := matchedRefsFor(n.Refs, cleanPaths); len(matched) > 0 {
			matches = append(matches, RefMatch{
				Note:        info(n, false),
				MatchedRefs: redactAll(matched),
			})
		}
	}
	return matches, nil
}

// Refs returns all notes (optionally filtered by noteType) whose frontmatter
// refs match any of the given repository-relative file paths or directory prefixes.
func (v *Vault) Refs(paths []string, noteType string) (*RefsResult, error) {
	if len(paths) == 0 {
		return nil, errorf(ExitError, "usage", "at least one path is required")
	}
	cleanPaths, err := normalizeQueryPaths(paths, true)
	if err != nil {
		return nil, err
	}
	matches, err := v.matchNotes(cleanPaths, func(n *Note) bool {
		return noteType == "" || n.Type == noteType
	})
	if err != nil {
		return nil, err
	}
	return &RefsResult{Paths: redactAll(cleanPaths), Matches: matches}, nil
}

// MatchDecisions returns active type:decision notes whose refs match any of
// the provided repository-relative changed paths. Invalid paths are ignored.
func (v *Vault) MatchDecisions(paths []string) ([]RefMatch, error) {
	cleanPaths, _ := normalizeQueryPaths(paths, false)
	if len(cleanPaths) == 0 {
		return nil, nil
	}
	return v.matchNotes(cleanPaths, func(n *Note) bool {
		return n.Type == "decision" && n.IsActive()
	})
}

// checkRefs validates that each frontmatter ref exists on disk inside v.Root
// and that neither the target nor any ancestor directory escapes v.Root via symlink.
func (v *Vault) checkRefs(n *Note) []Issue {
	if len(n.Refs) == 0 {
		return nil
	}
	line := n.fieldLines["refs"]
	var out []Issue
	for _, ref := range n.Refs {
		if is := v.checkOneRef(n.File, line, ref); is != nil {
			out = append(out, *is)
		}
	}
	return out
}

func (v *Vault) checkOneRef(file string, line int, ref string) *Issue {
	cur := v.Root
	for _, seg := range strings.Split(ref, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return &Issue{Code: "ref_missing", Level: LevelWarning, File: file, Line: line, Data: &IssueData{Target: ref}}
		}
		if err != nil {
			return &Issue{Code: "unreadable", Level: LevelWarning, File: file, Line: line, Data: &IssueData{Target: ref}}
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if is := v.checkSymlinkComponent(file, line, ref, cur); is != nil {
			return is
		}
	}
	return nil
}

func (v *Vault) checkSymlinkComponent(file string, line int, ref, linkPath string) *Issue {
	resolved, err := filepath.EvalSymlinks(linkPath)
	if err == nil {
		if !insideRoot(v.Root, resolved) {
			return &Issue{Code: "bad_ref", Level: LevelError, File: file, Line: line,
				Data: &IssueData{Target: ref, Detail: "resolves outside the repository"}}
		}
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if symlinkTargetEscapes(v.Root, linkPath) {
			return &Issue{Code: "bad_ref", Level: LevelError, File: file, Line: line,
				Data: &IssueData{Target: ref, Detail: "resolves outside the repository"}}
		}
		return &Issue{Code: "ref_missing", Level: LevelWarning, File: file, Line: line, Data: &IssueData{Target: ref}}
	}
	return &Issue{Code: "bad_ref", Level: LevelError, File: file, Line: line,
		Data: &IssueData{Target: ref, Detail: "resolves outside the repository"}}
}

// symlinkTargetEscapes checks whether a dangling symlink's target points outside root.
func symlinkTargetEscapes(root, linkPath string) bool {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return true
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(linkPath), target)
	}
	return !insideRoot(root, filepath.Clean(target))
}
