package verify

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// visualTestFixture builds a git repository with optional committed files and a
// fake chromium binary that copies a prepared PNG to --screenshot=<path> and
// optionally records its args and environment.
type visualTestFixture struct {
	dir     string
	browser string
	envLog  string
	argLog  string
}

func newVisualFixture(t *testing.T, captureSrc string) *visualTestFixture {
	t.Helper()
	dir := goldenRepo(t)
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	envLog := filepath.Join(binDir, "env.log")
	argLog := filepath.Join(binDir, "args.log")
	browser := filepath.Join(binDir, "chromium")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + shellQuote(argLog) + "\n" +
		"env > " + shellQuote(envLog) + "\n" +
		"out=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in --screenshot=*) out=\"${a#--screenshot=}\" ;; esac\n" +
		"done\n" +
		"if [ -n \"$out\" ] && [ -n " + shellQuote(captureSrc) + " ]; then\n" +
		"  cp " + shellQuote(captureSrc) + " \"$out\"\n" +
		"fi\n"
	if err := os.WriteFile(browser, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &visualTestFixture{dir: dir, browser: browser, envLog: envLog, argLog: argLog}
}

func (f *visualTestFixture) commitFile(t *testing.T, rel, content, msg string) string {
	t.Helper()
	writeFile(t, filepath.Join(f.dir, filepath.FromSlash(rel)), content)
	runGit(t, f.dir, "add", "-A")
	runGit(t, f.dir, "commit", "-q", "-m", msg)
	return gitRev(t, f.dir)
}

// writePatternPNG creates a PNG of size w×h with bg fill and optional colored rectangles.
type colorRect struct {
	rect image.Rectangle
	col  color.RGBA
}

func writePatternPNG(t *testing.T, path string, w, h int, bg color.RGBA, rects ...colorRect) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillColorRect(img, colorRect{rect: image.Rect(0, 0, w, h), col: bg})
	for _, r := range rects {
		fillColorRect(img, r)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func fillColorRect(img *image.RGBA, r colorRect) {
	b := img.Bounds()
	clipped := r.rect.Intersect(b)
	for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
		for x := clipped.Min.X; x < clipped.Max.X; x++ {
			img.SetRGBA(x, y, r.col)
		}
	}
}

func findFixedSystemBin(name string) string {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func setNoBrowserEnv(t *testing.T) {
	t.Helper()
	binDir := t.TempDir()
	for _, tool := range []string{"git", "sh", "true"} {
		if p := findFixedSystemBin(tool); p != "" {
			_ = os.Symlink(p, filepath.Join(binDir, tool))
		}
	}
	t.Setenv("TB_BROWSER", "missing-browser-xyz")
	t.Setenv("PATH", binDir)
}

func assertHasFinding(t *testing.T, findings []VisualFinding, wantType string) {
	t.Helper()
	for _, f := range findings {
		if f.Type == wantType {
			return
		}
	}
	t.Fatalf("expected finding %q, got %+v", wantType, findings)
}

func TestParseVisualDeterminismValidSchemas(t *testing.T) {
	grouped := `
server:
  frozen_clock: "2026-01-15T10:00:00Z"
  timezone: "UTC"
  locale: "en-US"
visual:
  viewport: [1440, 900]
  dpr: 2
  seed: 42
  disable_animations: true
  hide_scrollbars: false
  wait_for_idle: "500ms"
  max_mask_coverage: 0.15
  env:
    APP_DETERMINISTIC: "1"
`
	det, err := ParseVisualDeterminism([]byte(grouped))
	if err != nil {
		t.Fatal(err)
	}
	assertGroupedDeterminism(t, det)

	flat := "version: 1\nviewport: [1280, 720]\ndpr: 1.5\ntimezone: America/Sao_Paulo\nlocale: pt_BR.UTF-8\n"
	det2, err := ParseVisualDeterminism([]byte(flat))
	if err != nil {
		t.Fatal(err)
	}
	if det2.DPR != 1.5 || det2.Timezone != "America/Sao_Paulo" || !det2.HideScrollbars || det2.MaxMaskCoverage != DefaultMaxMaskCoverage {
		t.Fatalf("unexpected flat determinism: %+v", det2)
	}
}

func assertGroupedDeterminism(t *testing.T, det *VisualDeterminism) {
	t.Helper()
	if det.Viewport != [2]int{1440, 900} || det.DPR != 2 || det.Timezone != "UTC" || det.Locale != "en-US" {
		t.Fatalf("unexpected geometry/locale: %+v", det)
	}
	if det.FrozenClock != "2026-01-15T10:00:00Z" || !det.DisableAnimations || det.HideScrollbars {
		t.Fatalf("unexpected clock/animation flags: %+v", det)
	}
	if det.Seed == nil || *det.Seed != 42 || det.WaitForIdleDuration.Milliseconds() != 500 ||
		det.MaxMaskCoverage != 0.15 || det.Env["APP_DETERMINISTIC"] != "1" {
		t.Fatalf("unexpected seed/wait/env: %+v", det)
	}
}

func TestParseVisualDeterminismRejectsInvalidAndUnsafe(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"unknown_key", "version: 1\nunknown_knob: true\n"},
		{"bad_version", "version: 2\ndpr: 1\n"},
		{"bad_viewport", "viewport: [0, 720]\n"},
		{"bad_viewport_len", "viewport: [1280]\n"},
		{"bad_dpr_high", "dpr: 8\n"},
		{"bad_dpr_zero", "dpr: 0\n"},
		{"bad_clock", "frozen_clock: not-a-time\n"},
		{"bad_tz", "timezone: 'UTC; rm -rf /'\n"},
		{"bad_locale", "locale: 'en US'\n"},
		{"bad_wait", "wait_for_idle: 5m\n"},
		{"bad_mask_cap", "max_mask_coverage: 0.9\n"},
		{"secret_env_token", "env:\n  GITHUB_TOKEN: abc\n"},
		{"secret_env_key", "env:\n  API_KEY: abc\n"},
		{"blocked_env_path", "env:\n  PATH: /tmp/evil\n"},
		{"blocked_env_ld", "env:\n  LD_PRELOAD: /tmp/evil.so\n"},
		{"blocked_env_tb", "env:\n  TB_BROWSER: /tmp/evil\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseVisualDeterminism([]byte(tc.yaml)); err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
		})
	}
}

