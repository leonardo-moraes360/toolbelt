package graph

import (
	"os"
	"path/filepath"
	"testing"
)

func assertNodeRange(t *testing.T, ids map[string]Node, id string, wantType NodeType, wantStart, wantEnd int) {
	t.Helper()
	n, ok := ids[id]
	if !ok {
		t.Fatalf("missing node %q", id)
	}
	if n.Type != wantType {
		t.Errorf("%s: type = %q, want %q", id, n.Type, wantType)
	}
	if n.StartLine != wantStart || n.EndLine != wantEnd {
		t.Errorf("%s: lines = %d..%d, want %d..%d", id, n.StartLine, n.EndLine, wantStart, wantEnd)
	}
}

func TestGoNodeLineRangesAndTypes(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.22\n")
	src := `package store

// Doc comment stays outside StartLine..EndLine.
type A struct {
	v int
}

type (
	B[T any] struct{ x T }
	Alias    = int
	_        int
)

// Open on *A.
func (a *A) Open() {
	a.close()
}

func (a *A) close() {}

//line fake.go:999
func (b B[T]) Open() {
	b.reset()
}

func (b B[T]) reset() {}

func TopLevel() int {
	return 42
}
`
	mustWrite(t, filepath.Join(root, "store", "store.go"), src)

	idx, err := BuildFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := nodeIDs(idx)

	assertNodeRange(t, ids, "class:example.com/app/store.A", NodeClass, 4, 6)
	assertNodeRange(t, ids, "class:example.com/app/store.B", NodeClass, 9, 9)
	assertNodeRange(t, ids, "class:example.com/app/store.Alias", NodeClass, 10, 10)
	if _, ok := ids["class:example.com/app/store._"]; ok {
		t.Error("blank type _ must not create a node")
	}

	assertNodeRange(t, ids, "func:example.com/app/store.A.Open", NodeFunction, 15, 17)
	assertNodeRange(t, ids, "func:example.com/app/store.A.close", NodeFunction, 19, 19)
	assertNodeRange(t, ids, "func:example.com/app/store.B.Open", NodeFunction, 22, 24)
	assertNodeRange(t, ids, "func:example.com/app/store.B.reset", NodeFunction, 26, 26)
	assertNodeRange(t, ids, "func:example.com/app/store.TopLevel", NodeFunction, 28, 30)

	// Receiver-qualified call edges stay separate across same-named methods.
	if !hasEdge(idx, EdgeCalls, "func:example.com/app/store.A.Open", "func:example.com/app/store.A.close") {
		t.Error("missing A.Open -> A.close edge")
	}
	if !hasEdge(idx, EdgeCalls, "func:example.com/app/store.B.Open", "func:example.com/app/store.B.reset") {
		t.Error("missing B.Open -> B.reset edge")
	}
	if hasEdge(idx, EdgeCalls, "func:example.com/app/store.A.Open", "func:example.com/app/store.B.reset") {
		t.Error("B.Open call edge leaked onto A.Open")
	}
	if !hasEdge(idx, EdgeDefines, "file:store/store.go", "class:example.com/app/store.A") {
		t.Error("missing defines edge from file to type A")
	}

	assertGoSymbolsMatchGraph(t, ids, "example.com/app/store", src)
}

