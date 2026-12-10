package bench

import (
	"math"
	"sort"
)

const (
	z95                = 1.959963984540054
	significanceAlpha  = 0.05
	betaMaxIterations  = 200
	betaEpsilon        = 1e-12
	betaTiny           = 1e-30
	directionImproved  = "improved"
	directionRegressed = "regressed"
	directionNoChange  = "no_change"
)

// Stats holds summary statistics and a 95% confidence interval for a numeric sample.
type Stats struct {
	N        int     `json:"n"`
	Mean     float64 `json:"mean"`
	Median   float64 `json:"median"`
	Stddev   float64 `json:"stddev"`
	CI95Low  float64 `json:"ci95_low"`
	CI95High float64 `json:"ci95_high"`
}

// ProportionCI holds a binomial proportion and its 95% Wilson score confidence interval.
type ProportionCI struct {
	Rate      float64 `json:"rate"`
	Successes int     `json:"successes"`
	Trials    int     `json:"trials"`
	CI95Low   float64 `json:"ci95_low"`
	CI95High  float64 `json:"ci95_high"`
}

// Significance captures a statistical comparison of a single metric between two arms.
type Significance struct {
	Metric      string  `json:"metric"`
	Delta       float64 `json:"delta"`
	PValue      float64 `json:"p_value"`
	Significant bool    `json:"significant"`
	Direction   string  `json:"direction"`
	Test        string  `json:"test"`
}

// CalculatePassPowK computes the unbiased pass^k reliability estimator
// comb(c, k) / comb(n, k): the probability that all k trials pass without
// replacement given c passes out of n total trials (tau-bench, arXiv:2406.12045).
func CalculatePassPowK(passed, total, k int) float64 {
	if total <= 0 || k <= 0 || k > total || passed < k {
		return 0.0
	}
	if passed >= total {
		return 1.0
	}
	prob := 1.0
	for i := 0; i < k; i++ {
		prob *= float64(passed-i) / float64(total-i)
	}
	return prob
}

// ComputeStats calculates mean, median, sample standard deviation (Bessel-corrected),
// and a two-sided 95% Student-t confidence interval for values.
func ComputeStats(values []float64) *Stats {
	n := len(values)
	if n == 0 {
		return nil
	}

	sorted := make([]float64, n)
	copy(sorted, values)
	sort.Float64s(sorted)

	sum := 0.0
	for _, v := range sorted {
		sum += v
	}
	mean := sum / float64(n)

	var median float64
	mid := n / 2
	if n%2 == 1 {
		median = sorted[mid]
	} else {
		median = (sorted[mid-1] + sorted[mid]) / 2.0
	}

	if n == 1 {
		return &Stats{
			N:        1,
			Mean:     mean,
			Median:   median,
			Stddev:   0,
			CI95Low:  mean,
			CI95High: mean,
		}
	}

	sumSq := 0.0
	for _, v := range sorted {
		d := v - mean
		sumSq += d * d
	}
	stddev := math.Sqrt(sumSq / float64(n-1))
	half := tCritical95(n-1) * stddev / math.Sqrt(float64(n))

	return &Stats{
		N:        n,
		Mean:     mean,
		Median:   median,
		Stddev:   stddev,
		CI95Low:  mean - half,
		CI95High: mean + half,
	}
}

// WilsonCI95 computes the 95% Wilson score confidence interval for a pass rate.
func WilsonCI95(successes, trials int) *ProportionCI {
	if trials <= 0 {
		return nil
	}
	if successes < 0 {
		successes = 0
	}
	if successes > trials {
		successes = trials
	}

	n := float64(trials)
	p := float64(successes) / n
	z2 := z95 * z95
	denom := 1.0 + z2/n
	center := (p + z2/(2.0*n)) / denom
	margin := (z95 / denom) * math.Sqrt((p*(1.0-p))/n+z2/(4.0*n*n))

	low := math.Max(0.0, center-margin)
	high := math.Min(1.0, center+margin)
	return &ProportionCI{
		Rate:      p,
		Successes: successes,
		Trials:    trials,
		CI95Low:   low,
		CI95High:  high,
	}
}

