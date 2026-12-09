package graph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildAndLoadVectors(t *testing.T, root string, fake *fakeEmbedder, o *VectorOptions) (*Index, *VectorStore, VectorStats) {
	t.Helper()
	idx := buildIdx(t, root)
	st, err := BuildVectors(context.Background(), root, idx, fake, o)
	if err != nil {
		t.Fatal(err)
	}
	store, err := LoadVectorsOpts(filepath.Join(root, ".toolbelt", DefaultVectorFile), o)
	if err != nil {
		t.Fatal(err)
	}
	return idx, store, st
}

func assertDistinctFunctionChunks(t *testing.T, texts []string) {
	t.Helper()
	var sawVerify, sawRotate bool
	for _, txt := range texts {
		hasV := strings.Contains(txt, "VerifySignature")
		hasR := strings.Contains(txt, "RotateVaultKey")
		if hasV && hasR {
			t.Fatalf("two functions collapsed into one chunk:\n%s", txt)
		}
		sawVerify = sawVerify || (hasV && strings.Contains(txt, "ed25519"))
		sawRotate = sawRotate || (hasR && strings.Contains(txt, "symmetric cipher"))
	}
	if !sawVerify || !sawRotate {
		t.Fatalf("expected separate doc+body chunks for both functions; texts=%q", texts)
	}
}

func assertSemanticLines(t *testing.T, idx *Index, store *VectorStore, fake *fakeEmbedder, query, wantLines string) {
	t.Helper()
	hits, err := SearchSemantic(context.Background(), idx, store, fake, query, 5)
	if err != nil || len(hits) == 0 || hits[0].Lines != wantLines {
		t.Fatalf("query %q: hits=%+v err=%v, want lines %s", query, hits, err, wantLines)
	}
}

func TestFunctionLevelVectorChunkingAndSemanticRecall(t *testing.T) {
	root := t.TempDir()
	const cryptoBase = `package sec

// VerifySignature checks the ed25519 signature bytes against the public key.
func VerifySignature(sig, pub []byte) bool {
	return len(sig) == 64 && len(pub) == 32
}

// RotateVaultKey derives a fresh symmetric cipher key for backup snapshots.
func RotateVaultKey(seed []byte) []byte {
	return append([]byte(nil), seed...)
}
`
	writeRepo(t, root, map[string]string{
		"go.mod":    "module example.com/sec\n\ngo 1.22\n",
		"crypto.go": cryptoBase,
	})
	fake := newFake()
	opts := VectorOptions{ChunkLines: 40, ChunkBytes: 1536, OverlapLines: 8}
	idx, store, st := buildAndLoadVectors(t, root, fake, &opts)
	if store.Header.V != vectorVersion || st.Units < 2 {
		t.Fatalf("header=%+v stats=%+v", store.Header, st)
	}

	assertDistinctFunctionChunks(t, fake.take())
	assertSemanticLines(t, idx, store, fake, "ed25519 signature public key", "3-6")
	assertSemanticLines(t, idx, store, fake, "symmetric cipher backup snapshots", "8-11")

	// Editing one function re-embeds ONLY that function's chunk.
	writeRepo(t, root, map[string]string{
		"crypto.go": strings.Replace(cryptoBase, "[]byte(nil)", `[]byte("v2")`, 1),
	})
	_, _, st2 := buildAndLoadVectors(t, root, fake, &opts)
	reembedded := fake.take()
	if st2.Embedded != 1 || len(reembedded) != 1 || !strings.Contains(reembedded[0], "RotateVaultKey") {
		t.Fatalf("edit re-embedded %d texts (%q), want only RotateVaultKey", st2.Embedded, reembedded)
	}
}

