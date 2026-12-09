package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type graphCLIRepo struct {
	dir string
	bin string
}

func newGraphCLIRepo(t *testing.T) *graphCLIRepo {
	t.Helper()
	dir := t.TempDir()
	r := &graphCLIRepo{dir: dir, bin: buildTB(t)}
	r.git(t, "init", "-b", "main")
	r.git(t, "config", "user.email", "t@example.com")
	r.git(t, "config", "user.name", "t")
	r.write(t, "go.mod", "module example.com/imp\n\ngo 1.21\n")
	r.write(t, "a.go", "package imp\n\nfunc LoadCustomer() {}\n")
	r.write(t, "b.go", "package imp\n\nfunc HandleOrder() { LoadCustomer() }\n")
	r.write(t, "c.go", "package imp\n\nfunc ServeHTTP() { HandleOrder() }\n")
	r.write(t, ".toolbelt/config.yaml", "")
	r.write(t, ".toolbelt/vault/customer.md", "---\ntitle: Customer\ntype: concept\naliases: [client]\nauthoritative: true\nrefs:\n  - a.go\n  - LoadCustomer\n---\n# Customer\n")
	r.git(t, "add", ".")
	r.git(t, "commit", "-m", "initial")
	_, stderr, code := r.run("graph", "index")
	if code != 0 {
		t.Fatalf("graph index failed (%d): %s", code, stderr)
	}
	return r
}

func (r *graphCLIRepo) git(t *testing.T, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = r.dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *graphCLIRepo) write(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(r.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *graphCLIRepo) run(args ...string) (stdout, stderr string, code int) {
	c := exec.Command(r.bin, args...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "TB_GRAPH=on")
	var outBuf, errBuf bytes.Buffer
	c.Stdout, c.Stderr = &outBuf, &errBuf
	if err := c.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return outBuf.String(), errBuf.String(), code
}

func (r *graphCLIRepo) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, stderr, code := r.run(args...)
	if code != 0 {
		t.Fatalf("tb %v failed (%d): stdout=%q stderr=%q", args, code, out, stderr)
	}
	return out
}

func assertContainsAll(t *testing.T, label, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Fatalf("%s missing %q in:\n%s", label, w, got)
		}
	}
}

func TestGraphImpactDiffDefault(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	r := newGraphCLIRepo(t)

	// 1. Clean tree without --file: clean actionable message in text and JSON.
	assertContainsAll(t, "clean impact text", r.mustRun(t, "graph", "impact"), "no changed files in git diff")
	var cleanPayload struct {
		Files   []string `json:"files"`
		Message string   `json:"message"`
	}
	jout := r.mustRun(t, "--json", "graph", "impact")
	if err := json.Unmarshal([]byte(jout), &cleanPayload); err != nil || len(cleanPayload.Files) != 0 || cleanPayload.Message == "" {
		t.Fatalf("clean impact json payload = %+v (err=%v, raw=%s)", cleanPayload, err, jout)
	}

	// 2. Explicit --file preserves exact existing behavior on a clean tree.
	assertContainsAll(t, "explicit --file impact", r.mustRun(t, "graph", "impact", "--file", "a.go"), "HandleOrder")

	// 3. Unstaged change to a.go -> default diff impact finds HandleOrder.
	r.write(t, "a.go", "package imp\n\n// edited\nfunc LoadCustomer() {}\n")
	assertContainsAll(t, "unstaged diff impact", r.mustRun(t, "--json", "graph", "impact", "--depth", "1"), `"HandleOrder"`, `"a.go"`)

	// 4. Staged change to b.go -> default diff impact finds ServeHTTP.
	r.git(t, "checkout", "--", "a.go")
	r.write(t, "b.go", "package imp\n\n// staged edit\nfunc HandleOrder() { LoadCustomer() }\n")
	r.git(t, "add", "b.go")
	assertContainsAll(t, "staged diff impact", r.mustRun(t, "graph", "impact", "--depth", "1"), "ServeHTTP")

	// 5. Non-git directory without --file returns an actionable error.
	nonGit := &graphCLIRepo{dir: t.TempDir(), bin: r.bin}
	nonGit.write(t, "a.go", "package x\n\nfunc F() {}\n")
	_, stderr, code := nonGit.run("graph", "impact")
	if code == 0 || !strings.Contains(stderr, "--file") {
		t.Fatalf("non-git impact: code=%d stderr=%q", code, stderr)
	}
}

func TestGraphStatsEdgeLintAndConceptSearchCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	r := newGraphCLIRepo(t)

	var stats map[string]any
	jout := r.mustRun(t, "--json", "graph", "stats")
	if err := json.Unmarshal([]byte(jout), &stats); err != nil {
		t.Fatalf("stats json unmarshal: %v\n%s", err, jout)
	}
	if stats["edge_lint_issues"] != float64(0) || stats["nodes_concept"] != float64(1) {
		t.Fatalf("unexpected stats payload: %+v", stats)
	}
	if _, hasDetails := stats["edge_lint_details"]; hasDetails {
		t.Fatalf("expected no edge_lint_details when 0 issues: %+v", stats)
	}

	assertContainsAll(t, "search text", r.mustRun(t, "graph", "search", "client"), "concept:customer", "[alias: client]")
	assertAliasSearchJSON(t, r.mustRun(t, "--json", "graph", "search", "client"))
}

func assertAliasSearchJSON(t *testing.T, jout string) {
	t.Helper()
	var payload struct {
		Nodes []struct {
			Title          string `json:"title"`
			MatchedAlias   string `json:"matched_alias"`
			MatchedConcept string `json:"matched_concept"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(jout), &payload); err != nil {
		t.Fatalf("search json unmarshal: %v\n%s", err, jout)
	}
	for _, n := range payload.Nodes {
		if n.Title == "LoadCustomer" && n.MatchedAlias == "client" && n.MatchedConcept == "concept:customer" {
			return
		}
	}
	t.Fatalf("search json missing alias-matched LoadCustomer: %s", jout)
}
