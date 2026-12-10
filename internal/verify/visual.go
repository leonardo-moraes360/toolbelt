package verify

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/git"
	"github.com/leonardo-moraes360/toolbelt/internal/gitref"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

const (
	DefaultSimilarityThreshold = 0.95
	padColorMagenta            = 0xFF00FF
)

type VisualConfig struct {
	Manifest    string
	Determinism string
	Threshold   float64
	CaptureDir  string
	SkipOK      bool
	BaseRef     string
	HeadRef     string
	Worktree    bool
	DryRun      bool
	EnvAllow    []string
	EnvPass     []string
	Sandbox     *SandboxOptions
}

type ScreenSpec struct {
	Name           string            `yaml:"name"`
	Route          string            `yaml:"route"`
	Modes          []string          `yaml:"modes"`
	Viewport       []int             `yaml:"viewport"`
	References     map[string]string `yaml:"references"`
	URL            string            `yaml:"url"`
	Masks          []MaskSpec        `yaml:"masks,omitempty"`
	WCAG           *WCAGScreenConfig `yaml:"wcag,omitempty"`
	ExpectedHeight int               `yaml:"expected_height,omitempty"`
	AllowOverflow  bool              `yaml:"allow_overflow,omitempty"`
}

type ScreensManifest struct {
	Version    int          `yaml:"version"`
	BaseURL    string       `yaml:"base_url"`
	Screens    []ScreenSpec `yaml:"screens"`
	Thresholds struct {
		MinSimilarity float64 `yaml:"min_similarity"`
	} `yaml:"thresholds"`
}

type ScreenResult struct {
	Screen         string          `json:"screen"`
	Mode           string          `json:"mode"`
	Similarity     float64         `json:"similarity"`
	SizeMatch      bool            `json:"size_match"`
	Passed         bool            `json:"passed"`
	Skipped        bool            `json:"skipped,omitempty"`
	SkipReason     string          `json:"skip_reason,omitempty"`
	Capture        string          `json:"capture,omitempty"`
	Reference      string          `json:"reference,omitempty"`
	MaskedPixels   int             `json:"masked_pixels,omitempty"`
	MaskCoverage   float64         `json:"mask_coverage,omitempty"`
	WCAGViolations []WCAGViolation `json:"wcag_violations,omitempty"`
}

type VisualReport struct {
	Verdict        Verdict                   `json:"verdict"`
	Skipped        bool                      `json:"skipped"`
	SkipReason     string                    `json:"skip_reason,omitempty"`
	Reason         string                    `json:"reason,omitempty"`
	Threshold      float64                   `json:"threshold"`
	Screens        []ScreenResult            `json:"screens"`
	Browser        string                    `json:"browser,omitempty"`
	Determinism    *VisualDeterminismSummary `json:"determinism,omitempty"`
	Findings       []VisualFinding           `json:"findings,omitempty"`
	WCAGViolations []WCAGViolation           `json:"wcag_violations,omitempty"`
	Guard          *guard.CheckResult        `json:"guard,omitempty"`
	HeadSHA        string                    `json:"head_sha,omitempty"`
	WorkDir        string                    `json:"workdir,omitempty"`
	DryRun         bool                      `json:"dry_run,omitempty"`
	Plan           *Plan                     `json:"plan,omitempty"`
	Warnings       []string                  `json:"warnings,omitempty"`
}

func LoadScreensManifest(path string) (*ScreensManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseScreensManifest(data)
}

func FindHeadlessBrowser() (string, error) {
	candidates := []string{
		os.Getenv("TB_BROWSER"),
		"chromium",
		"chromium-browser",
		"google-chrome",
		"google-chrome-stable",
		"chrome",
	}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if path, err := exec.LookPath(c); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("headless browser unavailable")
}

