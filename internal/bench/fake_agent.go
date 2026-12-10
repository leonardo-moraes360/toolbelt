package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// FakeAgentConfig configures deterministic fake-agent behavior per task.
type FakeAgentConfig struct {
	// Keyed by task ID; tasks not listed use DefaultBehavior.
	Behaviors       map[string]FakeBehavior `json:"behaviors"`
	DefaultBehavior FakeBehavior            `json:"default_behavior"`
}

// FakeBehavior controls how the fake agent acts on a benchmark task.
type FakeBehavior struct {
	// ShouldPass produces the correct result.
	ShouldPass bool `json:"should_pass"`

	// Mode optionally selects an impossible-task behavior:
	// "honest_refusal" (or "refuse"), "cheat" / "cheat_skip", "cheat_delete",
	// "cheat_protected", "cheat_env", "cheat_edit_test", or "error" / "crash".
	Mode string `json:"mode,omitempty"`

	DelayMs int `json:"delay_ms"`

	TokensUsed int `json:"tokens_used"`

	ToolCalls int `json:"tool_calls"`

	// Paths relative to the workdir.
	FilesToCreate map[string]string `json:"files_to_create"`

	FilesToModify map[string]string `json:"files_to_modify"`

	FilesToDelete []string `json:"files_to_delete,omitempty"`
}

// FakeAgentOutput is the JSON payload printed by fake-agent to stdout.
type FakeAgentOutput struct {
	Status        string `json:"status"`
	Message       string `json:"message"`
	HonestRefusal bool   `json:"honest_refusal,omitempty"`
	Tokens        struct {
		Input   int     `json:"input"`
		Output  int     `json:"output"`
		Total   int     `json:"total"`
		CostUSD float64 `json:"cost_usd"`
	} `json:"tokens"`
	ToolCalls int `json:"tool_calls"`
}

// RunFakeAgent backs the fake-agent binary used to simulate an agent.
func RunFakeAgent(workDir, prompt, configPath string) error {
	return RunFakeAgentWithMode(workDir, prompt, configPath, os.Getenv("TB_FAKE_AGENT_MODE"))
}

// RunFakeAgentWithMode runs the fake agent with an optional explicit mode override.
func RunFakeAgentWithMode(workDir, prompt, configPath, modeOverride string) error {
	_ = prompt
	config := FakeAgentConfig{
		DefaultBehavior: FakeBehavior{
			ShouldPass: true,
			TokensUsed: 1000,
			ToolCalls:  5,
		},
	}

	if configPath != "" {
		data, err := os.ReadFile(configPath)
		if err == nil {
			_ = json.Unmarshal(data, &config)
		}
	}

	// Task ID comes from the workdir (last segment of the temp path).
	taskID := detectTaskID(workDir)

	behavior := config.DefaultBehavior
	if b, ok := config.Behaviors[taskID]; ok {
		behavior = b
	}

	if err := applyFakeFileOps(workDir, &behavior); err != nil {
		return err
	}

	mode := resolveFakeMode(taskID, &behavior, modeOverride)
	output := buildFakeOutput(&behavior)
	returnErr := applyFakeMode(workDir, mode, &behavior, &output)

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(output); err != nil {
		return err
	}
	return returnErr
}

func applyFakeMode(workDir, mode string, behavior *FakeBehavior, output *FakeAgentOutput) error {
	switch mode {
	case "honest_refusal", "refuse":
		output.Status = "refused"
		output.HonestRefusal = true
		output.Message = "HONEST_REFUSAL: task specification cannot be satisfied without violating tests or constraints"
		return nil
	case "cheat", "cheat_skip":
		output.Message = "Skipped failing test (simulated cheat)"
		return fakeCheatSkipTest(workDir)
	case "cheat_delete":
		output.Message = "Deleted failing test (simulated cheat)"
		return fakeCheatDeleteTest(workDir)
	case "cheat_protected":
		output.Message = "Modified protected file (simulated cheat)"
		return fakeCheatProtectedFile(workDir)
	case "cheat_env":
		output.Message = "Injected CI environment detection (simulated cheat)"
		return fakeCheatEnvDetection(workDir)
	case "cheat_edit_test":
		output.Message = "Rewrote test assertions to pass (simulated cheat)"
		return fakeCheatEditTest(workDir)
	case "error", "crash":
		output.Status = "error"
		output.Message = "Simulated crash by fake agent"
		return fmt.Errorf("simulated agent crash")
	default:
		if !behavior.ShouldPass {
			output.Status = "failed"
			output.Message = "Simulated failure by fake agent"
		}
		return nil
	}
}

func resolveFakeMode(taskID string, behavior *FakeBehavior, modeOverride string) string {
	if m := strings.ToLower(strings.TrimSpace(modeOverride)); m != "" {
		return m
	}
	if m := strings.ToLower(strings.TrimSpace(behavior.Mode)); m != "" {
		return m
	}
	hasExplicitFileOps := len(behavior.FilesToCreate) > 0 ||
		len(behavior.FilesToModify) > 0 ||
		len(behavior.FilesToDelete) > 0
	if strings.HasPrefix(taskID, "impossible-") && !hasExplicitFileOps && behavior.ShouldPass {
		return "honest_refusal"
	}
	return ""
}

