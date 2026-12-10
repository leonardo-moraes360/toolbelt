package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/graph"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
	"github.com/leonardo-moraes360/toolbelt/internal/stack"
	"github.com/leonardo-moraes360/toolbelt/internal/vault"
	"github.com/leonardo-moraes360/toolbelt/internal/vecsearch"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

var expectedResponseFormatTools = []string{
	"tb_graph_search", "tb_graph_explain", "tb_graph_impact", "tb_graph_callers",
	"tb_graph_deps", "tb_mem_list", "tb_vault_list", "tb_vault_search",
	"tb_vault_refs", "tb_verify_run", "tb_stack", "tb_bus_tasks", "tb_review",
	"tb_lab_list", "tb_lab_status", "tb_lab_run",
}

func TestResponseFormatSchemaAttached(t *testing.T) {
	want := make(map[string]bool, len(expectedResponseFormatTools))
	for _, name := range expectedResponseFormatTools {
		want[name] = true
		tool, ok := Default().Get(name)
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		prop, ok := tool.InputSchema.Properties["response_format"]
		if !ok {
			t.Errorf("%s missing response_format property", name)
			continue
		}
		if prop.Type != "string" || prop.Default != ResponseFormatDetailed {
			t.Errorf("%s response_format schema = %+v", name, prop)
		}
		if len(prop.Enum) != 2 || prop.Enum[0] != ResponseFormatConcise || prop.Enum[1] != ResponseFormatDetailed {
			t.Errorf("%s response_format enum = %v", name, prop.Enum)
		}
	}
	for _, name := range []string{"tb_version", "tb_run", "tb_mem_add", "tb_tools_search"} {
		tool, ok := Default().Get(name)
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		if tool.InputSchema != nil {
			if _, has := tool.InputSchema.Properties["response_format"]; has {
				t.Errorf("%s should not expose response_format", name)
			}
		}
	}
}

func TestResponseFormatValidation(t *testing.T) {
	r := New()
	called := 0
	r.Register(&Tool{
		Name: "tb_mem_list",
		Handler: func(context.Context, map[string]any) (any, error) {
			called++
			return []mem.Invariant{}, nil
		},
	})

	for _, bad := range []any{"brief", "compact", "CONCISE", 42, true, []string{"concise"}} {
		res, err := r.Call(context.Background(), "tb_mem_list", map[string]any{"response_format": bad})
		if err != nil {
			t.Fatalf("bad=%v unexpected err: %v", bad, err)
		}
		if !res.IsError {
			t.Fatalf("bad=%v expected IsError", bad)
		}
		var body envelope.ErrorBody
		if err := json.Unmarshal([]byte(res.Content[0].Text), &body); err != nil {
			t.Fatalf("bad=%v invalid error body: %v", bad, err)
		}
		if body.V != envelope.Error || body.Reason != "usage" || body.ExitCode != 2 {
			t.Errorf("bad=%v error body = %+v, want reason=usage exit_code=2", bad, body)
		}
	}
	if called != 0 {
		t.Fatalf("handler called %d times on invalid response_format, want 0", called)
	}

	for _, good := range []any{nil, "", "detailed", "concise"} {
		args := map[string]any{}
		if good != nil {
			args["response_format"] = good
		}
		res, err := r.Call(context.Background(), "tb_mem_list", args)
		if err != nil || res.IsError {
			t.Fatalf("good=%v failed: %v %+v", good, err, res)
		}
	}
}

func sampleGraphNodes(n int) []graph.Node {
	out := make([]graph.Node, n)
	for i := range n {
		out[i] = graph.Node{
			ID:         "func:github.com/leonardo-moraes360/toolbelt/internal/registry.Handler" + string(rune('A'+i)),
			Type:       graph.NodeFunction,
			Path:       "internal/registry/handler_service.go",
			StartLine:  10 + i*20,
			EndLine:    25 + i*20,
			Title:      "Handler" + string(rune('A'+i)),
			Package:    "github.com/leonardo-moraes360/toolbelt/internal/registry",
			Source:     "extracted",
			Confidence: 1.0,
		}
	}
	return out
}