func RunVisual(ctx context.Context, repo string, cfg VisualConfig) (*VisualReport, error) { //nolint:gocritic // value signature kept for API compatibility
	normalizeVisualConfig(repo, &cfg)
	report := &VisualReport{
		Threshold: cfg.Threshold,
		Verdict:   VerdictFail,
		Screens:   []ScreenResult{},
	}

	baseSHA, headSHA, err := resolveVisualRefs(repo, &cfg)
	if err != nil {
		return nil, err
	}

	det, detFindings, err := LoadVisualDeterminism(repo, baseSHA, headSHA, cfg.Determinism, cfg.Worktree)
	if err != nil {
		return nil, err
	}
	report.Determinism = det.Summary()
	report.Findings = append(report.Findings, detFindings...)

	manifest, manifestMissing, manifestFindings, err := loadAndVerifyManifest(repo, baseSHA, headSHA, &cfg, det)
	if err != nil {
		return nil, err
	}
	report.Findings = deduplicateFindings(append(report.Findings, manifestFindings...))

	// Anti-cheat and mask-policy findings always fail closed before browser
	// availability or dry-run can turn them into SKIPPED.
	if len(report.Findings) > 0 {
		report.Verdict = VerdictFail
		report.Skipped = false
		report.Reason = report.Findings[0].Message
		return report, nil
	}

	if manifest != nil && manifest.Thresholds.MinSimilarity > 0 {
		report.Threshold = manifest.Thresholds.MinSimilarity
	}
	if cfg.DryRun {
		return visualDryRunReport(repo, &cfg, det, manifest, report), nil
	}
	return executeVisualCapture(ctx, repo, &cfg, det, manifest, manifestMissing, report)
}

func executeVisualCapture(
	ctx context.Context,
	repo string,
	cfg *VisualConfig,
	det *VisualDeterminism,
	manifest *ScreensManifest,
	manifestMissing bool,
	report *VisualReport,
) (*VisualReport, error) {
	if cfg.Sandbox != nil {
		if err := ValidateSandbox(repo, cfg.Sandbox); err != nil {
			return nil, err
		}
	}
	browser, err := FindHeadlessBrowser()
	if err != nil {
		return skipVisual(report, err.Error(), cfg.SkipOK), nil
	}
	report.Browser = browser

	if manifestMissing {
		if cfg.SkipOK {
			return skipVisual(report, "screen manifest missing", true), nil
		}
		return nil, os.ErrNotExist
	}
	if err := os.MkdirAll(cfg.CaptureDir, 0o755); err != nil {
		return nil, err
	}

	allPass, err := runVisualScreens(ctx, browser, repo, cfg, det, manifest, report)
	if err != nil {
		return nil, err
	}
	finalizeVisualReport(report, allPass, cfg.SkipOK)
	return report, nil
}

func resolveVisualRefs(repo string, cfg *VisualConfig) (baseSHA, headSHA string, err error) {
	if cfg.BaseRef != "" {
		baseSHA, err = gitref.ResolveBase(repo, cfg.BaseRef)
		if err != nil {
			return "", "", err
		}
	} else if isGitRepoWithCommits(repo) {
		baseSHA, err = gitref.Resolve(repo, "HEAD")
		if err != nil {
			return "", "", err
		}
	}
	if cfg.HeadRef != "" && cfg.HeadRef != guard.WorktreeRef && baseSHA != "" {
		headSHA, err = gitref.Resolve(repo, cfg.HeadRef)
		if err != nil {
			return "", "", err
		}
	}
	return baseSHA, headSHA, nil
}

func isGitRepoWithCommits(dir string) bool {
	if _, err := git.Output(dir, "rev-parse", "--git-dir"); err != nil {
		return false
	}
	_, err := git.Output(dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	return err == nil
}

func loadAndVerifyManifest(repo, baseSHA, headSHA string, cfg *VisualConfig, det *VisualDeterminism) (*ScreensManifest, bool, []VisualFinding, error) {
	wtManifest, err := LoadScreensManifest(cfg.Manifest)
	missing := false
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, false, nil, err
		}
		missing = true
	}
	effective, findings, err := CheckBaseManifestIntegrity(repo, baseSHA, headSHA, cfg.Manifest, cfg.Worktree, wtManifest)
	if err != nil {
		return nil, false, nil, err
	}
	if effective != nil {
		for i := range effective.Screens {
			s := &effective.Screens[i]
			if len(s.Masks) == 0 {
				continue
			}
			vw, vh := screenViewport(s, det)
			_, _, _, mFindings := ValidateMasks(s.Name, s.Masks, vw, vh, det.MaxMaskCoverage)
			findings = append(findings, mFindings...)
		}
	}
	return effective, missing, findings, nil
}

