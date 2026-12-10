package registry

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/graph"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
	"github.com/leonardo-moraes360/toolbelt/internal/stack"
	"github.com/leonardo-moraes360/toolbelt/internal/vault"
	"github.com/leonardo-moraes360/toolbelt/internal/vecsearch"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

const (
	ResponseFormatConcise  = "concise"
	ResponseFormatDetailed = "detailed"

	conciseMaxReasonRunes  = 180
	conciseMaxSnippetRunes = 80
	conciseMaxMessageRunes = 140
	conciseMaxNeighbors    = 10
	conciseMaxFindings     = 15
	conciseMaxViolations   = 10
	conciseMaxTags         = 5
)

var responseFormatProperty = Property{
	Type:        "string",
	Description: "Response detail level: concise (compact summary) or detailed (full payload)",
	Default:     ResponseFormatDetailed,
	Enum:        []string{ResponseFormatConcise, ResponseFormatDetailed},
}

// responseFormatTools lists the read-heavy MCP tools that accept the optional
// response_format parameter.
var responseFormatTools = map[string]bool{
	"tb_graph_search":  true,
	"tb_graph_explain": true,
	"tb_graph_impact":  true,
	"tb_graph_callers": true,
	"tb_graph_deps":    true,
	"tb_mem_list":      true,
	"tb_vault_list":    true,
	"tb_vault_search":  true,
	"tb_vault_refs":    true,
	"tb_verify_run":    true,
	"tb_stack":         true,
	"tb_bus_tasks":     true,
	"tb_review":        true,
	"tb_lab_list":      true,
	"tb_lab_status":    true,
	"tb_lab_run":       true,
}

// SupportsResponseFormat reports whether name accepts the response_format parameter.
func SupportsResponseFormat(name string) bool {
	return responseFormatTools[name]
}

// attachResponseFormatProperty adds response_format to a tool's schema when it
// is in responseFormatTools, preserving existing properties.
func attachResponseFormatProperty(tool *Tool) {
	if !responseFormatTools[tool.Name] {
		return
	}
	if tool.InputSchema == nil {
		tool.InputSchema = &InputSchema{Type: "object", Properties: map[string]Property{}}
	}
	if tool.InputSchema.Properties == nil {
		tool.InputSchema.Properties = map[string]Property{}
	}
	if _, exists := tool.InputSchema.Properties["response_format"]; !exists {
		tool.InputSchema.Properties["response_format"] = responseFormatProperty
	}
}

// ParseResponseFormat validates and normalizes the optional response_format arg.
// An absent or empty value defaults to "detailed". Any other non-enum value
// returns a structured usage error.
func ParseResponseFormat(args map[string]any) (string, error) {
	if args == nil {
		return ResponseFormatDetailed, nil
	}
	raw, ok := args["response_format"]
	if !ok || raw == nil {
		return ResponseFormatDetailed, nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", &envelope.ReasonError{
			Reason: "usage",
			Err:    fmt.Errorf("invalid response_format %v (use %q or %q)", raw, ResponseFormatConcise, ResponseFormatDetailed),
		}
	}
	v := strings.TrimSpace(s)
	switch v {
	case "", ResponseFormatDetailed:
		return ResponseFormatDetailed, nil
	case ResponseFormatConcise:
		return ResponseFormatConcise, nil
	default:
		return "", &envelope.ReasonError{
			Reason: "usage",
			Err:    fmt.Errorf("invalid response_format %q (use %q or %q)", s, ResponseFormatConcise, ResponseFormatDetailed),
		}
	}
}

