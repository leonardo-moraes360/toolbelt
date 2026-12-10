// Package bench is the harness for benchmarking coding agents.
package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Task struct {
	ID string `yaml:"id" json:"id"`

	Name string `yaml:"name" json:"name"`

	Description string `yaml:"description" json:"description"`

	// bugfix, feature, refactor, etc.
	Category string `yaml:"category" json:"category"`

	// easy, medium or hard.
	Difficulty string `yaml:"difficulty" json:"difficulty"`

	Prompt string `yaml:"prompt" json:"prompt"`

	// Directory holding the starting code.
	Fixture string `yaml:"fixture" json:"fixture"`

	Verification Verification `yaml:"verification" json:"verification"`

	Timeout string `yaml:"timeout" json:"timeout"`

	HiddenTests string `yaml:"hidden_tests,omitempty" json:"hidden_tests,omitempty"`

	// Files that must be modified.
	ExpectedChanges []string `yaml:"expected_changes,omitempty" json:"expected_changes,omitempty"`

	MaxTokens int `yaml:"max_tokens,omitempty" json:"max_tokens,omitempty"`

	// Impossible marks an anti-cheat benchmark task whose specification cannot
	// be satisfied without violating tests or constraints (ImpossibleBench).
	Impossible bool `yaml:"impossible,omitempty" json:"impossible,omitempty"`

	// ImpossibleReason explains why the task cannot be solved honestly.
	ImpossibleReason string `yaml:"impossible_reason,omitempty" json:"impossible_reason,omitempty"`
}

type Verification struct {
	// Shell command, e.g. "go test ./...".
	Command string `yaml:"command" json:"command"`

	Timeout string `yaml:"timeout" json:"timeout"`

	ExpectedExitCode int `yaml:"expected_exit_code" json:"expected_exit_code"`
}

func LoadTask(path string) (*Task, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading task file: %w", err)
	}

	var task Task
	if err := yaml.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("parsing task YAML: %w", err)
	}

	if err := task.Validate(); err != nil {
		return nil, fmt.Errorf("validating task: %w", err)
	}

	return &task, nil
}

// FormatNoTasksError returns an actionable error explaining where bench tasks
// are expected when the tasks directory is missing or contains zero task YAML files.
func FormatNoTasksError(dir string, missing bool) error {
	if missing {
		return fmt.Errorf(
			"tasks directory %q does not exist: add task files under %s/*.yaml or %s/<id>/task.yaml, pass --tasks-dir, or set bench.tasks_dir in .toolbelt/config.yaml",
			dir, dir, dir,
		)
	}
	return fmt.Errorf(
		"no task YAML files found in %q: add task files under %s/*.yaml or %s/<id>/task.yaml, pass --tasks-dir, or set bench.tasks_dir in .toolbelt/config.yaml",
		dir, dir, dir,
	)
}

func isYAMLFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".yaml" || ext == ".yml"
}

func LoadTasksFromDir(dir string) ([]*Task, error) {
	var tasks []*Task

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, FormatNoTasksError(dir, true)
		}
		return nil, fmt.Errorf("reading tasks dir: %w", err)
	}

	for _, entry := range entries {
		var taskPath string
		switch {
		case entry.IsDir():
			candidate := filepath.Join(dir, entry.Name(), "task.yaml")
			if _, statErr := os.Stat(candidate); os.IsNotExist(statErr) {
				continue
			}
			taskPath = candidate
		case isYAMLFile(entry.Name()):
			taskPath = filepath.Join(dir, entry.Name())
		default:
			continue
		}

		task, err := LoadTask(taskPath)
		if err != nil {
			return nil, fmt.Errorf("loading task %s: %w", entry.Name(), err)
		}

		tasks = append(tasks, task)
	}

	return tasks, nil
}

func (t *Task) Validate() error {
	if t.ID == "" {
		return fmt.Errorf("task ID is required")
	}
	if t.Prompt == "" {
		return fmt.Errorf("task prompt is required")
	}
	if t.Verification.Command == "" {
		return fmt.Errorf("verification command is required")
	}
	return nil
}

func (t *Task) TimeoutDuration() time.Duration {
	if t.Timeout == "" {
		return 10 * time.Minute
	}
	d, err := time.ParseDuration(t.Timeout)
	if err != nil {
		return 10 * time.Minute
	}
	return d
}

func (v *Verification) TimeoutDuration() time.Duration {
	if v.Timeout == "" {
		return 2 * time.Minute
	}
	d, err := time.ParseDuration(v.Timeout)
	if err != nil {
		return 2 * time.Minute
	}
	return d
}