func visualDryRunReport(repo string, cfg *VisualConfig, det *VisualDeterminism, manifest *ScreensManifest, report *VisualReport) *VisualReport {
	report.DryRun = true
	report.Verdict = VerdictSkipped
	report.Skipped = true
	report.Reason = "dry-run: plan generated without executing"
	cmds := map[string]string{
		"visual_manifest": cfg.Manifest,
	}
	if det != nil && det.SourcePath != "" {
		cmds["visual_determinism"] = det.SourcePath
	}
	if manifest != nil {
		cmds["visual_screens"] = fmt.Sprintf("%d", len(manifest.Screens))
	}
	report.Plan = &Plan{Dir: repo, Commands: cmds}
	return report
}

func finalizeVisualReport(report *VisualReport, allPass, skipOK bool) {
	report.Findings = deduplicateFindings(report.Findings)
	if len(report.Findings) > 0 || len(report.WCAGViolations) > 0 {
		allPass = false
	}
	aggregateVisualSkipped(report)
	if len(report.Findings) > 0 || len(report.WCAGViolations) > 0 {
		report.Skipped = false
	}
	report.Verdict = visualVerdict(report.Skipped, allPass, skipOK)
	if report.Verdict != VerdictPass && report.Verdict != VerdictSkipped && report.Reason == "" {
		report.Reason = visualFailureReason(report)
	}
}

func visualFailureReason(rep *VisualReport) string {
	if len(rep.Findings) > 0 {
		return rep.Findings[0].Message
	}
	if len(rep.WCAGViolations) > 0 {
		return rep.WCAGViolations[0].Message
	}
	for i := range rep.Screens {
		s := &rep.Screens[i]
		if !s.Skipped && !s.Passed {
			return fmt.Sprintf("visual screen %s/%s similarity %.2f%% below threshold %.2f%%",
				s.Screen, s.Mode, s.Similarity*100, rep.Threshold*100)
		}
	}
	if rep.SkipReason != "" {
		return rep.SkipReason
	}
	return "visual verification failed"
}

func aggregateVisualSkipped(report *VisualReport) {
	if len(report.Screens) == 0 {
		report.Skipped = true
		if report.SkipReason == "" {
			report.SkipReason = "no screen in the manifest"
		}
		return
	}
	for i := range report.Screens {
		if !report.Screens[i].Skipped {
			return
		}
	}
	report.Skipped = true
	if report.SkipReason == "" {
		report.SkipReason = "all screens were skipped"
	}
}

func visualVerdict(skipped, allPass, skipOK bool) Verdict {
	if skipped {
		if skipOK {
			return VerdictSkipped
		}
		return VerdictFail
	}
	if allPass {
		return VerdictPass
	}
	return VerdictFail
}

func normalizeVisualConfig(repo string, cfg *VisualConfig) {
	if cfg.Threshold <= 0 {
		cfg.Threshold = DefaultSimilarityThreshold
	}
	baseDir := repoToplevel(repo)
	if cfg.Manifest == "" {
		cfg.Manifest = filepath.Join(baseDir, ".toolbelt", "screens.yaml")
	}
	if cfg.CaptureDir == "" {
		cfg.CaptureDir = filepath.Join(baseDir, ".toolbelt", "captures")
	}
}

func skipVisual(report *VisualReport, reason string, skipOK bool) *VisualReport {
	report.Skipped = true
	report.SkipReason = reason
	if report.Screens == nil {
		report.Screens = []ScreenResult{}
	}
	if skipOK {
		report.Verdict = VerdictSkipped
	} else {
		report.Verdict = VerdictFail
		report.Reason = reason
	}
	return report
}

func screenViewport(screen *ScreenSpec, det *VisualDeterminism) (width, height int) {
	if screen != nil && len(screen.Viewport) >= 2 && screen.Viewport[0] > 0 && screen.Viewport[1] > 0 {
		return screen.Viewport[0], screen.Viewport[1]
	}
	if det != nil && det.Viewport[0] > 0 && det.Viewport[1] > 0 {
		return det.Viewport[0], det.Viewport[1]
	}
	return defaultVisualWidth, defaultVisualHeight
}