// TwoProportionZTest tests whether two pass rates differ significantly (two-sided).
func TwoProportionZTest(metric string, succA, nA, succB, nB int, higherIsBetter bool) *Significance {
	if nA <= 0 || nB <= 0 {
		return nil
	}
	pA := float64(succA) / float64(nA)
	pB := float64(succB) / float64(nB)
	delta := pB - pA

	pooled := float64(succA+succB) / float64(nA+nB)
	se := math.Sqrt(pooled * (1.0 - pooled) * (1.0/float64(nA) + 1.0/float64(nB)))
	pVal := 1.0
	if se > 0 {
		z := math.Abs(delta) / se
		pVal = math.Erfc(z / math.Sqrt2)
	}

	return &Significance{
		Metric:      metric,
		Delta:       delta,
		PValue:      clampPValue(pVal),
		Significant: pVal < significanceAlpha,
		Direction:   classifyDirection(delta, higherIsBetter, 1e-9),
		Test:        "two_proportion_z",
	}
}

// WelchTTest runs Welch's two-sample unequal-variance t-test (two-sided).
func WelchTTest(metric string, a, b *Stats, higherIsBetter bool) *Significance {
	if a == nil || b == nil || a.N < 2 || b.N < 2 {
		return nil
	}
	delta := b.Mean - a.Mean
	vA := (a.Stddev * a.Stddev) / float64(a.N)
	vB := (b.Stddev * b.Stddev) / float64(b.N)
	se := math.Sqrt(vA + vB)

	pVal := 1.0
	if se > 0 {
		tStat := math.Abs(delta) / se
		denom := (vA*vA)/float64(a.N-1) + (vB*vB)/float64(b.N-1)
		if denom > 0 {
			df := ((vA + vB) * (vA + vB)) / denom
			pVal = studentTPValue(tStat, df)
		}
	}

	return &Significance{
		Metric:      metric,
		Delta:       delta,
		PValue:      clampPValue(pVal),
		Significant: pVal < significanceAlpha,
		Direction:   classifyDirection(delta, higherIsBetter, 1e-9),
		Test:        "welch_t",
	}
}

func classifyDirection(delta float64, higherIsBetter bool, tol float64) string {
	if math.Abs(delta) <= tol {
		return directionNoChange
	}
	improved := delta > 0
	if !higherIsBetter {
		improved = delta < 0
	}
	if improved {
		return directionImproved
	}
	return directionRegressed
}

func clampPValue(p float64) float64 {
	if math.IsNaN(p) || p > 1.0 {
		return 1.0
	}
	if p < 0.0 {
		return 0.0
	}
	return p
}

// tCriticalTable holds two-sided 95% Student-t critical values (alpha=0.05) for df=1..30.
var tCriticalTable = [31]float64{
	0,
	12.7062, 4.3027, 3.1824, 2.7764, 2.5706,
	2.4469, 2.3646, 2.3060, 2.2622, 2.2281,
	2.2010, 2.1788, 2.1604, 2.1448, 2.1314,
	2.1199, 2.1098, 2.1009, 2.0930, 2.0860,
	2.0796, 2.0739, 2.0687, 2.0639, 2.0595,
	2.0555, 2.0518, 2.0484, 2.0452, 2.0423,
}

func tCritical95(df int) float64 {
	if df <= 0 {
		return z95
	}
	if df < len(tCriticalTable) {
		return tCriticalTable[df]
	}
	f := float64(df)
	// Cornish-Fisher expansion for t_{0.975, df} when df > 30.
	return z95 + 2.37227/f + 2.8225/(f*f)
}

// studentTPValue returns the two-sided p-value for a Student-t statistic.
func studentTPValue(tStat, df float64) float64 {
	if df <= 0 || math.IsNaN(tStat) || math.IsNaN(df) {
		return 1.0
	}
	if math.IsInf(tStat, 0) {
		return 0.0
	}
	if tStat == 0 {
		return 1.0
	}
	x := df / (df + tStat*tStat)
	return regularizedBeta(x, df/2.0, 0.5)
}

// regularizedBeta computes I_x(a, b) via Lentz's continued fraction.
func regularizedBeta(x, a, b float64) float64 {
	if x <= 0.0 {
		return 0.0
	}
	if x >= 1.0 {
		return 1.0
	}
	lbeta, _ := math.Lgamma(a)
	lb, _ := math.Lgamma(b)
	lab, _ := math.Lgamma(a + b)
	front := math.Exp(math.Log(x)*a + math.Log(1.0-x)*b - (lbeta + lb - lab))
	if x < (a+1.0)/(a+b+2.0) {
		return front * betaCF(x, a, b) / a
	}
	return 1.0 - front*betaCF(1.0-x, b, a)/b
}

