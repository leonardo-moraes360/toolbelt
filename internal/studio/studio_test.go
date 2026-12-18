package studio

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestValidateLoopbackAddr(t *testing.T) {
	valid := []string{"127.0.0.1:0", "127.0.0.1:4311", "[::1]:0", "localhost:4311"}
	for _, addr := range valid {
		if err := ValidateLoopbackAddr(addr); err != nil {
			t.Errorf("ValidateLoopbackAddr(%q) unexpected error: %v", addr, err)
		}
	}

	invalid := []string{"0.0.0.0:4311", ":4311", "192.168.1.10:4311", "example.com:80", "badaddr"}
	for _, addr := range invalid {
		if err := ValidateLoopbackAddr(addr); err == nil {
			t.Errorf("ValidateLoopbackAddr(%q) = nil, want error", addr)
		}
	}
}

func TestSecurityMiddlewareHostAndOrigin(t *testing.T) {
	dir := t.TempDir()
	srv := mustNewTestServer(t, dir, "4311")

	for _, badHost := range []string{"evil.example.com:4311", "127.0.0.1", "localhost", "127.0.0.1:9999"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4311/api/health", http.NoBody)
		req.Host = badHost
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Host %q status = %d, want 403", badHost, rec.Code)
		}
	}

	for _, badOrigin := range []string{"https://evil.example.com", "http://127.0.0.1", "https://127.0.0.1:4311", "http://localhost:80"} {
		req := authedReq(http.MethodPost, "http://127.0.0.1:4311/api/pipeline/items", srv.Token(), `{}`)
		req.Header.Set("Origin", badOrigin)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Origin %q status = %d, want 403", badOrigin, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4311/api/meta", http.NoBody)
	req.Host = "127.0.0.1:4311"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/meta status = %d, want 401", rec.Code)
	}
}

func TestSecurityBootstrapNonceAndCookieCSRF(t *testing.T) {
	dir := t.TempDir()
	srv := mustNewTestServer(t, dir, "4311")

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4311/?token="+srv.BootstrapToken(), http.NoBody)
	req.Host = "127.0.0.1:4311"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("bootstrap status = %d, want 302", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected bootstrap cookies: %+v", cookies)
	}
	if cookies[0].Value == srv.BootstrapToken() || cookies[0].Value != srv.Token() {
		t.Fatalf("session cookie should equal distinct session token")
	}

	// Reusing single-use bootstrap token fails
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4311/?token="+srv.BootstrapToken(), http.NoBody)
	req.Host = "127.0.0.1:4311"
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("reused bootstrap token status = %d, want 401", rec.Code)
	}

	// Cookie-authed mutating request without Origin/Sec-Fetch-Site rejected
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4311/api/pipeline/items", strings.NewReader(`{"title":"x"}`))
	req.Host = "127.0.0.1:4311"
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cookie POST without Origin status = %d, want 403", rec.Code)
	}

	// Cookie-authed mutating request with exact loopback Origin succeeds
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4311/api/pipeline/items", strings.NewReader(`{"title":"Cookie OK"}`))
	req.Host = "127.0.0.1:4311"
	req.Header.Set("Origin", "http://127.0.0.1:4311")
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("cookie POST with valid Origin status = %d: %s", rec.Code, rec.Body.String())
	}
}

