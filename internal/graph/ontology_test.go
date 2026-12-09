package graph

import (
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var (
	realRepoOnce sync.Once
	realRepoIdx  *Index
	realRepoErr  error
)

func realRepoIndex(t *testing.T) *Index {
	t.Helper()
	realRepoOnce.Do(func() {
		realRepoIdx, realRepoErr = BuildFromRoot(filepath.Join("..", ".."))
	})
	if realRepoErr != nil {
		t.Fatal(realRepoErr)
	}
	return realRepoIdx
}

func buildConceptRepo(t *testing.T, extra map[string]string) (*Store, *Index) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		".toolbelt/config.yaml": "",
		"go.mod":                "module example.com/shop\n\ngo 1.21\n",
		"internal/billing/customer.go": `package billing

func LoadCustomer() {}
func SyncAccount() {}
`,
		"internal/billing/client.go": `package billing

func GetClientID() {}
`,
		"internal/billing/order.go": `package billing

func CreateOrder() { LoadCustomer() }
`,
		"docs/spec.md": "# Billing Spec\n\nSee [customer](../.toolbelt/vault/customer.md).\n",
		".toolbelt/vault/billing.md": `---
title: Billing Notes
type: fact
---
# Billing Notes

Links to [[customer]].
`,
		".toolbelt/vault/customer.md": `---
title: Customer
type: concept
aliases:
  - client
  - billing entity
  - account_id
authoritative: true
refs:
  - internal/billing/customer.go
  - LoadCustomer
  - "[[billing]]"
tags:
  - domain
---
# Customer

Canonical domain concept. Uses ` + "`CreateOrder`" + ` and [spec](../../docs/spec.md).
`,
	}
	for rel, body := range extra {
		files[rel] = body
	}
	for rel, body := range files {
		mustWrite(t, filepath.Join(root, filepath.FromSlash(rel)), body)
	}
	s := NewStore(filepath.Join(t.TempDir(), "graph.json"))
	idx, err := s.Rebuild(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, idx
}

func findLexicalHit(hits []LexicalHit, id string) (LexicalHit, bool) {
	for i := range hits {
		if hits[i].ID == id {
			return hits[i], true
		}
	}
	return LexicalHit{}, false
}

func assertHitAlias(t *testing.T, hits []LexicalHit, id, wantAlias, wantConcept string) {
	t.Helper()
	h, ok := findLexicalHit(hits, id)
	if !ok {
		t.Fatalf("missing hit %q in %+v", id, hits)
	}
	if wantAlias != "" && h.MatchedAlias != wantAlias {
		t.Fatalf("hit %q MatchedAlias = %q, want %q", id, h.MatchedAlias, wantAlias)
	}
	if wantConcept != "" && h.MatchedConcept != wantConcept {
		t.Fatalf("hit %q MatchedConcept = %q, want %q", id, h.MatchedConcept, wantConcept)
	}
}

func assertOrder(t *testing.T, ids []string, before, after string) {
	t.Helper()
	a, b := indexOf(ids, before), indexOf(ids, after)
	if a < 0 || b < 0 || a > b {
		t.Fatalf("expected %q (%d) before %q (%d) in %v", before, a, after, b, ids)
	}
}

func TestConceptNodeIngestionAndRepresents(t *testing.T) {
	secret := "ghp_" + strings.Repeat("z", 30)
	s, idx := buildConceptRepo(t, map[string]string{
		".toolbelt/vault/secret-concept.md": "---\ntitle: Token " + secret + "\ntype: concept\naliases: [" + secret + ", safe-alias]\nauthoritative: false\nrefs:\n  - internal/billing/order.go\n---\n# Token\n",
	})

	c, ok := nodeByID(idx, "concept:customer")
	if !ok || c.Type != NodeConcept || c.Title != "Customer" || !c.IsAuthoritative() {
		t.Fatalf("concept:customer = %+v (ok=%v)", c, ok)
	}
	if !reflect.DeepEqual(c.NodeAliases(), []string{"client", "billing entity", "account_id"}) {
		t.Fatalf("concept aliases = %v", c.NodeAliases())
	}
	if hasNodeID(idx, "note:customer") {
		t.Fatal("concept note must not also emit note:customer")
	}
	if sec, ok := nodeByID(idx, "section:.toolbelt/vault/customer.md#customer"); !ok || sec.StartLine <= 0 || sec.EndLine < sec.StartLine {
		t.Fatalf("concept section missing line range: %+v (ok=%v)", sec, ok)
	}
	assertConceptEdges(t, idx)
	assertConceptRedacted(t, idx, secret)

	for _, q := range []string{"Customer", "concept:customer", "client"} {
		exps, err := s.Explain(q, 5)
		if err != nil || len(exps) == 0 || exps[0].Node.ID != "concept:customer" {
			t.Fatalf("Explain(%q) = %+v, err=%v", q, exps, err)
		}
	}
}

