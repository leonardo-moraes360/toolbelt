package graph

import (
	"reflect"
	"testing"
)

func TestEdgeSchemaCoversAllEdgeTypes(t *testing.T) {
	all := []EdgeType{
		EdgeImports, EdgeCalls, EdgeDefines, EdgeLinks, EdgeMentions,
		EdgeRenders, EdgeTemplate, EdgeMirror, EdgeTagged, EdgeRepresents,
	}
	for _, et := range all {
		if len(EdgeSchema[et]) == 0 {
			t.Errorf("EdgeSchema missing or empty for %q", et)
		}
	}
}

func TestLintEdgesViolationsAndDeterminism(t *testing.T) {
	idx := &Index{
		Nodes: []Node{
			{ID: "pkg:a", Type: NodePackage, Title: "a"},
			{ID: "file:a.go", Type: NodeFile, Title: "a.go", Path: "a.go"},
			{ID: "func:a.Foo", Type: NodeFunction, Title: "Foo", Path: "a.go"},
			{ID: "func:a.Bar", Type: NodeFunction, Title: "Bar", Path: "a.go"},
			{ID: "section:doc.md#intro", Type: NodeSection, Title: "Intro", Path: "doc.md"},
			{ID: "tag:ops", Type: NodeTag, Title: "ops"},
			{ID: "note:n", Type: NodeNote, Title: "N", Path: ".toolbelt/vault/n.md"},
			{ID: "concept:c", Type: NodeConcept, Title: "C", Path: ".toolbelt/vault/c.md"},
			{ID: "playbook:red-x", Type: NodePlaybook, Title: "red-x"},
			{ID: "playbook:blue-x", Type: NodePlaybook, Title: "blue-x"},
		},
		Edges: []Edge{
			// Valid edges (must produce 0 issues).
			{SourceID: "pkg:a", TargetID: "file:a.go", Type: EdgeDefines},
			{SourceID: "file:a.go", TargetID: "func:a.Foo", Type: EdgeDefines},
			{SourceID: "func:a.Foo", TargetID: "func:a.Bar", Type: EdgeCalls},
			{SourceID: "func:a.Foo", TargetID: "func:fmt.Println", Type: EdgeCalls}, // unresolved stdlib target -> skipped
			{SourceID: "concept:c", TargetID: "func:a.Foo", Type: EdgeRepresents},
			{SourceID: "note:n", TargetID: "tag:ops", Type: EdgeTagged},
			{SourceID: "playbook:red-x", TargetID: "playbook:blue-x", Type: EdgeMirror},
			// Invalid edges (including one duplicate to check dedup + deterministic sort).
			{SourceID: "section:doc.md#intro", TargetID: "tag:ops", Type: EdgeCalls},
			{SourceID: "section:doc.md#intro", TargetID: "tag:ops", Type: EdgeCalls},
			{SourceID: "note:n", TargetID: "func:a.Foo", Type: EdgeRepresents},
			{SourceID: "func:a.Foo", TargetID: "file:a.go", Type: EdgeRenders},
			{SourceID: "file:a.go", TargetID: "file:a.go", Type: EdgeType("bogus_edge")},
		},
	}

	got := LintEdges(idx)
	if len(got) != 4 {
		t.Fatalf("LintEdges() returned %d issues, want 4: %+v", len(got), got)
	}
	wantTypes := []EdgeType{EdgeType("bogus_edge"), EdgeCalls, EdgeRenders, EdgeRepresents}
	for i, wt := range wantTypes {
		if got[i].EdgeType != wt {
			t.Errorf("issue[%d].EdgeType = %q, want %q (%+v)", i, got[i].EdgeType, wt, got[i])
		}
	}
	if again := LintEdges(idx); !reflect.DeepEqual(got, again) {
		t.Fatalf("LintEdges not deterministic: %+v vs %+v", got, again)
	}

	s := NewStore("")
	s.index = idx
	if stats := s.Stats(); stats["edge_lint_issues"] != 4 {
		t.Fatalf("Stats()[edge_lint_issues] = %d, want 4", stats["edge_lint_issues"])
	}
}

func TestLintEdgesZeroViolationsOnRealRepoAndVault(t *testing.T) {
	// 1. Multi-language repo + vault with both notes and concepts.
	_, conceptIdx := buildConceptRepo(t, map[string]string{
		"web/App.tsx":          "import { Card } from './Card';\nexport function App() { return <Card />; }\n",
		"web/Card.tsx":         "export function Card() { return <div />; }\n",
		"web/a.component.ts":   "@Component({selector: 'app-a', templateUrl: './a.component.html'})\nexport class AComponent {}\n",
		"web/a.component.html": "<app-card></app-card>\n",
		"py/mod.py":            "def helper():\n    pass\ndef run():\n    helper()\n",
		"rs/lib.rs":            "pub fn init() {}\npub fn start() { init(); }\n",
	})
	if issues := LintEdges(conceptIdx); len(issues) != 0 {
		t.Fatalf("temp multi-language + vault repo produced %d edge lint issues: %+v", len(issues), issues)
	}

	// 2. Real toolbelt repository root.
	if testing.Short() {
		return
	}
	if issues := LintEdges(realRepoIndex(t)); len(issues) != 0 {
		t.Fatalf("real repository produced %d edge lint issues (first 5): %+v", len(issues), issues[:min(5, len(issues))])
	}
}