func mustNewTestServer(t *testing.T, dir, port string) *Server {
	t.Helper()
	srv, err := NewServer(&Config{
		WorkDir:        dir,
		TBBin:          writeFakeTB(t, dir),
		Token:          "session-secret-token-1234567890",
		BootstrapToken: "once-bootstrap-nonce-0987654321",
		Port:           port,
		Assets:         fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestVaultAtomicWriteAndBacklinks(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"../escape.md", "/etc/passwd", ".env", "cmd/tb/main.go", ".toolbelt/config.yaml"} {
		if _, _, err := SafeVaultWritePath(dir, p); err == nil {
			t.Errorf("SafeVaultWritePath(%q) = nil, want error", p)
		}
	}

	writeVaultFixture(t, dir, ".toolbelt/vault/hypotheses/annual-toggle.md", "---\ntitle: Annual Toggle\ntype: hypothesis\nstage: discovery\n---\n\nSee [[checkout-friction]].\n")
	writeVaultFixture(t, dir, ".toolbelt/vault/feedback/checkout-friction.md", "---\ntitle: Checkout Friction\ntype: feedback\n---\n\nUsers hesitate.\n")

	detail, err := ReadVaultNote(dir, ".toolbelt/vault/feedback/checkout-friction.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Backlinks) != 1 || detail.Backlinks[0] != ".toolbelt/vault/hypotheses/annual-toggle.md" {
		t.Fatalf("backlinks = %v, want [.toolbelt/vault/hypotheses/annual-toggle.md]", detail.Backlinks)
	}
}

func writeVaultFixture(t *testing.T, dir, rel, content string) {
	t.Helper()
	abs, _, err := SafeVaultWritePath(dir, rel)
	if err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFile(abs, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func TestPipelineSchemasCreateAndMoveStage(t *testing.T) {
	dir := t.TempDir()
	srv := mustNewTestServer(t, dir, "4312")

	createBody := `{"title":"Annual \"Pricing\" Spike","stage":"framing","owner":"Builder","kpi":"+12% annual"}`
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(http.MethodPost, "http://127.0.0.1:4312/api/pipeline/items", srv.Token(), createBody))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/pipeline/items = %d: %s", rec.Code, rec.Body.String())
	}
	var created PipelineItem
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	moveBody, _ := json.Marshal(MovePipelineItemRequest{Path: created.Path, Stage: "backlog"})
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(http.MethodPatch, "http://127.0.0.1:4312/api/pipeline/items", srv.Token(), string(moveBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/pipeline/items = %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(http.MethodGet, "http://127.0.0.1:4312/api/pipeline", srv.Token(), ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/pipeline = %d: %s", rec.Code, rec.Body.String())
	}
	var pipe PipelineResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pipe); err != nil {
		t.Fatal(err)
	}
	assertPipelineHas(t, pipe.Items, created.Path, "backlog", "TKT-9", "wt/demo")
}

func assertPipelineHas(t *testing.T, items []PipelineItem, movedPath, movedStage, blockedCode, wsBranch string) {
	t.Helper()
	var foundMoved, foundBlocked, foundWS bool
	for i := range items {
		it := &items[i]
		foundMoved = foundMoved || (it.Path == movedPath && it.Stage == movedStage)
		foundBlocked = foundBlocked || (it.Code == blockedCode && it.Title == "Blocked Auth")
		foundWS = foundWS || (it.Source == "workspace" && it.Title == wsBranch)
	}
	if !foundMoved || !foundBlocked || !foundWS {
		t.Fatalf("pipeline missing items (moved=%v blocked=%v ws=%v): %+v", foundMoved, foundBlocked, foundWS, items)
	}
}

func TestReadinessVisualMergeAndArgRedaction(t *testing.T) {
	dir := t.TempDir()
	srv, err := NewServer(&Config{
		WorkDir: dir,
		TBBin:   writeFakeTB(t, dir),
		Token:   "tok-merge-test",
		Port:    "4313",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Merge refuses unconfirmed, empty, and Cobra subcommand "receipts"
	for _, body := range []string{
		`{"tickets":["TKT-1"],"confirm":false}`,
		`{"tickets":[],"confirm":true}`,
		`{"tickets":["receipts"],"confirm":true}`,
	} {
		req := authedReq(http.MethodPost, "http://127.0.0.1:4313/api/merge/execute", srv.Token(), body)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("merge %s = %d, want 400", body, rec.Code)
		}
	}

	// Readiness parses real tb stack ok/warn/steps schema and redacts secrets
	req := authedReq(http.MethodPost, "http://127.0.0.1:4313/api/readiness/run", srv.Token(), `{"worktree":true}`)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/readiness/run = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_1234567890abcdefghij12345") {
		t.Fatalf("secret leaked in readiness response: %s", rec.Body.String())
	}
	var snap ReadinessSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Verdict != "WARN" || snap.BaseRef != "main" {
		t.Fatalf("readiness verdict/base = %q/%q, want WARN/main", snap.Verdict, snap.BaseRef)
	}

	// Visual capture invokes `tb verify run --ruler visual`
	req = authedReq(http.MethodPost, "http://127.0.0.1:4313/api/visual/capture", srv.Token(), `{}`)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"verdict":"PASS"`) {
		t.Fatalf("POST /api/visual/capture = %d: %s", rec.Code, rec.Body.String())
	}

	// Graph explain redacts secret args in audit history
	req = authedReq(http.MethodPost, "http://127.0.0.1:4313/api/graph/explain", srv.Token(), `{"symbol":"ghp_1234567890abcdefghij12345"}`)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "ghp_1234567890abcdefghij12345") {
		t.Fatalf("secret leaked in command audit entry: %s", rec.Body.String())
	}
}

func TestSafeVisualImagePathAndDirectoryReject(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, ".toolbelt", "visual", "home.png")
	if err := os.MkdirAll(filepath.Dir(img), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeDir := filepath.Join(dir, ".toolbelt", "visual", "dir.png")
	if err := os.MkdirAll(fakeDir, 0o750); err != nil {
		t.Fatal(err)
	}

	if _, err := SafeVisualImagePath(dir, ".toolbelt/visual/home.png"); err != nil {
		t.Fatalf("valid image path rejected: %v", err)
	}
	for _, bad := range []string{"../escape.png", ".toolbelt/config.yaml", "/etc/passwd.png"} {
		if _, err := SafeVisualImagePath(dir, bad); err == nil {
			t.Errorf("SafeVisualImagePath(%q) = nil, want error", bad)
		}
	}

	srv, err := NewServer(&Config{WorkDir: dir, TBBin: writeFakeTB(t, dir), Token: "tok-img", Port: "4314"})
	if err != nil {
		t.Fatal(err)
	}
	req := authedReq(http.MethodGet, "http://127.0.0.1:4314/api/visual/image?path=.toolbelt/visual/dir.png", srv.Token(), "")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("directory .png status = %d, want 400", rec.Code)
	}
}

func authedReq(method, rawURL, token, body string) *http.Request {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, rawURL, bytes.NewBufferString(body))
	} else {
		r = httptest.NewRequest(method, rawURL, http.NoBody)
	}
	r.Host = r.URL.Host
	r.Header.Set(tokenHeaderName, token)
	return r
}

func writeFakeTB(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, "fake-tb.bat")
		script := "@echo off\r\nif \"%1\"==\"version\" echo tb v1.1.0\r\nif \"%1\"==\"stack\" echo {\"ok\":true,\"warn\":true,\"base\":\"main\",\"steps\":[{\"op\":\"verify\",\"ok\":true,\"exit_code\":0}],\"note\":\"ghp_1234567890abcdefghij12345\"}\r\nif \"%1\"==\"verify\" if \"%2\"==\"run\" echo {\"verdict\":\"PASS\",\"screens\":[]}\r\nif \"%1\"==\"board\" echo {\"v\":\"board/1.0\",\"running\":[],\"ready\":[],\"blocked\":[{\"ticket\":{\"id\":\"TKT-9\",\"title\":\"Blocked Auth\"},\"reasons\":[\"waiting\"]}],\"done\":[],\"failed\":[]}\r\nif \"%1\"==\"workspace\" echo {\"v\":\"workspace/1.0\",\"workspaces\":[{\"id\":\"ws-1\",\"branch\":\"wt/demo\",\"path\":\".toolbelt/wt/demo\",\"base_ref\":\"main\"}]}\r\nif \"%1\"==\"mem\" echo {\"v\":\"mem/1.0\",\"count\":6}\r\n"
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := filepath.Join(dir, "fake-tb.sh")
	script := `#!/bin/sh
case "$1" in
  version) echo "tb v1.1.0" ;;
  stack) echo '{"ok":true,"warn":true,"base":"main","steps":[{"op":"verify","ok":true,"exit_code":0}],"note":"ghp_1234567890abcdefghij12345"}' ;;
  verify)
    if [ "$2" = "run" ]; then echo '{"verdict":"PASS","screens":[]}'; else exit 2; fi
    ;;
  board) echo '{"v":"board/1.0","running":[],"ready":[],"blocked":[{"ticket":{"id":"TKT-9","title":"Blocked Auth"},"reasons":["waiting"]}],"done":[],"failed":[]}' ;;
  workspace) echo '{"v":"workspace/1.0","workspaces":[{"id":"ws-1","branch":"wt/demo","path":".toolbelt/wt/demo","base_ref":"main"}]}' ;;
  mem) echo '{"v":"mem/1.0","count":6,"invariants":[]}' ;;
  router) echo '{"v":"router-status/1.0","status":"none"}' ;;
  watchdog) echo '{"alerts":[]}' ;;
  bus) echo '{"trees":[]}' ;;
  merge) echo '{"ok":true}' ;;
  *) echo '{}' ;;
esac
`
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}
