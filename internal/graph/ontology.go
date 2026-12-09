package graph

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/vault"
)

// Lightweight concept ontology node and edge types (docs/pesquisa/ontologia.md §§1–2).
const (
	NodeConcept    NodeType = "concept"
	EdgeRepresents EdgeType = "represents"
)

// LexicalHit flattens a Node with optional alias-expansion provenance so
// non-expanded lexical hits marshal identically to Node (omitempty).
type LexicalHit struct {
	Node
	MatchedAlias   string `json:"matched_alias,omitempty"`
	MatchedConcept string `json:"matched_concept,omitempty"`
}

// SearchLexical returns flattened lexical hits with optional alias-expansion
// metadata (MatchedAlias / MatchedConcept) populated when a hit came from a
// concept note's aliases or represents edges.
func (s *Store) SearchLexical(query string, limit int) []LexicalHit {
	hits := s.SearchRanked(query, limit)
	if len(hits) == 0 {
		return nil
	}
	out := make([]LexicalHit, len(hits))
	for i := range hits {
		out[i] = LexicalHit{
			Node:           hits[i].Node,
			MatchedAlias:   hits[i].MatchedAlias,
			MatchedConcept: hits[i].MatchedConcept,
		}
	}
	return out
}

func isConceptNote(n *vault.GraphNote) bool {
	return n != nil && strings.EqualFold(strings.TrimSpace(n.Type), string(NodeConcept))
}

func vaultNodeID(n *vault.GraphNote) string {
	if isConceptNote(n) {
		return "concept:" + n.Path
	}
	return "note:" + n.Path
}

// indexConceptNote emits a NodeConcept and converts its wikilinks, Markdown
// links, backtick mentions, frontmatter refs, and authoritative source into
// deduplicated EdgeRepresents edges.
func indexConceptNote(
	n *vault.GraphNote,
	noteIDByPath map[string]string,
	nodes map[string]Node,
	edges *[]Edge,
) {
	id := vaultNodeID(n)
	var meta *ConceptMeta
	if len(n.Aliases) > 0 || n.Authoritative {
		meta = &ConceptMeta{
			Aliases:       append([]string(nil), n.Aliases...),
			Authoritative: n.Authoritative,
		}
	}
	nodes[id] = Node{
		ID:          id,
		Type:        NodeConcept,
		Path:        n.File,
		Title:       n.Title,
		Source:      n.Source,
		Confidence:  n.Confidence,
		ConceptMeta: meta,
	}
	appendVaultHeadingsAndTags(id, n, nodes, edges)

	var reps []Edge
	for _, l := range n.Links {
		target := resolveVaultLinkTarget(l, noteIDByPath)
		if target == "" || target == id {
			continue
		}
		reps = append(reps, Edge{
			SourceID: id, TargetID: target, Type: EdgeRepresents,
			Source: "extracted", Confidence: 0.9,
		})
	}
	for _, ref := range n.Refs {
		if target := conceptRefTarget(ref, n.File, noteIDByPath); target != "" && target != id {
			reps = append(reps, Edge{
				SourceID: id, TargetID: target, Type: EdgeRepresents,
				Source: "extracted", Confidence: 0.9,
			})
		}
	}
	if n.AuthoritativeSource != "" {
		if target := conceptRefTarget(n.AuthoritativeSource, n.File, noteIDByPath); target != "" && target != id {
			reps = append(reps, Edge{
				SourceID: id, TargetID: target, Type: EdgeRepresents,
				Source: "extracted", Confidence: 0.95,
			})
		}
	}
	for _, e := range docLinkEdges(id, n.File, collectMDLinks(n.Body)) {
		e.Type = EdgeRepresents
		reps = append(reps, e)
	}
	for _, e := range docMentionEdges(id, n.Body) {
		e.Type = EdgeRepresents
		reps = append(reps, e)
	}
	*edges = append(*edges, dedupeRepresentsEdges(reps)...)
}

func resolveVaultLinkTarget(l vault.GraphLink, noteIDByPath map[string]string) string {
	if l.Heading != "" {
		return "section:" + l.ToFile + "#" + slugify(l.Heading)
	}
	if id, ok := noteIDByPath[l.ToPath]; ok {
		return id
	}
	return "note:" + l.ToPath
}

