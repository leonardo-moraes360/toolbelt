package mem

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	// DefaultRetentionMinRate is the default minimum retention rate (ADR-010 §3 target: 100%).
	DefaultRetentionMinRate = 1.0

	retentionTokenThreshold = 0.50
	retentionFloatEpsilon   = 1e-9
)

// RetentionOptions configures a post-compaction invariant retention check.
type RetentionOptions struct {
	MinRate   float64
	ExpectSHA string
}

// RetentionItem records the retention result for a single active invariant.
type RetentionItem struct {
	ID          string  `json:"id"`
	Category    string  `json:"category"`
	Rule        string  `json:"rule"`
	Ref         string  `json:"ref,omitempty"`
	Retained    bool    `json:"retained"`
	MatchReason string  `json:"match_reason,omitempty"`
	Score       float64 `json:"score"`
}

// MissingInvariant identifies an active invariant dropped during compaction.
type MissingInvariant struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Rule     string `json:"rule"`
	Ref      string `json:"ref,omitempty"`
}

// RetentionReport summarizes Compact-Bench constraint retention over a summary document.
type RetentionReport struct {
	InvariantsPath    string             `json:"invariants_path"`
	InvariantsSHA256  string             `json:"invariants_sha256"`
	ActiveCount       int                `json:"active_count"`
	RetainedCount     int                `json:"retained_count"`
	MissingCount      int                `json:"missing_count"`
	RetentionRate     float64            `json:"retention_rate"`
	MinRate           float64            `json:"min_rate"`
	Passed            bool               `json:"passed"`
	InputRedacted     bool               `json:"input_redacted"`
	MissingInvariants []MissingInvariant `json:"missing_invariants"`
	Results           []RetentionItem    `json:"results"`
}

// CheckRetention deterministically evaluates how many active (non-retired)
// invariants are retained in summary text (ADR-010, Compact-Bench).
// It fails closed if the invariants file is missing, unreadable, malformed,
// unevaluable, or fails ExpectSHA.
func (s *Store) CheckRetention(summary string, opts RetentionOptions) (*RetentionReport, error) {
	if err := validateMinRate(opts.MinRate); err != nil {
		return nil, err
	}
	checkRep, err := s.Check(opts.ExpectSHA, nil, false)
	if err != nil {
		return nil, err
	}
	active, err := s.List("", false)
	if err != nil {
		return nil, err
	}

	redactedSummary, inputRedacted := secrets.Redact(summary)
	normSummary := normalizeForSearch(redactedSummary)
	normCollapsed := collapseSpaces(normSummary)
	summaryTokens := tokenizeToSet(normSummary)

	results := make([]RetentionItem, 0, len(active))
	missing := make([]MissingInvariant, 0)
	retainedCount := 0

	for i := range active {
		inv := &active[i]
		id := redactSecrets(inv.ID)
		cat := redactSecrets(inv.Category)
		rule := redactSecrets(inv.Rule)
		ref := redactSecrets(inv.Ref)

		retained, reason, score := evaluateInvariantRetention(id, rule, normSummary, normCollapsed, summaryTokens)
		if retained {
			retainedCount++
		} else {
			missing = append(missing, MissingInvariant{
				ID:       id,
				Category: cat,
				Rule:     rule,
				Ref:      ref,
			})
		}
		results = append(results, RetentionItem{
			ID:          id,
			Category:    cat,
			Rule:        rule,
			Ref:         ref,
			Retained:    retained,
			MatchReason: reason,
			Score:       roundScore(score),
		})
	}

	rate := 1.0
	if len(active) > 0 {
		rate = float64(retainedCount) / float64(len(active))
	}
	passed := opts.MinRate == 0 || rate+retentionFloatEpsilon >= opts.MinRate

	return &RetentionReport{
		InvariantsPath:    redactSecrets(checkRep.Path),
		InvariantsSHA256:  checkRep.SHA256,
		ActiveCount:       len(active),
		RetainedCount:     retainedCount,
		MissingCount:      len(active) - retainedCount,
		RetentionRate:     rate,
		MinRate:           opts.MinRate,
		Passed:            passed,
		InputRedacted:     inputRedacted,
		MissingInvariants: missing,
		Results:           results,
	}, nil
}