func assertGoSymbolsMatchGraph(t *testing.T, ids map[string]Node, pkgID, src string) {
	t.Helper()
	syms, err := GoSymbols([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, sym := range syms {
		if sym.Name == "_" || sym.Kind == SymConst || sym.Kind == SymVar {
			continue
		}
		prefix := "func:"
		if sym.Kind == SymType {
			prefix = "class:"
		}
		n, ok := ids[prefix+pkgID+"."+sym.Name]
		if !ok {
			t.Fatalf("GoSymbols %s missing from graph", sym.Name)
		}
		if n.StartLine != sym.StartLine || n.EndLine != sym.EndLine {
			t.Errorf("%s: graph %d..%d != GoSymbols %d..%d", sym.Name, n.StartLine, n.EndLine, sym.StartLine, sym.EndLine)
		}
	}
}

func TestMarkdownHTMLAndVaultSectionLineRanges(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "docs", "guide.md"), `---
title: Guide
---
# Intro

Welcome text.

## Setup

`+"```sh\n# not a heading\n```"+`

### Substep

Detail line.

## Usage

Run tb.
`)
	mustWrite(t, filepath.Join(root, "web", "index.html"), `<html>
<body>
<h1>Home</h1>
<p>intro</p>
<h2>Details</h2>
<p>more</p>
<h1>Footer</h1>
</body>
</html>
`)
	mustWrite(t, filepath.Join(root, ".toolbelt", "config.yaml"), "")
	mustWrite(t, filepath.Join(root, ".toolbelt", "vault", "note.md"), `---
tags: [arch]
---
# Decision

Context line.

## Tradeoffs

One line.
`)

	idx, err := BuildFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := nodeIDs(idx)

	assertNodeRange(t, ids, "section:docs/guide.md#intro", NodeSection, 4, 20)
	assertNodeRange(t, ids, "section:docs/guide.md#setup", NodeSection, 8, 17)
	assertNodeRange(t, ids, "section:docs/guide.md#substep", NodeSection, 14, 17)
	assertNodeRange(t, ids, "section:docs/guide.md#usage", NodeSection, 18, 20)

	assertNodeRange(t, ids, "section:web/index.html#home", NodeSection, 3, 6)
	assertNodeRange(t, ids, "section:web/index.html#details", NodeSection, 5, 6)
	assertNodeRange(t, ids, "section:web/index.html#footer", NodeSection, 7, 9)

	assertNodeRange(t, ids, "section:.toolbelt/vault/note.md#decision", NodeSection, 4, 10)
	assertNodeRange(t, ids, "section:.toolbelt/vault/note.md#tradeoffs", NodeSection, 8, 10)
}

func TestOtherLanguageLineRanges(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "web", "app.ts"), `/*
 * multiline header
 * comment
 */
export function greet(name: string): string {
  return "hi " + name;
}

export const short = (x: number) => x + 1;
`)
	mustWrite(t, filepath.Join(root, "py", "mod.py"), `class Engine:
    def run(self):
        return 1

    # trailing comment

def only_doc():
    """docstring"""
`)
	mustWrite(t, filepath.Join(root, "rs", "lib.rs"), `pub struct Bag {
    n: usize,
}

pub fn count(b: &Bag) -> usize {
    b.n
}
`)
	mustWrite(t, filepath.Join(root, "rb", "app.rb"), `class Worker
  def perform(items)
    items.each do |x|
      puts x
    end
  end
end
`)
	mustWrite(t, filepath.Join(root, "sh", "run.sh"), `deploy() {
  echo "ok"
}
`)
	mustWrite(t, filepath.Join(root, "jv", "App.java"), `public class App {
    public int sum(int a, int b) {
        return a + b;
    }
}
`)

	idx, err := BuildFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := nodeIDs(idx)

	assertNodeRange(t, ids, "func:web.greet", NodeFunction, 5, 7)
	assertNodeRange(t, ids, "func:web.short", NodeFunction, 9, 9)
	assertNodeRange(t, ids, "class:py.mod.Engine", NodeClass, 1, 3)
	assertNodeRange(t, ids, "func:py.mod.run", NodeFunction, 2, 3)
	assertNodeRange(t, ids, "func:py.mod.only_doc", NodeFunction, 7, 8)
	assertNodeRange(t, ids, "class:rs.Bag", NodeClass, 1, 3)
	assertNodeRange(t, ids, "func:rs.count", NodeFunction, 5, 7)
	assertNodeRange(t, ids, "class:rb.Worker", NodeClass, 1, 7)
	assertNodeRange(t, ids, "func:rb.perform", NodeFunction, 2, 6)
	assertNodeRange(t, ids, "func:sh.deploy", NodeFunction, 1, 3)
	assertNodeRange(t, ids, "class:jv.App", NodeClass, 1, 5)
	assertNodeRange(t, ids, "func:jv.sum", NodeFunction, 2, 4)
}

func TestIndexVersionV2IsStaleAndDiscarded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	v2 := `{"version":2,"root":"/r","nodes":[{"id":"file:a.go","type":"file","path":"a.go","title":"a.go","source":"extracted","confidence":1}],"edges":[],"fingerprint":"fp"}`
	if err := os.WriteFile(path, []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(path)
	if err := s.Load(); err != nil {
		t.Fatalf("load v2: %v", err)
	}
	if len(s.Index().Nodes) != 0 || s.Index().Fingerprint != "" {
		t.Fatalf("v2 index must be discarded on load: %+v", s.Index())
	}
	s.index = &Index{Fingerprint: "fp", Version: 2}
	if !s.FormatOutdated() {
		t.Fatal("v2 index must report FormatOutdated")
	}
	if stale, err := s.CheckStale(t.TempDir(), nil); err != nil || !stale {
		t.Fatalf("v2 index must read stale: stale=%v err=%v", stale, err)
	}
}