var knownNodeIDPrefixes = []string{
	"file:", "func:", "pkg:", "class:", "section:", "component:",
	"hook:", "route:", "playbook:", "note:", "concept:", "tag:",
}

func hasKnownNodePrefix(s string) bool {
	for _, p := range knownNodeIDPrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func conceptRefTarget(raw, noteFile string, noteIDByPath map[string]string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "`")
	if strings.HasPrefix(s, "[[") && strings.HasSuffix(s, "]]") {
		s = strings.TrimSpace(s[2 : len(s)-2])
		if i := strings.IndexByte(s, '|'); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
		if i := strings.IndexByte(s, '#'); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
	}
	if s == "" {
		return ""
	}
	if hasKnownNodePrefix(s) {
		return s
	}
	if id, ok := lookupVaultRef(s, noteIDByPath); ok {
		return id
	}
	if looksLikePath(s) {
		if strings.HasPrefix(s, "../") {
			return "file:" + normalizeRelPath(noteFile, s)
		}
		return "file:" + filepath.ToSlash(strings.TrimPrefix(s, "./"))
	}
	return "sym:" + s
}

func lookupVaultRef(ref string, noteIDByPath map[string]string) (string, bool) {
	trimmed := strings.TrimSuffix(filepath.ToSlash(ref), ".md")
	if id, ok := noteIDByPath[trimmed]; ok {
		return id, true
	}
	var matches []string
	for p, id := range noteIDByPath {
		if strings.EqualFold(p, trimmed) || strings.EqualFold(filepath.Base(p), trimmed) {
			matches = append(matches, id)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return "", false
}

// dedupeRepresentsEdges keeps the highest-confidence EdgeRepresents per
// (SourceID, TargetID) pair in deterministic order.
func dedupeRepresentsEdges(edges []Edge) []Edge {
	best := make(map[string]int, len(edges))
	out := make([]Edge, 0, len(edges))
	for _, e := range edges {
		if e.TargetID == "" || e.TargetID == e.SourceID {
			continue
		}
		key := e.SourceID + "->" + e.TargetID
		if idx, exists := best[key]; exists {
			if e.Confidence > out[idx].Confidence {
				out[idx] = e
			}
			continue
		}
		best[key] = len(out)
		out = append(out, e)
	}
	return out
}

// resolveRepresentsCandidate deterministically picks the best target node for
// a concept's symbolic reference, preferring code symbols over files and docs.
func resolveRepresentsCandidate(nodes map[string]Node, cands []string) string {
	bestID := cands[0]
	bestRank := representsTypeRank(nodes[bestID].Type)
	for _, id := range cands[1:] {
		r := representsTypeRank(nodes[id].Type)
		if r > bestRank || (r == bestRank && id < bestID) {
			bestID, bestRank = id, r
		}
	}
	return bestID
}

func representsTypeRank(t NodeType) int {
	switch t {
	case NodeFunction, NodeClass, NodeComponent, NodeHook, NodeRoute:
		return 5
	case NodeFile:
		return 4
	case NodePackage:
		return 3
	case NodeConcept, NodeNote, NodePlaybook:
		return 2
	default:
		return 1
	}
}

// resolveConceptAliasIDs resolves a query matching a concept node's alias
// (case-insensitive) for tb graph explain / path.
func (s *Store) resolveConceptAliasIDs(q string) []string {
	var ids []string
	for i := range s.index.Nodes {
		n := &s.index.Nodes[i]
		if n.Type != NodeConcept {
			continue
		}
		for _, a := range n.NodeAliases() {
			if strings.EqualFold(strings.TrimSpace(a), q) {
				ids = append(ids, n.ID)
				break
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// Deterministic pure-Go alias query expansion (docs/pesquisa/ontologia.md §2).
const (
	aliasExpandedWeight   = 0.75
	aliasConceptBaseBoost = 1.5
	aliasRepresentsBoost  = 0.8
	aliasAuthBonus        = 0.5
)

type conceptMatch struct {
	conceptID     string
	conceptTitle  string
	matchedAlias  string // empty when matched literally by title
	trigger       string
	exact         bool
	authoritative bool
}

type representedHit struct {
	conceptID     string
	matchedAlias  string
	exact         bool
	authoritative bool
	confidence    float64
}

type expandedTermInfo struct {
	conceptID    string
	matchedAlias string
}

type conceptExpansion struct {
	matchedConcepts    map[string]conceptMatch
	representedTargets map[string]representedHit
	extraTerms         map[string]expandedTermInfo
	extraTermList      []string
}

func expandConceptQuery(idx *Index, q string, qTerms []string) *conceptExpansion {
	if idx == nil || len(qTerms) == 0 {
		return nil
	}
	var concepts []Node
	for i := range idx.Nodes {
		if idx.Nodes[i].Type == NodeConcept {
			concepts = append(concepts, idx.Nodes[i])
		}
	}
	if len(concepts) == 0 {
		return nil
	}
	sort.Slice(concepts, func(i, j int) bool { return concepts[i].ID < concepts[j].ID })

	qSet := make(map[string]bool, len(qTerms))
	for _, t := range qTerms {
		qSet[t] = true
	}

	exp := &conceptExpansion{
		matchedConcepts:    map[string]conceptMatch{},
		representedTargets: map[string]representedHit{},
		extraTerms:         map[string]expandedTermInfo{},
	}

	for i := range concepts {
		c := &concepts[i]
		cm, ok := matchConceptNode(c, q, qSet)
		if !ok {
			continue
		}
		exp.matchedConcepts[c.ID] = cm
		exp.collectTerms(c, cm, qSet)
	}
	if len(exp.matchedConcepts) == 0 {
		return nil
	}
	exp.collectRepresentsTargets(idx.Edges)
	sort.Strings(exp.extraTermList)
	return exp
}

func matchConceptNode(c *Node, q string, qSet map[string]bool) (conceptMatch, bool) {
	if ok, exact := phraseMatchesQuery(c.Title, q, qSet); ok {
		return conceptMatch{
			conceptID:     c.ID,
			conceptTitle:  c.Title,
			trigger:       c.Title,
			exact:         exact,
			authoritative: c.IsAuthoritative(),
		}, true
	}
	var best conceptMatch
	found := false
	for _, alias := range c.NodeAliases() {
		a := strings.TrimSpace(alias)
		if a == "" {
			continue
		}
		ok, exact := phraseMatchesQuery(a, q, qSet)
		if !ok {
			continue
		}
		cand := conceptMatch{
			conceptID:     c.ID,
			conceptTitle:  c.Title,
			matchedAlias:  a,
			trigger:       a,
			exact:         exact,
			authoritative: c.IsAuthoritative(),
		}
		if !found || (cand.exact && !best.exact) {
			best, found = cand, true
		}
	}
	return best, found
}

func phraseMatchesQuery(phrase, q string, qSet map[string]bool) (matched, exact bool) {
	p := strings.ToLower(strings.TrimSpace(phrase))
	if p == "" {
		return false, false
	}
	if p == q {
		return true, true
	}
	terms := uniqueTerms(tokenize(phrase))
	if len(terms) == 0 {
		return false, false
	}
	for _, t := range terms {
		if !qSet[t] {
			return false, false
		}
	}
	return true, false
}

func (e *conceptExpansion) collectTerms(c *Node, cm conceptMatch, qSet map[string]bool) {
	addPhrase := func(phrase, label string) {
		tokens := uniqueTerms(tokenize(phrase))
		for _, tok := range tokens {
			if len(tokens) > 1 && len(tok) < 3 {
				continue
			}
			if qSet[tok] {
				continue
			}
			if _, exists := e.extraTerms[tok]; exists {
				continue
			}
			e.extraTerms[tok] = expandedTermInfo{conceptID: c.ID, matchedAlias: label}
			e.extraTermList = append(e.extraTermList, tok)
		}
	}
	if cm.matchedAlias != "" {
		addPhrase(c.Title, cm.matchedAlias)
	}
	for _, alias := range c.NodeAliases() {
		a := strings.TrimSpace(alias)
		if a == "" {
			continue
		}
		label := cm.matchedAlias
		if label == "" {
			label = a
		}
		addPhrase(a, label)
	}
}

func (e *conceptExpansion) collectRepresentsTargets(edges []Edge) {
	for i := range edges {
		ed := &edges[i]
		if ed.Type != EdgeRepresents {
			continue
		}
		cm, ok := e.matchedConcepts[ed.SourceID]
		if !ok {
			continue
		}
		cand := representedHit{
			conceptID:     cm.conceptID,
			matchedAlias:  cm.trigger,
			exact:         cm.exact,
			authoritative: cm.authoritative,
			confidence:    ed.Confidence,
		}
		if prev, exists := e.representedTargets[ed.TargetID]; exists {
			if !betterRepresentedHit(cand, prev) {
				continue
			}
		}
		e.representedTargets[ed.TargetID] = cand
	}
}

func betterRepresentedHit(a, b representedHit) bool {
	if a.authoritative != b.authoritative {
		return a.authoritative
	}
	if a.exact != b.exact {
		return a.exact
	}
	if a.confidence != b.confidence {
		return a.confidence > b.confidence
	}
	return a.conceptID < b.conceptID
}

type expansionOutcome struct {
	tier           int
	score          float64
	matchedAlias   string
	matchedConcept string
	include        bool
}

// applyConceptExpansion augments a node's literal score/tier with deterministic
// concept alias expansion and EdgeRepresents boosts. Returns include=false if
// the node matched neither literally nor via concept expansion.
func (e *conceptExpansion) apply(
	nd *Node,
	docTF map[string]float64,
	docLen, avgLen float64,
	extraIDF map[string]float64,
	litTier int,
	litScore float64,
	litMatched bool,
) expansionOutcome {
	res := expansionOutcome{tier: litTier, score: litScore, include: litMatched}
	e.applyExpandedTerms(&res, docTF, docLen, avgLen, extraIDF)
	e.applyMatchedConcept(&res, nd.ID, litScore)
	e.applyRepresentedTarget(&res, nd.ID, litTier, litMatched)
	return res
}

func (e *conceptExpansion) applyExpandedTerms(
	res *expansionOutcome,
	docTF map[string]float64,
	docLen, avgLen float64,
	extraIDF map[string]float64,
) {
	expScore := 0.0
	bestTermScore := 0.0
	var bestTermInfo expandedTermInfo
	for _, t := range e.extraTermList {
		f := docTF[t]
		if f == 0 {
			continue
		}
		norm := 1 - bm25B + bm25B*docLen/avgLen
		termScore := extraIDF[t] * f * (bm25K1 + 1) / (f + bm25K1*norm)
		expScore += termScore
		if termScore > bestTermScore {
			bestTermScore = termScore
			bestTermInfo = e.extraTerms[t]
		}
	}
	if expScore <= 0 {
		return
	}
	res.score += aliasExpandedWeight * expScore
	if !res.include {
		res.include = true
		res.matchedAlias = bestTermInfo.matchedAlias
		res.matchedConcept = bestTermInfo.conceptID
	}
}

func (e *conceptExpansion) applyMatchedConcept(res *expansionOutcome, id string, litScore float64) {
	cm, ok := e.matchedConcepts[id]
	if !ok {
		return
	}
	res.include = true
	boost := aliasConceptBaseBoost
	if cm.authoritative {
		boost += aliasAuthBonus
	}
	// Base matched-concept score on literal match + concept/authoritative
	// boost so a rarer concept title cannot outrank an authoritative one
	// via self-IDF on its own expanded title.
	res.score = litScore + boost
	if cm.exact && res.tier < tierExact {
		res.tier = tierExact
	} else if res.tier < tierSubstring {
		res.tier = tierSubstring
	}
	if cm.matchedAlias != "" {
		res.matchedAlias = cm.matchedAlias
		res.matchedConcept = cm.conceptID
	}
}

func (e *conceptExpansion) applyRepresentedTarget(res *expansionOutcome, id string, litTier int, litMatched bool) {
	rep, ok := e.representedTargets[id]
	if !ok {
		return
	}
	res.include = true
	conf := rep.confidence
	if conf <= 0 {
		conf = 0.75
	}
	boost := aliasRepresentsBoost * conf
	if rep.authoritative {
		boost += aliasAuthBonus
	}
	res.score += boost
	if rep.exact && res.tier < tierSubstring {
		res.tier = tierSubstring
	}
	if !litMatched || (litTier < tierSubstring && rep.exact) {
		res.matchedAlias = rep.matchedAlias
		res.matchedConcept = rep.conceptID
	}
}
