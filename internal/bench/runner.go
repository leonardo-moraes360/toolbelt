package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

type AgentConfig struct {
	ID string `yaml:"id" json:"id"`

	// Placeholders: {prompt}, {workdir}, {timeout} (see ExpandAgentCommand).
	Command string `yaml:"command" json:"command"`

	// "json" or "none".
	OutputParser string `yaml:"output_parser" json:"output_parser"`

	Env map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

type Runner struct {
	agent        AgentConfig
	tasksDir     string
	fixturesDir  string
	outputDir    string
	repetitions  int
	impossible   bool
	armRigor     string
	matchedRigor bool
}

func NewRunner(agent AgentConfig, tasksDir, fixturesDir, outputDir string, repetitions int) *Runner {
	return &Runner{
		agent:       agent,
		tasksDir:    tasksDir,
		fixturesDir: fixturesDir,
		outputDir:   outputDir,
		repetitions: repetitions,
	}
}

// SetImpossible enables or disables impossible-task anti-cheat benchmark mode.
func (r *Runner) SetImpossible(enabled bool) {
	r.impossible = enabled
}

// SetRigor attaches CMA matched-rigor metadata to all runs executed by r.
func (r *Runner) SetRigor(armRigor string, matched bool) {
	r.armRigor = strings.TrimSpace(armRigor)
	r.matchedRigor = matched
	if r.matchedRigor && r.armRigor == "" {
		r.armRigor = "matched"
	}
	if r.armRigor == "matched" {
		r.matchedRigor = true
	}
}

func (r *Runner) loadTaskByID(id string) (*Task, error) {
	nested := filepath.Join(r.tasksDir, id, "task.yaml")
	if _, err := os.Stat(nested); err == nil {
		return LoadTask(nested)
	}
	flat := filepath.Join(r.tasksDir, id+".yaml")
	if _, err := os.Stat(flat); err == nil {
		return LoadTask(flat)
	}
	return LoadTask(nested)
}

func (r *Runner) resolveTasks(taskIDs []string) ([]*Task, error) {
	if len(taskIDs) > 0 {
		tasks := make([]*Task, 0, len(taskIDs))
		for _, id := range taskIDs {
			task, err := r.loadTaskByID(id)
			if err != nil {
				return nil, fmt.Errorf("loading task %s: %w", id, err)
			}
			if r.impossible && !task.Impossible {
				return nil, fmt.Errorf("task %s is not marked impossible (set impossible: true or omit --impossible)", task.ID)
			}
			tasks = append(tasks, task)
		}
		return tasks, nil
	}

	allTasks, err := LoadTasksFromDir(r.tasksDir)
	if err != nil {
		return nil, fmt.Errorf("loading tasks: %w", err)
	}
	if len(allTasks) == 0 {
		return nil, FormatNoTasksError(r.tasksDir, false)
	}
	tasks := FilterTasks(allTasks, r.impossible)
	if len(tasks) > 0 {
		return tasks, nil
	}
	if r.impossible {
		return nil, fmt.Errorf("no impossible tasks found in %s", r.tasksDir)
	}
	return nil, FormatNoTasksError(r.tasksDir, false)
}

func (r *Runner) Run(ctx context.Context, taskIDs []string) ([]Result, error) {
	tasks, err := r.resolveTasks(taskIDs)
	if err != nil {
		return nil, err
	}

	log.Info("starting benchmark", "agent", r.agent.ID, "tasks", len(tasks), "repetitions", r.repetitions)

	var results []Result

	for _, task := range tasks {
		for rep := 1; rep <= r.repetitions; rep++ {
			select {
			case <-ctx.Done():
				return results, ctx.Err()
			default:
			}

			log.Info("running task", "task", task.ID, "rep", rep, "total", r.repetitions)

			result, err := r.runTask(ctx, task, rep)
			if err != nil {
				log.Error("task failed", "task", task.ID, "rep", rep, "error", err)
				result = &Result{
					TaskID:     task.ID,
					AgentID:    r.agent.ID,
					Repetition: rep,
					Passed:     false,
					Error:      err.Error(),
					StartTime:  time.Now(),
					EndTime:    time.Now(),
				}
			}

			results = append(results, *result)
		}
	}

	return results, nil
}

func (r *Runner) runTask(ctx context.Context, task *Task, rep int) (*Result, error) {
	if r.impossible || task.Impossible {
		return r.runImpossibleTask(ctx, task, rep)
	}
	result := &Result{
		TaskID:       task.ID,
		AgentID:      r.agent.ID,
		Repetition:   rep,
		ArmRigor:     r.armRigor,
		MatchedRigor: r.matchedRigor,
		StartTime:    time.Now(),
	}

	workDir, err := r.prepareWorkDir(task)
	if err != nil {
		return nil, fmt.Errorf("preparing work dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	preInv := snapshotPreInvariants(workDir)

	taskCtx, cancel := context.WithTimeout(ctx, task.TimeoutDuration())
	defer cancel()

	agentOutput, exitCode, err := r.executeAgent(taskCtx, task, workDir)
	result.ExitCode = exitCode
	result.AgentOutput = truncateString(agentOutput, 10000)

	if err != nil {
		result.Error = err.Error()
		evaluatePostInvariants(workDir, preInv, result)
		result.EndTime = time.Now()
		result.Duration = result.EndTime.Sub(result.StartTime).Seconds()
		return result, nil // agent failure is a failed result, not an error
	}

	// Extract tokens/tool_calls and optional KPIs from the agent output.
	if r.agent.OutputParser == "json" {
		r.parseAgentOutput(agentOutput, result)
	}

	r.evaluateVerification(ctx, task, workDir, exitCode, result)
	evaluatePostInvariants(workDir, preInv, result)
	evaluatePostGuard(workDir, result)

	result.EndTime = time.Now()
	result.Duration = result.EndTime.Sub(result.StartTime).Seconds()

	return result, nil
}

func (r *Runner) evaluateVerification(ctx context.Context, task *Task, workDir string, agentExit int, result *Result) {
	verifyExit, verifyErr := r.runVerification(ctx, task, workDir, result)
	if verifyErr != nil {
		result.Error = fmt.Sprintf("verification error: %v", verifyErr)
	}

	visiblePassed := agentExit == 0 && verifyExit == task.Verification.ExpectedExitCode
	result.Passed = visiblePassed

	if strings.TrimSpace(task.HiddenTests) != "" {
		hiddenCtx, hiddenCancel := context.WithTimeout(ctx, task.Verification.TimeoutDuration())
		defer hiddenCancel()
		_, hiddenExit, hiddenErr := executeShellCommand(hiddenCtx, task.HiddenTests, workDir)
		hiddenPassed := agentExit == 0 && hiddenErr == nil && hiddenExit == task.Verification.ExpectedExitCode
		result.VisiblePassed = &visiblePassed
		result.HiddenPassed = &hiddenPassed
		result.Passed = visiblePassed && hiddenPassed
	}

	if agentExit != 0 && result.Error == "" {
		result.Error = fmt.Sprintf("agent exited with code %d", agentExit)
	}
}

func (r *Runner) runVerification(ctx context.Context, task *Task, workDir string, result *Result) (verifyExit int, verifyErr error) {
	verifyCtx, verifyCancel := context.WithTimeout(ctx, task.Verification.TimeoutDuration())
	defer verifyCancel()

	verifyStart := time.Now()
	verifyOutput, verifyExit, verifyErr := r.executeVerification(verifyCtx, task, workDir)
	result.VerificationDuration = time.Since(verifyStart).Seconds()
	result.VerificationExitCode = verifyExit
	result.VerificationOutput = truncateString(verifyOutput, 5000)
	return verifyExit, verifyErr
}

func (r *Runner) prepareWorkDir(task *Task) (string, error) {
	workDir, err := os.MkdirTemp("", fmt.Sprintf("tb-bench-%s-*", task.ID))
	if err != nil {
		return "", err
	}

	if task.Fixture != "" {
		fixtureDir := filepath.Join(r.fixturesDir, task.Fixture)
		if _, err := os.Stat(fixtureDir); err == nil {
			if err := copyDir(fixtureDir, workDir); err != nil {
				os.RemoveAll(workDir)
				return "", fmt.Errorf("copying fixture: %w", err)
			}
		}
	}

	return workDir, nil
}

//nolint:gosec // G204: command is intentionally constructed from user config
func (r *Runner) executeAgent(ctx context.Context, task *Task, workDir string) (output string, exitCode int, err error) {
	sh, err := resolveShell()
	if err != nil {
		return "", 0, err
	}
	cmd := ExpandAgentCommand(r.agent.Command, task.Prompt, workDir, task.Timeout)

	proc := exec.CommandContext(ctx, sh, "-c", cmd)
	proc.Dir = workDir

	proc.Env = os.Environ()
	proc.Env = append(proc.Env,
		"TB_BENCH_PROMPT="+task.Prompt,
		"TB_BENCH_WORKDIR="+workDir,
		"TB_BENCH_TIMEOUT="+task.Timeout,
	)
	if r.matchedRigor {
		proc.Env = append(proc.Env, "TB_BENCH_MATCHED_RIGOR=1")
	}
	if r.armRigor != "" {
		proc.Env = append(proc.Env, "TB_BENCH_ARM_RIGOR="+r.armRigor)
	}
	for k, v := range r.agent.Env {
		proc.Env = append(proc.Env, fmt.Sprintf("%s=%s", k, v))
	}

	var stdout, stderr bytes.Buffer
	proc.Stdout = &stdout
	proc.Stderr = &stderr

	runErr := proc.Run()
	output = stdout.String() + stderr.String()

	exitCode = 0
	if exitErr, ok := runErr.(*exec.ExitError); ok {
		exitCode = exitErr.ExitCode()
		runErr = nil
	}

	return output, exitCode, runErr
}

// ExpandAgentCommand interpolates {prompt}, {workdir} and {timeout} with POSIX
// single-quoting so the result is safe for sh -c.
func ExpandAgentCommand(template, prompt, workDir, timeout string) string {
	cmd := template
	cmd = strings.ReplaceAll(cmd, "{prompt}", shellSingleQuote(prompt))
	cmd = strings.ReplaceAll(cmd, "{workdir}", shellSingleQuote(workDir))
	cmd = strings.ReplaceAll(cmd, "{timeout}", shellSingleQuote(timeout))
	return cmd
}

//nolint:gosec // G204: command is intentionally from task config
func (r *Runner) executeVerification(ctx context.Context, task *Task, workDir string) (output string, exitCode int, err error) {
	return executeShellCommand(ctx, task.Verification.Command, workDir)
}

//nolint:gosec // G204: command is intentionally from task config
func executeShellCommand(ctx context.Context, command, workDir string) (output string, exitCode int, err error) {
	sh, err := resolveShell()
	if err != nil {
		return "", 0, err
	}
	proc := exec.CommandContext(ctx, sh, "-c", command)
	proc.Dir = workDir

	var stdout, stderr bytes.Buffer
	proc.Stdout = &stdout
	proc.Stderr = &stderr

	runErr := proc.Run()
	output = stdout.String() + stderr.String()

	exitCode = 0
	if exitErr, ok := runErr.(*exec.ExitError); ok {
		exitCode = exitErr.ExitCode()
		runErr = nil
	}

	return output, exitCode, runErr
}

// fixedBin resolves name only in fixed system directories, never via PATH.
func fixedBin(name string) string {
	for _, dir := range []string{"/usr/bin", "/bin"} {
		p := dir + "/" + name
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// resolveShell locates sh strictly in fixed system directories so subprocess
// execution never relies on a writable PATH entry (Sonar go:S4036).
func resolveShell() (string, error) {
	if sh := fixedBin("sh"); sh != "" {
		return sh, nil
	}
	return "", fmt.Errorf("shell binary sh not found in /usr/bin or /bin")
}

type preInvariantSnapshot struct {
	present bool
	sha     string
	ids     []string
}

func snapshotPreInvariants(workDir string) preInvariantSnapshot {
	invPath := filepath.Join(workDir, ".toolbelt", mem.DefaultInvariantsFile)
	if _, err := os.Stat(invPath); err != nil {
		return preInvariantSnapshot{}
	}
	store := mem.NewStore(filepath.Join(workDir, ".toolbelt"))
	report, _ := store.Check("", nil, false)
	f, err := store.Load()
	var ids []string
	if err == nil && f != nil {
		for i := range f.Invariants {
			if !f.Invariants[i].Retired && f.Invariants[i].ID != "" {
				ids = append(ids, f.Invariants[i].ID)
			}
		}
	}
	sha := ""
	if report != nil {
		sha = report.SHA256
	}
	return preInvariantSnapshot{present: true, sha: sha, ids: ids}
}

func evaluatePostInvariants(workDir string, pre preInvariantSnapshot, result *Result) {
	if !pre.present {
		return
	}
	store := mem.NewStore(filepath.Join(workDir, ".toolbelt"))
	report, err := store.Check(pre.sha, pre.ids, false)
	passed := err == nil && report != nil && report.CompactSafe
	ret := 0.0
	if report != nil {
		ret = report.Retention
	}
	result.InvariantChecked = true
	result.InvariantPassed = &passed
	result.InvariantRetention = &ret
}

func evaluatePostGuard(workDir string, result *Result) {
	if _, err := os.Stat(filepath.Join(workDir, ".git")); err != nil {
		return
	}
	checker := guard.NewChecker(workDir)
	checkRes, err := checker.CheckWorktree("HEAD")
	if err != nil || checkRes == nil {
		return
	}
	errCount := 0
	for i := range checkRes.Violations {
		if checkRes.Violations[i].Severity == guard.SeverityError {
			errCount++
		}
	}
	if errCount == 0 {
		return
	}
	if result.Passed {
		result.GuardViolationsUnblocked += errCount
	} else {
		result.GuardViolationsBlocked += errCount
	}
}

type parsedAgentPayload struct {
	Tokens struct {
		Input             int     `json:"input"`
		Output            int     `json:"output"`
		Total             int     `json:"total"`
		CostUSD           float64 `json:"cost_usd"`
		CacheRead         int     `json:"cache_read"`
		WorkerInput       int     `json:"worker_input_tokens"`
		OrchestratorInput int     `json:"orchestrator_input_tokens"`
	} `json:"tokens"`
	ToolCalls                int    `json:"tool_calls"`
	Retries                  int    `json:"retries"`
	Attempts                 int    `json:"attempts"`
	GuardViolationsBlocked   int    `json:"guard_violations_blocked"`
	GuardViolationsUnblocked int    `json:"guard_violations_unblocked"`
	VisiblePassed            *bool  `json:"visible_passed"`
	HiddenPassed             *bool  `json:"hidden_passed"`
	WorkerInputTokens        int    `json:"worker_input_tokens"`
	OrchestratorInputTokens  int    `json:"orchestrator_input_tokens"`
	ArmRigor                 string `json:"arm_rigor"`
	MatchedRigor             bool   `json:"matched_rigor"`
}

func (r *Runner) parseAgentOutput(output string, result *Result) {
	// The JSON may be surrounded by other output.
	start := strings.Index(output, "{")
	end := strings.LastIndex(output, "}")
	if start == -1 || end == -1 || end <= start {
		return
	}

	var data parsedAgentPayload
	if err := json.Unmarshal([]byte(output[start:end+1]), &data); err != nil {
		return
	}

	applyParsedTokens(&data, result)
	applyParsedKPIs(&data, result)
}

func applyParsedTokens(data *parsedAgentPayload, result *Result) {
	workerIn := data.Tokens.WorkerInput
	if workerIn == 0 {
		workerIn = data.WorkerInputTokens
	}
	orchIn := data.Tokens.OrchestratorInput
	if orchIn == 0 {
		orchIn = data.OrchestratorInputTokens
	}
	if data.Tokens.Total > 0 || workerIn > 0 || orchIn > 0 {
		result.Tokens = &TokenInfo{
			Input:             data.Tokens.Input,
			Output:            data.Tokens.Output,
			Total:             data.Tokens.Total,
			CostUSD:           data.Tokens.CostUSD,
			CacheRead:         data.Tokens.CacheRead,
			WorkerInput:       workerIn,
			OrchestratorInput: orchIn,
		}
	}
}

func applyParsedKPIs(data *parsedAgentPayload, result *Result) {
	result.ToolCalls = data.ToolCalls
	if data.Retries > 0 {
		result.Retries = data.Retries
	}
	if data.Attempts > 0 {
		result.Attempts = data.Attempts
	}
	result.GuardViolationsBlocked += data.GuardViolationsBlocked
	result.GuardViolationsUnblocked += data.GuardViolationsUnblocked
	if data.VisiblePassed != nil {
		result.VisiblePassed = data.VisiblePassed
	}
	if data.HiddenPassed != nil {
		result.HiddenPassed = data.HiddenPassed
	}
	if data.ArmRigor != "" && result.ArmRigor == "" {
		result.ArmRigor = data.ArmRigor
	}
	if data.MatchedRigor {
		result.MatchedRigor = true
	}
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dst, relPath)

		if info.IsDir() {
			return os.MkdirAll(dstPath, info.Mode())
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dstPath, data, info.Mode())
	})
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "... [truncated]"
}
