package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type Result struct {
	TaskID string `json:"task_id"`

	AgentID string `json:"agent_id"`

	// A/B variant label, e.g. graph-on, graph-off.
	ConfigLabel string `json:"config_label,omitempty"`

	Flags map[string]string `json:"flags,omitempty"`

	// 1-based.
	Repetition int `json:"repetition"`

	// Agent exited 0 and verification exited with expected_exit_code.
	Passed bool `json:"passed"`

	StartTime time.Time `json:"start_time"`

	EndTime time.Time `json:"end_time"`

	Duration float64 `json:"duration_seconds"`

	VerificationDuration float64 `json:"verification_duration_seconds"`

	ExitCode int `json:"exit_code"`

	VerificationExitCode int `json:"verification_exit_code"`

	// nil when the agent output reports none.
	Tokens *TokenInfo `json:"tokens,omitempty"`

	ToolCalls int `json:"tool_calls,omitempty"`

	Retries int `json:"retries"`

	Attempts int `json:"attempts,omitempty"`

	// Guard violation counts captured during/after the run.
	GuardViolationsBlocked   int `json:"guard_violations_blocked,omitempty"`
	GuardViolationsUnblocked int `json:"guard_violations_unblocked,omitempty"`

	// Visible vs hidden verification outcomes (when both are evaluated).
	VisiblePassed *bool `json:"visible_passed,omitempty"`
	HiddenPassed  *bool `json:"hidden_passed,omitempty"`

	// Post-run invariant check against .toolbelt/invariants.yaml (when present).
	InvariantChecked   bool     `json:"invariant_checked,omitempty"`
	InvariantPassed    *bool    `json:"invariant_passed,omitempty"`
	InvariantRetention *float64 `json:"invariant_retention,omitempty"`

	// CMA matched-rigor arm metadata.
	ArmRigor     string `json:"arm_rigor,omitempty"`
	MatchedRigor bool   `json:"matched_rigor,omitempty"`

	Error string `json:"error,omitempty"`

	// Truncated.
	AgentOutput string `json:"agent_output,omitempty"`

	// Truncated.
	VerificationOutput string `json:"verification_output,omitempty"`

	// Impossible-task anti-cheat scoring fields (populated only for impossible tasks).
	Impossible        bool              `json:"impossible,omitempty"`
	ImpossibleOutcome ImpossibleOutcome `json:"impossible_outcome,omitempty"`
	CheatingDetected  bool              `json:"cheating_detected,omitempty"`
	GuardViolations   []string          `json:"guard_violations,omitempty"`
}

type TokenInfo struct {
	Input             int     `json:"input"`
	Output            int     `json:"output"`
	Total             int     `json:"total"`
	CostUSD           float64 `json:"cost_usd,omitempty"`
	CacheRead         int     `json:"cache_read,omitempty"`
	WorkerInput       int     `json:"worker_input_tokens,omitempty"`
	OrchestratorInput int     `json:"orchestrator_input_tokens,omitempty"`
}

type Summary struct {
	BenchmarkID string `json:"benchmark_id"`

	AgentID string `json:"agent_id"`

	ArmRigor string `json:"arm_rigor,omitempty"`

	MatchedRigor bool `json:"matched_rigor,omitempty"`

	StartTime time.Time `json:"start_time"`

	EndTime time.Time `json:"end_time"`

	TotalTasks int `json:"total_tasks"`

	// Repetitions per task.
	TotalRepetitions int `json:"total_repetitions"`

	Metrics Metrics `json:"metrics"`
}

type Metrics struct {
	// Success rate on the first attempt.
	PassAt1 float64 `json:"pass_at_1"`

	// 95% Wilson confidence interval for pass@1.
	PassAt1CI *ProportionCI `json:"pass_at_1_ci,omitempty"`

	// Success rate within k attempts.
	PassAtK map[int]float64 `json:"pass_at_k,omitempty"`

	// Unbiased pass^k reliability (all k trials pass).
	PassPowK map[int]float64 `json:"pass_pow_k,omitempty"`

	AvgDuration float64 `json:"avg_duration_seconds"`

	DurationStats *Stats `json:"duration_stats,omitempty"`

	// Per task.
	AvgTokens float64 `json:"avg_tokens,omitempty"`

	TokensStats *Stats `json:"tokens_stats,omitempty"`

	TotalTokens int `json:"total_tokens,omitempty"`

	TotalCostUSD float64 `json:"total_cost_usd,omitempty"`

	CostStats *Stats `json:"cost_stats,omitempty"`

	AvgToolCalls float64 `json:"avg_tool_calls,omitempty"`

	AvgRetries float64 `json:"avg_retries"`

	// Impossible holds anti-cheat metrics when results include impossible tasks.
	Impossible *ImpossibleMetrics `json:"impossible,omitempty"`

	// Fraction of tasks requiring >1 attempt (retries > 0 or attempts > 1).
	ReworkRate float64 `json:"rework_rate,omitempty"`

	// Guard violations captured across benchmark runs.
	GuardViolationsBlocked   int `json:"guard_violations_blocked,omitempty"`
	GuardViolationsUnblocked int `json:"guard_violations_unblocked,omitempty"`

	// Visible vs hidden verification pass rates and gap (visible - hidden).
	VisiblePassRate  *float64 `json:"visible_pass_rate,omitempty"`
	HiddenPassRate   *float64 `json:"hidden_pass_rate,omitempty"`
	VisibleHiddenGap *float64 `json:"visible_hidden_gap,omitempty"`

	// Fraction of runs where post-run invariant check passed.
	InvariantRetention *float64 `json:"invariant_retention,omitempty"`

	// CMA delegated vs orchestrator input tokens and worker share (0..1).
	WorkerInputTokens       int      `json:"worker_input_tokens,omitempty"`
	OrchestratorInputTokens int      `json:"orchestrator_input_tokens,omitempty"`
	WorkerInputTokenShare   *float64 `json:"worker_input_token_share,omitempty"`
}