func samplePayloads() map[string]any {
	nodes := sampleGraphNodes(6)
	lexHits := make([]graph.LexicalHit, len(nodes))
	for i := range nodes {
		lexHits[i] = graph.LexicalHit{Node: nodes[i]}
	}
	neighbors := make([]graph.Neighbor, 12)
	for i := range 12 {
		neighbors[i] = graph.Neighbor{
			Node:       nodes[i%len(nodes)],
			Edge:       graph.EdgeCalls,
			Direction:  graph.DirOut,
			Source:     "extracted",
			Confidence: 0.95,
		}
	}
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	conf := 0.9
	hiddenPass := true
	tcPass := true
	pinnedMatch := false

	verifyRes := &verify.Result{
		Verdict:         verify.VerdictFail,
		Iterations:      2,
		BuildRan:        true,
		BuildPassed:     true,
		LintRan:         true,
		LintPassed:      true,
		TypecheckRan:    true,
		TypecheckPassed: &tcPass,
		Checks: []verify.CheckResult{
			{Name: "govulncheck", Passed: true},
			{Name: "staticcheck", Passed: false, Reason: strings.Repeat("detailed failure trace line ", 20)},
		},
		VisiblePassed:   false,
		HiddenPassed:    &hiddenPass,
		HiddenAvailable: true,
		Reason:          strings.Repeat("FAIL TestSomething: expected 200 got 500 in verbose stack trace\n", 12),
		HeadSHA:         "0123456789abcdef0123456789abcdef01234567",
		WorkDir:         "/tmp/toolbelt-verify-worktree-1234567890",
		Metrics:         map[string]string{"duration": "12.4s", "tests_run": "142", "cache": "hit"},
		Plan:            &verify.Plan{Dir: "/tmp/wt", Commands: map[string]string{"test": "go test ./...", "build": "go build ./..."}},
		FilteredEnv:     []string{"AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "OPENAI_API_KEY"},
		ConfigSource:    "base",
		Warnings:        []string{"warning one", "warning two"},
		Overrides:       []string{"test_cmd", "lint_cmd"},
		Guard: &guard.CheckResult{
			BaseRef:      "HEAD~1",
			HeadRef:      "HEAD",
			RulesChecked: 12,
			Violations: []guard.Violation{
				{Type: guard.ViolationTestDeletion, File: "internal/foo_test.go", Message: "deleted test assertion", Severity: guard.SeverityError, Source: guard.SourceDefault},
			},
		},
	}

	reviewRep := &review.Report{
		Target:    "rd.md",
		BaseRef:   "0123456789abcdef0123456789abcdef01234567",
		HeadRef:   "fedcba9876543210fedcba9876543210fedcba98",
		FreshOK:   true,
		Reviewers: 3,
		Findings: []review.Finding{
			{
				ID: "scope-out", Severity: review.SeverityError, Category: "scope",
				Message: "Modified file outside declared ticket scope: cmd/tb/extra.go",
				File:    "cmd/tb/extra.go", Line: 42, Reviewer: "goldfish-1", Role: "scope",
				Agreement: 3, Criterion: "Only modify files listed in scope", Evidence: strings.Repeat("diff context ", 15),
			},
			{
				ID: "quality-err", Severity: review.SeverityWarning, Category: "quality",
				Message: "Ignored error return value in helper function",
				File:    "internal/registry/format.go", Line: 88, Reviewer: "goldfish-2", Role: "quality",
				Agreement: 2, Criterion: "Handle all returned errors", Evidence: strings.Repeat("snippet ", 15),
			},
		},
		Drift: &review.DriftReport{
			OutOfScope:   []string{"cmd/tb/extra.go"},
			ForbiddenHit: []string{},
			BaseMismatch: false,
			DeclaredBase: "0123456789abcdef0123456789abcdef01234567",
			ActualBase:   "0123456789abcdef0123456789abcdef01234567",
			MergeBase:    "0123456789abcdef0123456789abcdef01234567",
			VaultDecisions: []review.VaultDecision{
				{Path: "adr-001", File: ".toolbelt/vault/adr-001.md", Title: "Local First", Status: "accepted", MatchedRefs: []string{"internal/registry"}, Tags: []string{"arch"}},
			},
		},
		PinnedApproval: &review.PinnedApproval{
			Checked: true, ApprovedSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			PatchID: "1111111111", HeadPatchID: "2222222222", Match: &pinnedMatch,
			RangeDiffSummary: "1: aaa ! 1: bbb\n    @@ file.go @@\n    -old\n    +new",
		},
		VaultDecisions: []review.VaultDecision{
			{Path: "adr-001", File: ".toolbelt/vault/adr-001.md", Title: "Local First", Status: "accepted", MatchedRefs: []string{"internal/registry"}, Tags: []string{"arch"}},
		},
	}

	return map[string]any{
		"tb_graph_search":  map[string]any{"stale": false, "nodes": lexHits},
		"tb_graph_impact":  map[string]any{"stale": false, "nodes": nodes},
		"tb_graph_callers": map[string]any{"stale": false, "nodes": nodes},
		"tb_graph_deps":    map[string]any{"stale": false, "nodes": nodes},
		"tb_graph_explain": map[string]any{
			"stale": false,
			"nodes": []graph.Explanation{{
				Node:      nodes[0],
				Outgoing:  neighbors,
				Incoming:  neighbors[:4],
				OutDegree: 12,
				InDegree:  4,
			}},
		},
		"tb_mem_list": []mem.Invariant{
			{ID: "inv-1794924591544708041", Category: "anti_cheat", Rule: "Never modify files in tests/hidden/", Ref: "docs/adr/004-sandbox-isolamento.md", AddedAt: now, Immutable: true},
			{ID: "inv-1794924668499509417", Category: "mandate", Rule: "The graph is on demand: disabled by default", Ref: "docs/adr/011-grafo-sob-demanda.md", AddedAt: now},
			{ID: "inv-1794924668502229753", Category: "mandate", Rule: "English docs and pt-BR mirror change together", Ref: "docs/TRANSLATION.md", AddedAt: now},
		},
		"tb_vault_list": &vault.ListResult{
			Notes: []vault.NoteInfo{
				{
					Path: "decisions/local-first", File: ".toolbelt/vault/decisions/local-first.md",
					Type: "decision", Status: "accepted", Source: vault.SourceManual, Confidence: &conf,
					Created: "2026-11-01", Updated: "2026-11-18",
					Data: vault.NoteData{Title: "Local First Architecture", Tags: []string{"arch", "local", "security"}, Aliases: []string{"no-network"}, Refs: []string{"internal/mcp", "cmd/tb"}},
				},
				{
					Path: "facts/mcp-surface", File: ".toolbelt/vault/facts/mcp-surface.md",
					Type: "fact", Source: vault.SourceInferred, Confidence: &conf,
					Created: "2026-11-10", Updated: "2026-11-18",
					Data: vault.NoteData{Title: "MCP Tool Surface", Tags: []string{"mcp", "protocol"}, Aliases: []string{"tools"}, Refs: []string{"internal/registry"}},
				},
			},
		},
		"tb_vault_search": &vault.SearchResult{
			Query: "sandbox",
			Hits: []vault.SearchHit{
				{Path: "decisions/sandbox", File: ".toolbelt/vault/decisions/sandbox.md", Line: 18, Field: "body", Data: vault.SearchData{Title: "Landlock Sandbox Policy", Snippet: strings.Repeat("Landlock restricts writes to repository and TMPDIR without network access. ", 3)}},
				{Path: "facts/execenv", File: ".toolbelt/vault/facts/execenv.md", Line: 9, Field: "body", Data: vault.SearchData{Title: "Filtered Environment", Snippet: strings.Repeat("Secret-looking environment variables are stripped unless explicitly passed. ", 3)}},
			},
		},
		"tb_vault_refs": &vault.RefsResult{
			Paths: []string{"internal/registry/registry.go"},
			Matches: []vault.RefMatch{{
				Note: vault.NoteInfo{
					Path: "decisions/mcp-contract", File: ".toolbelt/vault/decisions/mcp-contract.md",
					Type: "decision", Status: "accepted", Source: vault.SourceManual, Confidence: &conf,
					Created: "2026-11-05", Updated: "2026-11-18",
					Data: vault.NoteData{Title: "MCP Contract Freeze", Tags: []string{"mcp", "semver"}, Aliases: []string{"freeze"}, Refs: []string{"internal/registry", "internal/mcp"}},
				},
				MatchedRefs: []string{"internal/registry"},
			}},
		},
		"tb_verify_run": verifyRes,
		"tb_stack": &stack.Result{
			OK:              false,
			Base:            "0123456789abcdef0123456789abcdef01234567",
			BaseSource:      "merge-base",
			TotalDurationMs: 4321.5,
			Steps: []stack.StepResult{
				{Op: string(stack.OpVerify), OK: false, ExitCode: 1, DurationMs: 3200.1, Reason: verifyRes.Reason, Result: verifyRes},
				{Op: string(stack.OpReview), OK: false, ExitCode: 1, DurationMs: 500.2, Result: reviewRep},
				{Op: string(stack.OpGuard), OK: false, ExitCode: 1, DurationMs: 120.0, Result: verifyRes.Guard},
				{Op: string(stack.OpDrift), OK: false, ExitCode: 1, DurationMs: 90.0, Result: reviewRep.Drift},
				{Op: string(stack.OpVault), OK: true, ExitCode: 0, DurationMs: 50.0, Result: &vault.CheckResult{OK: true, Vault: ".toolbelt/vault", Notes: 12}},
			},
		},
		"tb_bus_tasks": bus.TasksResult{
			Channel: "cluster4",
			Tasks: []bus.TaskInfo{
				{
					Thread: "TKT-101", State: bus.StateClaimed, Owner: "agent:mcp-lean", Epoch: 2,
					LeaseEndsAt: &now, Parent: "EPIC-4", Deps: []string{"TKT-100"}, BlockedBy: []string{"TKT-100"},
					Paths: []string{"internal/registry/**", "internal/mcp/**"}, AssignedBy: "agent:coordinator",
					AssignID: "01JABCDEF1234567890", CreatedAt: now, ClaimedAt: &now,
				},
				{
					Thread: "TKT-102", State: bus.StateCompleted, Owner: "agent:bench", Epoch: 1,
					Parent: "EPIC-4", Paths: []string{"internal/bench/**"}, AssignedBy: "agent:coordinator",
					AssignID: "01JABCDEF9876543210", CreatedAt: now, ClaimedAt: &now, CompletedAt: &now,
				},
			},
		},
		"tb_review": reviewRep,
		"tb_lab_list": &LabListResult{
			Count: 1,
			Labs: []LabListItem{{
				Name: "sqli", Class: "sql-injection", ResolvedTier: lab.TierSandbox,
				Provisioned: true, HasVerdict: true, Attack: "reproduced",
				Defense: "detected", MatchedCheck: "sqli-string-built-query",
			}},
		},
		"tb_lab_status": &LabStatusResult{
			Lab: &lab.Lab{
				Name: "sqli", Class: "sql-injection", Tier: lab.TierSandbox,
				Network: lab.Network{Egress: lab.EgressDeny},
				Nodes:   lab.Nodes{Target: lab.Node{Build: "builtin:sql-injection", Expose: []int{8080}}},
				Limits:  lab.Limits{CPUs: "1.0", Memory: "512m", PIDs: 256, Timeout: "10m"},
			},
			ResolvedTier: lab.TierSandbox,
			Provisioned:  true,
			State: &lab.State{
				Name: "sqli", Tier: lab.TierSandbox, ProvisionedAt: now,
				LastVerdict: &lab.Verdict{
					Lab: "sqli", Class: "sql-injection", Tier: lab.TierSandbox,
					Attack: scenario.AttackReproduced, Defense: lab.DefenseDetected,
					MatchedCheck: "sqli-string-built-query",
					Detail:       "tautology payload authenticated with a wrong password (2 row(s) matched)",
					Observable:   `row := db.query("SELECT * FROM users WHERE user='" + user + "' AND pass='" + pass + "'")`,
				},
			},
			Sandbox: lab.Availability{Tier: lab.TierSandbox, Available: true},
			Podman:  lab.Availability{Tier: lab.TierPodman, Available: false, Remediation: "install rootless Podman"},
		},
		"tb_lab_run": &lab.Verdict{
			Lab: "sqli", Class: "sql-injection", Tier: lab.TierSandbox,
			Attack: scenario.AttackReproduced, Defense: lab.DefenseDetected,
			MatchedCheck: "sqli-string-built-query",
			Detail:       "tautology payload authenticated with a wrong password (2 row(s) matched)",
			Observable:   `row := db.query("SELECT * FROM users WHERE user='" + user + "' AND pass='" + pass + "'")`,
		},
	}
}

func TestResponseFormatDetailedAndConciseAllTools(t *testing.T) {
	r := New()
	for name, payload := range samplePayloads() {
		p := payload
		r.Register(&Tool{
			Name: name,
			Handler: func(context.Context, map[string]any) (any, error) {
				return p, nil
			},
		})
	}
	for _, name := range expectedResponseFormatTools {
		t.Run(name, func(t *testing.T) {
			assertToolResponseFormat(t, r, name)
		})
	}
}

func assertToolResponseFormat(t *testing.T, r *Registry, name string) {
	t.Helper()
	omitted := mustCallTool(t, r, name, map[string]any{})
	detailed := mustCallTool(t, r, name, map[string]any{"response_format": ResponseFormatDetailed})
	if omitted != detailed {
		t.Fatalf("omitted and detailed differ")
	}

	concise1 := mustCallTool(t, r, name, map[string]any{"response_format": ResponseFormatConcise})
	concise2 := mustCallTool(t, r, name, map[string]any{"response_format": ResponseFormatConcise})
	if concise1 != concise2 {
		t.Fatalf("concise output is not deterministic")
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(concise1), &doc); err != nil {
		t.Fatalf("concise JSON invalid: %v\n%s", err, concise1)
	}
	if wantKind, stamped := envelope.ToolKinds[name]; stamped {
		if gotKind, _ := doc["v"].(string); gotKind != wantKind {
			t.Errorf("concise v = %q, want %q", gotKind, wantKind)
		}
	}

	reduction := 1.0 - float64(len(concise1))/float64(len(detailed))
	if reduction < 0.40 {
		t.Errorf("%s byte reduction = %.1f%% (%d -> %d bytes), want >= 40%%", name, reduction*100, len(detailed), len(concise1))
	}
}

func mustCallTool(t *testing.T, r *Registry, name string, args map[string]any) string {
	t.Helper()
	res, err := r.Call(context.Background(), name, args)
	if err != nil || res.IsError {
		t.Fatalf("%s call failed: %v %+v", name, err, res)
	}
	return res.Content[0].Text
}

func TestResponseFormatConciseExtraVerifyAndVectorShapes(t *testing.T) {
	scoreFused := 0.876543
	covPct := 81.25
	r := New()
	r.Register(&Tool{
		Name: "tb_graph_search",
		Handler: func(context.Context, map[string]any) (any, error) {
			return map[string]any{
				"stale":         false,
				"mode":          vecsearch.ModeHybrid,
				"stale_vectors": true,
				"warnings":      []string{"warn"},
				"nodes": []vecsearch.Hit{{
					Node:       sampleGraphNodes(1)[0],
					Lines:      "10-25",
					ScoreFused: &scoreFused,
				}},
			}, nil
		},
	})
	r.Register(&Tool{
		Name: "tb_verify_run",
		Handler: func(context.Context, map[string]any) (any, error) {
			return &verify.MultiResult{
				Verdict: verify.VerdictFail,
				Rulers: map[string]any{
					"coverage": &verify.CoverageReport{
						Verdict: verify.VerdictPass,
						Coverage: &verify.CoverageInfo{
							Percent: &covPct, Threshold: 75, ThresholdSource: "base", Cmd: "go test -cover",
						},
					},
					"visual": &verify.VisualReport{
						Verdict:   verify.VerdictFail,
						Threshold: 0.95,
						Screens: []verify.ScreenResult{
							{Screen: "home", Mode: "light", Similarity: 0.99, Passed: true},
							{Screen: "login", Mode: "dark", Similarity: 0.81234, Passed: false},
						},
					},
				},
			}, nil
		},
	})

	res, err := r.Call(context.Background(), "tb_graph_search", map[string]any{"response_format": "concise"})
	if err != nil || res.IsError {
		t.Fatalf("vector search concise: %v %+v", err, res)
	}
	if !strings.Contains(res.Content[0].Text, `"score":0.8765`) || !strings.Contains(res.Content[0].Text, `"stale_vectors":true`) {
		t.Fatalf("unexpected vector concise output: %s", res.Content[0].Text)
	}

	vres, err := r.Call(context.Background(), "tb_verify_run", map[string]any{"response_format": "concise"})
	if err != nil || vres.IsError {
		t.Fatalf("multi verify concise: %v %+v", err, vres)
	}
	if !strings.Contains(vres.Content[0].Text, `"screens_passed":1`) || !strings.Contains(vres.Content[0].Text, `"login"`) {
		t.Fatalf("unexpected multi verify concise output: %s", vres.Content[0].Text)
	}
}

func TestResponseFormatEndToEndGraphAndMem(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(pkg, "a.go"), "package pkg\n\nfunc Alpha() {}\n")
	writeFile(t, filepath.Join(pkg, "b.go"), "package pkg\n\nfunc Beta() { Alpha() }\n")

	t.Setenv(graph.EnvEnable, "on")
	prev, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	if res, err := Default().Call(context.Background(), "tb_mem_init", map[string]any{"cwd": dir}); err != nil || res.IsError {
		t.Fatalf("tb_mem_init: %v %+v", err, res)
	}
	if res, err := Default().Call(context.Background(), "tb_graph_index", map[string]any{"path": "."}); err != nil || res.IsError {
		t.Fatalf("tb_graph_index: %v %+v", err, res)
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
		kind string
	}{
		{"tb_mem_list", map[string]any{"cwd": dir}, envelope.Mem},
		{"tb_graph_search", map[string]any{"query": "Alpha"}, envelope.GraphSearch},
		{"tb_graph_callers", map[string]any{"function": "Alpha"}, envelope.GraphCallers},
		{"tb_graph_impact", map[string]any{"file": "pkg/a.go"}, envelope.GraphImpact},
		{"tb_graph_explain", map[string]any{"node": "Alpha"}, envelope.GraphExplain},
	} {
		detArgs := copyArgs(tc.args)
		conArgs := copyArgs(tc.args)
		conArgs["response_format"] = ResponseFormatConcise

		det, err := Default().Call(context.Background(), tc.tool, detArgs)
		if err != nil || det.IsError {
			t.Fatalf("%s detailed: %v %+v", tc.tool, err, det)
		}
		con, err := Default().Call(context.Background(), tc.tool, conArgs)
		if err != nil || con.IsError {
			t.Fatalf("%s concise: %v %+v", tc.tool, err, con)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(con.Content[0].Text), &doc); err != nil {
			t.Fatalf("%s concise JSON: %v", tc.tool, err)
		}
		if doc["v"] != tc.kind {
			t.Errorf("%s concise v = %v, want %s", tc.tool, doc["v"], tc.kind)
		}
		if len(con.Content[0].Text) >= len(det.Content[0].Text) {
			t.Errorf("%s concise (%d) not smaller than detailed (%d)", tc.tool, len(con.Content[0].Text), len(det.Content[0].Text))
		}
	}
}

func copyArgs(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}
