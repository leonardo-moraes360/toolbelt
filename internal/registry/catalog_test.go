package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

type catalogSearchCase struct {
	name      string
	query     string
	opts      ToolSearchOptions
	wantFirst string
	wantAny   string
}

func TestToolsSearchRankingAndDeterminism(t *testing.T) {
	cases := []catalogSearchCase{
		{
			name:      "exact tool name ranks first",
			query:     "tb_graph_search",
			wantFirst: "tb_graph_search",
		},
		{
			name:    "parameter name discovery",
			query:   "approved_sha",
			wantAny: "tb_review",
		},
		{
			name:    "category query finds vault tools",
			query:   "vault",
			opts:    ToolSearchOptions{Tier: TierExperimental, Limit: 5},
			wantAny: "tb_vault_list",
		},
		{
			name:      "category plus verb ranks exact tool first",
			query:     "vault search",
			opts:      ToolSearchOptions{Tier: TierExperimental, Limit: 5},
			wantFirst: "tb_vault_search",
		},
		{
			name:    "description term finds anti-cheat guard",
			query:   "anti-cheat violations",
			opts:    ToolSearchOptions{Tier: TierStable, Limit: 5},
			wantAny: "tb_guard_check",
		},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			assertCatalogSearchCase(t, tc)
		})
	}
}

func assertCatalogSearchCase(t *testing.T, tc *catalogSearchCase) {
	t.Helper()
	res1, err := Default().Search(tc.query, tc.opts)
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	res2, err := Default().Search(tc.query, tc.opts)
	if err != nil {
		t.Fatalf("Search repeat failed: %v", err)
	}
	b1, _ := json.Marshal(res1)
	b2, _ := json.Marshal(res2)
	if !bytes.Equal(b1, b2) {
		t.Fatalf("Search output is not deterministic:\n%s\nvs\n%s", b1, b2)
	}
	if len(res1.Matches) == 0 {
		t.Fatalf("expected matches for %q", tc.query)
	}
	if tc.opts.Limit > 0 && len(res1.Matches) > tc.opts.Limit {
		t.Errorf("len(matches)=%d exceeds limit=%d", len(res1.Matches), tc.opts.Limit)
	}
	if tc.wantFirst != "" && res1.Matches[0].Name != tc.wantFirst {
		t.Errorf("first match = %q, want %q", res1.Matches[0].Name, tc.wantFirst)
	}
	assertCatalogMatches(t, res1.Matches, tc.opts.Tier, tc.wantAny)
}

func assertCatalogMatches(t *testing.T, matches []ToolSearchMatch, wantTier, wantAny string) {
	t.Helper()
	found := wantAny == ""
	for _, m := range matches {
		if m.Name == wantAny {
			found = true
		}
		if wantTier != "" && wantTier != TierAll && m.Tier != wantTier {
			t.Errorf("match %s tier=%q, want %q", m.Name, m.Tier, wantTier)
		}
		if m.InputSchema == nil {
			t.Errorf("match %s missing input_schema", m.Name)
		}
	}
	if !found {
		t.Errorf("expected %q in matches: %+v", wantAny, matches)
	}
}

func TestToolsSearchMCPToolEnvelope(t *testing.T) {
	res, err := Default().Call(context.Background(), "tb_tools_search", map[string]any{
		"query": "graph impact",
		"limit": 3,
		"tier":  TierStable,
	})
	if err != nil || res.IsError {
		t.Fatalf("tb_tools_search failed: %v %+v", err, res)
	}

	var doc struct {
		V string `json:"v"`
		ToolSearchResult
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &doc); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, res.Content[0].Text)
	}
	if doc.V != envelope.ToolsSearch {
		t.Errorf("v = %q, want %q", doc.V, envelope.ToolsSearch)
	}
	if doc.Tier != TierStable || len(doc.Matches) == 0 || len(doc.Matches) > 3 {
		t.Errorf("unexpected result: %+v", doc.ToolSearchResult)
	}
	assertCatalogMatches(t, doc.Matches, TierStable, "")
}

func TestToolsSearchMCPToolUsageErrors(t *testing.T) {
	for _, badArgs := range []map[string]any{
		{"query": ""},
		{"query": "graph", "tier": "beta"},
		{"query": "graph", "limit": -2},
	} {
		errRes, err := Default().Call(context.Background(), "tb_tools_search", badArgs)
		if err != nil || !errRes.IsError {
			t.Fatalf("badArgs=%v expected error result, got %v %+v", badArgs, err, errRes)
		}
		var body envelope.ErrorBody
		if err := json.Unmarshal([]byte(errRes.Content[0].Text), &body); err != nil {
			t.Fatalf("badArgs=%v invalid error JSON: %v", badArgs, err)
		}
		if body.V != envelope.Error || body.Reason != "usage" || body.ExitCode != 2 {
			t.Errorf("badArgs=%v error body = %+v, want usage/2", badArgs, body)
		}
	}
}