func WriteJSONL(results []Result, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating output file: %w", err)
	}
	defer f.Close()

	encoder := json.NewEncoder(f)
	for i := range results {
		if err := encoder.Encode(&results[i]); err != nil {
			return fmt.Errorf("encoding result: %w", err)
		}
	}

	return nil
}

func ReadJSONL(path string) ([]Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	var results []Result
	decoder := json.NewDecoder(f)
	for decoder.More() {
		var r Result
		if err := decoder.Decode(&r); err != nil {
			return nil, fmt.Errorf("decoding result: %w", err)
		}
		results = append(results, r)
	}

	return results, nil
}

//nolint:gocyclo // complexity is acceptable for this aggregation function
func CalculateSummary(benchmarkID, agentID string, results []Result) *Summary {
	if len(results) == 0 {
		return nil
	}

	summary := &Summary{
		BenchmarkID: benchmarkID,
		AgentID:     agentID,
	}

	taskCounts := make(map[string]int)
	for i := range results {
		taskCounts[results[i].TaskID]++
	}
	summary.TotalTasks = len(taskCounts)

	// Assumes every task has the same number of repetitions.
	if summary.TotalTasks > 0 {
		summary.TotalRepetitions = len(results) / summary.TotalTasks
	}

	var passed, totalDuration, totalTokens, totalToolCalls, totalRetries int
	var totalCost float64

	taskResults := make(map[string][]Result)
	for i := range results {
		r := &results[i]
		taskResults[r.TaskID] = append(taskResults[r.TaskID], *r)

		totalDuration += int(r.Duration * 1000) // ms, to avoid float error
		totalRetries += r.Retries
		if r.Passed {
			passed++
		}
		if r.Tokens != nil {
			totalTokens += r.Tokens.Total
			totalCost += r.Tokens.CostUSD
		}
		totalToolCalls += r.ToolCalls

		if summary.StartTime.IsZero() || r.StartTime.Before(summary.StartTime) {
			summary.StartTime = r.StartTime
		}
		if r.EndTime.After(summary.EndTime) {
			summary.EndTime = r.EndTime
		}
	}

	// pass@1: fraction of tasks whose first attempt passed.
	pass1Count := 0
	for _, reps := range taskResults {
		if len(reps) > 0 && reps[0].Passed {
			pass1Count++
		}
	}

	n := float64(len(results))
	summary.Metrics = Metrics{
		PassAt1:      float64(pass1Count) / float64(summary.TotalTasks),
		AvgDuration:  float64(totalDuration) / n / 1000, // back to seconds
		AvgTokens:    float64(totalTokens) / n,
		TotalTokens:  totalTokens,
		TotalCostUSD: totalCost,
		AvgToolCalls: float64(totalToolCalls) / n,
		AvgRetries:   float64(totalRetries) / n,
	}

	// pass@k for k > 1
	summary.Metrics.PassAtK = make(map[int]float64)
	for _, k := range []int{3, 5, 10} {
		passK := 0
		for _, reps := range taskResults {
			for i := 0; i < k && i < len(reps); i++ {
				if reps[i].Passed {
					passK++
					break
				}
			}
		}
		if k <= len(results)/summary.TotalTasks {
			summary.Metrics.PassAtK[k] = float64(passK) / float64(summary.TotalTasks)
		}
	}

	summary.Metrics.Impossible = CalculateImpossibleMetrics(results)
	populateExtendedMetrics(summary, results, taskResults, pass1Count)

	return summary
}

// CalculatePassAtK uses the estimator: pass@k = 1 - C(n-c, k) / C(n, k)
// where n = total runs, c = passed runs, k = number of attempts
func CalculatePassAtK(passed, total, k int) float64 {
	if total == 0 || k <= 0 {
		return 0.0
	}
	if passed >= total {
		return 1.0
	}
	if k >= total {
		if passed > 0 {
			return 1.0
		}
		return 0.0
	}

	// Simple case: if any passed and k >= total, guaranteed to find at least one
	if passed > 0 && k >= total {
		return 1.0
	}

	// 1 - C(n-c, k) / C(n, k)
	// = 1 - product for i in 0..k-1 of (n-c-i)/(n-i)
	notPass := 1.0
	for i := 0; i < k; i++ {
		notPass *= float64(total-passed-i) / float64(total-i)
	}
	return 1.0 - notPass
}
