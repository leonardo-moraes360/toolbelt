package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

// OutcomeVersion is the schema version written to per-worker outcome.json files.
const OutcomeVersion = 1

// Disposition classifies how a worker attempt's output was treated.
type Disposition string

const (
	DispositionUsed      Disposition = "used"
	DispositionPartial   Disposition = "partial"
	DispositionDiscarded Disposition = "discarded"
)

func (d Disposition) Valid() bool {
	switch d {
	case DispositionUsed, DispositionPartial, DispositionDiscarded:
		return true
	}
	return false
}

// Outcome is the versioned, secret-free spend and result record written to
// .toolbelt/router/outcomes/<ticket_id>/attempt-<N>/outcome.json.
type Outcome struct {
	Version     int         `json:"version"`
	TicketID    string      `json:"ticket_id"`
	Attempt     int         `json:"attempt"`
	Worker      string      `json:"worker,omitempty"`
	Tier        string      `json:"tier,omitempty"`
	Profile     string      `json:"profile,omitempty"`
	Status      string      `json:"status"`
	Disposition Disposition `json:"disposition"`
	DurationMS  int64       `json:"duration_ms"`
	TokensIn    int         `json:"tokens_in,omitempty"`
	TokensOut   int         `json:"tokens_out,omitempty"`
	CostUSD     float64     `json:"cost_usd,omitempty"`
	ErrorReason string      `json:"error_reason,omitempty"`
	RecordedAt  time.Time   `json:"recorded_at"`
}

// WorkerMetrics captures optional spend/usage metrics parsed from worker output.
type WorkerMetrics struct {
	TokensIn    int
	TokensOut   int
	CostUSD     float64
	Disposition Disposition
}