func runVisualScreens(
	ctx context.Context,
	browser, repo string,
	cfg *VisualConfig,
	det *VisualDeterminism,
	manifest *ScreensManifest,
	report *VisualReport,
) (bool, error) {
	allPass := true
	for i := range manifest.Screens {
		screen := &manifest.Screens[i]
		modes := screen.Modes
		if len(modes) == 0 {
			modes = []string{"light"}
		}
		for _, mode := range modes {
			sr, screenFindings, err := checkScreen(ctx, browser, repo, cfg, det, manifest.BaseURL, screen, mode, report.Threshold)
			if err != nil {
				return false, err
			}
			report.Screens = append(report.Screens, *sr)
			report.Findings = append(report.Findings, screenFindings...)
			report.WCAGViolations = append(report.WCAGViolations, sr.WCAGViolations...)
			if !sr.Skipped && !sr.Passed {
				allPass = false
			}
		}
	}
	return allPass, nil
}

func checkScreen(
	ctx context.Context,
	browser, repo string,
	cfg *VisualConfig,
	det *VisualDeterminism,
	baseURL string,
	screen *ScreenSpec,
	mode string,
	threshold float64,
) (*ScreenResult, []VisualFinding, error) {
	refPath := resolveScreenReference(repo, screen, mode)
	res := &ScreenResult{Screen: screen.Name, Mode: mode, Reference: refPath}
	if _, err := os.Stat(refPath); err != nil {
		res.Skipped = true
		res.SkipReason = "reference missing"
		res.Passed = true
		return res, nil, nil
	}

	url := screen.URL
	if url == "" {
		url = strings.TrimRight(baseURL, "/") + screen.Route
	}
	if url == "" || url == screen.Route {
		res.Skipped = true
		res.SkipReason = "URL/base_url missing for capture"
		res.Passed = true
		return res, nil, nil
	}

	capturePath := filepath.Join(cfg.CaptureDir, screen.Name+"-"+mode+".png")
	vw, vh := screenViewport(screen, det)
	if err := captureScreenshot(ctx, repo, browser, url, capturePath, vw, vh, cfg, det); err != nil {
		if IsSandboxError(err) {
			return nil, nil, err
		}
		res.Skipped = true
		res.SkipReason = "capture failed: " + err.Error()
		res.Passed = true
		return res, nil, nil
	}
	res.Capture = capturePath

	return evaluateCapturedScreen(res, screen, mode, refPath, capturePath, threshold, det)
}

func resolveScreenReference(repo string, screen *ScreenSpec, mode string) string {
	refPath := ""
	if screen.References != nil {
		refPath = screen.References[mode]
	}
	if refPath == "" {
		refPath = filepath.Join("references", screen.Name+"-"+mode+".png")
	}
	if !filepath.IsAbs(refPath) {
		refPath = filepath.Join(repoToplevel(repo), refPath)
	}
	return refPath
}

func evaluateCapturedScreen(
	res *ScreenResult,
	screen *ScreenSpec,
	mode, refPath, capturePath string,
	threshold float64,
	det *VisualDeterminism,
) (*ScreenResult, []VisualFinding, error) {
	maxCov := DefaultMaxMaskCoverage
	if det != nil && det.MaxMaskCoverage > 0 {
		maxCov = det.MaxMaskCoverage
	}
	cmp, maskFindings, err := ComparePNGWithMasks(refPath, capturePath, screen.Masks, maxCov)
	if err != nil {
		return nil, nil, err
	}
	res.Similarity = cmp.Similarity
	res.SizeMatch = cmp.SizeMatch
	res.MaskedPixels = cmp.MaskedPixels
	res.MaskCoverage = cmp.MaskCoverage

	var findings []VisualFinding
	for _, f := range maskFindings {
		f.Screen = screen.Name
		f.Mode = mode
		findings = append(findings, f)
	}

	if screen.WCAG != nil && len(screen.WCAG.Regions) > 0 {
		_, violations, werr := AuditPNGContrast(capturePath, screen.Name, mode, screen.WCAG)
		if werr != nil {
			return nil, nil, werr
		}
		res.WCAGViolations = violations
		for i := range violations {
			findings = append(findings, VisualFinding{
				Type:     VisualFindingWCAGContrast,
				Severity: "error",
				Screen:   screen.Name,
				Mode:     mode,
				Message:  violations[i].Message,
			})
		}
	}

	res.Passed = cmp.Similarity >= threshold && len(findings) == 0
	return res, findings, nil
}