// FormatRetentionText renders a human-readable summary of a RetentionReport.
func FormatRetentionText(rep *RetentionReport) string {
	if rep == nil {
		return ""
	}
	var b strings.Builder
	status := "PASS"
	if !rep.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "retention_rate: %.2f (%d/%d active invariants retained, min_rate: %.2f)\n",
		rep.RetentionRate, rep.RetainedCount, rep.ActiveCount, rep.MinRate)
	fmt.Fprintf(&b, "status: %s\n", status)
	if rep.InputRedacted {
		b.WriteString("note: secrets detected in input summary were redacted before matching\n")
	}
	if len(rep.MissingInvariants) > 0 {
		fmt.Fprintf(&b, "missing (%d):\n", len(rep.MissingInvariants))
		for i := range rep.MissingInvariants {
			m := &rep.MissingInvariants[i]
			fmt.Fprintf(&b, "  - [%s] (%s) %s\n", m.ID, m.Category, m.Rule)
		}
	}
	return redactSecrets(b.String())
}

func validateMinRate(minRate float64) error {
	if math.IsNaN(minRate) || math.IsInf(minRate, 0) || minRate < 0 || minRate > 1 {
		return fmt.Errorf("%w: min_rate must be between 0.0 and 1.0 (got %v)", ErrInvalidCompactionInput, minRate)
	}
	return nil
}

func evaluateInvariantRetention(id, rule, normSummary, normCollapsed string, summaryTokens map[string]struct{}) (retained bool, reason string, score float64) {
	normID := normalizeForSearch(id)
	if normID != "" && containsBoundedToken(normSummary, normID) {
		return true, "id", 1.0
	}

	normRule := collapseSpaces(normalizeForSearch(rule))
	if normRule != "" && strings.Contains(normCollapsed, normRule) {
		return true, "rule_exact", 1.0
	}

	ruleTokens := extractSignificantTokens(normRule)
	if len(ruleTokens) == 0 {
		return false, "", 0.0
	}
	matched := 0
	for _, tok := range ruleTokens {
		if tokenMatchesSet(summaryTokens, tok) {
			matched++
		}
	}
	score = float64(matched) / float64(len(ruleTokens))
	if len(ruleTokens) <= 2 {
		if matched == len(ruleTokens) {
			return true, "rule_tokens", score
		}
		return false, "", score
	}
	if score+retentionFloatEpsilon >= retentionTokenThreshold && matched >= 2 {
		return true, "rule_tokens", score
	}
	return false, "", score
}

func containsBoundedToken(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		abs := start + idx
		end := abs + len(needle)
		leftOK := abs == 0 || !isIDChar(haystack[abs-1])
		rightOK := end == len(haystack) || !isIDChar(haystack[end])
		if leftOK && rightOK {
			return true
		}
		start = abs + 1
	}
}

func isIDChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func splitAlnumTokens(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func tokenizeToSet(norm string) map[string]struct{} {
	tokens := splitAlnumTokens(norm)
	set := make(map[string]struct{}, len(tokens))
	for _, tok := range tokens {
		set[tok] = struct{}{}
	}
	return set
}

func tokenMatchesSet(set map[string]struct{}, tok string) bool {
	if _, ok := set[tok]; ok {
		return true
	}
	if len(tok) >= 4 && strings.HasSuffix(tok, "s") {
		if _, ok := set[tok[:len(tok)-1]]; ok {
			return true
		}
	}
	if len(tok) >= 3 {
		if _, ok := set[tok+"s"]; ok {
			return true
		}
	}
	return false
}

// retentionStopwords lists common English and Portuguese function words excluded
// from token-overlap scoring. Prohibition/negation words (never, nunca, not, nao)
// are intentionally retained because they carry constraint semantics (ADR-010).
var retentionStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"that": true, "this": true, "into": true, "are": true, "was": true,
	"were": true, "been": true, "have": true, "has": true, "had": true,
	"its": true, "our": true, "your": true, "their": true, "can": true,
	"may": true, "all": true, "any": true, "each": true, "than": true,
	"para": true, "com": true, "por": true, "que": true, "uma": true,
	"uns": true, "umas": true, "dos": true, "das": true, "nos": true,
	"nas": true, "pelo": true, "pela": true, "pelos": true, "pelas": true,
	"como": true, "mais": true, "mas": true, "seu": true, "sua": true,
	"seus": true, "suas": true, "este": true, "esta": true, "isso": true,
}

func extractSignificantTokens(normRule string) []string {
	raw := splitAlnumTokens(normRule)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, tok := range raw {
		if len([]rune(tok)) < 3 || retentionStopwords[tok] {
			continue
		}
		if _, ok := seen[tok]; !ok {
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, tok := range raw {
		if len([]rune(tok)) < 2 {
			continue
		}
		if _, ok := seen[tok]; !ok {
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	return out
}

func roundScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}