func TestChunkFileForNodesNestedMarkdown(t *testing.T) {
	md := "# Guide\n\nIntro line.\n\n## Install\n\nRun install.\n\n## Usage\n\nRun usage.\n"
	spans := []nodeLineSpan{
		{start: 1, end: 11, attachComments: false},
		{start: 5, end: 8, attachComments: false},
		{start: 9, end: 11, attachComments: false},
	}
	cs := chunkFileForNodes(md, spans, 40, 1536, 8)
	want := [][2]int{{1, 4}, {5, 8}, {9, 11}}
	if len(cs) != len(want) {
		t.Fatalf("want %d disjoint markdown chunks, got %+v", len(want), cs)
	}
	for i, w := range want {
		if cs[i].start != w[0] || cs[i].end != w[1] {
			t.Fatalf("chunk %d = %d..%d, want %d..%d", i, cs[i].start, cs[i].end, w[0], w[1])
		}
	}
}

func TestChunkFileForNodesLongFunction(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc Long() {\n")
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&b, "\tstep%d()\n", i)
	}
	b.WriteString("}\n\nfunc Neighbor() {}\n")
	fnSpans := []nodeLineSpan{
		{start: 3, end: 16, attachComments: true},
		{start: 18, end: 18, attachComments: true},
	}
	fcs := chunkFileForNodes(b.String(), fnSpans, 5, 256, 1)
	for _, c := range fcs {
		if strings.Contains(c.text, "step") && strings.Contains(c.text, "Neighbor") {
			t.Fatalf("long function chunk bled into neighbor: %+v", c)
		}
		if len(c.text) > 256 {
			t.Fatalf("chunk exceeded byte budget: %d", len(c.text))
		}
	}
	last := fcs[len(fcs)-1]
	if last.start != 18 || last.end != 18 || !strings.Contains(last.text, "Neighbor") {
		t.Fatalf("neighbor chunk = %+v", last)
	}
}

func TestVectorStoreV1StaleAndRebuiltToV2(t *testing.T) {
	root := baseRepo(t)
	fake := newFake()
	info := fake.Info()
	o := smallOpts()

	v1 := &VectorStore{
		Header: VectorHeader{
			V: 1, EngineCommit: info.Commit, ModelSHA256: info.ModelSHA256, Dims: info.Dims,
			ChunkLines: o.ChunkLines, ChunkBytes: o.ChunkBytes, OverlapLines: o.OverlapLines,
			PrefixesSHA256: o.prefixesSHA(), GraphFingerprint: "old", Count: 1,
		},
		records: []vectorRecord{
			{Path: "alpha.go", Start: 1, End: 4, Vec: make([]float32, info.Dims)},
		},
	}
	raw, err := v1.encode()
	if err != nil {
		t.Fatal(err)
	}
	vecPath := filepath.Join(root, ".toolbelt", DefaultVectorFile)
	if err := os.MkdirAll(filepath.Dir(vecPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vecPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadVectors(vecPath)
	if err != nil {
		t.Fatalf("v1 store must load so staleness can be reported, got: %v", err)
	}
	if !loaded.Stale(&o, info) {
		t.Fatal("v1 store must report Stale under v2")
	}
	idx := buildIdx(t, root)
	if _, err := SearchSemantic(context.Background(), idx, loaded, fake, "Alpha", 5); !errors.Is(err, ErrVectorsStale) {
		t.Fatalf("v1 SearchSemantic err = %v, want ErrVectorsStale", err)
	}

	// BuildVectors rebuilds v1 cleanly into v2.
	st, err := BuildVectors(context.Background(), root, idx, fake, &o)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Rebuilt || st.Embedded != st.Units {
		t.Fatalf("v1 upgrade must rebuild: %+v", st)
	}
	reloaded, err := LoadVectors(vecPath)
	if err != nil || reloaded.Header.V != vectorVersion || reloaded.Stale(&o, info) {
		t.Fatalf("rebuilt v2 store invalid/stale: err=%v hdr=%+v", err, reloaded.Header)
	}

	// Out-of-range versions remain ErrVectorsInvalid.
	for _, badV := range []int{0, vectorVersion + 1} {
		bad := *v1
		bad.Header.V = badV
		b, _ := bad.encode()
		if _, err := decodeVectors(b, 0); !errors.Is(err, ErrVectorsInvalid) {
			t.Errorf("version %d: err = %v, want ErrVectorsInvalid", badV, err)
		}
	}
}
