package registry

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

const (
	DefaultToolSearchLimit = 10
	TierAll                = "all"

	catalogBM25K1 = 1.2
	catalogBM25B  = 0.75

	weightToolName  = 4.0
	weightToolCat   = 2.5
	weightToolParam = 2.0
	weightToolDesc  = 1.0
	weightParamDesc = 0.5

	bonusExactName     = 10.0
	bonusSubstringName = 3.0
	bonusExactCategory = 2.0
)

func init() {
	Default().RegisterCatalogTool()
}

// ToolSearchOptions configures catalog search over registered MCP tools.
type ToolSearchOptions struct {
	Limit int
	Tier  string
}

// ToolSearchMatch is a single ranked tool returned by Search.
type ToolSearchMatch struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Category    string           `json:"category"`
	Tier        string           `json:"tier"`
	Score       float64          `json:"score"`
	InputSchema *InputSchema     `json:"input_schema,omitempty"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
}

// ToolSearchResult is the tools-search/1.0 payload for tb tools search and tb_tools_search.
type ToolSearchResult struct {
	Query      string            `json:"query"`
	Tier       string            `json:"tier"`
	TotalTools int               `json:"total_tools"`
	Matched    int               `json:"matched"`
	Matches    []ToolSearchMatch `json:"matches"`
}

// RegisterCatalogTool registers tb_tools_search bound to r.
func (r *Registry) RegisterCatalogTool() {
	r.Register(&Tool{
		Name:        "tb_tools_search",
		Description: "Searches the MCP tool catalog by name, description, category, stability tier, or parameter names and returns matching tools with input schemas on demand",
		InputSchema: &InputSchema{
			Type: "object",
			Properties: map[string]Property{
				"query": {Type: "string", Description: "Search query matching tool names, descriptions, categories, tiers, or parameter names"},
				"limit": {Type: "integer", Description: "Maximum matching tools to return", Default: DefaultToolSearchLimit},
				"tier": {
					Type:        "string",
					Description: "Filter by stability tier: all, stable, or experimental",
					Default:     TierAll,
					Enum:        []string{TierAll, TierStable, TierExperimental},
				},
			},
			Required: []string{"query"},
		},
		Handler: func(_ context.Context, args map[string]any) (any, error) {
			return r.Search(StringArg(args, "query"), ToolSearchOptions{
				Limit: IntArg(args, "limit", DefaultToolSearchLimit),
				Tier:  StringArg(args, "tier"),
			})
		},
	})
}

// NormalizeTierFilter validates a catalog search tier filter.
func NormalizeTierFilter(raw string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(raw))
	switch t {
	case "", TierAll:
		return TierAll, nil
	case TierStable, TierExperimental:
		return t, nil
	default:
		return "", &envelope.ReasonError{
			Reason: "usage",
			Err:    fmt.Errorf("invalid tier %q (use %s, %s, or %s)", raw, TierAll, TierStable, TierExperimental),
		}
	}
}

// ToolCategory derives the tool family/category from its namespaced name.
func ToolCategory(name string) string {
	trimmed := strings.TrimPrefix(name, "tb_")
	if trimmed == name || trimmed == "" {
		return "other"
	}
	switch trimmed {
	case "version":
		return "core"
	case "run":
		return "sandbox"
	}
	if head, _, ok := strings.Cut(trimmed, "_"); ok && head != "" {
		return head
	}
	return trimmed
}

type catalogDoc struct {
	tool     *Tool
	category string
	tf       map[string]float64
	length   float64
}

// Search ranks registered tools deterministically using pure-Go BM25F over
// tool name, category/tier, parameter names, and descriptions.
func (r *Registry) Search(query string, opts ToolSearchOptions) (*ToolSearchResult, error) {
	qTrim := strings.TrimSpace(query)
	if qTrim == "" {
		return nil, &envelope.ReasonError{Reason: "usage", Err: fmt.Errorf("query is required")}
	}
	tier, err := NormalizeTierFilter(opts.Tier)
	if err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit < 0 {
		return nil, &envelope.ReasonError{Reason: "usage", Err: fmt.Errorf("limit must be >= 0 (got %d)", limit)}
	}
	if limit == 0 {
		limit = DefaultToolSearchLimit
	}

	candidates := r.filteredTools(tier)
	docs, df, avgLen := buildCatalogIndex(candidates)
	qLower := strings.ToLower(qTrim)
	qTerms := uniqueCatalogTerms(tokenizeCatalog(qTrim))

	n := float64(len(docs))
	idf := make(map[string]float64, len(qTerms))
	for _, term := range qTerms {
		f := float64(df[term])
		idf[term] = math.Log((n-f+0.5)/(f+0.5) + 1.0)
	}

	scored := make([]ToolSearchMatch, 0, len(docs))
	for i := range docs {
		score := scoreCatalogDoc(&docs[i], qLower, qTerms, idf, avgLen)
		if score <= 0 {
			continue
		}
		t := docs[i].tool
		schema := t.InputSchema
		if schema == nil {
			schema = &InputSchema{Type: "object", Properties: map[string]Property{}}
		}
		scored = append(scored, ToolSearchMatch{
			Name:        t.Name,
			Description: oneLine(t.Description),
			Category:    docs[i].category,
			Tier:        t.Tier,
			Score:       roundScore(score),
			InputSchema: schema,
			Annotations: t.Annotations,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].Name < scored[j].Name
	})

	matched := len(scored)
	if len(scored) > limit {
		scored = scored[:limit]
	}

	return &ToolSearchResult{
		Query:      qTrim,
		Tier:       tier,
		TotalTools: len(candidates),
		Matched:    matched,
		Matches:    scored,
	}, nil
}

func (r *Registry) filteredTools(tier string) []*Tool {
	all := r.List()
	if tier == TierAll {
		return all
	}
	out := make([]*Tool, 0, len(all))
	for _, t := range all {
		if t.Tier == tier {
			out = append(out, t)
		}
	}
	return out
}

func buildCatalogIndex(tools []*Tool) (docs []catalogDoc, df map[string]int, avgLen float64) {
	docs = make([]catalogDoc, len(tools))
	df = make(map[string]int)
	totalLen := 0.0

	for i, t := range tools {
		cat := ToolCategory(t.Name)
		tf := make(map[string]float64)
		addWeightedTokens(tf, t.Name, weightToolName)
		addWeightedTokens(tf, cat, weightToolCat)
		addWeightedTokens(tf, t.Tier, weightToolCat)
		addWeightedTokens(tf, t.Description, weightToolDesc)

		if t.InputSchema != nil && len(t.InputSchema.Properties) > 0 {
			keys := make([]string, 0, len(t.InputSchema.Properties))
			for k := range t.InputSchema.Properties {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				addWeightedTokens(tf, k, weightToolParam)
				addWeightedTokens(tf, t.InputSchema.Properties[k].Description, weightParamDesc)
			}
		}

		length := 0.0
		for term, w := range tf {
			length += w
			df[term]++
		}
		totalLen += length
		docs[i] = catalogDoc{tool: t, category: cat, tf: tf, length: length}
	}

	if len(docs) > 0 {
		avgLen = totalLen / float64(len(docs))
	}
	if avgLen <= 0 {
		avgLen = 1.0
	}
	return docs, df, avgLen
}

func scoreCatalogDoc(doc *catalogDoc, qLower string, qTerms []string, idf map[string]float64, avgLen float64) float64 {
	bm25 := 0.0
	for _, term := range qTerms {
		tf := doc.tf[term]
		if tf <= 0 {
			continue
		}
		denom := tf + catalogBM25K1*(1.0-catalogBM25B+catalogBM25B*(doc.length/avgLen))
		bm25 += idf[term] * (tf * (catalogBM25K1 + 1.0)) / denom
	}

	nameLower := strings.ToLower(doc.tool.Name)
	bonus := 0.0
	switch {
	case nameLower == qLower:
		bonus += bonusExactName
	case strings.Contains(nameLower, qLower):
		bonus += bonusSubstringName
	}
	if doc.category == qLower {
		bonus += bonusExactCategory
	}
	return bm25 + bonus
}

func addWeightedTokens(tf map[string]float64, text string, weight float64) {
	for _, tok := range tokenizeCatalog(text) {
		tf[tok] += weight
	}
}

func tokenizeCatalog(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) == 0 {
			return
		}
		out = append(out, strings.ToLower(string(cur)))
		cur = cur[:0]
	}
	var prev rune
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			prev = 0
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) && unicode.IsLower(prev) {
			flush()
		}
		cur = append(cur, r)
		prev = r
	}
	flush()
	return out
}

func uniqueCatalogTerms(tokens []string) []string {
	seen := make(map[string]bool, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
