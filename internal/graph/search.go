package graph

import (
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// BM25 parameters (Robertson/Zaragoza defaults).
const (
	bm25K1 = 1.2
	bm25B  = 0.75

	// Field weights (BM25F-lite): a term in the title counts more than the
	// same term in the path or package.
	weightTitle       = 3.0
	weightDescription = 2.0
	weightPath        = 1.0
	weightPackage     = 1.0

	// Doc-noise dampening (dogfood #8, #20): keep code symbols ahead of
	// duplicated translation docs and doc sections on non-doc queries while
	// leaving code node scores unchanged (1.0).
	weightDocSection       = 0.35
	weightDocFile          = 0.55
	weightMirrorDocSection = 0.15
	weightMirrorDocFile    = 0.25
)

// Ranking tiers, highest first. Within a tier hits are ordered by BM25 score,
// then by node ID.
const (
	tierTerms     = iota // only BM25 term matches
	tierSubstring        // query is a substring of title/path/package/ID
	tierExact            // title equals the query (case-insensitive)
)

// SearchHit is one ranked node. The semantic/hybrid fields are omitempty so
// a lexical hit marshals exactly as before vectors existed (acceptance 8).
type SearchHit struct {
	Node  Node
	Score float64
	tier  int

	Lines          string   `json:"lines,omitempty"`
	ScoreSemantic  *float64 `json:"score_semantic,omitempty"`
	RankLexical    *int     `json:"rank_lexical,omitempty"`
	RankSemantic   *int     `json:"rank_semantic,omitempty"`
	ScoreFused     *float64 `json:"score_fused,omitempty"`
	MatchedAlias   string   `json:"matched_alias,omitempty"`
	MatchedConcept string   `json:"matched_concept,omitempty"`
}

type searchStats struct {
	idx      *Index
	nodes    int
	docs     []map[string]float64
	lengths  []float64
	avgLen   float64
	df       map[string]int
	haystack []string
}

var (
	searchCacheMu sync.Mutex
	searchCache   *searchStats
)

// See SearchRanked for the ranking rules.
func (s *Store) Search(query string, limit int) []Node {
	hits := s.SearchRanked(query, limit)
	if len(hits) == 0 {
		return nil
	}
	out := make([]Node, len(hits))
	for i := range hits {
		out[i] = hits[i].Node
	}
	return out
}

// SearchRanked ranks nodes by tier, then by BM25 over title/path/package
// tokens (camelCase, snake_case and path separators are split; multi-word
// queries match any term). Tiers, highest first: title equal to the query,
// query contained as a substring of title/path/package/ID (what the old
// search matched), BM25 term match only. Ties are broken by node ID so
// results are deterministic.
func (s *Store) SearchRanked(query string, limit int) []SearchHit {
	s.mu.RLock()
	idx := s.index
	s.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 || idx == nil || len(idx.Nodes) == 0 {
		return nil
	}
	st := statsFor(idx)
	qTerms := uniqueTerms(tokenize(query))
	n := float64(len(idx.Nodes))
	idf := computeIDFs(qTerms, st.df, n)
	exp := expandConceptQuery(idx, q, qTerms)
	var extraIDF map[string]float64
	if exp != nil && len(exp.extraTermList) > 0 {
		extraIDF = computeIDFs(exp.extraTermList, st.df, n)
	}
	docFocused := isDocFocusedQuery(q, qTerms)
	localized := isLocalizedQuery(query, q, qTerms)

	var hits []SearchHit
	for i := range idx.Nodes {
		hit, ok := scoreSearchNode(&idx.Nodes[i], i, q, qTerms, st, idf, exp, extraIDF, docFocused, localized)
		if ok {
			hits = append(hits, hit)
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		ha, hb := &hits[a], &hits[b]
		if ha.tier != hb.tier {
			return ha.tier > hb.tier
		}
		if ha.Score != hb.Score {
			return ha.Score > hb.Score
		}
		return ha.Node.ID < hb.Node.ID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// statsFor returns term statistics for idx, reusing the last computed set
// when it belongs to the same index. Indexes are replaced, not mutated, on
// Load/Rebuild; the node count guards against in-place appends.
func statsFor(idx *Index) *searchStats {
	searchCacheMu.Lock()
	defer searchCacheMu.Unlock()
	if c := searchCache; c != nil && c.idx == idx && c.nodes == len(idx.Nodes) {
		return c
	}
	st := &searchStats{
		idx:      idx,
		nodes:    len(idx.Nodes),
		docs:     make([]map[string]float64, len(idx.Nodes)),
		lengths:  make([]float64, len(idx.Nodes)),
		df:       map[string]int{},
		haystack: make([]string, len(idx.Nodes)),
	}
	var total float64
	for i := range idx.Nodes {
		nd := &idx.Nodes[i]
		tf, l := weightedTermFreqs(nd)
		st.docs[i], st.lengths[i] = tf, l
		hay := nd.Title + " " + nd.Path + " " + nd.Package + " " + nd.ID
		if desc := nd.NodeDescription(); desc != "" {
			hay += " " + desc
		}
		st.haystack[i] = strings.ToLower(hay)
		total += l
		for t := range tf {
			st.df[t]++
		}
	}
	st.avgLen = total / float64(len(idx.Nodes))
	if st.avgLen == 0 {
		st.avgLen = 1
	}
	searchCache = st
	return st
}

func weightedTermFreqs(n *Node) (tf map[string]float64, length float64) {
	tf = map[string]float64{}
	add := func(text string, w float64) {
		for _, t := range tokenize(text) {
			tf[t] += w
			length += w
		}
	}
	add(n.Title, weightTitle)
	if desc := n.NodeDescription(); desc != "" {
		add(desc, weightDescription)
	}
	add(n.Path, weightPath)
	add(n.Package, weightPackage)
	return tf, length
}

// tokenize lowercases text and splits it on runs that are not letters, digits
// or combining marks, and on camelCase / letter-digit boundaries. A word that
// splits into several parts is also emitted whole, so "numeroBr" yields
// "numerobr", "numero" and "br".
func tokenize(text string) []string {
	var out []string
	for _, word := range strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}) {
		parts := splitCamel(word)
		if len(parts) > 1 {
			out = append(out, strings.ToLower(word))
		}
		for _, p := range parts {
			out = append(out, strings.ToLower(p))
		}
	}
	return out
}

// splitCamel splits "parseHTTPRequest2x" into ["parse", "HTTP", "Request", "2", "x"].
// An upper-case run followed by a single lower-case letter is kept whole, so
// plural acronyms such as "APIs" or "IDs" are not split.
func splitCamel(word string) []string {
	rs := []rune(word)
	var parts []string
	start := 0
	for i := 1; i < len(rs); i++ {
		prev, cur := rs[i-1], rs[i]
		boundary := false
		switch {
		case unicode.IsMark(cur):
			// combining mark stays with its base letter
		case unicode.IsLower(prev) && unicode.IsUpper(cur):
			boundary = true
		case unicode.IsUpper(prev) && unicode.IsUpper(cur) &&
			i+2 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsLower(rs[i+2]):
			boundary = true
		case unicode.IsDigit(prev) != unicode.IsDigit(cur) && !unicode.IsMark(prev):
			boundary = true
		}
		if boundary {
			parts = append(parts, string(rs[start:i]))
			start = i
		}
	}
	return append(parts, string(rs[start:]))
}

func uniqueTerms(terms []string) []string {
	seen := map[string]bool{}
	out := terms[:0]
	for _, t := range terms {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func computeIDFs(terms []string, df map[string]int, n float64) map[string]float64 {
	idf := make(map[string]float64, len(terms))
	for _, t := range terms {
		d := float64(df[t])
		idf[t] = math.Log(1 + (n-d+0.5)/(d+0.5))
	}
	return idf
}

func scoreSearchNode(
	nd *Node,
	i int,
	q string,
	qTerms []string,
	st *searchStats,
	idf map[string]float64,
	exp *conceptExpansion,
	extraIDF map[string]float64,
	docFocused, localized bool,
) (SearchHit, bool) {
	litScore := 0.0
	for _, t := range qTerms {
		f := st.docs[i][t]
		if f == 0 {
			continue
		}
		norm := 1 - bm25B + bm25B*st.lengths[i]/st.avgLen
		litScore += idf[t] * f * (bm25K1 + 1) / (f + bm25K1*norm)
	}
	litTier := tierTerms
	litMatched := true
	switch {
	case strings.EqualFold(nd.Title, q):
		litTier = tierExact
	case strings.Contains(st.haystack[i], q):
		litTier = tierSubstring
	case litScore == 0:
		litMatched = false
	}

	res := expansionOutcome{tier: litTier, score: litScore, include: litMatched}
	if exp != nil {
		res = exp.apply(nd, st.docs[i], st.lengths[i], st.avgLen, extraIDF, litTier, litScore, litMatched)
	}
	if !res.include {
		return SearchHit{}, false
	}
	tier, score := applyDocNoiseDampening(nd, res.tier, res.score, docFocused, localized)
	return SearchHit{
		Node:           *nd,
		Score:          score,
		tier:           tier,
		MatchedAlias:   res.matchedAlias,
		MatchedConcept: res.matchedConcept,
	}, true
}

func applyDocNoiseDampening(nd *Node, tier int, score float64, docFocused, localized bool) (outTier int, outScore float64) {
	mirror := isTranslationMirrorPath(nd.Path)
	switch nd.Type {
	case NodeSection:
		if mirror && !localized {
			if tier > tierTerms {
				tier = tierTerms
			}
			return tier, score * weightMirrorDocSection
		}
		if !docFocused && !localized {
			if tier > tierTerms {
				tier = tierTerms
			}
			return tier, score * weightDocSection
		}
	case NodeFile:
		if !isDocFilePath(nd.Path) {
			return tier, score
		}
		if mirror && !localized {
			if tier > tierTerms {
				tier = tierTerms
			}
			return tier, score * weightMirrorDocFile
		}
		if !docFocused && !localized {
			return tier, score * weightDocFile
		}
	}
	return tier, score
}

var (
	translationLangCodes = map[string]bool{
		"pt": true, "es": true, "fr": true, "de": true, "it": true,
		"ja": true, "ko": true, "zh": true, "ru": true, "nl": true,
		"pl": true, "tr": true, "uk": true, "vi": true, "id": true,
		"ar": true, "he": true, "sv": true, "da": true, "fi": true,
		"no": true, "cs": true, "en": true,
	}
	docQueryTerms = map[string]bool{
		"doc": true, "docs": true, "readme": true, "changelog": true,
		"adr": true, "spec": true, "specs": true, "guide": true,
		"guides": true, "manual": true, "tutorial": true,
		"license": true, "contributing": true, "security": true,
	}
	localizedQueryTerms = map[string]bool{
		"barramento": true, "grafo": true, "busca": true, "arquitetura": true,
		"guia": true, "resumo": true, "comandos": true, "codigo": true,
		"codigos": true, "saida": true, "configuracao": true, "instalacao": true,
		"documentacao": true, "traducao": true, "memoria": true, "seguranca": true,
		"decisao": true, "como": true, "para": true, "sobre": true,
	}
)

// isTranslationMirrorPath reports whether p is under a translated docs mirror
// such as docs/pt-BR/... or docs/es/... (BCP-47 locale segment right under docs/).
func isTranslationMirrorPath(p string) bool {
	if p == "" {
		return false
	}
	slash := strings.ToLower(filepath.ToSlash(p))
	rest, ok := strings.CutPrefix(slash, "docs/")
	if !ok {
		return false
	}
	seg, _, hasSlash := strings.Cut(rest, "/")
	if !hasSlash || seg == "" {
		return false
	}
	lang, region, hasDash := strings.Cut(seg, "-")
	if !translationLangCodes[lang] {
		return false
	}
	if !hasDash {
		return true
	}
	return len(region) >= 2 && len(region) <= 4 && isASCIIAlphaNum(region)
}

func isASCIIAlphaNum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func isDocFilePath(p string) bool {
	if p == "" {
		return false
	}
	slash := strings.ToLower(filepath.ToSlash(p))
	if strings.HasPrefix(slash, "docs/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(slash)) {
	case ".md", ".mdx", ".html", ".htm", ".txt":
		return true
	default:
		return false
	}
}

func isDocFocusedQuery(lowerQ string, qTerms []string) bool {
	for _, marker := range []string{"docs/", ".md", ".mdx", ".html", ".txt", "section:"} {
		if strings.Contains(lowerQ, marker) {
			return true
		}
	}
	for _, t := range qTerms {
		if docQueryTerms[t] {
			return true
		}
	}
	return false
}

func isLocalizedQuery(rawQuery, lowerQ string, qTerms []string) bool {
	for _, r := range rawQuery {
		if r > 127 && (unicode.IsLetter(r) || unicode.IsMark(r)) {
			return true
		}
	}
	for _, marker := range []string{"pt-br", "pt_br", "docs/pt", "zh-cn", "zh-tw", "es-mx"} {
		if strings.Contains(lowerQ, marker) {
			return true
		}
	}
	for _, t := range qTerms {
		if localizedQueryTerms[t] {
			return true
		}
	}
	return false
}