func assertConceptEdges(t *testing.T, idx *Index) {
	t.Helper()
	wantEdges := [][3]string{
		{"concept:customer", "file:internal/billing/customer.go", string(EdgeRepresents)},
		{"concept:customer", "func:example.com/shop/internal/billing.LoadCustomer", string(EdgeRepresents)},
		{"concept:customer", "func:example.com/shop/internal/billing.CreateOrder", string(EdgeRepresents)},
		{"concept:customer", "note:billing", string(EdgeRepresents)},
		{"concept:customer", "file:docs/spec.md", string(EdgeRepresents)},
		{"concept:customer", "tag:domain", string(EdgeTagged)},
		{"note:billing", "concept:customer", string(EdgeLinks)},
		{"file:docs/spec.md", "concept:customer", string(EdgeLinks)},
	}
	for _, want := range wantEdges {
		if !edgeExists(idx, want[0], want[1], EdgeType(want[2])) {
			t.Errorf("missing expected edge %v", want)
		}
	}
}

func assertConceptRedacted(t *testing.T, idx *Index, secret string) {
	t.Helper()
	sc, ok := nodeByID(idx, "concept:secret-concept")
	if !ok || sc.IsAuthoritative() {
		t.Fatalf("secret concept wrong state: %+v (ok=%v)", sc, ok)
	}
	if strings.Contains(sc.Title, secret) || strings.Contains(strings.Join(sc.NodeAliases(), " "), secret) {
		t.Fatalf("secret concept not redacted: %+v", sc)
	}
}

func TestConceptAliasSearchExpansion(t *testing.T) {
	s, _ := buildConceptRepo(t, map[string]string{
		".toolbelt/vault/non-auth.md": "---\ntitle: Buyer\ntype: concept\naliases: [client]\nauthoritative: false\nrefs:\n  - internal/billing/order.go\n---\n# Buyer\n",
	})

	hits := s.SearchLexical("client", 20)
	assertHitAlias(t, hits, "concept:customer", "client", "concept:customer")
	assertHitAlias(t, hits, "func:example.com/shop/internal/billing.LoadCustomer", "client", "concept:customer")
	if sh, ok := findLexicalHit(hits, "func:example.com/shop/internal/billing.SyncAccount"); !ok || sh.MatchedAlias == "" {
		t.Fatalf("alias-expanded SyncAccount hit = %+v (ok=%v)", sh, ok)
	}
	ids := make([]string, len(hits))
	for i := range hits {
		ids[i] = hits[i].ID
	}
	assertOrder(t, ids, "concept:customer", "concept:non-auth")

	multi := s.SearchLexical("billing entity", 20)
	assertHitAlias(t, multi, "func:example.com/shop/internal/billing.LoadCustomer", "billing entity", "concept:customer")

	byTitle := s.SearchLexical("customer", 20)
	assertHitAlias(t, byTitle, "func:example.com/shop/internal/billing.GetClientID", "client", "concept:customer")

	if again := s.SearchLexical("client", 20); !reflect.DeepEqual(hits, again) {
		t.Fatalf("non-deterministic alias search:\nfirst=%+v\nagain=%+v", hits, again)
	}
}