func TestBuildVisualEnvAndBrowserArgs(t *testing.T) {
	det, err := ParseVisualDeterminism([]byte(`
version: 1
viewport: [1024, 768]
dpr: 2
timezone: UTC
locale: en-US
frozen_clock: "2026-01-15T10:00:00Z"
disable_animations: true
hide_scrollbars: false
seed: 7
wait_for_idle: 250ms
env:
  APP_FREEZE: "true"
`))
	if err != nil {
		t.Fatal(err)
	}
	host := []string{"PATH=/usr/bin", "TZ=America/New_York", "GITHUB_TOKEN=secret123", "ALLOWED_VAR=ok"}
	env := BuildVisualEnv(host, []string{"ALLOWED_VAR"}, nil, det)
	joined := strings.Join(env, "\n")
	for _, want := range []string{"TZ=UTC", "LANG=en-US", "LC_ALL=en-US", "TB_VISUAL_FROZEN_CLOCK=2026-01-15T10:00:00Z", "TB_VISUAL_DPR=2", "TB_VISUAL_SEED=7", "TB_VISUAL_DISABLE_ANIMATIONS=1", "APP_FREEZE=true", "ALLOWED_VAR=ok"} {
		if !slices.Contains(env, want) {
			t.Fatalf("missing %q in env:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "secret123") || strings.Contains(joined, "America/New_York") {
		t.Fatalf("leaked secret or host TZ:\n%s", joined)
	}

	args := BuildBrowserArgs(det, "http://127.0.0.1:3000/login", "/tmp/out.png", 0, 0)
	for _, want := range []string{"--window-size=1024,768", "--force-device-scale-factor=2", "--lang=en-US", "--force-prefers-reduced-motion", "--virtual-time-budget=250", "--screenshot=/tmp/out.png"} {
		if !slices.Contains(args, want) {
			t.Fatalf("missing arg %q in %v", want, args)
		}
	}
	if slices.Contains(args, "--hide-scrollbars") {
		t.Fatalf("hide_scrollbars=false should omit --hide-scrollbars: %v", args)
	}
}

func TestLoadVisualDeterminismBaseAnchoringAndAntiCheat(t *testing.T) {
	fx := newVisualFixture(t, "")
	baseContent := "version: 1\ndpr: 2\ntimezone: UTC\nlocale: en-US\n"
	baseSHA := fx.commitFile(t, DefaultDeterminismPath, baseContent, "add determinism")

	// Clean working tree matches base ref: zero findings, source=base.
	det, findings, err := LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, "", false)
	if err != nil || len(findings) != 0 || det.Source != "base" || det.DPR != 2 {
		t.Fatalf("clean base: det=%+v findings=%+v err=%v", det, findings, err)
	}

	// Uncommitted working tree tamper fails closed and still keeps base DPR=2.
	writeFile(t, filepath.Join(fx.dir, DefaultDeterminismPath), "version: 1\ndpr: 1\ntimezone: UTC\n")
	det, findings, err = LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, "", true)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismTampered)
	if det.DPR != 2 {
		t.Fatalf("tampered working tree must not override base DPR, got %v", det.DPR)
	}

	// Even with missing browser, RunVisual fails closed on tampered determinism.yaml.
	setNoBrowserEnv(t)
	rep, err := RunVisual(context.Background(), fx.dir, VisualConfig{BaseRef: baseSHA, SkipOK: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != VerdictFail || rep.Skipped {
		t.Fatalf("tampered determinism must FAIL closed even without browser: %+v", rep)
	}
	assertHasFinding(t, rep.Findings, VisualFindingDeterminismTampered)

	// Deleting determinism.yaml in working tree also fails closed.
	if err := os.Remove(filepath.Join(fx.dir, DefaultDeterminismPath)); err != nil {
		t.Fatal(err)
	}
	_, findings, err = LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, "", true)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismTampered)

	// Adding alternate path .toolbelt/visual/determinism.yaml outside base fails closed.
	runGit(t, fx.dir, "checkout", "--", DefaultDeterminismPath)
	writeFile(t, filepath.Join(fx.dir, AltDeterminismPath), "version: 1\ndpr: 1\n")
	_, findings, err = LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, "", true)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismTampered)

	// Committed modification at head relative to base also fails closed.
	_ = os.Remove(filepath.Join(fx.dir, AltDeterminismPath))
	headSHA := fx.commitFile(t, DefaultDeterminismPath, "version: 1\ndpr: 1\n", "tamper head")
	_, findings, err = LoadVisualDeterminism(fx.dir, baseSHA, headSHA, "", false)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismTampered)
}