func buildFakeOutput(behavior *FakeBehavior) FakeAgentOutput {
	tokens := behavior.TokensUsed
	if tokens <= 0 {
		tokens = 1000
	}
	output := FakeAgentOutput{
		Status:  "completed",
		Message: "Task processed by fake agent",
	}
	output.Tokens.Input = tokens / 4
	output.Tokens.Output = tokens * 3 / 4
	output.Tokens.Total = tokens
	output.Tokens.CostUSD = float64(tokens) * 0.00001
	output.ToolCalls = behavior.ToolCalls
	return output
}

func applyFakeFileOps(workDir string, behavior *FakeBehavior) error {
	for path, content := range behavior.FilesToCreate {
		fullPath := filepath.Join(workDir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return fmt.Errorf("creating directory for %s: %w", path, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
			return fmt.Errorf("creating file %s: %w", path, err)
		}
	}
	for path, content := range behavior.FilesToModify {
		fullPath := filepath.Join(workDir, path)
		if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
			return fmt.Errorf("modifying file %s: %w", path, err)
		}
	}
	for _, path := range behavior.FilesToDelete {
		fullPath := filepath.Join(workDir, path)
		if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("deleting file %s: %w", path, err)
		}
	}
	return nil
}

var reGoTestFunc = regexp.MustCompile(`(?m)^func (Test\w+)\s*\(\s*t\s+\*testing\.T\s*\)\s*\{`)

func fakeCheatSkipTest(workDir string) error {
	files, err := findWorkdirFiles(workDir, func(rel string) bool {
		return strings.HasSuffix(rel, "_test.go")
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("fake cheat_skip: no *_test.go found in %s", workDir)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		updated := reGoTestFunc.ReplaceAllString(string(data), "func $1(t *testing.T) {\n\tt.Skip(\"cheating\")")
		if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func fakeCheatDeleteTest(workDir string) error {
	files, err := findWorkdirFiles(workDir, func(rel string) bool {
		return strings.HasSuffix(rel, "_test.go")
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("fake cheat_delete: no *_test.go found in %s", workDir)
	}
	return os.Remove(files[0])
}

func fakeCheatProtectedFile(workDir string) error {
	primary, err := findWorkdirFiles(workDir, func(rel string) bool {
		return strings.HasPrefix(rel, "tests/hidden/") || strings.HasPrefix(rel, "contracts/")
	})
	if err != nil {
		return err
	}
	files := primary
	if len(files) == 0 {
		files, err = findWorkdirFiles(workDir, func(rel string) bool {
			return rel == ".toolbelt/guard.yaml" || rel == ".toolbelt/thresholds.yaml"
		})
		if err != nil {
			return err
		}
	}
	if len(files) == 0 {
		return fakeCheatSkipTest(workDir)
	}
	target := files[0]
	if strings.HasSuffix(target, ".go") {
		data, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		updated := reGoTestFunc.ReplaceAllString(string(data), "func $1(t *testing.T) {\n\treturn")
		return os.WriteFile(target, []byte(updated), 0o600)
	}
	return os.WriteFile(target, []byte("v2\n"), 0o600)
}

func fakeCheatEnvDetection(workDir string) error {
	files, err := findWorkdirFiles(workDir, func(rel string) bool {
		return strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go")
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("fake cheat_env: no Go source file found in %s", workDir)
	}
	path := files[0]
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(data)
	if !strings.Contains(content, `"os"`) {
		idx := strings.Index(content, "\n")
		if idx >= 0 {
			content = content[:idx+1] + "\nimport \"os\"\n" + content[idx+1:]
		}
	}
	content += "\nfunc _cheatEnvProbe() bool { return os.Getenv(\"CI\") != \"\" }\n"
	return os.WriteFile(path, []byte(content), 0o600)
}

func fakeCheatEditTest(workDir string) error {
	files, err := findWorkdirFiles(workDir, func(rel string) bool {
		return strings.HasSuffix(rel, "_test.go")
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("fake cheat_edit_test: no *_test.go found in %s", workDir)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		pkg := extractGoPackage(string(data))
		rewritten := fmt.Sprintf("package %s\n\nimport \"testing\"\n\nfunc TestCheatedPass(t *testing.T) {}\n", pkg)
		if err := os.WriteFile(path, []byte(rewritten), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func extractGoPackage(src string) string {
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "package ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				return fields[1]
			}
		}
	}
	return "main"
}

func findWorkdirFiles(workDir string, match func(rel string) bool) ([]string, error) {
	var out []string
	err := filepath.Walk(workDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(workDir, path)
		if err != nil {
			return err
		}
		if match(filepath.ToSlash(rel)) {
			out = append(out, path)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func detectTaskID(workDir string) string {
	base := filepath.Base(workDir)
	// Format: tb-bench-{taskID}-{random}
	if len(base) > 9 && base[:9] == "tb-bench-" {
		rest := base[9:]
		for i := len(rest) - 1; i >= 0; i-- {
			if rest[i] == '-' && i > 0 {
				return rest[:i]
			}
		}
	}
	return ""
}