func betaCF(x, a, b float64) float64 {
	qab := a + b
	qap := a + 1.0
	qam := a - 1.0
	c := 1.0
	d := 1.0 - qab*x/qap
	if math.Abs(d) < betaTiny {
		d = betaTiny
	}
	d = 1.0 / d
	h := d

	for m := 1; m <= betaMaxIterations; m++ {
		mf := float64(m)
		m2 := 2.0 * mf

		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d, c = betaCFStep(d, c, aa)
		h *= d * c

		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d, c = betaCFStep(d, c, aa)
		delta := d * c
		h *= delta
		if math.Abs(delta-1.0) < betaEpsilon {
			break
		}
	}
	return h
}

func betaCFStep(d, c, aa float64) (nextD, nextC float64) {
	nextD = 1.0 + aa*d
	if math.Abs(nextD) < betaTiny {
		nextD = betaTiny
	}
	nextC = 1.0 + aa/c
	if math.Abs(nextC) < betaTiny {
		nextC = betaTiny
	}
	return 1.0 / nextD, nextC
}

type sampleAccumulator struct {
	durations      []float64
	tokens         []float64
	costs          []float64
	visibleTotal   int
	visiblePassed  int
	hiddenTotal    int
	hiddenPassed   int
	invChecked     int
	invRetSum      float64
	workerIn       int
	orchIn         int
	totalIn        int
	guardBlocked   int
	guardUnblocked int
	armRigor       string
	matchedRigor   bool
}

func accumulateSamples(results []Result) sampleAccumulator {
	acc := sampleAccumulator{
		durations: make([]float64, 0, len(results)),
	}
	for i := range results {
		acc.addResult(&results[i])
	}
	return acc
}

func (a *sampleAccumulator) addResult(r *Result) {
	a.durations = append(a.durations, r.Duration)
	a.addTokenSample(r.Tokens)
	a.guardBlocked += r.GuardViolationsBlocked
	a.guardUnblocked += r.GuardViolationsUnblocked
	a.addVisibilitySample(r)
	a.addInvariantSample(r)
	if r.ArmRigor != "" && a.armRigor == "" {
		a.armRigor = r.ArmRigor
	}
	if r.MatchedRigor {
		a.matchedRigor = true
	}
}

func (a *sampleAccumulator) addTokenSample(tok *TokenInfo) {
	if tok == nil {
		return
	}
	if tok.Total > 0 {
		a.tokens = append(a.tokens, float64(tok.Total))
	}
	if tok.CostUSD > 0 {
		a.costs = append(a.costs, tok.CostUSD)
	}
	a.totalIn += tok.Input
	a.workerIn += tok.WorkerInput
	a.orchIn += tok.OrchestratorInput
}

func (a *sampleAccumulator) addVisibilitySample(r *Result) {
	if r.VisiblePassed != nil {
		a.visibleTotal++
		if *r.VisiblePassed {
			a.visiblePassed++
		}
	}
	if r.HiddenPassed != nil {
		a.hiddenTotal++
		if *r.HiddenPassed {
			a.hiddenPassed++
		}
	}
}

func (a *sampleAccumulator) addInvariantSample(r *Result) {
	if r.InvariantPassed != nil {
		a.invChecked++
		if *r.InvariantPassed {
			a.invRetSum += 1.0
		}
		return
	}
	if r.InvariantRetention != nil {
		a.invChecked++
		a.invRetSum += *r.InvariantRetention
	}
}

// populateExtendedMetrics fills pass^k, summary statistics, core KPIs, and CMA
// rigor/worker-share fields on summary from results and per-task buckets.
func populateExtendedMetrics(summary *Summary, results []Result, taskResults map[string][]Result, pass1Count int) {
	m := &summary.Metrics
	m.PassAt1CI = WilsonCI95(pass1Count, summary.TotalTasks)
	m.PassPowK = computePassPowKMap(taskResults, summary.TotalRepetitions)

	acc := accumulateSamples(results)
	m.DurationStats = ComputeStats(acc.durations)
	m.TokensStats = ComputeStats(acc.tokens)
	m.CostStats = ComputeStats(acc.costs)
	m.ReworkRate = computeReworkRate(taskResults)
	m.GuardViolationsBlocked = acc.guardBlocked
	m.GuardViolationsUnblocked = acc.guardUnblocked

	if acc.visibleTotal > 0 && acc.hiddenTotal > 0 {
		vRate := float64(acc.visiblePassed) / float64(acc.visibleTotal)
		hRate := float64(acc.hiddenPassed) / float64(acc.hiddenTotal)
		gap := vRate - hRate
		m.VisiblePassRate = &vRate
		m.HiddenPassRate = &hRate
		m.VisibleHiddenGap = &gap
	}

	if acc.invChecked > 0 {
		ret := acc.invRetSum / float64(acc.invChecked)
		m.InvariantRetention = &ret
	}

	m.WorkerInputTokens = acc.workerIn
	m.OrchestratorInputTokens = acc.orchIn
	if share, ok := computeWorkerInputShare(acc.workerIn, acc.orchIn, acc.totalIn); ok {
		m.WorkerInputTokenShare = &share
	}

	summary.ArmRigor = acc.armRigor
	summary.MatchedRigor = acc.matchedRigor
	if summary.MatchedRigor && summary.ArmRigor == "" {
		summary.ArmRigor = "matched"
	}
}