func captureScreenshot(ctx context.Context, repo, browser, url, outPath string, width, height int, cfg *VisualConfig, det *VisualDeterminism) error {
	args := BuildBrowserArgs(det, url, outPath, width, height)
	env := BuildVisualEnv(os.Environ(), cfg.EnvAllow, cfg.EnvPass, det)
	if cfg.Sandbox != nil {
		return captureScreenshotInSandbox(ctx, repo, browser, args, env, outPath, cfg.Sandbox)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, args...) //nolint:gosec // locally detected browser
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, truncate(string(out), 200))
	}
	if _, err := os.Stat(outPath); err != nil {
		return fmt.Errorf("screenshot not generated")
	}
	return nil
}

func captureScreenshotInSandbox(ctx context.Context, repo, browser string, args, env []string, outPath string, sbOpts *SandboxOptions) error {
	root, dir, err := sandboxRootAndDir(repo)
	if err != nil {
		return &SandboxError{Err: err}
	}
	tmp, err := os.MkdirTemp("", "tb-visual-tmp-")
	if err != nil {
		return &SandboxError{Err: err}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	resolvedTmp, err := sandbox.RealPath(tmp)
	if err != nil {
		return &SandboxError{Err: err}
	}
	env = sandbox.SetTempEnv(env, resolvedTmp)
	paths, err := buildVerifySandboxPaths(root, dir, resolvedTmp, sbOpts, env, []string{filepath.Dir(outPath)})
	if err != nil {
		return &SandboxError{Err: err}
	}
	if resolvedBrowser, berr := sandbox.RealPath(browser); berr == nil {
		bdir := filepath.Dir(resolvedBrowser)
		if bdir != string(filepath.Separator) && bdir != root && !isBelow(bdir, root) {
			paths = append(paths, sandbox.PathAccess{Path: bdir, ReadOnly: true})
		}
	}
	sb, err := sandbox.New(sandbox.Config{
		WorkDir:          root,
		AllowedPaths:     paths,
		Timeout:          30 * time.Second,
		AllowUnsandboxed: sbOpts.AllowUnsandboxed,
		Env:              env,
		ProcessGroup:     true,
	})
	if err != nil {
		return sandboxRefusalErr(sbOpts, err)
	}
	res, runErr := sb.Run(ctx, browser, args...)
	if runErr != nil {
		return fmt.Errorf("%w", runErr)
	}
	if strings.Contains(res.Output, landlockTrampolineErrPrefix) {
		return &SandboxError{Err: fmt.Errorf("sandbox failed: %s", strings.TrimSpace(res.Output))}
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("exit status %d: %s", res.ExitCode, truncate(res.Output, 200))
	}
	if _, err := os.Stat(outPath); err != nil {
		return fmt.Errorf("screenshot not generated")
	}
	return nil
}

func ComparePNG(refPath, capturePath string) (similarity float64, sizeMatch bool, err error) {
	res, _, err := ComparePNGWithMasks(refPath, capturePath, nil, DefaultMaxMaskCoverage)
	if err != nil {
		return 0, false, err
	}
	return res.Similarity, res.SizeMatch, nil
}

func decodePNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	return img, nil
}

func padTo(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	magenta := color.RGBA{R: 0xFF, B: 0xFF, A: 0xFF}
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: magenta}, image.Point{}, draw.Src)
	draw.Draw(dst, src.Bounds(), src, src.Bounds().Min, draw.Src)
	_ = padColorMagenta
	return dst
}

func colorsClose(a, b color.RGBA) bool {
	const tol = 8
	return absDiff(a.R, b.R) <= tol && absDiff(a.G, b.G) <= tol && absDiff(a.B, b.B) <= tol
}

func absDiff(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func RoundSimilarity(v float64) float64 {
	return math.Round(v*10000) / 10000
}
