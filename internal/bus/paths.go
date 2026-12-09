package bus

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
)

const (
	// MaxTaskPaths caps the number of path/glob declarations per task or claim.
	MaxTaskPaths = 128
	// MaxPathLen caps the byte length of a single normalized path/glob.
	MaxPathLen = 512
)

// Path-related error codes (error text prefixes, matching hierarchy.go).
var (
	ErrInvalidPath         = errors.New("invalid_path")
	ErrPathConflict        = errors.New("path_conflict")
	ErrPathsRequiresAssign = errors.New("paths_requires_assign")
	ErrPathsRequiresThread = errors.New("paths_requires_thread")
)

// PathOverlap describes an overlap between a task/claim path and another active
// task or claim in the same channel.
type PathOverlap struct {
	Thread    string `json:"thread"`
	State     string `json:"state"`
	Owner     string `json:"owner,omitempty"`
	Path      string `json:"path"`
	OtherPath string `json:"other_path"`
}

// NormalizePaths validates and normalizes repo-relative paths/globs, rejecting
// empty entries, absolute paths, Windows drive letters, NUL bytes, path
// traversal ("..") and malformed glob brackets. The returned slice is sorted
// and deduplicated.
func NormalizePaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > MaxTaskPaths {
		return nil, fmt.Errorf("%w: at most %d paths allowed", ErrInvalidPath, MaxTaskPaths)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		norm, err := normalizePath(item)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	sort.Strings(out)
	return out, nil
}

func normalizePath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: path cannot be empty", ErrInvalidPath)
	}
	if strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("%w: path %q contains NUL byte", ErrInvalidPath, raw)
	}
	if len(s) > MaxPathLen {
		return "", fmt.Errorf("%w: path exceeds %d bytes", ErrInvalidPath, MaxPathLen)
	}
	slash := strings.ReplaceAll(s, "\\", "/")
	if strings.HasPrefix(slash, "/") || hasDrivePrefix(slash) {
		return "", fmt.Errorf("%w: %q must be repo-relative (absolute paths are not allowed)", ErrInvalidPath, raw)
	}
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: %q contains path traversal (\"..\")", ErrInvalidPath, raw)
		}
	}
	cleaned := path.Clean(slash)
	if cleaned == "." || cleaned == "" || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: %q must name a repo-relative path or glob, not %q", ErrInvalidPath, raw, cleaned)
	}
	if err := validateGlobSyntax(cleaned); err != nil {
		return "", fmt.Errorf("%w: invalid glob %q: %v", ErrInvalidPath, raw, err)
	}
	return cleaned, nil
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func validateGlobSyntax(p string) error {
	for _, seg := range strings.Split(p, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return err
		}
	}
	return nil
}

func hasGlobMeta(p string) bool {
	return strings.ContainsAny(p, "*?[")
}

func looksLikeDir(p string) bool {
	if hasGlobMeta(p) {
		return false
	}
	base := path.Base(p)
	ext := path.Ext(base)
	return ext == "" || base == ext
}

// PathsOverlap reports whether two normalized repo-relative paths or globs can
// match a common file or directory (including directory prefix containment,
// single-segment wildcards *, ?, [...] and recursive **).
func PathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	aConcrete, bConcrete := !hasGlobMeta(a), !hasGlobMeta(b)
	if aConcrete && bConcrete {
		return strings.HasPrefix(b, a+"/") || strings.HasPrefix(a, b+"/")
	}
	aDir, bDir := looksLikeDir(a), looksLikeDir(b)
	segA := strings.Split(a, "/")
	segB := strings.Split(b, "/")
	memo := make([]int8, (len(segA)+1)*(len(segB)+1))
	stride := len(segB) + 1
	var dp func(i, j int) bool
	dp = func(i, j int) bool {
		idx := i*stride + j
		if memo[idx] != 0 {
			return memo[idx] == 1
		}
		res := matchSegments(segA, segB, i, j, aDir, bDir, dp)
		if res {
			memo[idx] = 1
		} else {
			memo[idx] = -1
		}
		return res
	}
	return dp(0, 0)
}