// compactToolResult strips verbose/redundant fields from a supported tool's
// result when response_format is "concise". Detailed results are never passed here.
func compactToolResult(name string, result any) any {
	switch name {
	case "tb_graph_search", "tb_graph_impact", "tb_graph_callers", "tb_graph_deps":
		return compactGraphNodesPayload(result)
	case "tb_graph_explain":
		return compactGraphExplainPayload(result)
	case "tb_mem_list":
		return compactMemList(result)
	case "tb_vault_list":
		return compactVaultList(result)
	case "tb_vault_search":
		return compactVaultSearch(result)
	case "tb_vault_refs":
		return compactVaultRefs(result)
	case "tb_verify_run":
		return compactVerifyPayload(result)
	case "tb_stack":
		return compactStackResult(result)
	case "tb_bus_tasks":
		return compactBusTasks(result)
	case "tb_review":
		return compactReviewReport(result)
	case "tb_lab_list":
		return compactLabList(result)
	case "tb_lab_status":
		return compactLabStatus(result)
	case "tb_lab_run":
		return compactLabRun(result)
	default:
		return result
	}
}

// --- Graph compactors ---

type conciseGraphNode struct {
	ID             string         `json:"id"`
	Type           graph.NodeType `json:"type"`
	Path           string         `json:"path,omitempty"`
	Lines          string         `json:"lines,omitempty"`
	Score          *float64       `json:"score,omitempty"`
	MatchedAlias   string         `json:"matched_alias,omitempty"`
	MatchedConcept string         `json:"matched_concept,omitempty"`
}

func formatLineRange(start, end int) string {
	if start <= 0 {
		return ""
	}
	if end > start {
		return fmt.Sprintf("%d-%d", start, end)
	}
	return fmt.Sprintf("%d", start)
}

func roundScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func toConciseGraphNode(n *graph.Node) conciseGraphNode {
	return conciseGraphNode{
		ID:    n.ID,
		Type:  n.Type,
		Path:  n.Path,
		Lines: formatLineRange(n.StartLine, n.EndLine),
	}
}

func compactGraphNodesPayload(result any) any {
	m, ok := result.(map[string]any)
	if !ok {
		return result
	}
	out := copyGraphEnvelopeMeta(m)
	var nodes []conciseGraphNode
	switch raw := m["nodes"].(type) {
	case []graph.Node:
		nodes = make([]conciseGraphNode, len(raw))
		for i := range raw {
			nodes[i] = toConciseGraphNode(&raw[i])
		}
	case []graph.LexicalHit:
		nodes = make([]conciseGraphNode, len(raw))
		for i := range raw {
			cn := toConciseGraphNode(&raw[i].Node)
			cn.MatchedAlias = raw[i].MatchedAlias
			cn.MatchedConcept = raw[i].MatchedConcept
			nodes[i] = cn
		}
	case []vecsearch.Hit:
		nodes = make([]conciseGraphNode, len(raw))
		for i := range raw {
			cn := toConciseGraphNode(&raw[i].Node)
			if raw[i].Lines != "" {
				cn.Lines = raw[i].Lines
			}
			if raw[i].ScoreFused != nil {
				s := roundScore(*raw[i].ScoreFused)
				cn.Score = &s
			} else if raw[i].ScoreSemantic != nil {
				s := roundScore(*raw[i].ScoreSemantic)
				cn.Score = &s
			}
			nodes[i] = cn
		}
	default:
		return result
	}
	out["count"] = len(nodes)
	out["nodes"] = nodes
	return out
}

func copyGraphEnvelopeMeta(m map[string]any) map[string]any {
	out := map[string]any{}
	if stale, ok := m["stale"].(bool); ok {
		out["stale"] = stale
	}
	if hint, ok := m["hint"].(string); ok && hint != "" {
		out["hint"] = hint
	}
	if mode, ok := m["mode"].(string); ok && mode != "" {
		out["mode"] = mode
	}
	if sv, ok := m["stale_vectors"].(bool); ok && sv {
		out["stale_vectors"] = true
	}
	if w, ok := m["warnings"].([]string); ok && len(w) > 0 {
		out["warnings"] = w
	}
	return out
}