// SpendTotals aggregates disposition counts, duration and optional token/cost
// spend across attempts.
type SpendTotals struct {
	Attempts   int     `json:"attempts"`
	Used       int     `json:"used"`
	Partial    int     `json:"partial"`
	Discarded  int     `json:"discarded"`
	DurationMS int64   `json:"duration_ms"`
	TokensIn   int     `json:"tokens_in,omitempty"`
	TokensOut  int     `json:"tokens_out,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
}

// SpendSummary aggregates all recorded outcomes overall and broken down by tier.
type SpendSummary struct {
	SpendTotals
	ByTier map[string]SpendTotals `json:"by_tier,omitempty"`
}

// OutcomesDir returns <root>/.toolbelt/router/outcomes.
func OutcomesDir(root string) string { return filepath.Join(Dir(root), "outcomes") }

// OutcomePath returns <root>/.toolbelt/router/outcomes/<ticketID>/attempt-<attempt>/outcome.json.
func OutcomePath(root, ticketID string, attempt int) string {
	return filepath.Join(OutcomesDir(root), ticketID, fmt.Sprintf("attempt-%d", attempt), "outcome.json")
}

// WriteOutcome writes a versioned, redacted outcome.json atomically (mode 0600).
func WriteOutcome(root string, o *Outcome) error {
	if o == nil || o.TicketID == "" || o.Attempt < 1 {
		return fmt.Errorf("invalid outcome: ticket_id and attempt >= 1 are required")
	}
	cp := *o
	cp.Version = OutcomeVersion
	if !cp.Disposition.Valid() {
		cp.Disposition = DispositionDiscarded
	}
	if cp.DurationMS < 0 {
		cp.DurationMS = 0
	}
	if cp.TokensIn < 0 {
		cp.TokensIn = 0
	}
	if cp.TokensOut < 0 {
		cp.TokensOut = 0
	}
	if cp.CostUSD < 0 || math.IsNaN(cp.CostUSD) || math.IsInf(cp.CostUSD, 0) {
		cp.CostUSD = 0
	}
	if cp.ErrorReason != "" {
		cp.ErrorReason = redactReason(cp.ErrorReason)
	}
	if cp.RecordedAt.IsZero() {
		cp.RecordedAt = time.Now().UTC()
	} else {
		cp.RecordedAt = cp.RecordedAt.UTC()
	}
	data, err := json.MarshalIndent(&cp, "", "  ")
	if err != nil {
		return err
	}
	return ticket.WriteFileAtomic(OutcomePath(root, cp.TicketID, cp.Attempt), append(data, '\n'))
}

// ReadOutcome loads a single persisted outcome.json.
func ReadOutcome(root, ticketID string, attempt int) (*Outcome, error) {
	data, err := os.ReadFile(OutcomePath(root, ticketID, attempt)) //nolint:gosec // inside .toolbelt/router/outcomes
	if err != nil {
		return nil, err
	}
	var o Outcome
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("outcome %s attempt %d unreadable: %w", ticketID, attempt, err)
	}
	return &o, nil
}

// UpdateOutcomeDisposition updates the disposition of an existing persisted outcome.
func UpdateOutcomeDisposition(root, ticketID string, attempt int, disp Disposition) error {
	if !disp.Valid() {
		return fmt.Errorf("invalid disposition %q (use used, partial or discarded)", disp)
	}
	o, err := ReadOutcome(root, ticketID, attempt)
	if err != nil {
		return err
	}
	o.Disposition = disp
	return WriteOutcome(root, o)
}

// LoadOutcomes reads all valid outcome.json records under .toolbelt/router/outcomes,
// sorted deterministically by ticket ID and attempt number.
func LoadOutcomes(root string) ([]Outcome, error) {
	base := OutcomesDir(root)
	ticketDirs, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Outcome
	for _, td := range ticketDirs {
		if !td.IsDir() {
			continue
		}
		attemptDirs, err := os.ReadDir(filepath.Join(base, td.Name()))
		if err != nil {
			continue
		}
		for _, ad := range attemptDirs {
			if !ad.IsDir() || !strings.HasPrefix(ad.Name(), "attempt-") {
				continue
			}
			p := filepath.Join(base, td.Name(), ad.Name(), "outcome.json")
			data, err := os.ReadFile(p) //nolint:gosec // inside .toolbelt/router/outcomes
			if err != nil {
				continue
			}
			var o Outcome
			if err := json.Unmarshal(data, &o); err != nil {
				continue
			}
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TicketID != out[j].TicketID {
			return out[i].TicketID < out[j].TicketID
		}
		return out[i].Attempt < out[j].Attempt
	})
	return out, nil
}

// SummarizeOutcomes reads persisted outcomes under root and returns their
// aggregated spend and disposition summary. Returns nil when no outcomes exist.
func SummarizeOutcomes(root string) (*SpendSummary, error) {
	list, err := LoadOutcomes(root)
	if err != nil {
		return nil, err
	}
	return SummarizeOutcomeList(list), nil
}

// SummarizeOutcomeList aggregates a slice of Outcome records overall and by tier.
func SummarizeOutcomeList(list []Outcome) *SpendSummary {
	if len(list) == 0 {
		return nil
	}
	sum := &SpendSummary{ByTier: map[string]SpendTotals{}}
	for i := range list {
		o := &list[i]
		addSpend(&sum.SpendTotals, o)
		tierKey := o.Tier
		if tierKey == "" {
			tierKey = "default"
		}
		t := sum.ByTier[tierKey]
		addSpend(&t, o)
		sum.ByTier[tierKey] = t
	}
	return sum
}

func addSpend(dst *SpendTotals, o *Outcome) {
	dst.Attempts++
	switch o.Disposition {
	case DispositionUsed:
		dst.Used++
	case DispositionPartial:
		dst.Partial++
	default:
		dst.Discarded++
	}
	dst.DurationMS += o.DurationMS
	dst.TokensIn += o.TokensIn
	dst.TokensOut += o.TokensOut
	dst.CostUSD = roundUSD(dst.CostUSD + o.CostUSD)
}

func roundUSD(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// redactReason redacts secrets BEFORE stripping control chars and truncating
// so a truncation boundary can never split a secret token.
func redactReason(s string) string {
	redacted, _ := secrets.Redact(s)
	return cleanText(redacted, maxSummaryBytes)
}

// ParseWorkerMetrics scans worker output lines (most recent first) for a JSON
// object carrying standard token/cost/disposition fields (flat keys, bench
// `tokens`, or Claude stream-json `result`/`usage` shape).
func ParseWorkerMetrics(output string) WorkerMetrics {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
			continue
		}
		if m, ok := parseMetricsJSON([]byte(line)); ok {
			return m
		}
	}
	return WorkerMetrics{}
}

type rawMetrics struct {
	TokensIn     int     `json:"tokens_in"`
	TokensOut    int     `json:"tokens_out"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Disposition  string  `json:"disposition"`
	Tokens       *struct {
		Input   int     `json:"input"`
		Output  int     `json:"output"`
		CostUSD float64 `json:"cost_usd"`
	} `json:"tokens"`
	Usage *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func parseMetricsJSON(data []byte) (WorkerMetrics, bool) {
	var raw rawMetrics
	if err := json.Unmarshal(data, &raw); err != nil {
		return WorkerMetrics{}, false
	}
	var tokIn, tokOut, useIn, useOut int
	var tokCost float64
	if raw.Tokens != nil {
		tokIn, tokOut, tokCost = raw.Tokens.Input, raw.Tokens.Output, raw.Tokens.CostUSD
	}
	if raw.Usage != nil {
		useIn, useOut = raw.Usage.InputTokens, raw.Usage.OutputTokens
	}
	m := WorkerMetrics{
		TokensIn:  firstPositive(raw.TokensIn, raw.InputTokens, tokIn, useIn),
		TokensOut: firstPositive(raw.TokensOut, raw.OutputTokens, tokOut, useOut),
		CostUSD:   firstPositiveFloat(raw.CostUSD, raw.TotalCostUSD, tokCost),
	}
	if d := Disposition(strings.ToLower(strings.TrimSpace(raw.Disposition))); d == DispositionPartial {
		m.Disposition = d
	}
	hasAny := m.TokensIn > 0 || m.TokensOut > 0 || m.CostUSD > 0 || m.Disposition != ""
	return m, hasAny
}

func firstPositiveFloat(vals ...float64) float64 {
	for _, v := range vals {
		if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v
		}
	}
	return 0
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

// OrderedTierKeys returns the keys of byTier sorted in canonical tier order
// (cheap, standard, strong, default, then alphabetical).
func OrderedTierKeys(byTier map[string]SpendTotals) []string {
	keys := make([]string, 0, len(byTier))
	for k := range byTier {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		switch k {
		case string(ticket.TierCheap):
			return 0
		case string(ticket.TierStandard):
			return 1
		case string(ticket.TierStrong):
			return 2
		case "default":
			return 3
		default:
			return 4
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := rank(keys[i]), rank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	return keys
}