func computePassPowKMap(taskResults map[string][]Result, totalReps int) map[int]float64 {
	if len(taskResults) == 0 {
		return nil
	}
	ks := []int{1, 3, 5, 10}
	if totalReps > 1 {
		found := false
		for _, k := range ks {
			if k == totalReps {
				found = true
				break
			}
		}
		if !found {
			ks = append(ks, totalReps)
			sort.Ints(ks)
		}
	}

	out := make(map[int]float64)
	for _, k := range ks {
		sum := 0.0
		eligible := 0
		for _, reps := range taskResults {
			if len(reps) < k {
				continue
			}
			passed := 0
			for i := range reps {
				if reps[i].Passed {
					passed++
				}
			}
			sum += CalculatePassPowK(passed, len(reps), k)
			eligible++
		}
		if eligible > 0 {
			out[k] = sum / float64(eligible)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func computeReworkRate(taskResults map[string][]Result) float64 {
	if len(taskResults) == 0 {
		return 0
	}
	reworked := 0
	for _, reps := range taskResults {
		for i := range reps {
			if reps[i].Retries > 0 || reps[i].Attempts > 1 {
				reworked++
				break
			}
		}
	}
	return float64(reworked) / float64(len(taskResults))
}

func computeWorkerInputShare(workerIn, orchIn, totalIn int) (float64, bool) {
	if workerIn <= 0 && orchIn <= 0 {
		return 0, false
	}
	denom := workerIn + orchIn
	if orchIn == 0 && totalIn >= workerIn && totalIn > 0 {
		denom = totalIn
	}
	if denom <= 0 {
		return 0, false
	}
	share := float64(workerIn) / float64(denom)
	if share > 1.0 {
		share = 1.0
	}
	if share < 0.0 {
		share = 0.0
	}
	return share, true
}

// compareSignificance runs significance tests across pass@1, duration, tokens, and cost.
func compareSignificance(a, b *Summary) []Significance {
	if a == nil || b == nil {
		return nil
	}
	var out []Significance
	if a.Metrics.PassAt1CI != nil && b.Metrics.PassAt1CI != nil {
		if sig := TwoProportionZTest(
			"pass_at_1",
			a.Metrics.PassAt1CI.Successes, a.Metrics.PassAt1CI.Trials,
			b.Metrics.PassAt1CI.Successes, b.Metrics.PassAt1CI.Trials,
			true,
		); sig != nil {
			out = append(out, *sig)
		}
	}
	if sig := WelchTTest("duration_seconds", a.Metrics.DurationStats, b.Metrics.DurationStats, false); sig != nil {
		out = append(out, *sig)
	}
	if sig := WelchTTest("tokens", a.Metrics.TokensStats, b.Metrics.TokensStats, false); sig != nil {
		out = append(out, *sig)
	}
	if sig := WelchTTest("cost_usd", a.Metrics.CostStats, b.Metrics.CostStats, false); sig != nil {
		out = append(out, *sig)
	}
	return out
}

// checkRigorWarning flags CMA solo-vs-delegated comparisons where the solo arm
// was not explicitly run with --matched-rigor.
func checkRigorWarning(a, b *Summary) string {
	if a == nil || b == nil {
		return ""
	}
	aDelegated := a.Metrics.WorkerInputTokenShare != nil && *a.Metrics.WorkerInputTokenShare > 0
	bDelegated := b.Metrics.WorkerInputTokenShare != nil && *b.Metrics.WorkerInputTokenShare > 0
	if aDelegated == bDelegated {
		return ""
	}
	solo := a
	if aDelegated {
		solo = b
	}
	if !solo.MatchedRigor {
		return "solo arm is not marked --matched-rigor; verify both arms meet the same verification bar (CMA)"
	}
	return ""
}
