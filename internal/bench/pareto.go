package bench

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
)

const (
	paretoEpsilon       = 1e-12
	costMetricUSD       = "cost_usd_per_task"
	costMetricTokens    = "tokens_per_task" //nolint:gosec // metric identifier, not a credential
	costMetricDuration  = "avg_duration_seconds"
	accuracyMetricPass1 = "pass_at_1"
	accuracyMetricPowK  = "pass_pow_k"
)

// ParetoOptions configures which axes ComputeParetoFrontier compares.
type ParetoOptions struct {
	// CostMetric: "cost_usd_per_task", "tokens_per_task", or "avg_duration_seconds".
	// Empty selects cost_usd_per_task if any arm reports cost, else tokens_per_task,
	// else avg_duration_seconds.
	CostMetric string
	// AccuracyMetric: "pass_at_1" (default) or "pass_pow_k".
	AccuracyMetric string
	// PassPowK selects which k to use when AccuracyMetric == "pass_pow_k" (0 = highest available k).
	PassPowK int
}

// ParetoPoint represents one evaluated arm on the Cost x Accuracy plane.
type ParetoPoint struct {
	Label          string   `json:"label"`
	AgentID        string   `json:"agent_id,omitempty"`
	CostValue      float64  `json:"cost_value"`
	AccuracyValue  float64  `json:"accuracy_value"`
	PassAt1        float64  `json:"pass_at_1"`
	PassPowK       float64  `json:"pass_pow_k,omitempty"`
	PassPowKLevel  int      `json:"pass_pow_k_level,omitempty"`
	CostPerTaskUSD float64  `json:"cost_per_task_usd,omitempty"`
	AvgTokens      float64  `json:"avg_tokens,omitempty"`
	ParetoOptimal  bool     `json:"pareto_optimal"`
	DominatedBy    []string `json:"dominated_by,omitempty"`
}

// ParetoFrontier holds deterministic Cost x Accuracy dominance results over arms.
type ParetoFrontier struct {
	CostMetric     string        `json:"cost_metric"`
	AccuracyMetric string        `json:"accuracy_metric"`
	Points         []ParetoPoint `json:"points"`
	OptimalLabels  []string      `json:"optimal_labels"`
}

// ReportDocument is the JSON envelope payload emitted by `tb bench report --json`.
type ReportDocument struct {
	Summary *Summary `json:"summary"`
	Results []Result `json:"results"`
}

// ComparisonDocument is the JSON envelope payload emitted by `tb bench compare --json`.
type ComparisonDocument struct {
	Arms   []*Summary      `json:"arms"`
	AB     *ABComparison   `json:"ab,omitempty"`
	Pareto *ParetoFrontier `json:"pareto,omitempty"`
}

// ComputeParetoFrontier computes deterministic 2D Pareto dominance over arms
// minimizing cost (USD/task, tokens/task, or wall time) and maximizing accuracy
// (pass@1 or pass^k).
func ComputeParetoFrontier(arms []*Summary, opts *ParetoOptions) *ParetoFrontier {
	valid := filterNonNilSummaries(arms)
	if len(valid) == 0 {
		return nil
	}
	if opts == nil {
		opts = &ParetoOptions{}
	}

	costMetric := selectCostMetric(valid, opts.CostMetric)
	accMetric := opts.AccuracyMetric
	if accMetric == "" {
		accMetric = accuracyMetricPass1
	}

	points := make([]ParetoPoint, len(valid))
	for i, s := range valid {
		points[i] = buildParetoPoint(s, i, costMetric, accMetric, opts.PassPowK)
	}

	for i := range points {
		var doms []string
		for j := range points {
			if i == j {
				continue
			}
			if paretoDominates(&points[j], &points[i]) {
				doms = append(doms, points[j].Label)
			}
		}
		if len(doms) == 0 {
			points[i].ParetoOptimal = true
		} else {
			sort.Strings(doms)
			points[i].DominatedBy = doms
		}
	}

	sort.Slice(points, func(i, j int) bool {
		if math.Abs(points[i].CostValue-points[j].CostValue) > paretoEpsilon {
			return points[i].CostValue < points[j].CostValue
		}
		if math.Abs(points[i].AccuracyValue-points[j].AccuracyValue) > paretoEpsilon {
			return points[i].AccuracyValue > points[j].AccuracyValue
		}
		return points[i].Label < points[j].Label
	})

	optimal := make([]string, 0, len(points))
	for i := range points {
		if points[i].ParetoOptimal {
			optimal = append(optimal, points[i].Label)
		}
	}

	return &ParetoFrontier{
		CostMetric:     costMetric,
		AccuracyMetric: accMetric,
		Points:         points,
		OptimalLabels:  optimal,
	}
}