func TestLoadVisualDeterminismSymlinkRejected(t *testing.T) {
	fx := newVisualFixture(t, "")
	writeFile(t, filepath.Join(fx.dir, "real-det.yaml"), "version: 1\ndpr: 1\n")
	if err := os.MkdirAll(filepath.Join(fx.dir, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../real-det.yaml", filepath.Join(fx.dir, DefaultDeterminismPath)); err != nil {
		t.Fatal(err)
	}
	runGit(t, fx.dir, "add", "-A")
	runGit(t, fx.dir, "commit", "-q", "-m", "symlink det")
	baseSHA := gitRev(t, fx.dir)

	_, findings, err := LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, "", false)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismSymlink)
}

func TestLoadVisualDeterminismAntiCheatHardening(t *testing.T) {
	fx := newVisualFixture(t, "")
	baseSHA := fx.commitFile(t, DefaultDeterminismPath, "version: 1\ndpr: 2\ntimezone: UTC\n", "base det")

	// 1. Subdirectory execution must NOT trigger false positive determinism_tampered.
	sub := filepath.Join(fx.dir, "apps", "web")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	det, findings, err := LoadVisualDeterminism(sub, baseSHA, baseSHA, "", false)
	if err != nil || len(findings) != 0 || det.DPR != 2 || det.Source != "base" {
		t.Fatalf("subdir load: det=%+v findings=%+v err=%v", det, findings, err)
	}

	// 2. Explicit path outside repo must fail closed when anchored.
	outside := filepath.Join(t.TempDir(), "relaxed.yaml")
	writeFile(t, outside, "version: 1\ndpr: 1\n")
	if _, _, err := LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, outside, false); err == nil {
		t.Fatal("outside-repo determinism path must fail closed")
	}

	// 3. Explicit nonexistent path inside repo must fail with os.ErrNotExist.
	if _, _, err := LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, ".toolbelt/nope.yaml", false); err == nil || !strings.Contains(err.Error(), "nope.yaml") {
		t.Fatalf("missing explicit determinism must return error, got %v", err)
	}

	// 4. Even with a nonexistent explicit path, tampered canonical determinism.yaml is still caught.
	writeFile(t, filepath.Join(fx.dir, DefaultDeterminismPath), "version: 1\ndpr: 1\n")
	_, findings, err = LoadVisualDeterminism(fx.dir, baseSHA, baseSHA, ".toolbelt/nope.yaml", true)
	if err != nil {
		t.Fatal(err)
	}
	assertHasFinding(t, findings, VisualFindingDeterminismTampered)
	runGit(t, fx.dir, "checkout", "--", DefaultDeterminismPath)

	// 5. Git error when reading headSHA must fail closed (never silently ignored).
	if _, _, err := LoadVisualDeterminism(fx.dir, baseSHA, "0123456789abcdef0123456789abcdef01234567", "", false); err == nil {
		t.Fatal("invalid headSHA must propagate git error")
	}
}