func TestSearchDocNoiseFix(t *testing.T) {
	s := searchStore(
		Node{ID: "func:internal/busrun.Harness.wake", Type: NodeFunction, Title: "Harness.wake", Path: "internal/busrun/harness.go", Package: "internal/busrun"},
		Node{ID: "section:docs/bus-harness.md#wake-packet", Type: NodeSection, Title: "Wake packet", Path: "docs/bus-harness.md"},
		Node{ID: "section:docs/pt-BR/bus-harness.md#wake-packet", Type: NodeSection, Title: "Wake packet", Path: "docs/pt-BR/bus-harness.md"},
		Node{ID: "section:docs/pt-BR/cli.md#codigos-de-saida", Type: NodeSection, Title: "Códigos de Saída", Path: "docs/pt-BR/cli.md"},
		Node{ID: "section:docs/bus-harness.md#wake", Type: NodeSection, Title: "Wake", Path: "docs/bus-harness.md"},
		Node{ID: "section:docs/pt-BR/bus-harness.md#wake", Type: NodeSection, Title: "Wake", Path: "docs/pt-BR/bus-harness.md"},
		Node{ID: "file:docs/bus-harness.md", Type: NodeFile, Title: "bus-harness.md", Path: "docs/bus-harness.md"},
		Node{ID: "file:docs/pt-BR/bus-harness.md", Type: NodeFile, Title: "bus-harness.md", Path: "docs/pt-BR/bus-harness.md"},
		Node{ID: "section:docs/pt-BR/bus-harness.md#barramento", Type: NodeSection, Title: "Barramento de agentes", Path: "docs/pt-BR/bus-harness.md"},
	)

	cases := []struct {
		name      string
		query     string
		wantFirst string
		wantOrder []string
	}{
		{
			name:      "code query ranks function ahead of canonical and pt-BR doc sections",
			query:     "bus harness wake",
			wantFirst: "func:internal/busrun.Harness.wake",
			wantOrder: []string{"func:internal/busrun.Harness.wake", "section:docs/bus-harness.md#wake-packet", "section:docs/pt-BR/bus-harness.md#wake-packet"},
		},
		{
			name:      "single term code symbol beats matching section title",
			query:     "wake",
			wantFirst: "func:internal/busrun.Harness.wake",
		},
		{
			name:      "explicit Portuguese accented query finds pt-BR section first",
			query:     "Códigos de Saída",
			wantFirst: "section:docs/pt-BR/cli.md#codigos-de-saida",
		},
		{
			name:      "unaccented Portuguese keyword finds pt-BR section first",
			query:     "barramento",
			wantFirst: "section:docs/pt-BR/bus-harness.md#barramento",
		},
		{
			name:      "explicit pt-BR path query finds translated doc",
			query:     "docs/pt-BR/bus-harness.md",
			wantFirst: "file:docs/pt-BR/bus-harness.md",
		},
		{
			name:      "doc-focused query finds canonical doc file",
			query:     "docs/bus-harness.md",
			wantFirst: "file:docs/bus-harness.md",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hitIDs(s.Search(tc.query, 10))
			if len(got) == 0 || got[0] != tc.wantFirst {
				t.Fatalf("Search(%q) = %v, want first %q", tc.query, got, tc.wantFirst)
			}
			for i := 1; i < len(tc.wantOrder); i++ {
				a, b := indexOf(got, tc.wantOrder[i-1]), indexOf(got, tc.wantOrder[i])
				if a < 0 || b < 0 || a > b {
					t.Fatalf("Search(%q) = %v, want %q before %q", tc.query, got, tc.wantOrder[i-1], tc.wantOrder[i])
				}
			}
		})
	}
}

func TestSearchRealRepoBusHarnessWakeDogfood20(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-repo index in -short mode")
	}
	s := NewStore("")
	s.index = realRepoIndex(t)
	hits := s.Search("bus harness wake", 5)
	if len(hits) == 0 {
		t.Fatal("expected hits on real repository")
	}
	if hits[0].Type != NodeFunction {
		t.Fatalf("dogfood #20 regression: top hit = %s (%s, %s), want code function ahead of doc sections", hits[0].ID, hits[0].Type, hits[0].Path)
	}
}

func indexOf(list []string, want string) int {
	for i, v := range list {
		if v == want {
			return i
		}
	}
	return -1
}
