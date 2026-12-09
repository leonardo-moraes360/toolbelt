package router

import (
	"path"
	"strings"
)

// ScopesOverlap reports whether two ticket Mandate.Scope path lists may touch
// any common file or directory (identical file, parent/child directory prefix,
// or overlapping glob patterns). Empty scopes are treated as unrestricted /
// non-conflicting so tickets without declared scope retain parallel scheduling.
func ScopesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, pa := range a {
		sa, litA, okA := normalizeScopePattern(pa)
		if !okA {
			continue
		}
		for _, pb := range b {
			sb, litB, okB := normalizeScopePattern(pb)
			if !okB {
				continue
			}
			if segmentsOverlap(sa, litA, sb, litB) {
				return true
			}
		}
	}
	return false
}

// normalizeScopePattern normalizes a scope pattern into slash-separated segments.
// literal is true when the pattern has no glob metacharacters (*, ?, [).
func normalizeScopePattern(raw string) (segs []string, literal, ok bool) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if p == "" {
		return nil, false, false
	}
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" || p == "." {
		return []string{"**"}, false, true
	}
	literal = !strings.ContainsAny(p, "*?[")
	if literal {
		p = path.Clean(p)
		if p == "." || p == "/" {
			return []string{"**"}, false, true
		}
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		// Collapse adjacent ** segments to keep matching fast.
		if part == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, part)
	}
	if len(out) == 0 {
		return []string{"**"}, false, true
	}
	return out, literal, true
}

// segmentsOverlap determines whether two normalized path/glob segment lists can
// match a common path. Literal paths also match their descendants (parent/child
// directory prefix), while glob patterns follow path-segment wildcard semantics.
func segmentsOverlap(a []string, litA bool, b []string, litB bool) bool {
	na, nb := len(a), len(b)
	memo := make([]int8, (na+1)*(nb+1)) // 0 = unknown, 1 = false, 2 = true
	var dp func(i, j int) bool
	dp = func(i, j int) bool {
		idx := i*(nb+1) + j
		if memo[idx] != 0 {
			return memo[idx] == 2
		}
		res := false
		switch {
		case i == na && j == nb:
			res = true
		case i == na:
			res = litA || allDoubleStar(b[j:])
		case j == nb:
			res = litB || allDoubleStar(a[i:])
		case a[i] == "**":
			res = dp(i+1, j) || dp(i, j+1)
		case b[j] == "**":
			res = dp(i, j+1) || dp(i+1, j)
		default:
			if singleSegmentOverlap(a[i], b[j]) {
				res = dp(i+1, j+1)
			}
		}
		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}
	return dp(0, 0)
}

func allDoubleStar(segs []string) bool {
	for _, s := range segs {
		if s != "**" {
			return false
		}
	}
	return true
}

// singleSegmentOverlap reports whether two single-segment globs (supporting *
// and ?) can match at least one common segment string.
func singleSegmentOverlap(a, b string) bool {
	if a == b {
		return true
	}
	na, nb := len(a), len(b)
	memo := make([]int8, (na+1)*(nb+1))
	var dp func(i, j int) bool
	dp = func(i, j int) bool {
		idx := i*(nb+1) + j
		if memo[idx] != 0 {
			return memo[idx] == 2
		}
		res := singleSegmentStep(a, b, i, j, dp)
		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}
	return dp(0, 0)
}

func singleSegmentStep(a, b string, i, j int, dp func(int, int) bool) bool {
	na, nb := len(a), len(b)
	if i == na && j == nb {
		return true
	}
	if i < na && a[i] == '*' {
		return dp(i+1, j) || (j < nb && dp(i, j+1))
	}
	if j < nb && b[j] == '*' {
		return dp(i, j+1) || (i < na && dp(i+1, j))
	}
	return i < na && j < nb && charsMatch(a[i], b[j]) && dp(i+1, j+1)
}

func charsMatch(x, y byte) bool {
	return x == '?' || y == '?' || x == y
}
