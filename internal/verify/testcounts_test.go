package verify

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
)

func TestParseTestCounts(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   *TestCounts
	}{
		{
			name:   "empty",
			output: "",
			want:   nil,
		},
		{
			name:   "plain_build_log_no_false_positive",
			output: "compiling main.go\n3 passed through the filter in 0.2s\ndone\n",
			want:   nil,
		},
		{
			name: "go_test_verbose",
			output: "=== RUN   TestAlpha\n--- PASS: TestAlpha (0.00s)\n" +
				"=== RUN   TestBeta\n--- FAIL: TestBeta (0.01s)\n" +
				"=== RUN   TestGamma\n--- SKIP: TestGamma (0.00s)\nFAIL\n",
			want: &TestCounts{Passed: 1, Failed: 1, Skipped: 1, Total: 3},
		},
		{
			name: "go_test_packages",
			output: "ok  \tgithub.com/acme/a\t0.123s\n" +
				"ok  \tgithub.com/acme/b\t(cached)\n" +
				"FAIL\tgithub.com/acme/c\t0.045s\n" +
				"?   \tgithub.com/acme/d\t[no test files]\n",
			want: &TestCounts{Passed: 2, Failed: 1, Skipped: 0, Total: 3},
		},
		{
			name:   "go_test_zero_tests",
			output: "testing: warning: no tests to run\nPASS\nok  \tgithub.com/acme/e\t0.001s [no tests to run]\n",
			want:   &TestCounts{Passed: 0, Failed: 0, Skipped: 0, Total: 0},
		},
		{
			name:   "vitest_with_ansi",
			output: "\x1b[32m Test Files  2 passed (2)\x1b[0m\n\x1b[32m      Tests  12 passed | 1 skipped (13)\x1b[0m\n",
			want:   &TestCounts{Passed: 12, Failed: 0, Skipped: 1, Total: 13},
		},
		{
			name:   "jest",
			output: "Test Suites: 1 failed, 2 passed, 3 total\nTests:       2 failed, 1 skipped, 10 passed, 13 total\n",
			want:   &TestCounts{Passed: 10, Failed: 2, Skipped: 1, Total: 13},
		},
		{
			name:   "playwright_multiline",
			output: "Running 15 tests using 4 workers\n  1 failed\n  2 skipped\n  12 passed (4.2s)\n",
			want:   &TestCounts{Passed: 12, Failed: 1, Skipped: 2, Total: 15},
		},
		{
			name:   "playwright_singleline_zero",
			output: "  0 passed (0.1s)\n",
			want:   &TestCounts{Passed: 0, Failed: 0, Skipped: 0, Total: 0},
		},
		{
			name:   "pytest_passed_skipped",
			output: "=== 12 passed, 1 skipped, 2 warnings in 0.45s ===\n",
			want:   &TestCounts{Passed: 12, Failed: 0, Skipped: 1, Total: 13},
		},
		{
			name:   "pytest_no_tests_ran",
			output: "=== no tests ran in 0.01s ===\n",
			want:   &TestCounts{Passed: 0, Failed: 0, Skipped: 0, Total: 0},
		},
		{
			name: "cargo_multi_suite",
			output: "test result: ok. 12 passed; 0 failed; 1 ignored; 0 measured; 0 filtered out; finished in 0.01s\n" +
				"test result: ok. 3 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s\n",
			want: &TestCounts{Passed: 15, Failed: 0, Skipped: 1, Total: 16},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseTestCounts(tc.output)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseTestCounts() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRunRecordsStepObservabilityOnPass(t *testing.T) {
	dir := goldenRepo(t)
	cfg := DefaultConfig(dir)
	cfg.BaseRef = "HEAD"
	cfg.HeadRef = "HEAD"
	cfg.Timeout = 15 * time.Second
	cfg.BuildCmd = "true"
	cfg.TypecheckCmd = "true"
	cfg.LintCmd = "true"
	cfg.Checks = []config.VerifyCheck{
		{Name: "e2e", Cmd: "echo '  12 passed (1.4s)'; echo '  2 skipped'"},
	}
	cfg.VisibleTest = "echo 'Tests  8 passed | 1 skipped (9)'"
	cfg.HiddenTest = "echo '--- PASS: TestH1'; echo '--- PASS: TestH2'"

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Verdict != VerdictPass {
		t.Fatalf("verdict=%s reason=%q", res.Verdict, res.Reason)
	}
	wantNames := []string{"build", "typecheck", "lint", "check:e2e", "visible", "hidden"}
	if len(res.Steps) != len(wantNames) {
		t.Fatalf("steps len=%d (%+v), want %d", len(res.Steps), res.Steps, len(wantNames))
	}
	for i, name := range wantNames {
		s := res.Steps[i]
		if s.Name != name || !s.Ran || !s.Passed || s.DurationMs < 0 {
			t.Errorf("step[%d] = %+v, want name=%s ran=true passed=true duration>=0", i, s, name)
		}
	}
	wantE2E := &TestCounts{Passed: 12, Failed: 0, Skipped: 2, Total: 14}
	if len(res.Checks) != 1 || !reflect.DeepEqual(res.Checks[0].Counts, wantE2E) || res.Checks[0].DurationMs < 0 {
		t.Fatalf("checks[0] = %+v, want counts=%+v", res.Checks, wantE2E)
	}
	if !reflect.DeepEqual(res.Steps[3].Counts, wantE2E) {
		t.Errorf("step check:e2e counts = %+v, want %+v", res.Steps[3].Counts, wantE2E)
	}
	wantVisible := &TestCounts{Passed: 8, Failed: 0, Skipped: 1, Total: 9}
	if !reflect.DeepEqual(res.Steps[4].Counts, wantVisible) {
		t.Errorf("step visible counts = %+v, want %+v", res.Steps[4].Counts, wantVisible)
	}
	wantHidden := &TestCounts{Passed: 2, Failed: 0, Skipped: 0, Total: 2}
	if !reflect.DeepEqual(res.Steps[5].Counts, wantHidden) {
		t.Errorf("step hidden counts = %+v, want %+v", res.Steps[5].Counts, wantHidden)
	}
}

func TestRunRedactsSecretsInFailureReasons(t *testing.T) {
	dir := goldenRepo(t)
	const canary = "ghp_1234567890abcdefghij1234567890"
	cfg := DefaultConfig(dir)
	cfg.BaseRef = "HEAD"
	cfg.HeadRef = "HEAD"
	cfg.Timeout = 15 * time.Second
	cfg.Checks = []config.VerifyCheck{
		{Name: "e2e", Cmd: "echo 'Error: auth failed with " + canary + "'; exit 1"},
	}
	cfg.VisibleTest = "true"

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Verdict != VerdictEscalate {
		t.Fatalf("verdict=%s, want ESCALATE", res.Verdict)
	}
	raw, err := res.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), canary) {
		t.Fatalf("JSON leaked secret canary:\n%s", raw)
	}
	if !strings.Contains(res.Reason, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in reason, got %q", res.Reason)
	}
	if len(res.Checks) != 1 || !strings.Contains(res.Checks[0].Reason, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in check reason, got %+v", res.Checks)
	}
}
