package verify

import (
	"context"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

func TestComparePNGWithMasksAndOverlap(t *testing.T) {
	dir := t.TempDir()
	ref := filepath.Join(dir, "ref.png")
	capPath := filepath.Join(dir, "cap.png")
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	red := color.RGBA{R: 220, G: 20, B: 20, A: 255}

	// 100x100 image; dynamic 20x20 corner differs completely (4% of viewport).
	writePatternPNG(t, ref, 100, 100, white)
	writePatternPNG(t, capPath, 100, 100, white, colorRect{rect: image.Rect(0, 0, 20, 20), col: red})

	// Unmasked: 400 / 10000 diff => 0.96 similarity.
	unmasked, _, err := ComparePNGWithMasks(ref, capPath, nil, DefaultMaxMaskCoverage)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(unmasked.Similarity-0.96) > 0.001 || unmasked.MaskedPixels != 0 {
		t.Fatalf("unmasked=%+v", unmasked)
	}

	// Masked with two overlapping rectangles covering [0..20, 0..20]: union is 400 px (not 600).
	masks := []MaskSpec{
		{Region: []int{0, 0, 15, 20}, Reason: "clock left", Type: MaskTypeDynamicData},
		{Region: []int{10, 0, 10, 20}, Reason: "clock right", Type: MaskTypeDynamicData},
	}
	masked, findings, err := ComparePNGWithMasks(ref, capPath, masks, DefaultMaxMaskCoverage)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 || masked.Similarity != 1.0 || masked.MaskedPixels != 400 || masked.MaskCoverage != 0.04 {
		t.Fatalf("masked=%+v findings=%+v", masked, findings)
	}
}

func TestValidateMasksRejectsInvalidAndExcessiveCoverage(t *testing.T) {
	badMasks := []MaskSpec{
		{Region: []int{0, 0, 10, 10}, Reason: "", Type: MaskTypeDynamicData},
		{Region: []int{0, 0, 10, 10}, Reason: "hide bug", Type: "layout_bug"},
		{Region: []int{0, 0, 10, 10}, Reason: "font diff", Type: MaskTypeApprovedDeviation},
		{Region: []int{95, 95, 10, 10}, Reason: "oob", Type: MaskTypeUserContent},
		{Region: []int{0, 0, 50, 50}, Reason: "too big", Type: MaskTypeDynamicData},
	}
	_, _, coverage, findings := ValidateMasks("login", badMasks, 100, 100, DefaultMaxMaskCoverage)
	if coverage <= 0.10 {
		t.Fatalf("expected coverage > 10%%, got %.2f", coverage)
	}
	assertHasFinding(t, findings, VisualFindingMaskInvalid)
	assertHasFinding(t, findings, VisualFindingMaskCoverageExceeded)
}

func TestManifestMaskThresholdAndWCAGBaseAntiCheat(t *testing.T) {
	fx := newVisualFixture(t, "")
	baseManifest := `version: 1
base_url: http://127.0.0.1:3000
thresholds:
  min_similarity: 0.95
screens:
  - name: login
    route: /login
    modes: [light]
    viewport: [100, 100]
    masks:
      - region: [0, 0, 10, 10]
        reason: "clock"
        type: dynamic_data
    wcag:
      level: AAA
      regions:
        - name: title
          region: [10, 10, 40, 20]
          type: text_normal
`
	baseSHA := fx.commitFile(t, ".toolbelt/screens.yaml", baseManifest, "base manifest")

	// Tamper working tree: widen mask, lower threshold, weaken WCAG AAA -> AA.
	tampered := strings.ReplaceAll(baseManifest, "[0, 0, 10, 10]", "[0, 0, 20, 20]")
	tampered = strings.ReplaceAll(tampered, "min_similarity: 0.95", "min_similarity: 0.50")
	tampered = strings.ReplaceAll(tampered, "level: AAA", "level: AA")
	writeFile(t, filepath.Join(fx.dir, ".toolbelt", "screens.yaml"), tampered)

	setNoBrowserEnv(t)
	rep, err := RunVisual(context.Background(), fx.dir, VisualConfig{BaseRef: baseSHA, SkipOK: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != VerdictFail || rep.Skipped {
		t.Fatalf("tampered manifest must FAIL closed: %+v", rep)
	}
	assertHasFinding(t, rep.Findings, VisualFindingMaskTampered)
	assertHasFinding(t, rep.Findings, VisualFindingThresholdTampered)
	assertHasFinding(t, rep.Findings, VisualFindingWCAGConfigTampered)

	// Working tree adds masks when no manifest existed at base -> mask_tampered.
	fx2 := newVisualFixture(t, "")
	emptyBase := gitRev(t, fx2.dir)
	writeFile(t, filepath.Join(fx2.dir, ".toolbelt", "screens.yaml"), baseManifest)
	rep2, err := RunVisual(context.Background(), fx2.dir, VisualConfig{BaseRef: emptyBase, SkipOK: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Verdict != VerdictFail {
		t.Fatalf("unanchored masks must fail closed: %+v", rep2)
	}
	assertHasFinding(t, rep2.Findings, VisualFindingMaskTampered)
}

func TestManifestAnchoringScreensTargetsOutsideAndDetachedWorktree(t *testing.T) {
	fx := newVisualFixture(t, "")
	baseManifest := "version: 1\nbase_url: http://127.0.0.1:3000\nscreens:\n  - name: login\n    route: /login\n    modes: [light, dark]\n    references:\n      light: references/login-light.png\n      dark: references/login-dark.png\n"
	baseSHA := fx.commitFile(t, ".toolbelt/screens.yaml", baseManifest, "base screens")

	// 1. Removing screens (screens: []) triggers manifest_tampered and fails closed.
	writeFile(t, filepath.Join(fx.dir, ".toolbelt", "screens.yaml"), "version: 1\nbase_url: http://127.0.0.1:3000\nscreens: []\n")
	setNoBrowserEnv(t)
	rep, err := RunVisual(context.Background(), fx.dir, VisualConfig{BaseRef: baseSHA, SkipOK: true})
	if err != nil || rep.Verdict != VerdictFail {
		t.Fatalf("removed screen must fail closed: rep=%+v err=%v", rep, err)
	}
	assertHasFinding(t, rep.Findings, VisualFindingManifestTampered)

	// 2. Altering base_url, route, modes, or references triggers manifest_tampered.
	altered := "version: 1\nbase_url: http://127.0.0.1:9999\nscreens:\n  - name: login\n    route: /other\n    modes: [light]\n    references:\n      light: references/fake.png\n"
	writeFile(t, filepath.Join(fx.dir, ".toolbelt", "screens.yaml"), altered)
	rep2, err := RunVisual(context.Background(), fx.dir, VisualConfig{BaseRef: baseSHA, SkipOK: true})
	if err != nil || rep2.Verdict != VerdictFail {
		t.Fatalf("altered manifest targets must fail closed: rep=%+v err=%v", rep2, err)
	}
	assertHasFinding(t, rep2.Findings, VisualFindingManifestTampered)

	// 3. Manifest path outside repo must fail closed when anchored.
	outside := filepath.Join(t.TempDir(), "outside-screens.yaml")
	writeFile(t, outside, "version: 1\nscreens: []\n")
	if _, err := RunVisual(context.Background(), fx.dir, VisualConfig{BaseRef: baseSHA, Manifest: outside, SkipOK: true}); err == nil {
		t.Fatal("outside-repo manifest path must fail closed")
	}

	// 4. Detached head worktree (--ruler tests,visual with base != head) remaps
	//    an absolute in-repo manifest path and still catches committed tamper on head.
	headSHA := fx.commitFile(t, ".toolbelt/screens.yaml", "version: 1\nbase_url: http://127.0.0.1:3000\nscreens: []\n", "drop screens on head")
	runGit(t, fx.dir, "checkout", "-q", baseSHA)
	cfg := rulerCfg(fx.dir)
	cfg.BaseRef = baseSHA
	cfg.HeadRef = headSHA
	cfg.Visual = &VisualConfig{Manifest: filepath.Join(fx.dir, ".toolbelt", "screens.yaml"), SkipOK: true}
	multi, err := RunRulers(context.Background(), &cfg, []string{RulerTests, RulerVisual})
	if err != nil {
		t.Fatal(err)
	}
	if multi.Verdict != VerdictFail {
		t.Fatalf("detached head tamper must fail composed verdict: %+v", multi)
	}
	assertHasFinding(t, multi.Rulers[RulerVisual].(*VisualReport).Findings, VisualFindingManifestTampered)
}

func TestAuditImageContrastNilImageError(t *testing.T) {
	cfg := &WCAGScreenConfig{
		Level:   WCAGLevelAA,
		Regions: []WCAGRegion{{Name: "btn", Region: []int{0, 0, 10, 10}, Type: WCAGTypeTextNormal}},
	}
	if _, _, err := AuditImageContrast(nil, "home", "light", cfg); err == nil || !strings.Contains(err.Error(), "nil image") {
		t.Fatalf("expected nil image error, got %v", err)
	}
}

func TestWCAG22ContrastMathAndThresholds(t *testing.T) {
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	if got := ContrastRatio(black, white); math.Abs(got-21.0) > 0.001 {
		t.Fatalf("black/white ratio=%f want 21.0", got)
	}
	if got := ContrastRatio(white, white); math.Abs(got-1.0) > 0.001 {
		t.Fatalf("white/white ratio=%f want 1.0", got)
	}
	// #767676 on #FFFFFF ≈ 4.54 (passes AA normal 4.5); #777777 on #FFFFFF ≈ 4.48 (fails AA normal).
	aaPass := color.RGBA{R: 0x76, G: 0x76, B: 0x76, A: 255}
	aaFail := color.RGBA{R: 0x77, G: 0x77, B: 0x77, A: 255}
	if r := ContrastRatio(aaPass, white); r < WCAGAANormalText {
		t.Fatalf("#767676 on white=%.3f want >= 4.5", r)
	}
	if r := ContrastRatio(aaFail, white); r >= WCAGAANormalText || r < WCAGAALargeText {
		t.Fatalf("#777777 on white=%.3f want in [3.0, 4.5)", r)
	}
	// #595959 on #FFFFFF ≈ 7.00 (passes AAA normal 7.0).
	aaaPass := color.RGBA{R: 0x59, G: 0x59, B: 0x59, A: 255}
	if r := ContrastRatio(aaaPass, white); r < WCAGAAANormalText {
		t.Fatalf("#595959 on white=%.3f want >= 7.0", r)
	}

	// Required thresholds matrix.
	for _, tc := range []struct {
		lvl, kind string
		want      float64
	}{
		{WCAGLevelAA, WCAGTypeTextNormal, 4.5},
		{WCAGLevelAA, WCAGTypeTextLarge, 3.0},
		{WCAGLevelAA, WCAGTypeUIControl, 3.0},
		{WCAGLevelAAA, WCAGTypeTextNormal, 7.0},
		{WCAGLevelAAA, WCAGTypeTextLarge, 4.5},
		{WCAGLevelAAA, WCAGTypeGraphic, 3.0},
	} {
		got, err := WCAGRequiredContrast(tc.lvl, tc.kind)
		if err != nil || got != tc.want {
			t.Fatalf("%s/%s: got %v err=%v want %v", tc.lvl, tc.kind, got, err, tc.want)
		}
	}
	if _, err := WCAGRequiredContrast("A", WCAGTypeTextNormal); err == nil {
		t.Fatal("invalid WCAG level must fail")
	}
	if _, err := WCAGRequiredContrast(WCAGLevelAA, "invalid_kind"); err == nil {
		t.Fatal("invalid WCAG kind must fail")
	}
}

func TestAuditPNGContrastAutoAndExplicitRegions(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "screen.png")
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	aaFringe := color.RGBA{R: 160, G: 160, B: 160, A: 255}
	lowContrast := color.RGBA{R: 0x99, G: 0x99, B: 0x99, A: 255} // ~2.85:1 on white

	// Region 1 [0..40, 0..40]: white bg + black ink + gray anti-aliasing fringe (passes AA & AAA).
	// Region 2 [50..90, 0..40]: white bg + #999999 text (fails AA normal & UI 3.0).
	// Region 3 [0..40, 50..90]: exempt decorative icon with low contrast.
	writePatternPNG(t, pngPath, 100, 100, white,
		colorRect{rect: image.Rect(10, 10, 20, 20), col: black},
		colorRect{rect: image.Rect(20, 10, 25, 20), col: aaFringe},
		colorRect{rect: image.Rect(60, 10, 75, 20), col: lowContrast},
		colorRect{rect: image.Rect(10, 60, 25, 70), col: lowContrast},
	)

	cfg := &WCAGScreenConfig{
		Level: WCAGLevelAA,
		Regions: []WCAGRegion{
			{Name: "heading", Selector: "h1", Region: []int{0, 0, 40, 40}, Type: WCAGTypeTextNormal, Level: WCAGLevelAAA},
			{Name: "muted-btn", Selector: "button.muted", Region: []int{50, 0, 40, 40}, Type: WCAGTypeUIControl},
			{Name: "explicit-pair", ForegroundRegion: []int{10, 10, 8, 8}, BackgroundRegion: []int{0, 0, 5, 5}, Type: WCAGTypeTextNormal},
			{Name: "deco", Selector: ".decorative", Region: []int{0, 50, 40, 40}, Type: WCAGTypeGraphic},
		},
		Exceptions: []WCAGException{{Selector: ".decorative", Reason: "decorative icon"}},
	}

	results, violations, err := AuditPNGContrast(pngPath, "home", "light", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 audited regions (1 exempt), got %d: %+v", len(results), results)
	}
	if !results[0].Passed || results[0].Foreground != "#000000" || results[0].Background != "#FFFFFF" {
		t.Fatalf("anti-aliased heading should pass AAA with #000000/#FFFFFF: %+v", results[0])
	}
	if !results[2].Passed {
		t.Fatalf("explicit fg/bg pair should pass: %+v", results[2])
	}
	if len(violations) != 1 || violations[0].Element != "muted-btn" || violations[0].Foreground != "#999999" || violations[0].Required != 3.0 {
		t.Fatalf("unexpected violations: %+v", violations)
	}
}

func TestRunVisualEndToEndDeterminismMaskAndWCAG(t *testing.T) {
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	dark := color.RGBA{R: 0x11, G: 0x11, B: 0x11, A: 255}
	red := color.RGBA{R: 220, G: 20, B: 20, A: 255}
	lowContrast := color.RGBA{R: 0xAA, G: 0xAA, B: 0xAA, A: 255}

	capDir := t.TempDir()
	capPNG := filepath.Join(capDir, "captured.png")
	// Captured screen has dynamic clock change in [0..10, 0..10] (masked) and dark text in [20..80, 20..50].
	writePatternPNG(t, capPNG, 100, 100, white,
		colorRect{rect: image.Rect(0, 0, 10, 10), col: red},
		colorRect{rect: image.Rect(30, 30, 50, 40), col: dark},
	)

	fx := newVisualFixture(t, capPNG)
	// Reference has identical text, no red clock box.
	refPath := filepath.Join(fx.dir, "references", "login-light.png")
	writePatternPNG(t, refPath, 100, 100, white,
		colorRect{rect: image.Rect(30, 30, 50, 40), col: dark},
	)
	detYAML := "version: 1\nviewport: [100, 100]\ndpr: 2\ntimezone: UTC\nlocale: en-US\nfrozen_clock: \"2026-01-15T10:00:00Z\"\ndisable_animations: true\nenv:\n  APP_VISUAL_MODE: frozen\n"
	manifestYAML := `version: 1
base_url: http://127.0.0.1:3000
thresholds:
  min_similarity: 0.95
screens:
  - name: login
    route: /login
    modes: [light]
    viewport: [100, 100]
    references:
      light: references/login-light.png
    masks:
      - region: [0, 0, 10, 10]
        reason: "server clock"
        type: dynamic_data
    wcag:
      level: AA
      regions:
        - name: login-heading
          region: [20, 20, 60, 30]
          type: text_normal
`
	fx.commitFile(t, DefaultDeterminismPath, detYAML, "add determinism")
	baseSHA := fx.commitFile(t, ".toolbelt/screens.yaml", manifestYAML, "add screens and ref")

	t.Setenv("TB_BROWSER", fx.browser)
	t.Setenv("HOST_SECRET_TOKEN", "must-not-leak")

	// Compose tests + visual via RunRulers: both PASS, deterministic env/args reach browser, no secret leaked.
	cfg := rulerCfg(fx.dir)
	cfg.BaseRef = baseSHA
	cfg.HeadRef = baseSHA
	cfg.Visual = &VisualConfig{SkipOK: false}
	multi, err := RunRulers(context.Background(), &cfg, []string{RulerTests, RulerVisual})
	if err != nil {
		t.Fatal(err)
	}
	if multi.Verdict != VerdictPass || multi.ExitCode() != 0 {
		t.Fatalf("composed tests,visual want PASS, got verdict=%s payload=%+v", multi.Verdict, multi.Rulers)
	}
	vr := multi.Rulers[RulerVisual].(*VisualReport)
	assertEndToEndVisualPass(t, vr, fx)

	// Now degrade captured text contrast (#AAAAAA on white) -> WCAG failure fails composed verdict!
	writePatternPNG(t, capPNG, 100, 100, white,
		colorRect{rect: image.Rect(0, 0, 10, 10), col: red},
		colorRect{rect: image.Rect(30, 30, 50, 40), col: lowContrast},
	)
	multiFail, err := RunRulers(context.Background(), &cfg, []string{RulerTests, RulerVisual})
	if err != nil {
		t.Fatal(err)
	}
	if multiFail.Verdict != VerdictFail || multiFail.ExitCode() != 1 {
		t.Fatalf("WCAG violation must fail composed verdict: %+v", multiFail)
	}
	vrFail := multiFail.Rulers[RulerVisual].(*VisualReport)
	if len(vrFail.WCAGViolations) != 1 || !strings.Contains(multiFail.FirstReason(), "WCAG 2.2 AA") {
		t.Fatalf("expected WCAG violation & reason, got %+v reason=%q", vrFail, multiFail.FirstReason())
	}
}

func assertEndToEndVisualPass(t *testing.T, vr *VisualReport, fx *visualTestFixture) {
	t.Helper()
	if len(vr.Screens) != 1 || vr.Screens[0].Similarity != 1.0 || vr.Screens[0].MaskedPixels != 100 || vr.Determinism == nil || vr.Determinism.DPR != 2 {
		t.Fatalf("unexpected visual report: %+v", vr)
	}
	envDump := readFile(t, fx.envLog)
	if !strings.Contains(envDump, "TZ=UTC") || !strings.Contains(envDump, "APP_VISUAL_MODE=frozen") || strings.Contains(envDump, "must-not-leak") {
		t.Fatalf("browser env unexpected:\n%s", envDump)
	}
	argDump := readFile(t, fx.argLog)
	if !strings.Contains(argDump, "--force-device-scale-factor=2") || !strings.Contains(argDump, "--force-prefers-reduced-motion") {
		t.Fatalf("browser args unexpected:\n%s", argDump)
	}
}

func TestVisualRulerSandboxFailClosedAndDryRun(t *testing.T) {
	restore := sandbox.OverrideLandlockProbe(func() (bool, int, error) { return false, 0, nil })
	defer restore()

	fx := newVisualFixture(t, "")
	baseSHA := gitRev(t, fx.dir)
	cfg := rulerCfg(fx.dir)
	cfg.BaseRef = baseSHA
	cfg.HeadRef = baseSHA
	cfg.Timeout = 10 * time.Second
	cfg.Sandbox = &SandboxOptions{ToolName: "tb_verify_run"}
	cfg.TrustedConfig = config.DefaultConfig()
	cfg.TrustedEnvPassOnly = true

	// Without Landlock, visual ruler MUST fail closed with SandboxError.
	if _, err := RunRulers(context.Background(), &cfg, []string{RulerVisual}); !IsSandboxError(err) {
		t.Fatalf("visual ruler must fail closed without Landlock, got %v", err)
	}
	// Dry-run executes nothing and succeeds without Landlock.
	cfg.DryRun = true
	multi, err := RunRulers(context.Background(), &cfg, []string{RulerTests, RulerVisual})
	if err != nil || !multi.DryRun {
		t.Fatalf("composed dry-run failed: err=%v multi=%+v", err, multi)
	}
	vr := multi.Rulers[RulerVisual].(*VisualReport)
	if !vr.DryRun || vr.Plan == nil {
		t.Fatalf("expected visual dry-run plan: %+v", vr)
	}
}