// BuildComparisonDocument assembles a structured comparison payload for 2+ arms.
func BuildComparisonDocument(arms []*Summary) *ComparisonDocument {
	valid := filterNonNilSummaries(arms)
	if len(valid) == 0 {
		return nil
	}
	doc := &ComparisonDocument{
		Arms:   valid,
		Pareto: ComputeParetoFrontier(valid, nil),
	}
	if len(valid) == 2 {
		doc.AB = CompareAB(valid[0], valid[1])
	}
	return doc
}

func filterNonNilSummaries(arms []*Summary) []*Summary {
	out := make([]*Summary, 0, len(arms))
	for _, s := range arms {
		if s != nil {
			out = append(out, s)
		}
	}
	return out
}

func selectCostMetric(arms []*Summary, preferred string) string {
	if preferred != "" {
		return preferred
	}
	hasCost := false
	hasTokens := false
	for _, s := range arms {
		if costPerTaskUSD(s) > 0 {
			hasCost = true
		}
		if s.Metrics.AvgTokens > 0 {
			hasTokens = true
		}
	}
	if hasCost {
		return costMetricUSD
	}
	if hasTokens {
		return costMetricTokens
	}
	return costMetricDuration
}

func costPerTaskUSD(s *Summary) float64 {
	if s == nil {
		return 0
	}
	if s.Metrics.CostStats != nil && s.Metrics.CostStats.Mean > 0 {
		return s.Metrics.CostStats.Mean
	}
	if s.Metrics.TotalCostUSD <= 0 {
		return 0
	}
	runs := s.TotalTasks * s.TotalRepetitions
	if runs <= 0 {
		runs = s.TotalTasks
	}
	if runs <= 0 {
		return s.Metrics.TotalCostUSD
	}
	return s.Metrics.TotalCostUSD / float64(runs)
}

func highestPassPowK(passPowK map[int]float64, preferredK int) (k int, val float64, ok bool) {
	if len(passPowK) == 0 {
		return 0, 0, false
	}
	if preferredK > 0 {
		if v, exists := passPowK[preferredK]; exists {
			return preferredK, v, true
		}
	}
	bestK := 0
	for kk := range passPowK {
		if kk > bestK {
			bestK = kk
		}
	}
	return bestK, passPowK[bestK], bestK > 0
}

func buildParetoPoint(s *Summary, idx int, costMetric, accMetric string, preferredK int) ParetoPoint {
	label := summaryLabel(s, idx)
	costUSD := costPerTaskUSD(s)

	var costVal float64
	switch costMetric {
	case costMetricUSD:
		costVal = costUSD
	case costMetricTokens:
		costVal = s.Metrics.AvgTokens
	default:
		costVal = s.Metrics.AvgDuration
	}

	pkLevel, pkVal, hasPK := highestPassPowK(s.Metrics.PassPowK, preferredK)
	accVal := s.Metrics.PassAt1
	if accMetric == accuracyMetricPowK && hasPK {
		accVal = pkVal
	}

	pt := ParetoPoint{
		Label:          label,
		AgentID:        s.AgentID,
		CostValue:      costVal,
		AccuracyValue:  accVal,
		PassAt1:        s.Metrics.PassAt1,
		CostPerTaskUSD: costUSD,
		AvgTokens:      s.Metrics.AvgTokens,
	}
	if hasPK {
		pt.PassPowK = pkVal
		pt.PassPowKLevel = pkLevel
	}
	return pt
}

func summaryLabel(s *Summary, idx int) string {
	if s.BenchmarkID != "" {
		return s.BenchmarkID
	}
	if s.AgentID != "" {
		return s.AgentID
	}
	return fmt.Sprintf("arm-%d", idx+1)
}

// paretoDominates reports whether a strictly Pareto-dominates b:
// lower-or-equal cost AND higher-or-equal accuracy, with at least one strict.
func paretoDominates(a, b *ParetoPoint) bool {
	costLE := a.CostValue <= b.CostValue+paretoEpsilon
	accGE := a.AccuracyValue >= b.AccuracyValue-paretoEpsilon
	costStrict := a.CostValue < b.CostValue-paretoEpsilon
	accStrict := a.AccuracyValue > b.AccuracyValue+paretoEpsilon
	return costLE && accGE && (costStrict || accStrict)
}

