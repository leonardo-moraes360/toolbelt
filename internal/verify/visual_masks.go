package verify

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Visual finding types emitted for anti-cheat and accessibility checks.
const (
	VisualFindingDeterminismTampered  = "determinism_tampered"
	VisualFindingDeterminismSymlink   = "determinism_symlink"
	VisualFindingManifestSymlink      = "manifest_symlink"
	VisualFindingManifestTampered     = "manifest_tampered"
	VisualFindingMaskTampered         = "mask_tampered"
	VisualFindingMaskInvalid          = "mask_invalid"
	VisualFindingMaskCoverageExceeded = "mask_coverage_exceeded"
	VisualFindingThresholdTampered    = "threshold_tampered"
	VisualFindingWCAGConfigTampered   = "wcag_config_tampered"
	VisualFindingWCAGContrast         = "wcag_contrast"

	defaultScreensManifestPath = ".toolbelt/screens.yaml"
)

// Allowed mask types per docs/verificacao-visual.md.
const (
	MaskTypeDynamicData        = "dynamic_data"
	MaskTypeUserContent        = "user_content"
	MaskTypeUnpredictableState = "unpredictable_state"
	MaskTypeApprovedDeviation  = "approved_deviation"
)

var allowedMaskTypes = map[string]struct{}{
	MaskTypeDynamicData:        {},
	MaskTypeUserContent:        {},
	MaskTypeUnpredictableState: {},
	MaskTypeApprovedDeviation:  {},
}

// MaskSpec declares an excluded rectangular region [x, y, width, height] on a screen.
type MaskSpec struct {
	Region   []int  `yaml:"region" json:"region"`
	Reason   string `yaml:"reason" json:"reason"`
	Type     string `yaml:"type" json:"type"`
	Decision string `yaml:"decision,omitempty" json:"decision,omitempty"`
}

