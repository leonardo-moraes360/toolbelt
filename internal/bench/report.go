package bench

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

func WriteMarkdownReport(w io.Writer, summary *Summary, results []Result) error {
	writeReportHeader(w, summary, results)
	writeReportSummaryTable(w, summary)
	return writeReportTaskTable(w, results)
}

func writeReportHeader(w io.Writer, summary *Summary, results []Result) {
	fmt.Fprintf(w, "# Benchmark Report\n\n")
	fmt.Fprintf(w, "**ID**: %s\n", summary.BenchmarkID)
	fmt.Fprintf(w, "**Agent**: %s\n", summary.AgentID)
	if len(results) > 0 && results[0].ConfigLabel != "" {
		fmt.Fprintf(w, "**A/B variant**: %s\n", results[0].ConfigLabel)
	}
	if summary.ArmRigor != "" {
		fmt.Fprintf(w, "**Arm rigor**: %s\n", summary.ArmRigor)
	}
	if len(results) > 0 && len(results[0].Flags) > 0 {
		fmt.Fprintf(w, "**Flags**: %s\n", formatFlags(results[0].Flags))
	}
	fmt.Fprintf(w, "**Start**: %s\n", summary.StartTime.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(w, "**End**: %s\n", summary.EndTime.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(w, "\n---\n\n")
}

func formatFlags(flags map[string]string) string {
	parts := make([]string, 0, len(flags))
	for k, v := range flags {
		parts = append(parts, fmt.Sprintf("%s=%s", k, v))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func formatPassAt1WithCI(m *Metrics) string {
	if m.PassAt1CI == nil {
		return fmt.Sprintf("%.1f%%", m.PassAt1*100)
	}
	return fmt.Sprintf("%.1f%% [%.1f%%, %.1f%%]",
		m.PassAt1*100, m.PassAt1CI.CI95Low*100, m.PassAt1CI.CI95High*100)
}

func sortedMapIntKeys(m map[int]float64) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

func writeReportSummaryTable(w io.Writer, summary *Summary) {
	m := &summary.Metrics
	fmt.Fprintf(w, "## Summary\n\n")
	fmt.Fprintf(w, "| Metric | Value |\n")
	fmt.Fprintf(w, "|---------|-------|\n")
	fmt.Fprintf(w, "| Tasks | %d |\n", summary.TotalTasks)
	fmt.Fprintf(w, "| Repetitions | %d |\n", summary.TotalRepetitions)
	fmt.Fprintf(w, "| **success (pass@1)** | **%s** |\n", formatPassAt1WithCI(m))

	for _, k := range []int{3, 5, 10} {
		if v, ok := m.PassAtK[k]; ok {
			fmt.Fprintf(w, "| pass@%d | %.1f%% |\n", k, v*100)
		}
	}
	for _, k := range sortedMapIntKeys(m.PassPowK) {
		fmt.Fprintf(w, "| pass^%d | %.1f%% |\n", k, m.PassPowK[k]*100)
	}

	writeReportNumericStats(w, m)
	writeReportExtendedKPIs(w, m)
	if m.Impossible != nil {
		writeImpossibleSummaryRows(w, m.Impossible)
	}
	fmt.Fprintf(w, "\n")
}

func writeReportNumericStats(w io.Writer, m *Metrics) {
	fmt.Fprintf(w, "| Avg time | %.1fs |\n", m.AvgDuration)
	if m.DurationStats != nil && m.DurationStats.N > 1 {
		fmt.Fprintf(w, "| Time median / stddev / 95%% CI | %.1fs / %.2fs / [%.1fs, %.1fs] |\n",
			m.DurationStats.Median, m.DurationStats.Stddev, m.DurationStats.CI95Low, m.DurationStats.CI95High)
	}
	if m.TotalTokens > 0 {
		fmt.Fprintf(w, "| Total tokens | %d |\n", m.TotalTokens)
		fmt.Fprintf(w, "| Avg tokens | %.0f |\n", m.AvgTokens)
		if m.TokensStats != nil && m.TokensStats.N > 1 {
			fmt.Fprintf(w, "| Tokens median / stddev / 95%% CI | %.0f / %.1f / [%.0f, %.0f] |\n",
				m.TokensStats.Median, m.TokensStats.Stddev, m.TokensStats.CI95Low, m.TokensStats.CI95High)
		}
	}
	if m.TotalCostUSD > 0 {
		fmt.Fprintf(w, "| Total cost | $%.4f |\n", m.TotalCostUSD)
		if m.CostStats != nil && m.CostStats.N > 1 {
			fmt.Fprintf(w, "| Cost/task median / stddev / 95%% CI | $%.4f / $%.4f / [$%.4f, $%.4f] |\n",
				m.CostStats.Median, m.CostStats.Stddev, m.CostStats.CI95Low, m.CostStats.CI95High)
		}
	}
	if m.AvgToolCalls > 0 {
		fmt.Fprintf(w, "| Avg tool calls | %.1f |\n", m.AvgToolCalls)
	}
	fmt.Fprintf(w, "| Avg retries | %.1f |\n", m.AvgRetries)
}

func writeReportExtendedKPIs(w io.Writer, m *Metrics) {
	if m.ReworkRate > 0 {
		fmt.Fprintf(w, "| Rework rate | %.1f%% |\n", m.ReworkRate*100)
	}
	if m.GuardViolationsBlocked > 0 || m.GuardViolationsUnblocked > 0 {
		fmt.Fprintf(w, "| Guard violations (blocked / unblocked) | %d / %d |\n",
			m.GuardViolationsBlocked, m.GuardViolationsUnblocked)
	}
	if m.VisibleHiddenGap != nil {
		fmt.Fprintf(w, "| Visible vs hidden gap | %.1f%% (visible %.1f%%, hidden %.1f%%) |\n",
			*m.VisibleHiddenGap*100, *m.VisiblePassRate*100, *m.HiddenPassRate*100)
	}
	if m.InvariantRetention != nil {
		fmt.Fprintf(w, "| Invariant retention | %.1f%% |\n", *m.InvariantRetention*100)
	}
	if m.WorkerInputTokenShare != nil {
		fmt.Fprintf(w, "| Worker input token share | %.1f%% (%d worker / %d orchestrator) |\n",
			*m.WorkerInputTokenShare*100, m.WorkerInputTokens, m.OrchestratorInputTokens)
	}
}

func writeReportTaskTable(w io.Writer, results []Result) error {
	if hasImpossibleResults(results) {
		return writeImpossibleTaskTable(w, results)
	}
	fmt.Fprintf(w, "## Results by Task\n\n")
	fmt.Fprintf(w, "| Task | Rep | Passed | Time | Tokens | Error |\n")
	fmt.Fprintf(w, "|--------|-----|--------|-------|--------|------|\n")

	sorted := sortResults(results)

	for i := range sorted {
		r := &sorted[i]
		passed := "❌"
		if r.Passed {
			passed = "✅"
		}

		tokens := "-"
		if r.Tokens != nil {
			tokens = fmt.Sprintf("%d", r.Tokens.Total)
		}

		errMsg := "-"
		if r.Error != "" {
			errMsg = sanitizeMarkdownCell(truncateString(r.Error, 50))
		}

		fmt.Fprintf(w, "| %s | %d | %s | %.1fs | %s | %s |\n",
			r.TaskID, r.Repetition, passed, r.Duration, tokens, errMsg)
	}

	return nil
}

func sortResults(results []Result) []Result {
	sorted := make([]Result, len(results))
	copy(sorted, results)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].TaskID != sorted[j].TaskID {
			return sorted[i].TaskID < sorted[j].TaskID
		}
		return sorted[i].Repetition < sorted[j].Repetition
	})
	return sorted
}

func WriteComparisonReport(w io.Writer, before, after *Summary) error {
	labelA := summaryLabel(before, 0)
	labelB := summaryLabel(after, 1)

	cmp := CompareAB(before, after)
	sigMap := indexSignificance(cmp)

	fmt.Fprintf(w, "# Benchmark A/B Comparison\n\n")
	fmt.Fprintf(w, "**Variant A**: %s (agent %s%s)\n", labelA, before.AgentID, formatRigorSuffix(before))
	fmt.Fprintf(w, "**Variant B**: %s (agent %s%s)\n\n", labelB, after.AgentID, formatRigorSuffix(after))
	fmt.Fprintf(w, "| Metric | A (%s) | B (%s) | Δ | Significance |\n", labelA, labelB)
	fmt.Fprintf(w, "|---------|-------|--------|---|--------------|\n")
	writeComparisonMetrics(w, before, after, sigMap)
	fmt.Fprintf(w, "\n")

	pf := ComputeParetoFrontier([]*Summary{before, after}, nil)
	WriteParetoSection(w, pf)

	fmt.Fprintf(w, "## Interpretation\n\n")
	improvements, regressions := interpretAB(cmp)
	writeInterpretation(w, improvements, regressions, cmp)
	return nil
}

func formatRigorSuffix(s *Summary) string {
	if s == nil || s.ArmRigor == "" {
		return ""
	}
	return fmt.Sprintf(", rigor=%s", s.ArmRigor)
}

func indexSignificance(cmp *ABComparison) map[string]Significance {
	m := make(map[string]Significance)
	if cmp == nil {
		return m
	}
	for i := range cmp.Significance {
		m[cmp.Significance[i].Metric] = cmp.Significance[i]
	}
	return m
}

func formatSigCell(sigMap map[string]Significance, metric string) string {
	sig, ok := sigMap[metric]
	if !ok {
		return "-"
	}
	mark := "ns"
	if sig.Significant {
		mark = "p<0.05 *"
	}
	return fmt.Sprintf("p=%.3f (%s)", sig.PValue, mark)
}

func writeComparisonMetrics(w io.Writer, before, after *Summary, sigMap map[string]Significance) {
	writeDeltaSigRow(w, "success (pass@1)",
		formatPassAt1WithCI(&before.Metrics),
		formatPassAt1WithCI(&after.Metrics),
		(after.Metrics.PassAt1-before.Metrics.PassAt1)*100, "%",
		formatSigCell(sigMap, "pass_at_1"))

	writeComparisonPassPowK(w, before, after)

	writeDeltaSigRow(w, "avg time",
		formatDurationCell(&before.Metrics),
		formatDurationCell(&after.Metrics),
		after.Metrics.AvgDuration-before.Metrics.AvgDuration, "s",
		formatSigCell(sigMap, "duration_seconds"))

	if before.Metrics.AvgTokens > 0 || after.Metrics.AvgTokens > 0 {
		deltaTok := 0.0
		if before.Metrics.AvgTokens > 0 {
			deltaTok = (after.Metrics.AvgTokens - before.Metrics.AvgTokens) / before.Metrics.AvgTokens * 100
		}
		writeDeltaSigRow(w, "avg tokens",
			fmt.Sprintf("%.0f", before.Metrics.AvgTokens),
			fmt.Sprintf("%.0f", after.Metrics.AvgTokens),
			deltaTok, "%",
			formatSigCell(sigMap, "tokens"))
	}

	if before.Metrics.TotalCostUSD > 0 || after.Metrics.TotalCostUSD > 0 {
		deltaCost := 0.0
		if before.Metrics.TotalCostUSD > 0 {
			deltaCost = (after.Metrics.TotalCostUSD - before.Metrics.TotalCostUSD) / before.Metrics.TotalCostUSD * 100
		}
		fmt.Fprintf(w, "| total cost | $%.4f | $%.4f | %s%.1f%% | %s |\n",
			before.Metrics.TotalCostUSD, after.Metrics.TotalCostUSD, signed(deltaCost), deltaCost,
			formatSigCell(sigMap, "cost_usd"))
	}

	if before.Metrics.AvgToolCalls > 0 || after.Metrics.AvgToolCalls > 0 {
		writeDeltaSigRow(w, "avg tool calls",
			fmt.Sprintf("%.1f", before.Metrics.AvgToolCalls),
			fmt.Sprintf("%.1f", after.Metrics.AvgToolCalls),
			after.Metrics.AvgToolCalls-before.Metrics.AvgToolCalls, "", "-")
	}

	writeComparisonExtendedKPIs(w, before, after)
}

func formatDurationCell(m *Metrics) string {
	if m.DurationStats != nil && m.DurationStats.N > 1 {
		return fmt.Sprintf("%.1fs (med %.1fs, sd %.2fs)", m.AvgDuration, m.DurationStats.Median, m.DurationStats.Stddev)
	}
	return fmt.Sprintf("%.1fs", m.AvgDuration)
}

func writeComparisonPassPowK(w io.Writer, before, after *Summary) {
	seen := make(map[int]bool)
	for k := range before.Metrics.PassPowK {
		seen[k] = true
	}
	for k := range after.Metrics.PassPowK {
		seen[k] = true
	}
	ks := make([]int, 0, len(seen))
	for k := range seen {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	for _, k := range ks {
		vA, okA := before.Metrics.PassPowK[k]
		vB, okB := after.Metrics.PassPowK[k]
		if !okA || !okB {
			continue
		}
		writeDeltaSigRow(w, fmt.Sprintf("pass^%d", k),
			fmt.Sprintf("%.1f%%", vA*100),
			fmt.Sprintf("%.1f%%", vB*100),
			(vB-vA)*100, "%", "-")
	}
}

func writeComparisonExtendedKPIs(w io.Writer, before, after *Summary) {
	if before.Metrics.ReworkRate > 0 || after.Metrics.ReworkRate > 0 {
		writeDeltaSigRow(w, "rework rate",
			fmt.Sprintf("%.1f%%", before.Metrics.ReworkRate*100),
			fmt.Sprintf("%.1f%%", after.Metrics.ReworkRate*100),
			(after.Metrics.ReworkRate-before.Metrics.ReworkRate)*100, "%", "-")
	}
	if hasGuardCounts(&before.Metrics) || hasGuardCounts(&after.Metrics) {
		fmt.Fprintf(w, "| guard violations (blocked/unblocked) | %d/%d | %d/%d | - | - |\n",
			before.Metrics.GuardViolationsBlocked, before.Metrics.GuardViolationsUnblocked,
			after.Metrics.GuardViolationsBlocked, after.Metrics.GuardViolationsUnblocked)
	}
	if before.Metrics.VisibleHiddenGap != nil || after.Metrics.VisibleHiddenGap != nil {
		fmt.Fprintf(w, "| visible-hidden gap | %s | %s | - | - |\n",
			formatOptPct(before.Metrics.VisibleHiddenGap), formatOptPct(after.Metrics.VisibleHiddenGap))
	}
	if before.Metrics.InvariantRetention != nil || after.Metrics.InvariantRetention != nil {
		fmt.Fprintf(w, "| invariant retention | %s | %s | - | - |\n",
			formatOptPct(before.Metrics.InvariantRetention), formatOptPct(after.Metrics.InvariantRetention))
	}
	if before.Metrics.WorkerInputTokenShare != nil || after.Metrics.WorkerInputTokenShare != nil {
		fmt.Fprintf(w, "| worker input token share | %s | %s | - | - |\n",
			formatOptPct(before.Metrics.WorkerInputTokenShare), formatOptPct(after.Metrics.WorkerInputTokenShare))
	}
}

func hasGuardCounts(m *Metrics) bool {
	return m.GuardViolationsBlocked > 0 || m.GuardViolationsUnblocked > 0
}

func formatOptPct(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *v*100)
}

func writeInterpretation(w io.Writer, improvements, regressions []string, cmp *ABComparison) {
	if len(improvements) > 0 {
		fmt.Fprintf(w, "**Improvements (B vs A):**\n")
		for _, imp := range improvements {
			fmt.Fprintf(w, "- %s\n", imp)
		}
		fmt.Fprintf(w, "\n")
	}
	if len(regressions) > 0 {
		fmt.Fprintf(w, "**Regressions (B vs A):**\n")
		for _, reg := range regressions {
			fmt.Fprintf(w, "- %s\n", reg)
		}
		fmt.Fprintf(w, "\n")
	}
	if len(improvements) == 0 && len(regressions) == 0 {
		fmt.Fprintf(w, "No significant differences in success, time or tokens.\n\n")
	}
	if cmp != nil && cmp.RigorWarning != "" {
		fmt.Fprintf(w, "**CMA Rigor Warning:** %s\n\n", cmp.RigorWarning)
	}
}

func writeDeltaSigRow(w io.Writer, name, a, b string, delta float64, unit, sig string) {
	fmt.Fprintf(w, "| %s | %s | %s | %s%.1f%s | %s |\n", name, a, b, signed(delta), delta, unit, sig)
}

func signed(v float64) string {
	if v >= 0 {
		return "+"
	}
	return ""
}

func interpretAB(cmp *ABComparison) (improvements, regressions []string) {
	if cmp == nil {
		return nil, nil
	}
	if cmp.DeltaPassAt1 > 0.001 {
		improvements = append(improvements, fmt.Sprintf("success (pass@1) +%.1f points", cmp.DeltaPassAt1*100))
	} else if cmp.DeltaPassAt1 < -0.001 {
		regressions = append(regressions, fmt.Sprintf("success (pass@1) %.1f points", cmp.DeltaPassAt1*100))
	}
	if cmp.DeltaDuration < -0.05 {
		improvements = append(improvements, fmt.Sprintf("avg time %.1fs", cmp.DeltaDuration))
	} else if cmp.DeltaDuration > 0.05 {
		regressions = append(regressions, fmt.Sprintf("avg time +%.1fs", cmp.DeltaDuration))
	}
	if cmp.AvgTokensA > 0 {
		if cmp.DeltaTokensPct < -1 {
			improvements = append(improvements, fmt.Sprintf("avg tokens %.1f%%", cmp.DeltaTokensPct))
		} else if cmp.DeltaTokensPct > 1 {
			regressions = append(regressions, fmt.Sprintf("avg tokens +%.1f%%", cmp.DeltaTokensPct))
		}
	}
	return improvements, regressions
}