// WriteParetoSection renders the Cost x Accuracy Pareto frontier as Markdown.
func WriteParetoSection(w io.Writer, pf *ParetoFrontier) {
	if pf == nil || len(pf.Points) == 0 {
		return
	}
	fmt.Fprintf(w, "## Pareto Cost x Accuracy Frontier\n\n")
	fmt.Fprintf(w, "Axes: minimize `%s`, maximize `%s`.\n\n", pf.CostMetric, pf.AccuracyMetric)
	fmt.Fprintf(w, "| Arm | %s | %s | Frontier | Dominated By |\n", pf.CostMetric, pf.AccuracyMetric)
	fmt.Fprintf(w, "|-----|---|---|----------|--------------|\n")
	for i := range pf.Points {
		p := &pf.Points[i]
		status := "dominated"
		dom := strings.Join(p.DominatedBy, ", ")
		if p.ParetoOptimal {
			status = "**optimal**"
			dom = "-"
		}
		fmt.Fprintf(w, "| %s | %s | %.1f%% | %s | %s |\n",
			p.Label, formatParetoCost(pf.CostMetric, p.CostValue), p.AccuracyValue*100, status, dom)
	}
	fmt.Fprintf(w, "\n")
}

func formatParetoCost(metric string, val float64) string {
	switch metric {
	case costMetricUSD:
		return fmt.Sprintf("$%.4f", val)
	case costMetricTokens:
		return fmt.Sprintf("%.0f", val)
	default:
		return fmt.Sprintf("%.2fs", val)
	}
}

// WriteMultiComparisonReport renders a comparison across 2+ benchmark arms
// including statistical intervals, KPIs, CMA rigor/worker share, and the Pareto frontier.
func WriteMultiComparisonReport(w io.Writer, arms []*Summary) error {
	valid := filterNonNilSummaries(arms)
	if len(valid) == 0 {
		return fmt.Errorf("no benchmark summaries to compare")
	}

	fmt.Fprintf(w, "# Benchmark Multi-Arm Comparison\n\n")
	fmt.Fprintf(w, "| Arm | Agent | pass@1 (95%% CI) | pass^k | Avg / Median Time | Avg Tokens | Cost/Task | Rework | Worker Share | Rigor |\n")
	fmt.Fprintf(w, "|-----|-------|-----------------|--------|-------------------|------------|-----------|--------|--------------|-------|\n")
	for i, s := range valid {
		writeMultiArmRow(w, s, i)
	}
	fmt.Fprintf(w, "\n")

	pf := ComputeParetoFrontier(valid, nil)
	WriteParetoSection(w, pf)
	return nil
}

func writeMultiArmRow(w io.Writer, s *Summary, idx int) {
	label := summaryLabel(s, idx)
	passStr := formatPassAt1WithCI(&s.Metrics)

	pkStr := "-"
	if k, v, ok := highestPassPowK(s.Metrics.PassPowK, 0); ok {
		pkStr = fmt.Sprintf("k=%d: %.1f%%", k, v*100)
	}

	timeStr := fmt.Sprintf("%.1fs", s.Metrics.AvgDuration)
	if s.Metrics.DurationStats != nil {
		timeStr = fmt.Sprintf("%.1fs / %.1fs", s.Metrics.DurationStats.Mean, s.Metrics.DurationStats.Median)
	}

	tokStr := "-"
	if s.Metrics.AvgTokens > 0 {
		tokStr = fmt.Sprintf("%.0f", s.Metrics.AvgTokens)
	}

	costStr := "-"
	if c := costPerTaskUSD(s); c > 0 {
		costStr = fmt.Sprintf("$%.4f", c)
	}

	reworkStr := fmt.Sprintf("%.1f%%", s.Metrics.ReworkRate*100)

	workerStr := "-"
	if s.Metrics.WorkerInputTokenShare != nil {
		workerStr = fmt.Sprintf("%.1f%%", *s.Metrics.WorkerInputTokenShare*100)
	}

	rigorStr := "-"
	if s.ArmRigor != "" {
		rigorStr = s.ArmRigor
	} else if s.MatchedRigor {
		rigorStr = "matched"
	}

	fmt.Fprintf(w, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
		label, s.AgentID, passStr, pkStr, timeStr, tokStr, costStr, reworkStr, workerStr, rigorStr)
}