type conciseEdgeRef struct {
	Edge  graph.EdgeType `json:"edge"`
	ID    string         `json:"id"`
	Path  string         `json:"path,omitempty"`
	Lines string         `json:"lines,omitempty"`
}

type conciseExplanation struct {
	ID            string           `json:"id"`
	Type          graph.NodeType   `json:"type"`
	Path          string           `json:"path,omitempty"`
	Lines         string           `json:"lines,omitempty"`
	OutDegree     int              `json:"out_degree"`
	InDegree      int              `json:"in_degree"`
	Outgoing      []conciseEdgeRef `json:"outgoing"`
	Incoming      []conciseEdgeRef `json:"incoming"`
	TruncatedOut  int              `json:"truncated_out,omitempty"`
	TruncatedIn   int              `json:"truncated_in,omitempty"`
	UnresolvedOut int              `json:"unresolved_out,omitempty"`
}

func compactNeighbors(list []graph.Neighbor, existingTrunc int) (edges []conciseEdgeRef, truncated int) {
	truncated = existingTrunc
	n := len(list)
	if n > conciseMaxNeighbors {
		truncated += n - conciseMaxNeighbors
		n = conciseMaxNeighbors
	}
	edges = make([]conciseEdgeRef, n)
	for i := 0; i < n; i++ {
		nb := &list[i]
		edges[i] = conciseEdgeRef{
			Edge:  nb.Edge,
			ID:    nb.Node.ID,
			Path:  nb.Node.Path,
			Lines: formatLineRange(nb.Node.StartLine, nb.Node.EndLine),
		}
	}
	return edges, truncated
}

func compactGraphExplainPayload(result any) any {
	m, ok := result.(map[string]any)
	if !ok {
		return result
	}
	exps, ok := m["nodes"].([]graph.Explanation)
	if !ok {
		return result
	}
	out := copyGraphEnvelopeMeta(m)
	nodes := make([]conciseExplanation, len(exps))
	for i := range exps {
		e := &exps[i]
		outgoing, truncOut := compactNeighbors(e.Outgoing, e.TruncatedOut)
		incoming, truncIn := compactNeighbors(e.Incoming, e.TruncatedIn)
		nodes[i] = conciseExplanation{
			ID:            e.Node.ID,
			Type:          e.Node.Type,
			Path:          e.Node.Path,
			Lines:         formatLineRange(e.Node.StartLine, e.Node.EndLine),
			OutDegree:     e.OutDegree,
			InDegree:      e.InDegree,
			Outgoing:      outgoing,
			Incoming:      incoming,
			TruncatedOut:  truncOut,
			TruncatedIn:   truncIn,
			UnresolvedOut: e.UnresolvedOut,
		}
	}
	out["count"] = len(nodes)
	out["nodes"] = nodes
	return out
}

// --- Memory compactor ---

type conciseInvariant struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Rule      string `json:"rule"`
	Immutable bool   `json:"immutable,omitempty"`
	Retired   bool   `json:"retired,omitempty"`
}

type conciseMemList struct {
	Count      int                `json:"count"`
	Invariants []conciseInvariant `json:"invariants"`
}

func compactMemList(result any) any {
	list, ok := result.([]mem.Invariant)
	if !ok {
		return result
	}
	items := make([]conciseInvariant, len(list))
	for i := range list {
		inv := &list[i]
		items[i] = conciseInvariant{
			ID:        inv.ID,
			Category:  inv.Category,
			Rule:      inv.Rule,
			Immutable: inv.Immutable,
			Retired:   inv.Retired,
		}
	}
	return conciseMemList{Count: len(items), Invariants: items}
}

// --- Vault compactors ---

type conciseVaultNote struct {
	Path          string   `json:"path"`
	Type          string   `json:"type"`
	Status        string   `json:"status,omitempty"`
	Title         string   `json:"title"`
	Tags          []string `json:"tags,omitempty"`
	WarningsCount int      `json:"warnings_count,omitempty"`
}