// VisualFinding is an explicit, actionable anti-cheat or accessibility finding.
type VisualFinding struct {
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Screen   string `json:"screen,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

// CompareResult holds pixel-comparison metrics including mask coverage.
type CompareResult struct {
	Similarity   float64
	SizeMatch    bool
	TotalPixels  int
	MaskedPixels int
	MaskCoverage float64
	DiffPixels   int
}

// ValidateMasks checks each mask for valid schema, allowed category, required
// reason/decision, image bounds, and total viewport coverage cap.
func ValidateMasks(screen string, masks []MaskSpec, imgW, imgH int, maxCoverage float64) (rects []image.Rectangle, maskedPixels int, coverage float64, findings []VisualFinding) {
	if len(masks) == 0 {
		return nil, 0, 0, nil
	}
	if maxCoverage <= 0 || maxCoverage > HardMaxMaskCoverage {
		maxCoverage = DefaultMaxMaskCoverage
	}
	for i, m := range masks {
		rect, maskFindings := validateSingleMask(screen, i, m, imgW, imgH)
		findings = append(findings, maskFindings...)
		if !rect.Empty() {
			rects = append(rects, rect)
		}
	}
	totalPixels := imgW * imgH
	if totalPixels <= 0 {
		return rects, 0, 0, findings
	}
	maskedPixels = rectUnionArea(rects)
	coverage = float64(maskedPixels) / float64(totalPixels)
	if maskedPixels >= totalPixels || coverage > maxCoverage+1e-9 {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingMaskCoverageExceeded,
			Severity: "error",
			Screen:   screen,
			Message: fmt.Sprintf("screen %q masks cover %.1f%% of viewport (%d/%d px), exceeding max allowed %.1f%%",
				screen, coverage*100, maskedPixels, totalPixels, maxCoverage*100),
		})
	}
	return rects, maskedPixels, math.Round(coverage*10000) / 10000, findings
}

func validateSingleMask(screen string, idx int, m MaskSpec, imgW, imgH int) (image.Rectangle, []VisualFinding) {
	var findings []VisualFinding
	addInvalid := func(msg string) {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingMaskInvalid,
			Severity: "error",
			Screen:   screen,
			Message:  fmt.Sprintf("screen %q mask[%d]: %s", screen, idx, msg),
		})
	}
	if strings.TrimSpace(m.Reason) == "" {
		addInvalid("missing required reason")
	}
	t := strings.TrimSpace(m.Type)
	if _, ok := allowedMaskTypes[t]; !ok {
		addInvalid(fmt.Sprintf("invalid type %q (want dynamic_data, user_content, unpredictable_state, or approved_deviation)", m.Type))
	} else if t == MaskTypeApprovedDeviation && strings.TrimSpace(m.Decision) == "" {
		addInvalid("type approved_deviation requires a non-empty decision reference")
	}
	if len(m.Region) != 4 {
		addInvalid(fmt.Sprintf("region must have 4 integers [x, y, width, height], got %d", len(m.Region)))
		return image.Rectangle{}, findings
	}
	x, y, w, h := m.Region[0], m.Region[1], m.Region[2], m.Region[3]
	if x < 0 || y < 0 || w <= 0 || h <= 0 {
		addInvalid(fmt.Sprintf("region %v must have x>=0, y>=0, width>0, height>0", m.Region))
		return image.Rectangle{}, findings
	}
	if imgW > 0 && imgH > 0 && (x+w > imgW || y+h > imgH) {
		addInvalid(fmt.Sprintf("region %v exceeds viewport bounds %dx%d", m.Region, imgW, imgH))
		return image.Rectangle{}, findings
	}
	return image.Rect(x, y, x+w, y+h), findings
}

// rectUnionArea computes the exact pixel area of the union of axis-aligned
// rectangles using coordinate compression so overlapping masks are counted once.
func rectUnionArea(rects []image.Rectangle) int {
	xs, ys := collectRectCoords(rects)
	if len(xs) < 2 || len(ys) < 2 {
		return 0
	}
	area := 0
	for i := 0; i+1 < len(xs); i++ {
		area += columnUnionArea(xs[i], xs[i+1]-xs[i], ys, rects)
	}
	return area
}

func collectRectCoords(rects []image.Rectangle) (xs, ys []int) {
	xs = make([]int, 0, len(rects)*2)
	ys = make([]int, 0, len(rects)*2)
	for _, r := range rects {
		if r.Empty() {
			continue
		}
		xs = append(xs, r.Min.X, r.Max.X)
		ys = append(ys, r.Min.Y, r.Max.Y)
	}
	sort.Ints(xs)
	sort.Ints(ys)
	return slices.Compact(xs), slices.Compact(ys)
}

func columnUnionArea(x, dx int, ys []int, rects []image.Rectangle) int {
	if dx <= 0 {
		return 0
	}
	area := 0
	for j := 0; j+1 < len(ys); j++ {
		if dy := ys[j+1] - ys[j]; dy > 0 && pointInAnyRect(x, ys[j], rects) {
			area += dx * dy
		}
	}
	return area
}

func pointInAnyRect(x, y int, rects []image.Rectangle) bool {
	for _, r := range rects {
		if x >= r.Min.X && x < r.Max.X && y >= r.Min.Y && y < r.Max.Y {
			return true
		}
	}
	return false
}

// ComparePNGWithMasks compares two PNG images pixel by pixel, excluding pixels
// covered by valid masks from both diff count and denominator:
// similarity = 1 - diff_pixels / (total_pixels - masked_pixels).
func ComparePNGWithMasks(refPath, capturePath string, masks []MaskSpec, maxCoverage float64) (CompareResult, []VisualFinding, error) {
	ref, err := decodePNG(refPath)
	if err != nil {
		return CompareResult{}, nil, err
	}
	capImg, err := decodePNG(capturePath)
	if err != nil {
		return CompareResult{}, nil, err
	}
	res, findings := compareImagesWithMasks("", ref, capImg, masks, maxCoverage)
	return res, findings, nil
}

func compareImagesWithMasks(screen string, ref, capImg image.Image, masks []MaskSpec, maxCoverage float64) (CompareResult, []VisualFinding) {
	rb := ref.Bounds()
	cb := capImg.Bounds()
	sizeMatch := rb.Dx() == cb.Dx() && rb.Dy() == cb.Dy()

	w := maxInt(rb.Dx(), cb.Dx())
	h := maxInt(rb.Dy(), cb.Dy())
	refRGBA := padTo(ref, w, h)
	capRGBA := padTo(capImg, w, h)

	rects, _, _, findings := ValidateMasks(screen, masks, w, h, maxCoverage)
	var diff, total, masked int
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			total++
			if len(rects) > 0 && pointInAnyRect(x, y, rects) {
				masked++
				continue
			}
			if !colorsClose(refRGBA.RGBAAt(x, y), capRGBA.RGBAAt(x, y)) {
				diff++
			}
		}
	}
	res := CompareResult{
		SizeMatch:    sizeMatch,
		TotalPixels:  total,
		MaskedPixels: masked,
		DiffPixels:   diff,
	}
	if total > 0 {
		res.MaskCoverage = math.Round(float64(masked)/float64(total)*10000) / 10000
	}
	effective := total - masked
	if effective <= 0 {
		res.Similarity = 0
		return res, findings
	}
	res.Similarity = RoundSimilarity(1.0 - float64(diff)/float64(effective))
	return res, findings
}

// CheckBaseManifestIntegrity anchors screen masks, similarity thresholds,
// screen definitions (base_url, route, url, modes, references) and WCAG config
// to baseSHA. Paths outside the repository fail closed when baseSHA is set.
func CheckBaseManifestIntegrity(repoDir, baseSHA, headSHA, manifestPath string, worktree bool, wtManifest *ScreensManifest) (*ScreensManifest, []VisualFinding, error) {
	if baseSHA == "" || manifestPath == "" {
		return wtManifest, nil, nil
	}
	repoRoot := repoToplevel(repoDir)
	absManifest := manifestPath
	if !filepath.IsAbs(absManifest) {
		absManifest = filepath.Join(repoDir, absManifest)
	}
	rel, inside := relInsideRepo(repoRoot, absManifest)
	if !inside {
		return nil, nil, fmt.Errorf("manifest path %q must stay inside the repository when anchored to base ref %s", manifestPath, shortSHA(baseSHA))
	}

	effective, findings, err := auditManifestPath(repoRoot, baseSHA, headSHA, rel, absManifest, worktree, wtManifest)
	if err != nil {
		return nil, nil, err
	}
	// If a custom manifest path was passed, still audit the canonical manifest
	// when committed at baseSHA so tampering it cannot be bypassed.
	if rel != defaultScreensManifestPath {
		canonFindings, canonErr := auditCanonicalManifestIfAtBase(repoRoot, baseSHA, headSHA, worktree)
		if canonErr != nil {
			return nil, nil, canonErr
		}
		findings = append(findings, canonFindings...)
	}
	return effective, deduplicateFindings(findings), nil
}

func auditCanonicalManifestIfAtBase(repoRoot, baseSHA, headSHA string, worktree bool) ([]VisualFinding, error) {
	_, baseFound, baseSymlink, err := readBaseFile(repoRoot, baseSHA, defaultScreensManifestPath)
	if err != nil {
		return nil, err
	}
	if !baseFound && !baseSymlink {
		return nil, nil
	}
	canonAbs := filepath.Join(repoRoot, filepath.FromSlash(defaultScreensManifestPath))
	var wtCanon *ScreensManifest
	if m, lerr := LoadScreensManifest(canonAbs); lerr == nil {
		wtCanon = m
	} else if !os.IsNotExist(lerr) {
		return nil, lerr
	}
	_, findings, err := auditManifestPath(repoRoot, baseSHA, headSHA, defaultScreensManifestPath, canonAbs, worktree, wtCanon)
	return findings, err
}

func auditManifestPath(repoRoot, baseSHA, headSHA, rel, absManifest string, worktree bool, wtManifest *ScreensManifest) (*ScreensManifest, []VisualFinding, error) {
	if fi, err := os.Lstat(absManifest); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return wtManifest, []VisualFinding{{
			Type:     VisualFindingManifestSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("working tree %s is a symlink (fail-closed)", rel),
		}}, nil
	}

	baseData, baseFound, baseSymlink, err := readBaseFile(repoRoot, baseSHA, rel)
	if err != nil {
		return nil, nil, err
	}
	if baseSymlink {
		return wtManifest, []VisualFinding{{
			Type:     VisualFindingManifestSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("symlinked %s at base ref %s is not followed (fail-closed)", rel, shortSHA(baseSHA)),
		}}, nil
	}

	var baseManifest *ScreensManifest
	if baseFound {
		baseManifest, err = parseScreensManifest(baseData)
		if err != nil {
			return nil, nil, fmt.Errorf("%s malformed at base %s: %w", rel, shortSHA(baseSHA), err)
		}
	}

	findings := auditManifestAgainstBase(rel, baseSHA, "working tree", baseManifest, wtManifest)
	if !worktree && headSHA != "" && headSHA != baseSHA {
		headFindings, headErr := auditHeadManifestAgainstBase(repoRoot, rel, baseSHA, headSHA, baseManifest)
		if headErr != nil {
			return nil, nil, headErr
		}
		findings = append(findings, headFindings...)
	}

	effective := applyBaseManifestAnchors(baseManifest, wtManifest)
	return effective, findings, nil
}

func auditHeadManifestAgainstBase(repoRoot, rel, baseSHA, headSHA string, baseManifest *ScreensManifest) ([]VisualFinding, error) {
	headData, headFound, headSymlink, err := readBaseFile(repoRoot, headSHA, rel)
	if err != nil {
		return nil, err
	}
	if headSymlink {
		return []VisualFinding{{
			Type:     VisualFindingManifestSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("head ref %s commits %s as a symlink (fail-closed)", shortSHA(headSHA), rel),
		}}, nil
	}
	var headManifest *ScreensManifest
	if headFound {
		headManifest, err = parseScreensManifest(headData)
		if err != nil {
			return []VisualFinding{{
				Type:     VisualFindingMaskTampered,
				Severity: "error",
				Path:     rel,
				Message:  fmt.Sprintf("%s malformed at head %s: %v", rel, shortSHA(headSHA), err),
			}}, nil
		}
	}
	return auditManifestAgainstBase(rel, baseSHA, "head ref "+shortSHA(headSHA), baseManifest, headManifest), nil
}

func auditManifestAgainstBase(rel, baseSHA, sourceLabel string, baseManifest, curManifest *ScreensManifest) []VisualFinding {
	if baseManifest == nil {
		return auditUnanchoredManifest(rel, baseSHA, sourceLabel, curManifest)
	}
	if curManifest == nil {
		return []VisualFinding{{
			Type:     VisualFindingMaskTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("%s deleted in %s relative to committed base ref %s", rel, sourceLabel, shortSHA(baseSHA)),
		}}
	}

	var findings []VisualFinding
	if curManifest.Thresholds.MinSimilarity < baseManifest.Thresholds.MinSimilarity-1e-9 {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingThresholdTampered,
			Severity: "error",
			Path:     rel,
			Message: fmt.Sprintf("thresholds.min_similarity lowered in %s (%.4f < base %.4f at %s)",
				sourceLabel, curManifest.Thresholds.MinSimilarity, baseManifest.Thresholds.MinSimilarity, shortSHA(baseSHA)),
		})
	}
	if strings.TrimSpace(baseManifest.BaseURL) != strings.TrimSpace(curManifest.BaseURL) {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingManifestTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("base_url modified in %s relative to committed base ref %s", sourceLabel, shortSHA(baseSHA)),
		})
	}

	baseByName := indexScreensByName(baseManifest)
	curByName := indexScreensByName(curManifest)
	for _, name := range mergedScreenNames(baseByName, curByName) {
		findings = append(findings, auditScreenMasksAndWCAG(rel, baseSHA, sourceLabel, name, baseByName[name], curByName[name])...)
	}
	return findings
}

func auditUnanchoredManifest(rel, baseSHA, sourceLabel string, curManifest *ScreensManifest) []VisualFinding {
	if curManifest == nil {
		return nil
	}
	var findings []VisualFinding
	for i := range curManifest.Screens {
		s := &curManifest.Screens[i]
		if len(s.Masks) > 0 {
			findings = append(findings, VisualFinding{
				Type:     VisualFindingMaskTampered,
				Severity: "error",
				Screen:   s.Name,
				Path:     rel,
				Message:  fmt.Sprintf("screen %q declares %d mask(s) in %s outside committed base ref %s", s.Name, len(s.Masks), sourceLabel, shortSHA(baseSHA)),
			})
		}
	}
	return findings
}

func mergedScreenNames(a, b map[string]*ScreenSpec) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	names := make([]string, 0, len(a)+len(b))
	for name := range a {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range b {
		if _, ok := seen[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func auditScreenMasksAndWCAG(rel, baseSHA, sourceLabel, name string, bs, cs *ScreenSpec) []VisualFinding {
	var findings []VisualFinding
	if bs != nil && cs == nil {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingManifestTampered,
			Severity: "error",
			Screen:   name,
			Path:     rel,
			Message:  fmt.Sprintf("screen %q removed in %s relative to committed base ref %s", name, sourceLabel, shortSHA(baseSHA)),
		})
	}
	if bs != nil && cs != nil {
		findings = append(findings, auditScreenTargetFields(rel, baseSHA, sourceLabel, name, bs, cs)...)
	}
	var baseMasks, curMasks []MaskSpec
	if bs != nil {
		baseMasks = normalizeMasks(bs.Masks)
	}
	if cs != nil {
		curMasks = normalizeMasks(cs.Masks)
	}
	if !reflect.DeepEqual(baseMasks, curMasks) {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingMaskTampered,
			Severity: "error",
			Screen:   name,
			Path:     rel,
			Message:  fmt.Sprintf("masks for screen %q modified in %s relative to committed base ref %s (commit mask changes in base ref)", name, sourceLabel, shortSHA(baseSHA)),
		})
	}
	if bs != nil && bs.WCAG != nil {
		if cs == nil || wcagWeakened(bs.WCAG, cs.WCAG) {
			findings = append(findings, VisualFinding{
				Type:     VisualFindingWCAGConfigTampered,
				Severity: "error",
				Screen:   name,
				Path:     rel,
				Message:  fmt.Sprintf("wcag configuration for screen %q weakened or removed in %s relative to committed base ref %s", name, sourceLabel, shortSHA(baseSHA)),
			})
		}
	}
	return findings
}

func auditScreenTargetFields(rel, baseSHA, sourceLabel, name string, bs, cs *ScreenSpec) []VisualFinding {
	var changed []string
	if strings.TrimSpace(bs.Route) != strings.TrimSpace(cs.Route) {
		changed = append(changed, "route")
	}
	if strings.TrimSpace(bs.URL) != strings.TrimSpace(cs.URL) {
		changed = append(changed, "url")
	}
	if !equalStringMap(bs.References, cs.References) {
		changed = append(changed, "references")
	}
	if !slices.Equal(bs.Modes, cs.Modes) {
		changed = append(changed, "modes")
	}
	if len(changed) == 0 {
		return nil
	}
	return []VisualFinding{{
		Type:     VisualFindingManifestTampered,
		Severity: "error",
		Screen:   name,
		Path:     rel,
		Message:  fmt.Sprintf("screen %q modified %s in %s relative to committed base ref %s", name, strings.Join(changed, ", "), sourceLabel, shortSHA(baseSHA)),
	}}
}

func equalStringMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || strings.TrimSpace(v) != strings.TrimSpace(bv) {
			return false
		}
	}
	return true
}

func wcagWeakened(base, cur *WCAGScreenConfig) bool {
	if cur == nil {
		return true
	}
	if wcagLevelRank(cur.Level) < wcagLevelRank(base.Level) {
		return true
	}
	if len(cur.Regions) < len(base.Regions) || !reflect.DeepEqual(base.Regions, cur.Regions) {
		return true
	}
	if len(cur.Exceptions) > len(base.Exceptions) || !reflect.DeepEqual(base.Exceptions, cur.Exceptions) {
		return true
	}
	return false
}

func wcagLevelRank(level string) int {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case WCAGLevelAAA:
		return 2
	case "", WCAGLevelAA:
		return 1
	default:
		return 0
	}
}

func applyBaseManifestAnchors(baseManifest, wtManifest *ScreensManifest) *ScreensManifest {
	if wtManifest == nil {
		return baseManifest
	}
	if baseManifest == nil {
		return stripUnanchoredMasks(wtManifest)
	}
	out := *wtManifest
	if baseManifest.BaseURL != "" {
		out.BaseURL = baseManifest.BaseURL
	}
	if baseManifest.Thresholds.MinSimilarity > out.Thresholds.MinSimilarity {
		out.Thresholds.MinSimilarity = baseManifest.Thresholds.MinSimilarity
	}
	baseByName := indexScreensByName(baseManifest)
	seen := make(map[string]struct{}, len(wtManifest.Screens))
	out.Screens = make([]ScreenSpec, 0, len(wtManifest.Screens)+len(baseManifest.Screens))
	for i := range wtManifest.Screens {
		s := anchorScreenFromBase(&wtManifest.Screens[i], baseByName[wtManifest.Screens[i].Name])
		seen[s.Name] = struct{}{}
		out.Screens = append(out.Screens, s)
	}
	for i := range baseManifest.Screens {
		if _, ok := seen[baseManifest.Screens[i].Name]; !ok {
			out.Screens = append(out.Screens, baseManifest.Screens[i])
		}
	}
	return &out
}

func stripUnanchoredMasks(wtManifest *ScreensManifest) *ScreensManifest {
	out := *wtManifest
	out.Screens = make([]ScreenSpec, len(wtManifest.Screens))
	for i := range wtManifest.Screens {
		s := wtManifest.Screens[i]
		s.Masks = nil
		out.Screens[i] = s
	}
	return &out
}

func anchorScreenFromBase(src, bs *ScreenSpec) ScreenSpec {
	s := *src
	if bs == nil {
		s.Masks = nil
		return s
	}
	s.Route = bs.Route
	s.URL = bs.URL
	s.Modes = append([]string(nil), bs.Modes...)
	s.References = cloneStringMap(bs.References)
	s.Masks = append([]MaskSpec(nil), bs.Masks...)
	if bs.WCAG != nil {
		s.WCAG = bs.WCAG
	}
	return s
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func indexScreensByName(m *ScreensManifest) map[string]*ScreenSpec {
	idx := make(map[string]*ScreenSpec, len(m.Screens))
	for i := range m.Screens {
		idx[m.Screens[i].Name] = &m.Screens[i]
	}
	return idx
}

func normalizeMasks(masks []MaskSpec) []MaskSpec {
	if len(masks) == 0 {
		return nil
	}
	out := make([]MaskSpec, len(masks))
	for i, m := range masks {
		out[i] = MaskSpec{
			Region:   append([]int(nil), m.Region...),
			Reason:   strings.TrimSpace(m.Reason),
			Type:     strings.TrimSpace(m.Type),
			Decision: strings.TrimSpace(m.Decision),
		}
	}
	return out
}

func parseScreensManifest(data []byte) (*ScreensManifest, error) {
	var m ScreensManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Thresholds.MinSimilarity == 0 {
		m.Thresholds.MinSimilarity = DefaultSimilarityThreshold
	}
	if m.Thresholds.MinSimilarity > 1 && m.Thresholds.MinSimilarity <= 100 {
		// Support percentage form (e.g. 95 -> 0.95) as shown in docs/verificacao-visual.md.
		m.Thresholds.MinSimilarity /= 100.0
	}
	return &m, nil
}

// deduplicateFindings preserves order while removing identical findings.
func deduplicateFindings(in []VisualFinding) []VisualFinding {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[VisualFinding]struct{}, len(in))
	out := make([]VisualFinding, 0, len(in))
	for _, f := range in {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}