func matchSegments(segA, segB []string, i, j int, aConcrete, bConcrete bool, dp func(int, int) bool) bool {
	if i == len(segA) && j == len(segB) {
		return true
	}
	if i < len(segA) && segA[i] == "**" {
		if dp(i+1, j) {
			return true
		}
		return j < len(segB) && dp(i, j+1)
	}
	if j < len(segB) && segB[j] == "**" {
		if dp(i, j+1) {
			return true
		}
		return i < len(segA) && dp(i+1, j)
	}
	if i == len(segA) {
		// Concrete path a is a directory prefix of b (e.g. "internal/bus" vs "internal/bus/*.go").
		return aConcrete
	}
	if j == len(segB) {
		return bConcrete
	}
	if !segmentGlobsOverlap(segA[i], segB[j]) {
		return false
	}
	return dp(i+1, j+1)
}

type globAtom struct {
	star bool
	any  bool
	raw  string // literal single byte or bracket class "[...]"
}

func parseSegmentAtoms(seg string) []globAtom {
	var out []globAtom
	for i := 0; i < len(seg); {
		switch seg[i] {
		case '*':
			// Collapse consecutive stars.
			if len(out) == 0 || !out[len(out)-1].star {
				out = append(out, globAtom{star: true})
			}
			i++
		case '?':
			out = append(out, globAtom{any: true})
			i++
		case '[':
			end := findBracketEnd(seg, i)
			if end > i {
				out = append(out, globAtom{raw: seg[i : end+1]})
				i = end + 1
				continue
			}
			out = append(out, globAtom{raw: seg[i : i+1]})
			i++
		case '\\':
			if i+1 < len(seg) {
				out = append(out, globAtom{raw: seg[i+1 : i+2]})
				i += 2
				continue
			}
			out = append(out, globAtom{raw: seg[i : i+1]})
			i++
		default:
			out = append(out, globAtom{raw: seg[i : i+1]})
			i++
		}
	}
	return out
}

func findBracketEnd(s string, start int) int {
	i := start + 1
	if i < len(s) && s[i] == '^' {
		i++
	}
	if i < len(s) && s[i] == ']' {
		i++
	}
	for ; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == ']' {
			return i
		}
	}
	return -1
}

func atomsIntersect(a, b globAtom) bool {
	if a.any || b.any {
		return true
	}
	aBr := len(a.raw) > 1 && a.raw[0] == '['
	bBr := len(b.raw) > 1 && b.raw[0] == '['
	switch {
	case !aBr && !bBr:
		return a.raw == b.raw
	case aBr && !bBr:
		ok, _ := path.Match(a.raw, b.raw)
		return ok
	case !aBr && bBr:
		ok, _ := path.Match(b.raw, a.raw)
		return ok
	default:
		// Two bracket classes: test printable ASCII bytes.
		for c := byte(0x20); c < 0x7f; c++ {
			if c == '/' {
				continue
			}
			s := string([]byte{c})
			okA, _ := path.Match(a.raw, s)
			okB, _ := path.Match(b.raw, s)
			if okA && okB {
				return true
			}
		}
		return false
	}
}

func segmentGlobsOverlap(a, b string) bool {
	if a == b {
		return true
	}
	if !hasGlobMeta(a) && !hasGlobMeta(b) {
		return false
	}
	atomsA := parseSegmentAtoms(a)
	atomsB := parseSegmentAtoms(b)
	memo := make([]int8, (len(atomsA)+1)*(len(atomsB)+1))
	stride := len(atomsB) + 1
	var dp func(i, j int) bool
	dp = func(i, j int) bool {
		idx := i*stride + j
		if memo[idx] != 0 {
			return memo[idx] == 1
		}
		res := matchAtoms(atomsA, atomsB, i, j, dp)
		if res {
			memo[idx] = 1
		} else {
			memo[idx] = -1
		}
		return res
	}
	return dp(0, 0)
}

func matchAtoms(atomsA, atomsB []globAtom, i, j int, dp func(int, int) bool) bool {
	if i == len(atomsA) && j == len(atomsB) {
		return true
	}
	if i < len(atomsA) && atomsA[i].star {
		return dp(i+1, j) || (j < len(atomsB) && dp(i, j+1))
	}
	if j < len(atomsB) && atomsB[j].star {
		return dp(i, j+1) || (i < len(atomsA) && dp(i+1, j))
	}
	if i < len(atomsA) && j < len(atomsB) {
		return atomsIntersect(atomsA[i], atomsB[j]) && dp(i+1, j+1)
	}
	return false
}

// mergePaths unions two already-normalized path slices into a sorted, unique slice.
func mergePaths(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, p := range list {
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}
