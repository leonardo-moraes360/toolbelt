package egm

import (
	_ "embed"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

//go:embed stopwords.txt
var stopwordsTxt string

var (
	stopwords = parseStopwords(stopwordsTxt)
	// reEntitySplit splits backtick content into identifier-like pieces while
	// keeping dots, underscores and hyphens inside identifiers.
	reEntitySplit = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)
	// reCodeIdent matches un-backticked snake_case, CamelCase/PascalCase (2+
	// humps) or dotted Go-style symbols (pkg.Symbol).
	reCodeIdent = regexp.MustCompile(`\b(?:[a-z][a-z0-9]*_[a-z0-9_]+|[A-Z][a-z]+[A-Z][A-Za-z0-9]*|[a-z]+\.[A-Z][A-Za-z0-9]*)\b`)
	// reReqID matches structured requirement/goal/journey IDs (R0, R10, T-G1, CUJ-7).
	reReqID = regexp.MustCompile(`\b(?:[A-Z]{1,4}-)?[A-Z]\d+[a-z]?\b`)
)

func parseStopwords(s string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

func stripAccents(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return out
}

// splitCamelCase inserts a space between a lowercase/digit rune and an
// uppercase rune so identifiers like VaultIndexer split into Vault Indexer.
func splitCamelCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	var prev rune
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// Normalize splits CamelCase boundaries, lowercases, strips accents and
// punctuation, drops stopwords and single-rune tokens, and cuts each token to
// its first stem runes (0 keeps whole words) (R18).
func Normalize(msg string, stem int) map[string]bool {
	s := stripAccents(strings.ToLower(splitCamelCase(msg)))
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, s)
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		if stopwords[w] {
			continue
		}
		r := []rune(w)
		if len(r) <= 1 {
			continue
		}
		if stem > 0 && len(r) > stem {
			w = string(r[:stem])
		}
		out[w] = true
	}
	return out
}

// ExtractEntities extracts code identifiers (backtick spans, snake_case,
// CamelCase, dotted symbols) and structured IDs (R10, T-G1, CUJ-7) from msg
// so paraphrases sharing technical entities align while distinct findings with
// disjoint entities stay separated.
func ExtractEntities(msg string) map[string]bool {
	out := map[string]bool{}
	addIdent := func(raw string) {
		lp := strings.Trim(strings.ToLower(stripAccents(raw)), ".-_")
		if len(lp) < 2 || stopwords[lp] {
			return
		}
		out[lp] = true
		if i := strings.LastIndex(lp, "."); i >= 0 {
			leaf := lp[i+1:]
			if len(leaf) >= 3 && !stopwords[leaf] {
				out[leaf] = true
			}
		}
	}
	for _, m := range reSpan.FindAllStringSubmatch(msg, -1) {
		for _, part := range reEntitySplit.Split(strings.TrimSpace(m[1]), -1) {
			addIdent(part)
		}
	}
	for _, m := range reCodeIdent.FindAllString(msg, -1) {
		addIdent(m)
	}
	for _, m := range reReqID.FindAllString(msg, -1) {
		out[strings.ToLower(m)] = true
	}
	return out
}

func matchFeatures(msg string, stem int) map[string]bool {
	toks := Normalize(msg, stem)
	ents := ExtractEntities(msg)
	out := make(map[string]bool, len(toks)+len(ents))
	for t := range toks {
		out["t:"+t] = true
	}
	for e := range ents {
		out["e:"+e] = true
	}
	return out
}

// Sim is the Jaccard similarity over the normalized stemmed tokens and
// extracted entities of a and b (R18).
func Sim(a, b string, stem int) float64 {
	fa, fb := matchFeatures(a, stem), matchFeatures(b, stem)
	if len(fa) == 0 && len(fb) == 0 {
		return 0
	}
	inter := 0
	for k := range fa {
		if fb[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(fa)+len(fb)-inter)
}

// Region holds when both scopes share the heading and, when both carry lines,
// their gap is at most gap lines (R18).
func Region(a, b Scope, gap int) bool {
	if strings.TrimSpace(a.Heading) != strings.TrimSpace(b.Heading) {
		return false
	}
	if len(a.Lines) != 2 || len(b.Lines) != 2 {
		return true
	}
	return max(0, max(a.Lines[0], b.Lines[0])-min(a.Lines[1], b.Lines[1])) <= gap
}