type conciseVaultList struct {
	Count int                `json:"count"`
	Notes []conciseVaultNote `json:"notes"`
}

func compactVaultList(result any) any {
	var lr *vault.ListResult
	switch v := result.(type) {
	case *vault.ListResult:
		lr = v
	case vault.ListResult:
		lr = &v
	default:
		return result
	}
	if lr == nil {
		return result
	}
	notes := make([]conciseVaultNote, len(lr.Notes))
	for i := range lr.Notes {
		n := &lr.Notes[i]
		tags := n.Data.Tags
		if len(tags) > conciseMaxTags {
			tags = tags[:conciseMaxTags]
		}
		notes[i] = conciseVaultNote{
			Path:          n.Path,
			Type:          n.Type,
			Status:        n.Status,
			Title:         n.Data.Title,
			Tags:          tags,
			WarningsCount: len(n.Warnings),
		}
	}
	return conciseVaultList{Count: len(notes), Notes: notes}
}

type conciseVaultHit struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Field   string `json:"field"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty"`
}

type conciseVaultSearch struct {
	Query     string            `json:"query"`
	Count     int               `json:"count"`
	Truncated bool              `json:"truncated,omitempty"`
	Hits      []conciseVaultHit `json:"hits"`
}

func compactVaultSearch(result any) any {
	var sr *vault.SearchResult
	switch v := result.(type) {
	case *vault.SearchResult:
		sr = v
	case vault.SearchResult:
		sr = &v
	default:
		return result
	}
	if sr == nil {
		return result
	}
	hits := make([]conciseVaultHit, len(sr.Hits))
	for i := range sr.Hits {
		h := &sr.Hits[i]
		hits[i] = conciseVaultHit{
			Path:    h.Path,
			Line:    h.Line,
			Field:   h.Field,
			Title:   h.Data.Title,
			Snippet: truncateRunes(oneLine(h.Data.Snippet), conciseMaxSnippetRunes),
		}
	}
	return conciseVaultSearch{
		Query:     sr.Query,
		Count:     len(hits),
		Truncated: sr.Truncated,
		Hits:      hits,
	}
}

type conciseVaultRefMatch struct {
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Status      string   `json:"status,omitempty"`
	Title       string   `json:"title"`
	MatchedRefs []string `json:"matched_refs"`
}

type conciseVaultRefs struct {
	Paths   []string               `json:"paths"`
	Count   int                    `json:"count"`
	Matches []conciseVaultRefMatch `json:"matches"`
}

func compactVaultRefs(result any) any {
	var rr *vault.RefsResult
	switch v := result.(type) {
	case *vault.RefsResult:
		rr = v
	case vault.RefsResult:
		rr = &v
	default:
		return result
	}
	if rr == nil {
		return result
	}
	matches := make([]conciseVaultRefMatch, len(rr.Matches))
	for i := range rr.Matches {
		m := &rr.Matches[i]
		matches[i] = conciseVaultRefMatch{
			Path:        m.Note.Path,
			Type:        m.Note.Type,
			Status:      m.Note.Status,
			Title:       m.Note.Data.Title,
			MatchedRefs: m.MatchedRefs,
		}
	}
	paths := rr.Paths
	if paths == nil {
		paths = []string{}
	}
	return conciseVaultRefs{Paths: paths, Count: len(matches), Matches: matches}
}

// --- Verify compactor ---

type conciseGuardViolation struct {
	Type     guard.ViolationType `json:"type"`
	Severity guard.Severity      `json:"severity"`
	File     string              `json:"file,omitempty"`
	Message  string              `json:"message"`
}

type conciseCheckFail struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

