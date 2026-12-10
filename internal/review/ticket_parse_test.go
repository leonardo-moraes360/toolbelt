package review

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadTicketString(t *testing.T, content string) *TicketScope {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rd.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	ticket, err := LoadTicket(path)
	if err != nil {
		t.Fatalf("LoadTicket failed: %v", err)
	}
	return ticket
}

func TestTicketFrontmatterHardening(t *testing.T) {
	content := "---\n" +
		"title: \"Fix --- parser\"\n" +
		"base_commit: deadbeef\n" +
		"...\n\n" +
		"## Escopo (arquivos)\n\n" +
		"- apps/web/App.tsx — fix layout\n" +
		"- arquivo `internal/review/review.go` (parser)\n\n" +
		"- `cmd/tb/drift.go` e `cmd/tb/review.go`.\n\n" +
		"## Proibido (não tocar)\n\n" +
		"- `tests/hidden/**` - anti-cheat\n\n" +
		"## Acceptance\n\n" +
		"- [ ] Parser handles tables\n" +
		"- [x] Works with frontmatter\n" +
		"```md\n" +
		"- [ ] ignored inside fence\n" +
		"```\n"

	got := loadTicketString(t, content)
	if got.Title != "Fix --- parser" || got.BaseCommit != "deadbeef" {
		t.Fatalf("frontmatter metadata mismatch: %+v", got)
	}
	wantScope := []string{
		"apps/web/App.tsx",
		"internal/review/review.go",
		"cmd/tb/drift.go",
		"cmd/tb/review.go",
	}
	if !reflect.DeepEqual(got.Scope, wantScope) {
		t.Fatalf("scope = %v, want %v", got.Scope, wantScope)
	}
	wantForbidden := []string{"tests/hidden/**"}
	if !reflect.DeepEqual(got.Forbidden, wantForbidden) {
		t.Fatalf("forbidden = %v, want %v", got.Forbidden, wantForbidden)
	}
	wantAccept := []string{"Parser handles tables", "Works with frontmatter"}
	if !reflect.DeepEqual(got.Acceptance, wantAccept) {
		t.Fatalf("acceptance = %v, want %v", got.Acceptance, wantAccept)
	}
}

func TestTicketHeadingToleranceAndNoFalsePositives(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantScope []string
	}{
		{
			name:      "scope with colon",
			content:   "## Scope:\n\n- src/a.go\n",
			wantScope: []string{"src/a.go"},
		},
		{
			name:      "escopo with parens",
			content:   "## Escopo (arquivos)\n\n- src/b.go\n",
			wantScope: []string{"src/b.go"},
		},
		{
			name:      "arquivos no escopo",
			content:   "### Arquivos no escopo\n\n- src/c.go\n",
			wantScope: []string{"src/c.go"},
		},
		{
			name:      "ignores out of scope and fora do escopo",
			content:   "## Out of Scope\n- nope.go\n\n## Fora do Escopo\n- nope2.go\n\n## Scope (out of scope)\n- nope4.go\n\n## Escopo excluído\n- nope5.go\n\n## Scope — forbidden\n- nope6.go\n\n## Notes about scope\n- nope3.go\n\n## Files in Scope\n- ok.go\n",
			wantScope: []string{"ok.go"},
		},
		{
			name:      "ignores code fences backtick and tilde",
			content:   "```markdown\n## Scope\n- fake1.go\n```\n\n~~~\n## Escopo\n- fake2.go\n~~~\n\n## Scope\n```text\n- inside_fence.go\n```\n- real.go\n",
			wantScope: []string{"real.go"},
		},
		{
			name:      "blank lines and subheadings inside section",
			content:   "## Scope\n\n### Backend\n- internal/a.go\n\n- internal/b.go\n\n### Frontend\n- apps/web/App.tsx\n\n## Notes\n- ignored.go\n",
			wantScope: []string{"internal/a.go", "internal/b.go", "apps/web/App.tsx"},
		},
		{
			name:      "markdown table with Arquivo column",
			content:   "## Escopo\n\n| Arquivo | Motivo |\n| --- | --- |\n| `apps/web/App.tsx` | Layout |\n| packages/core/ops.ts | Helper |\n\n## Notes\n| Arquivo | Motivo |\n| --- | --- |\n| ignored.go | Nope |\n",
			wantScope: []string{"apps/web/App.tsx", "packages/core/ops.ts"},
		},
		{
			name:      "markdown table with Path column and index",
			content:   "## Scope\n\n| # | Path | Description |\n|---|------|-------------|\n| 1 | `cmd/tb/guard.go` — range | Fix range |\n| 2 | `cmd/tb/stack.go` | Dirty check |\n",
			wantScope: []string{"cmd/tb/guard.go", "cmd/tb/stack.go"},
		},
		{
			name:      "markdown table without path header ignored",
			content:   "## Scope\n\n| Criterion | Status |\n| --- | --- |\n| build passes | ok |\n\n- real.go\n",
			wantScope: []string{"real.go"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := loadTicketString(t, tc.content)
			if !reflect.DeepEqual(got.Scope, tc.wantScope) {
				t.Fatalf("scope = %v, want %v", got.Scope, tc.wantScope)
			}
		})
	}
}

func TestCleanScopePathAndSplitList(t *testing.T) {
	pathCases := map[string]string{
		"apps/web/App.tsx — fix":               "apps/web/App.tsx",
		"apps/web/App.tsx - fix":               "apps/web/App.tsx",
		"apps/web/App.tsx – fix":               "apps/web/App.tsx",
		"editar `apps/web/App.tsx` depois":     "apps/web/App.tsx",
		"`internal/my-pkg/a.go` — note":        "internal/my-pkg/a.go",
		"apps/web/App.tsx.":                    "apps/web/App.tsx",
		"apps/web/App.tsx;":                    "apps/web/App.tsx",
		"apps/web/App.tsx,":                    "apps/web/App.tsx",
		".toolbelt/config.yaml":                ".toolbelt/config.yaml",
		"internal/review/review.go (hardened)": "internal/review/review.go",
		"e":                                    "",
		"and":                                  "",
	}
	for in, want := range pathCases {
		if got := cleanScopePath(in); got != want {
			t.Errorf("cleanScopePath(%q) = %q, want %q", in, got, want)
		}
	}

	listCases := []struct {
		in   string
		want []string
	}{
		{"a.go, b.go e c.go.", []string{"a.go", "b.go", "c.go"}},
		{"`a.go` and `b.go`;", []string{"a.go", "b.go"}},
		{"a.go; b.go, c.go — only these", []string{"a.go", "b.go", "c.go"}},
	}
	for _, tc := range listCases {
		if got := splitList(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitList(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestDetectDriftDeclaredScopeAndEmptyWarning(t *testing.T) {
	rep := DetectDrift(&TicketScope{Scope: []string{"a.go", "b/"}}, []string{"a.go"}, "HEAD~1")
	if !reflect.DeepEqual(rep.DeclaredScope, []string{"a.go", "b/"}) {
		t.Fatalf("declared_scope = %v", rep.DeclaredScope)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", rep.Warnings)
	}

	empty := DetectDrift(&TicketScope{}, []string{"a.go"}, "HEAD~1")
	if len(empty.DeclaredScope) != 0 {
		t.Fatalf("expected empty declared_scope, got %v", empty.DeclaredScope)
	}
	if len(empty.Warnings) != 1 || !strings.Contains(empty.Warnings[0], "empty_declared_scope") {
		t.Fatalf("expected empty_declared_scope warning, got %v", empty.Warnings)
	}
}
