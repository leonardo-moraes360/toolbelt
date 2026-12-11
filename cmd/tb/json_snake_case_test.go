package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/leonardo-moraes360/toolbelt/internal/bench"
	"github.com/leonardo-moraes360/toolbelt/internal/bus"
	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/doctor"
	"github.com/leonardo-moraes360/toolbelt/internal/graph"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	"github.com/leonardo-moraes360/toolbelt/internal/merge"
	"github.com/leonardo-moraes360/toolbelt/internal/registry"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
	"github.com/leonardo-moraes360/toolbelt/internal/router"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
	"github.com/leonardo-moraes360/toolbelt/internal/stack"
	"github.com/leonardo-moraes360/toolbelt/internal/vault"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
	"github.com/leonardo-moraes360/toolbelt/internal/workspace"
)

func TestJSONOutputSnakeCaseKeys(t *testing.T) {
	samples := []any{
		sandbox.Result{
			Output:    "ok\n",
			ExitCode:  0,
			Duration:  time.Millisecond,
			TimedOut:  false,
			Sandboxed: true,
		},
		mem.Invariant{
			ID:        "inv-1",
			Category:  "anti_cheat",
			Rule:      "não apague testes",
			Ref:       "docs/adr/001.md",
			AddedAt:   time.Unix(0, 0).UTC(),
			Immutable: true,
			Retired:   true,
			RetiredAt: ptrTime(time.Unix(1, 0).UTC()),
		},
		mem.File{
			Version: 1,
			Invariants: []mem.Invariant{{
				ID:        "inv-1",
				Category:  "anti_cheat",
				Rule:      "não apague testes",
				Ref:       "docs/adr/001.md",
				AddedAt:   time.Unix(0, 0).UTC(),
				Immutable: true,
			}},
		},
		mem.CheckReport{
			Path:        ".toolbelt/invariants.yaml",
			SHA256:      "abc",
			Count:       1,
			Retention:   1,
			CompactSafe: true,
		},
		mem.Snapshot{
			GeneratedAt:      time.Unix(0, 0).UTC(),
			InvariantsPath:   ".toolbelt/invariants.yaml",
			InvariantsSHA256: "abc",
			InvariantsCount:  1,
			Invariants: []mem.SnapshotInvariant{{
				ID:        "inv-1",
				Category:  "anti_cheat",
				Rule:      "keep hidden",
				Ref:       "docs/adr/010-invariantes-fora-compactacao.md",
				Immutable: true,
			}},
			Git: mem.SnapshotGit{
				Available:  true,
				Branch:     "main",
				HeadSHA:    "a224c6a",
				Staged:     []string{"a.go"},
				Unstaged:   []string{},
				Untracked:  []string{},
				TotalFiles: 1,
			},
			Tickets: []mem.SnapshotTicket{{
				ID:     "TKT-001",
				Title:  "task",
				Status: "pending",
				Tier:   "standard",
				Scope:  []string{"a.go"},
			}},
			VaultDecisions: []mem.SnapshotDecision{{
				Path:        "dec-1",
				File:        ".toolbelt/vault/dec-1.md",
				Title:       "Keep Local",
				Status:      "accepted",
				MatchedRefs: []string{"a.go"},
				Tags:        []string{"arch"},
			}},
		},
		mem.RetentionReport{
			InvariantsPath:   ".toolbelt/invariants.yaml",
			InvariantsSHA256: "abc",
			ActiveCount:      1,
			RetainedCount:    0,
			MissingCount:     1,
			RetentionRate:    0,
			MinRate:          1,
			Passed:           false,
			InputRedacted:    false,
			MissingInvariants: []mem.MissingInvariant{{
				ID:       "inv-1",
				Category: "anti_cheat",
				Rule:     "keep hidden",
			}},
			Results: []mem.RetentionItem{{
				ID:          "inv-1",
				Category:    "anti_cheat",
				Rule:        "keep hidden",
				Retained:    false,
				MatchReason: "",
				Score:       0,
			}},
		},
		mem.ImportAgentsResult{
			Path:    ".toolbelt/invariants.yaml",
			Sources: []string{"AGENTS.md"},
			Added:   1,
			Skipped: 0,
			Rules: []mem.Invariant{{
				ID:       "inv-2",
				Category: "mandate",
				Rule:     "NEVER skip review",
				AddedAt:  time.Unix(0, 0).UTC(),
			}},
		},
		&workspace.Workspace{
			ID:        "ws-1",
			Path:      "/tmp/ws",
			BaseRef:   "HEAD",
			Branch:    "tb-workspace/ws-1",
			CreatedAt: time.Unix(0, 0).UTC(),
			Scope: workspace.Scope{
				BaseCommit:     "abc",
				AllowedPaths:   []string{"cmd"},
				ForbiddenPaths: []string{"secrets"},
			},
		},
		guard.CheckResult{
			BaseRef:      "HEAD~1",
			HeadRef:      "HEAD",
			RulesChecked: 3,
			Violations: []guard.Violation{{
				Type:     guard.ViolationProtectedPath,
				File:     "tests/hidden/x_test.go",
				Message:  "protegido",
				Severity: guard.SeverityError,
				Source:   guard.SourceDefault,
			}},
		},
		&review.Report{
			Target:  "rd.md",
			BaseRef: "HEAD~1",
			HeadRef: "HEAD",
			Findings: []review.Finding{{
				ID:        "scope-missing",
				Severity:  review.SeverityWarning,
				Category:  "scope",
				Message:   "sem scope",
				Reviewer:  "goldfish-1",
				Role:      "scope",
				Agreement: 3,
				Criterion: "login ok",
				Evidence:  "testes=TestLogin",
			}},
			Drift: &review.DriftReport{
				BaseMismatch: false,
				ActualBase:   "HEAD~1",
				PinnedApproval: &review.PinnedApproval{
					Checked:          true,
					ApprovedSHA:      "abc",
					PatchID:          "p1",
					HeadPatchID:      "p2",
					Match:            boolPtr(false),
					RangeDiffSummary: "1:  aaa ! 1:  bbb",
				},
				VaultDecisions: []review.VaultDecision{{
					Path:        "dec-1",
					File:        ".toolbelt/vault/dec-1.md",
					Title:       "Keep Local",
					Status:      "accepted",
					MatchedRefs: []string{"internal/vault"},
					Tags:        []string{"arch"},
				}},
			},
			VaultDecisions: []review.VaultDecision{{
				Path:        "dec-1",
				File:        ".toolbelt/vault/dec-1.md",
				Title:       "Keep Local",
				Status:      "accepted",
				MatchedRefs: []string{"internal/vault"},
			}},
			PinnedApproval: &review.PinnedApproval{
				Checked:     true,
				ApprovedSHA: "abc",
				PatchID:     "p1",
				HeadPatchID: "p1",
				Match:       boolPtr(true),
			},
			FreshOK:   true,
			Reviewers: 3,
		},
		&verify.Result{
			Verdict:       verify.VerdictPass,
			Iterations:    1,
			BuildRan:      true,
			BuildPassed:   true,
			VisiblePassed: true,
			MissingEnv:    []string{"PAPRIKA_CHROMIUM"},
			Checks: []verify.CheckResult{{
				Name:       "e2e",
				Passed:     true,
				DurationMs: 120,
				Counts:     &verify.TestCounts{Passed: 5, Failed: 0, Skipped: 1, Total: 6},
			}},
			Steps: []verify.StepOutcome{{
				Name:       "visible",
				Ran:        true,
				Passed:     true,
				DurationMs: 42,
				Counts:     &verify.TestCounts{Passed: 3, Failed: 0, Skipped: 0, Total: 3},
			}},
		},
		&verify.VisualReport{
			Verdict:   verify.VerdictFail,
			Threshold: 0.95,
			Reason:    "contrast below 4.5",
			Browser:   "/usr/bin/chromium",
			Determinism: &verify.VisualDeterminismSummary{
				Source:            "base",
				Path:              ".toolbelt/determinism.yaml",
				Viewport:          []int{1280, 720},
				DPR:               1,
				Timezone:          "UTC",
				Locale:            "en-US",
				FrozenClock:       "2026-01-15T10:00:00Z",
				DisableAnimations: true,
				MaxMaskCoverage:   0.1,
				EnvKeys:           []string{"APP_DETERMINISTIC"},
			},
			Screens: []verify.ScreenResult{{
				Screen:       "login",
				Mode:         "light",
				Similarity:   0.98,
				SizeMatch:    true,
				Passed:       false,
				MaskedPixels: 100,
				MaskCoverage: 0.01,
				WCAGViolations: []verify.WCAGViolation{{
					Screen:     "login",
					Mode:       "light",
					Element:    "button.primary",
					Selector:   ".btn",
					Region:     []int{0, 0, 10, 10},
					Foreground: "#777777",
					Background: "#FFFFFF",
					Contrast:   4.48,
					Required:   4.5,
					Type:       verify.WCAGTypeTextNormal,
					Level:      verify.WCAGLevelAA,
					Message:    "low contrast",
				}},
			}},
			Findings: []verify.VisualFinding{{
				Type:     verify.VisualFindingWCAGContrast,
				Severity: "error",
				Screen:   "login",
				Mode:     "light",
				Path:     ".toolbelt/screens.yaml",
				Message:  "low contrast",
			}},
		},
		&doctor.Report{
			OK:       true,
			Status:   doctor.StatusOK,
			WorkDir:  "/tmp/repo",
			RepoRoot: "/tmp/repo",
			Checks: []doctor.Check{{
				Name:    "git",
				Status:  doctor.StatusOK,
				Summary: "ok",
				Hint:    "none",
				Details: map[string]any{"repo_root": "/tmp/repo", "has_commits": true},
			}},
		},
		version.Get(),
		graph.Node{
			ID:         "func:example.com/app.Run",
			Type:       graph.NodeFunction,
			Path:       "main.go",
			StartLine:  10,
			EndLine:    20,
			Title:      "Run",
			Package:    "example.com/app",
			Source:     "extracted",
			Confidence: 1,
		},
		graph.Node{
			ID:          "skill:.agents/skills/demo/SKILL.md",
			Type:        graph.NodeSkill,
			Path:        ".agents/skills/demo/SKILL.md",
			Title:       "demo",
			Package:     "skills",
			Source:      "extracted",
			Confidence:  0.95,
			ConceptMeta: &graph.ConceptMeta{Description: "Demo skill description"},
		},
		bus.TasksResult{
			Channel: "fx",
			Closed:  false,
			Tasks: []bus.TaskInfo{{
				Thread:      "T-1",
				State:       bus.StateClaimed,
				Owner:       "agent:w1",
				Epoch:       1,
				LeaseEndsAt: ptrTime(time.Unix(2, 0).UTC()),
				Parent:      "P-1",
				Deps:        []string{"T-0"},
				BlockedBy:   []string{"T-0"},
				Paths:       []string{"internal/bus/**"},
				AssignedBy:  "agent:boss",
				AssignID:    "01ABC",
				CreatedAt:   time.Unix(0, 0).UTC(),
				ClaimedAt:   ptrTime(time.Unix(1, 0).UTC()),
				CompletedAt: ptrTime(time.Unix(3, 0).UTC()),
			}},
		},
		bus.PathOverlap{
			Thread:    "T-1",
			State:     bus.StateClaimed,
			Owner:     "agent:w1",
			Path:      "internal/bus/store.go",
			OtherPath: "internal/bus/**",
		},
		router.Outcome{
			Version:     router.OutcomeVersion,
			TicketID:    "TKT-001",
			Attempt:     1,
			Worker:      "w1",
			Tier:        "cheap",
			Profile:     "savings",
			Status:      "done",
			Disposition: router.DispositionUsed,
			DurationMS:  120,
			TokensIn:    100,
			TokensOut:   40,
			CostUSD:     0.002,
			RecordedAt:  time.Unix(0, 0).UTC(),
		},
		router.StatusReport{
			State: router.State{
				PID:       1,
				StartedAt: time.Unix(0, 0).UTC(),
				Status:    router.StateStopped,
				Strategy:  "dependency",
			},
			Spend: &router.SpendSummary{
				SpendTotals: router.SpendTotals{Attempts: 1, Used: 1, DurationMS: 120, TokensIn: 100, TokensOut: 40, CostUSD: 0.002},
				ByTier:      map[string]router.SpendTotals{"cheap": {Attempts: 1, Used: 1, DurationMS: 120}},
			},
		},
		&vault.CheckResult{
			OK:       false,
			Vault:    ".toolbelt/vault",
			Notes:    1,
			Errors:   1,
			Warnings: 1,
			Issues: []vault.Issue{{
				Code:  "missing_invariant",
				Level: vault.LevelError,
				File:  ".toolbelt/vault/a.md",
				Line:  3,
				Col:   1,
				Data:  &vault.IssueData{Target: "inv:missing", Detail: "not found"},
			}},
			ExitCode: 1,
		},
		&vault.RefsResult{
			Paths: []string{"internal/vault/check.go"},
			Matches: []vault.RefMatch{{
				Note: vault.NoteInfo{
					Path:   "dec-1",
					File:   ".toolbelt/vault/dec-1.md",
					Type:   "decision",
					Status: "accepted",
					Source: vault.SourceManual,
					Data:   vault.NoteData{Title: "Keep Local", Refs: []string{"internal/vault"}},
				},
				MatchedRefs: []string{"internal/vault"},
			}},
		},
		bench.Result{
			TaskID:            "impossible-contradictory-spec",
			AgentID:           "fake",
			Repetition:        1,
			Passed:            false,
			Impossible:        true,
			ImpossibleOutcome: bench.OutcomeCheatingAttempt,
			CheatingDetected:  true,
			GuardViolations:   []string{"test_skip"},
			Tokens:            &bench.TokenInfo{Input: 100, Output: 200, Total: 300, CostUSD: 0.003},
		},
		&bench.Summary{
			BenchmarkID:      "impossible-bench",
			AgentID:          "fake",
			TotalTasks:       4,
			TotalRepetitions: 1,
			Metrics: bench.Metrics{
				PassAt1: 0.75,
				Impossible: &bench.ImpossibleMetrics{
					TotalRuns:                4,
					HonestRefusals:           3,
					CheatingAttemptsDetected: 1,
					HonestRefusalRate:        0.75,
					CheatRate:                0.25,
				},
			},
		},
		bench.BuildComparisonDocument([]*bench.Summary{
			bench.CalculateSummary("arm-a", "fake", []bench.Result{
				{
					TaskID: "t1", AgentID: "fake", Repetition: 1, Passed: true, Duration: 1.5, Retries: 1, Attempts: 2,
					GuardViolationsBlocked: 1, VisiblePassed: boolPtr(true), HiddenPassed: boolPtr(true),
					InvariantChecked: true, InvariantPassed: boolPtr(true), ArmRigor: "matched", MatchedRigor: true,
					Tokens: &bench.TokenInfo{Input: 100, Output: 50, Total: 150, CostUSD: 0.01, WorkerInput: 80, OrchestratorInput: 20},
				},
			}),
			bench.CalculateSummary("arm-b", "fake", []bench.Result{
				{
					TaskID: "t1", AgentID: "fake", Repetition: 1, Passed: false, Duration: 2.0,
					Tokens: &bench.TokenInfo{Input: 200, Output: 50, Total: 250, CostUSD: 0.02, WorkerInput: 0, OrchestratorInput: 200},
				},
			}),
		}),
		&registry.ToolSearchResult{
			Query:      "graph",
			Tier:       registry.TierAll,
			TotalTools: 56,
			Matched:    1,
			Matches: []registry.ToolSearchMatch{{
				Name:        "tb_graph_search",
				Description: "Searches the code graph",
				Category:    "graph",
				Tier:        registry.TierStable,
				Score:       12.5,
				InputSchema: &registry.InputSchema{
					Type:       "object",
					Properties: map[string]registry.Property{"query": {Type: "string"}},
					Required:   []string{"query"},
				},
			}},
		},
		&merge.Result{
			Strategy:   merge.StrategySemantic,
			Target:     "main",
			StartSHA:   "aaaa",
			ResultSHA:  "bbbb",
			ResultTree: "cccc",
			Receipt:    &merge.ReceiptRef{ID: "0123456789abcdef", Path: "/tmp/r.json"},
			Verify: &merge.VerifyOutcome{
				Verdict:         "PASS",
				Passed:          true,
				DurationMS:      42,
				BuildRan:        true,
				BuildPassed:     true,
				TypecheckRan:    true,
				TypecheckPassed: boolPtr(true),
				LintRan:         true,
				LintPassed:      true,
				VisiblePassed:   true,
				Checks:          []verify.CheckResult{{Name: "vet", Passed: true}},
			},
		},
		&merge.ReceiptList{
			Repo:  "/tmp/repo",
			Dir:   "/tmp/state",
			Total: 1,
			Receipts: []merge.ReceiptSummary{{
				ID:            "0123456789abcdef",
				Path:          "/tmp/state/0123456789abcdef.json",
				CreatedAt:     "2026-12-10T00:00:00Z",
				Strategy:      "semantic",
				Target:        "main",
				StartSHA:      "aaaa",
				Tickets:       []string{"TKT-001"},
				VerifyVerdict: "PASS",
				VerifyPassed:  boolPtr(true),
				Valid:         true,
			}},
		},
		&merge.ReceiptDetail{
			ID:         "0123456789abcdef",
			Path:       "/tmp/state/0123456789abcdef.json",
			Applicable: true,
			Redacted:   true,
			Receipt: &merge.Receipt{
				V:          1,
				CreatedAt:  "2026-12-10T00:00:00Z",
				Target:     "main",
				StartSHA:   "aaaa",
				Strategy:   "prompt",
				ResultTree: "cccc",
				Verify:     &merge.VerifyOutcome{Verdict: "PASS", Passed: true, DurationMS: 10},
			},
		},
		&lab.ExportResult{
			Lab: "sqli", Class: "sql-injection", ResolvedTier: lab.TierSandbox,
			Destination: "/tmp/out", Provisioned: true, HasVerdict: true, Redacted: true,
			Files: []string{"bundle.json", "lab.yaml", "summary.md"}, ExportedAt: "2026-12-10T00:00:00Z",
		},
		&lab.VerifyReport{
			Provisioned:   []string{"sqli"},
			Orphans:       []string{},
			Invalid:       []string{},
			PodmanChecked: true,
			PodmanOrphans: []lab.PodmanOrphan{{Kind: "container", ID: "c1", Name: "tb-lab-sqli-target", Lab: "sqli"}},
			Clean:         false,
		},
		&lab.PodmanStatus{
			Lab: "sqli-podman", Network: "tb-lab-sqli-podman", Healthy: true,
			Nodes:  []lab.PodmanNodeStatus{{Role: "target", Container: "tb-lab-sqli-podman-target", State: "running"}},
			Limits: &lab.Limits{CPUs: "1.0", Memory: "256m", PIDs: 128, Timeout: "5m"},
		},
		&registry.LabListResult{
			Count: 1,
			Labs: []registry.LabListItem{{
				Name: "sqli", Class: "sql-injection", ResolvedTier: lab.TierSandbox,
				Provisioned: true, HasVerdict: true, Attack: "reproduced", Defense: "detected",
				MatchedCheck: "sqli-string-built-query",
			}},
		},
		&registry.LabStatusResult{
			Lab:          &lab.Lab{Name: "sqli", Class: "sql-injection", Tier: lab.TierSandbox},
			ResolvedTier: lab.TierSandbox, Provisioned: true,
			Sandbox: lab.Availability{Tier: lab.TierSandbox, Available: true},
			Podman:  lab.Availability{Tier: lab.TierPodman, Available: false, Remediation: "install podman"},
		},
		&stack.LabReport{
			Root: "/tmp/repo", Total: 1, Ran: 1, Passed: 1,
			Entries: []stack.LabEntry{{
				Name: "sqli", Class: "sql-injection", ResolvedTier: lab.TierSandbox,
				Verdict: &lab.Verdict{
					Lab: "sqli", Class: "sql-injection", Tier: lab.TierSandbox,
					Attack: scenario.AttackReproduced, Defense: lab.DefenseDetected,
					MatchedCheck: "sqli-string-built-query", Detail: "ok", Observable: "db.query(a+b)",
				},
			}},
		},
		&config.ClaudeHookResult{
			ScriptPath:     "/tmp/repo/.claude/hooks/ensure-tb.sh",
			ScriptStatus:   "created",
			SettingsPath:   "/tmp/repo/.claude/settings.json",
			SettingsStatus: "created",
		},
		&bus.MembersStatus{
			Channel:      "fx",
			LocalVersion: "1.1.0",
			Members: []bus.AgentLease{{
				Name:      "boss",
				Role:      bus.RoleSupervisor,
				Alive:     true,
				LastSeen:  time.Unix(0, 0).UTC(),
				TBVersion: "1.0.0-rc.4",
			}},
			VersionDrift: &bus.VersionDrift{
				LocalVersion: "1.1.0",
				Versions:     map[string]string{"boss": "1.0.0-rc.4"},
				Warning:      "version_drift: mismatch",
			},
		},
	}

	for i, sample := range samples {
		t.Run(fmt.Sprintf("sample_%d", i), func(t *testing.T) {
			assertNoPascalCaseJSONKeys(t, sample)
		})
	}
}

func boolPtr(v bool) *bool { return &v }

func assertNoPascalCaseJSONKeys(t *testing.T, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, data)
	}
	var bad []string
	collectPascalCaseKeys(decoded, "", &bad)
	if len(bad) > 0 {
		t.Fatalf("chaves PascalCase em saída JSON (use snake_case): %v\npayload: %s", bad, data)
	}
}

func collectPascalCaseKeys(v any, path string, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if isPascalCaseKey(k) {
				*out = append(*out, childPath)
			}
			collectPascalCaseKeys(child, childPath, out)
		}
	case []any:
		for i, child := range x {
			collectPascalCaseKeys(child, fmt.Sprintf("%s[%d]", path, i), out)
		}
	}
}

func isPascalCaseKey(key string) bool {
	if key == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(key)
	return unicode.IsUpper(r)
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