type conciseVerifyResult struct {
	Verdict         verify.Verdict          `json:"verdict"`
	SkipKind        verify.SkipKind         `json:"skip_kind,omitempty"`
	Iterations      int                     `json:"iterations,omitempty"`
	BuildPassed     *bool                   `json:"build_passed,omitempty"`
	LintPassed      *bool                   `json:"lint_passed,omitempty"`
	TypecheckPassed *bool                   `json:"typecheck_passed,omitempty"`
	VisiblePassed   bool                    `json:"visible_passed"`
	HiddenPassed    *bool                   `json:"hidden_passed,omitempty"`
	ChecksTotal     int                     `json:"checks_total,omitempty"`
	ChecksPassed    int                     `json:"checks_passed,omitempty"`
	FailedChecks    []conciseCheckFail      `json:"failed_checks,omitempty"`
	GuardViolations int                     `json:"guard_violations,omitempty"`
	TopViolations   []conciseGuardViolation `json:"top_violations,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
	Error           string                  `json:"error,omitempty"`
	DryRun          bool                    `json:"dry_run,omitempty"`
	MissingEnv      []string                `json:"missing_env,omitempty"`
	WarningsCount   int                     `json:"warnings_count,omitempty"`
}

type conciseCoverageReport struct {
	Verdict   verify.Verdict  `json:"verdict"`
	SkipKind  verify.SkipKind `json:"skip_kind,omitempty"`
	Percent   *float64        `json:"percent,omitempty"`
	Threshold *float64        `json:"threshold,omitempty"`
	Reason    string          `json:"reason,omitempty"`
	DryRun    bool            `json:"dry_run,omitempty"`
}

type conciseFailedScreen struct {
	Screen     string  `json:"screen"`
	Mode       string  `json:"mode"`
	Similarity float64 `json:"similarity"`
}

type conciseVisualReport struct {
	Verdict             verify.Verdict        `json:"verdict"`
	Skipped             bool                  `json:"skipped,omitempty"`
	SkipReason          string                `json:"skip_reason,omitempty"`
	Reason              string                `json:"reason,omitempty"`
	Threshold           float64               `json:"threshold"`
	ScreensTotal        int                   `json:"screens_total"`
	ScreensPassed       int                   `json:"screens_passed"`
	FailedScreens       []conciseFailedScreen `json:"failed_screens,omitempty"`
	FindingsCount       int                   `json:"findings_count,omitempty"`
	WCAGViolationsCount int                   `json:"wcag_violations_count,omitempty"`
}

type conciseMultiVerify struct {
	Verdict       verify.Verdict  `json:"verdict"`
	SkipKind      verify.SkipKind `json:"skip_kind,omitempty"`
	DryRun        bool            `json:"dry_run,omitempty"`
	WarningsCount int             `json:"warnings_count,omitempty"`
	Rulers        map[string]any  `json:"rulers"`
}

func compactVerifyPayload(result any) any {
	switch v := result.(type) {
	case *verify.Result:
		return compactVerifyResult(v)
	case verify.Result:
		return compactVerifyResult(&v)
	case *verify.CoverageReport:
		return compactCoverageReport(v)
	case *verify.VisualReport:
		return compactVisualReport(v)
	case *verify.MultiResult:
		if v == nil {
			return result
		}
		rulers := make(map[string]any, len(v.Rulers))
		for k, rv := range v.Rulers {
			rulers[k] = compactVerifyPayload(rv)
		}
		return conciseMultiVerify{
			Verdict:       v.Verdict,
			SkipKind:      v.SkipKind,
			DryRun:        v.DryRun,
			WarningsCount: len(v.Warnings),
			Rulers:        rulers,
		}
	default:
		return result
	}
}

func compactVerifyResult(r *verify.Result) any {
	if r == nil {
		return nil
	}
	out := conciseVerifyResult{
		Verdict:       r.Verdict,
		SkipKind:      r.SkipKind,
		Iterations:    r.Iterations,
		VisiblePassed: r.VisiblePassed,
		HiddenPassed:  r.HiddenPassed,
		Reason:        truncateRunes(oneLine(r.Reason), conciseMaxReasonRunes),
		Error:         truncateRunes(oneLine(r.Error), conciseMaxReasonRunes),
		DryRun:        r.DryRun,
		MissingEnv:    r.MissingEnv,
		WarningsCount: len(r.Warnings),
	}
	if r.BuildRan {
		b := r.BuildPassed
		out.BuildPassed = &b
	}
	if r.LintRan {
		l := r.LintPassed
		out.LintPassed = &l
	}
	if r.TypecheckRan {
		out.TypecheckPassed = r.TypecheckPassed
	}
	if len(r.Checks) > 0 {
		out.ChecksTotal = len(r.Checks)
		for _, c := range r.Checks {
			if c.Passed {
				out.ChecksPassed++
			} else {
				out.FailedChecks = append(out.FailedChecks, conciseCheckFail{
					Name:   c.Name,
					Reason: truncateRunes(oneLine(c.Reason), conciseMaxMessageRunes),
				})
			}
		}
	}
	if r.Guard != nil && len(r.Guard.Violations) > 0 {
		out.GuardViolations = len(r.Guard.Violations)
		out.TopViolations = compactGuardViolations(r.Guard.Violations)
	}
	return out
}

func compactCoverageReport(c *verify.CoverageReport) any {
	if c == nil {
		return nil
	}
	out := conciseCoverageReport{
		Verdict:  c.Verdict,
		SkipKind: c.SkipKind,
		Reason:   truncateRunes(oneLine(c.Reason), conciseMaxReasonRunes),
		DryRun:   c.DryRun,
	}
	if c.Coverage != nil {
		out.Percent = c.Coverage.Percent
		th := c.Coverage.Threshold
		out.Threshold = &th
	}
	return out
}

func compactVisualReport(vr *verify.VisualReport) any {
	if vr == nil {
		return nil
	}
	out := conciseVisualReport{
		Verdict:             vr.Verdict,
		Skipped:             vr.Skipped,
		SkipReason:          truncateRunes(oneLine(vr.SkipReason), conciseMaxReasonRunes),
		Reason:              truncateRunes(oneLine(vr.Reason), conciseMaxReasonRunes),
		Threshold:           vr.Threshold,
		ScreensTotal:        len(vr.Screens),
		FindingsCount:       len(vr.Findings),
		WCAGViolationsCount: len(vr.WCAGViolations),
	}
	for i := range vr.Screens {
		s := &vr.Screens[i]
		if s.Passed {
			out.ScreensPassed++
		} else if !s.Skipped {
			out.FailedScreens = append(out.FailedScreens, conciseFailedScreen{
				Screen:     s.Screen,
				Mode:       s.Mode,
				Similarity: roundScore(s.Similarity),
			})
		}
	}
	return out
}

func compactGuardViolations(vs []guard.Violation) []conciseGuardViolation {
	n := len(vs)
	if n > conciseMaxViolations {
		n = conciseMaxViolations
	}
	out := make([]conciseGuardViolation, n)
	for i := 0; i < n; i++ {
		out[i] = conciseGuardViolation{
			Type:     vs[i].Type,
			Severity: vs[i].Severity,
			File:     vs[i].File,
			Message:  truncateRunes(oneLine(vs[i].Message), conciseMaxMessageRunes),
		}
	}
	return out
}

// --- Review compactor ---

type conciseFinding struct {
	ID        string          `json:"id"`
	Severity  review.Severity `json:"severity"`
	File      string          `json:"file,omitempty"`
	Line      int             `json:"line,omitempty"`
	Message   string          `json:"message"`
	Agreement int             `json:"agreement,omitempty"`
}

type conciseDrift struct {
	OutOfScope   []string `json:"out_of_scope,omitempty"`
	ForbiddenHit []string `json:"forbidden_hit,omitempty"`
	BaseMismatch bool     `json:"base_mismatch,omitempty"`
}

type conciseReviewReport struct {
	Target              string           `json:"target"`
	Reviewers           int              `json:"reviewers"`
	FreshContext        bool             `json:"fresh_context"`
	FindingsCount       int              `json:"findings_count"`
	BySeverity          map[string]int   `json:"by_severity,omitempty"`
	Findings            []conciseFinding `json:"findings"`
	Drift               *conciseDrift    `json:"drift,omitempty"`
	PinnedMatch         *bool            `json:"pinned_match,omitempty"`
	VaultDecisionsCount int              `json:"vault_decisions_count,omitempty"`
}

func compactReviewReport(result any) any {
	var rep *review.Report
	switch v := result.(type) {
	case *review.Report:
		rep = v
	case review.Report:
		rep = &v
	default:
		return result
	}
	if rep == nil {
		return nil
	}
	bySev := map[string]int{}
	for i := range rep.Findings {
		bySev[string(rep.Findings[i].Severity)]++
	}
	n := len(rep.Findings)
	if n > conciseMaxFindings {
		n = conciseMaxFindings
	}
	findings := make([]conciseFinding, n)
	for i := 0; i < n; i++ {
		f := &rep.Findings[i]
		findings[i] = conciseFinding{
			ID:        f.ID,
			Severity:  f.Severity,
			File:      f.File,
			Line:      f.Line,
			Message:   truncateRunes(oneLine(f.Message), conciseMaxMessageRunes),
			Agreement: f.Agreement,
		}
	}
	out := conciseReviewReport{
		Target:              rep.Target,
		Reviewers:           rep.Reviewers,
		FreshContext:        rep.FreshOK,
		FindingsCount:       len(rep.Findings),
		Findings:            findings,
		VaultDecisionsCount: len(rep.VaultDecisions),
	}
	if len(bySev) > 0 {
		out.BySeverity = bySev
	}
	if d := compactDrift(rep.Drift); d != nil {
		out.Drift = d
	}
	if rep.PinnedApproval != nil && rep.PinnedApproval.Checked {
		out.PinnedMatch = rep.PinnedApproval.Match
	}
	return out
}

func compactDrift(d *review.DriftReport) *conciseDrift {
	if d == nil {
		return nil
	}
	if len(d.OutOfScope) == 0 && len(d.ForbiddenHit) == 0 && !d.BaseMismatch {
		return nil
	}
	return &conciseDrift{
		OutOfScope:   d.OutOfScope,
		ForbiddenHit: d.ForbiddenHit,
		BaseMismatch: d.BaseMismatch,
	}
}

// --- Stack compactor ---

type conciseStackStep struct {
	Op       string `json:"op"`
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exit_code"`
	Warn     bool   `json:"warn,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Error    string `json:"error,omitempty"`
	Summary  any    `json:"summary,omitempty"`
}

type conciseStackResult struct {
	OK              bool               `json:"ok"`
	Warn            bool               `json:"warn,omitempty"`
	Base            string             `json:"base,omitempty"`
	Worktree        bool               `json:"worktree,omitempty"`
	TotalDurationMs int64              `json:"total_duration_ms"`
	Steps           []conciseStackStep `json:"steps"`
}

func compactStackResult(result any) any {
	var sr *stack.Result
	switch v := result.(type) {
	case *stack.Result:
		sr = v
	case stack.Result:
		sr = &v
	default:
		return result
	}
	if sr == nil {
		return nil
	}
	base := sr.Base
	if len(base) > 12 {
		base = base[:12]
	}
	steps := make([]conciseStackStep, len(sr.Steps))
	for i := range sr.Steps {
		st := &sr.Steps[i]
		steps[i] = conciseStackStep{
			Op:       st.Op,
			OK:       st.OK,
			ExitCode: st.ExitCode,
			Warn:     st.Warn,
			Reason:   truncateRunes(oneLine(st.Reason), conciseMaxReasonRunes),
			Error:    truncateRunes(oneLine(st.Error), conciseMaxReasonRunes),
			Summary:  compactStackStepPayload(st.Op, st.Result),
		}
	}
	return conciseStackResult{
		OK:              sr.OK,
		Warn:            sr.Warn,
		Base:            base,
		Worktree:        sr.Worktree,
		TotalDurationMs: int64(math.Round(sr.TotalDurationMs)),
		Steps:           steps,
	}
}

func compactStackStepPayload(op string, payload any) any {
	if payload == nil {
		return nil
	}
	switch op {
	case string(stack.OpVerify):
		return compactVerifyPayload(payload)
	case string(stack.OpReview):
		return compactReviewReport(payload)
	case string(stack.OpDrift):
		return compactStackDriftPayload(payload)
	case string(stack.OpGuard):
		return compactStackGuardPayload(payload)
	case string(stack.OpVault):
		return compactStackVaultPayload(payload)
	case string(stack.OpLab):
		return compactStackLabPayload(payload)
	}
	return nil
}

func compactStackDriftPayload(payload any) any {
	d, ok := payload.(*review.DriftReport)
	if !ok {
		return nil
	}
	if cd := compactDrift(d); cd != nil {
		return cd
	}
	return map[string]any{"has_drift": false}
}

func compactStackGuardPayload(payload any) any {
	g, ok := payload.(*guard.CheckResult)
	if !ok || g == nil {
		return nil
	}
	out := map[string]any{"violations_count": len(g.Violations)}
	if len(g.Violations) > 0 {
		out["top_violations"] = compactGuardViolations(g.Violations)
	}
	return out
}

func compactStackVaultPayload(payload any) any {
	vc, ok := payload.(*vault.CheckResult)
	if !ok || vc == nil {
		return nil
	}
	return map[string]any{"ok": vc.OK, "notes": vc.Notes, "errors": vc.Errors, "warnings": vc.Warnings}
}

func compactStackLabPayload(payload any) any {
	lr, ok := payload.(*stack.LabReport)
	if !ok || lr == nil {
		return nil
	}
	return map[string]any{
		"total": lr.Total, "ran": lr.Ran, "passed": lr.Passed,
		"missed": lr.Missed, "failed": lr.Failed, "skipped": lr.Skipped,
	}
}

// --- Bus tasks compactor ---

type conciseBusTask struct {
	Thread    string   `json:"thread"`
	State     string   `json:"state"`
	Owner     string   `json:"owner,omitempty"`
	Epoch     int64    `json:"epoch,omitempty"`
	Parent    string   `json:"parent,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
}

type conciseBusTasksResult struct {
	Channel string           `json:"channel"`
	Closed  bool             `json:"closed,omitempty"`
	Count   int              `json:"count"`
	Tasks   []conciseBusTask `json:"tasks"`
}

func compactBusTasks(result any) any {
	var tr *bus.TasksResult
	switch v := result.(type) {
	case bus.TasksResult:
		tr = &v
	case *bus.TasksResult:
		tr = v
	default:
		return result
	}
	if tr == nil {
		return nil
	}
	tasks := make([]conciseBusTask, len(tr.Tasks))
	for i := range tr.Tasks {
		t := &tr.Tasks[i]
		tasks[i] = conciseBusTask{
			Thread:    t.Thread,
			State:     t.State,
			Owner:     t.Owner,
			Epoch:     t.Epoch,
			Parent:    t.Parent,
			BlockedBy: t.BlockedBy,
		}
	}
	return conciseBusTasksResult{
		Channel: tr.Channel,
		Closed:  tr.Closed,
		Count:   len(tasks),
		Tasks:   tasks,
	}
}

// --- Text helpers ---

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes-1 {
			break
		}
		b.WriteRune(r)
		count++
	}
	b.WriteRune('…')
	return b.String()
}
