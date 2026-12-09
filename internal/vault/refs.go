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
// stripping a leading "./" if present while enforcing the same safety rules as cleanRef.
func cleanQueryPath(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	return cleanRef(s)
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

// Refs returns all notes (optionally filtered by noteType) whose frontmatter
// refs match any of the given repository-relative file paths or directory prefixes.
func (v *Vault) Refs(paths []string, noteType string) (*RefsResult, error) {
	if len(paths) == 0 {
		return nil, errorf(ExitError, "usage", "at least one path is required")
	}
	cleanPaths := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, p := range paths {
		c, ok := cleanQueryPath(p)
		if !ok {
			return nil, errorf(ExitError, "bad_ref", "path %q must be a clean repository-relative path", Redact(p))
		}
		if !seen[c] {
			seen[c] = true
			cleanPaths = append(cleanPaths, c)
		}
	}
	sc, err := v.scan()
	if err != nil {
		return nil, err
	}
	matches := make([]RefMatch, 0)
	for _, n := range sc.notes {
		if noteType != "" && n.Type != noteType {
			continue
		}
		if len(n.Refs) == 0 {
			continue
		}
		matched := matchedRefsFor(n.Refs, cleanPaths)
		if len(matched) > 0 {
			matches = append(matches, RefMatch{
				Note:        info(n, false),
				MatchedRefs: redactAll(matched),
			})
		}
	}
	return &RefsResult{Paths: redactAll(cleanPaths), Matches: matches}, nil
}

// MatchDecisions returns active type:decision notes whose refs match any of
// the provided repository-relative changed paths. Invalid paths are ignored.
func (v *Vault) MatchDecisions(paths []string) ([]RefMatch, error) {
	var cleanPaths []string
	seen := map[string]bool{}
	for _, p := range paths {
		c, ok := cleanQueryPath(p)
		if !ok || seen[c] {
			continue
		}
		seen[c] = true
		cleanPaths = append(cleanPaths, c)
	}
	if len(cleanPaths) == 0 {
		return nil, nil
	}
	sc, err := v.scan()
	if err != nil {
		return nil, err
	}
	var out []RefMatch
	for _, n := range sc.notes {
		if n.Type != "decision" || !n.IsActive() || len(n.Refs) == 0 {
			continue
		}
		matched := matchedRefsFor(n.Refs, cleanPaths)
		if len(matched) > 0 {
			out = append(out, RefMatch{
				Note:        info(n, false),
				MatchedRefs: redactAll(matched),
			})
		}
	}
	return out, nil
}

// checkRefs validates that each frontmatter ref exists on disk inside v.Root
// and does not resolve via symlink outside the repository.
func (v *Vault) checkRefs(n *Note) []Issue {
	if len(n.Refs) == 0 {
		return nil
	}
	line := n.fieldLines["refs"]
	var out []Issue
	for _, ref := range n.Refs {
		abs := filepath.Join(v.Root, filepath.FromSlash(ref))
		if _, err := os.Lstat(abs); errors.Is(err, os.ErrNotExist) {
			out = append(out, Issue{Code: "ref_missing", Level: LevelWarning, File: n.File, Line: line, Data: &IssueData{Target: ref}})
			continue
		} else if err != nil {
			out = append(out, Issue{Code: "unreadable", Level: LevelWarning, File: n.File, Line: line, Data: &IssueData{Target: ref}})
			continue
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if errors.Is(err, os.ErrNotExist) {
			out = append(out, Issue{Code: "ref_missing", Level: LevelWarning, File: n.File, Line: line, Data: &IssueData{Target: ref}})
			continue
		}
		if err != nil || !insideRoot(v.Root, resolved) {
			out = append(out, Issue{Code: "bad_ref", Level: LevelError, File: n.File, Line: line, Data: &IssueData{Target: ref, Detail: "resolves outside the repository"}})
		}
	}
	return out
}
