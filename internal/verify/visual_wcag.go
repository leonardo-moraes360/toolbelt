package verify

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// WCAG 2.2 conformance levels and element kinds.
const (
	WCAGLevelAA  = "AA"
	WCAGLevelAAA = "AAA"

	WCAGTypeTextNormal  = "text_normal"
	WCAGTypeTextLarge   = "text_large"
	WCAGTypeUIControl   = "ui_control"
	WCAGTypeUIComponent = "ui_component"
	WCAGTypeGraphic     = "graphic"

	// WCAG 2.2 contrast thresholds (SC 1.4.3, 1.4.6, 1.4.11).
	WCAGAANormalText  = 4.5
	WCAGAALargeText   = 3.0
	WCAGAAUIControl   = 3.0
	WCAGAAANormalText = 7.0
	WCAGAAALargeText  = 4.5
)

// WCAGScreenConfig configures WCAG 2.2 contrast auditing for a screen in screens.yaml.
type WCAGScreenConfig struct {
	Level      string          `yaml:"level,omitempty" json:"level,omitempty"`
	Regions    []WCAGRegion    `yaml:"regions,omitempty" json:"regions,omitempty"`
	Exceptions []WCAGException `yaml:"exceptions,omitempty" json:"exceptions,omitempty"`
}

// WCAGRegion declares an image region to audit for WCAG 2.2 contrast.
type WCAGRegion struct {
	Name             string `yaml:"name,omitempty" json:"name,omitempty"`
	Element          string `yaml:"element,omitempty" json:"element,omitempty"`
	Selector         string `yaml:"selector,omitempty" json:"selector,omitempty"`
	Region           []int  `yaml:"region,omitempty" json:"region,omitempty"`
	ForegroundRegion []int  `yaml:"foreground_region,omitempty" json:"foreground_region,omitempty"`
	BackgroundRegion []int  `yaml:"background_region,omitempty" json:"background_region,omitempty"`
	Type             string `yaml:"type,omitempty" json:"type,omitempty"`
	Level            string `yaml:"level,omitempty" json:"level,omitempty"`
}

// WCAGException exempts a documented decorative/non-informative element.
type WCAGException struct {
	Selector string `yaml:"selector,omitempty" json:"selector,omitempty"`
	Name     string `yaml:"name,omitempty" json:"name,omitempty"`
	Reason   string `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// WCAGCheckResult is the deterministic outcome for one audited WCAG region.
type WCAGCheckResult struct {
	Element    string  `json:"element"`
	Selector   string  `json:"selector,omitempty"`
	Region     []int   `json:"region,omitempty"`
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Contrast   float64 `json:"contrast"`
	Required   float64 `json:"required"`
	Type       string  `json:"type"`
	Level      string  `json:"level"`
	Passed     bool    `json:"passed"`
}

// WCAGViolation reports a failing WCAG 2.2 contrast audit finding.
type WCAGViolation struct {
	Screen     string  `json:"screen,omitempty"`
	Mode       string  `json:"mode,omitempty"`
	Element    string  `json:"element"`
	Selector   string  `json:"selector,omitempty"`
	Region     []int   `json:"region,omitempty"`
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Contrast   float64 `json:"contrast"`
	Required   float64 `json:"required"`
	Type       string  `json:"type"`
	Level      string  `json:"level"`
	Message    string  `json:"message"`
}

// RelativeLuminance returns the WCAG 2.2 relative luminance in [0, 1] for an sRGB color.
func RelativeLuminance(c color.Color) float64 {
	nrgba := color.NRGBAModel.Convert(c).(color.NRGBA)
	r := linearizeSRGB(nrgba.R)
	g := linearizeSRGB(nrgba.G)
	b := linearizeSRGB(nrgba.B)
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func linearizeSRGB(channel uint8) float64 {
	srgb := float64(channel) / 255.0
	if srgb <= 0.04045 {
		return srgb / 12.92
	}
	return math.Pow((srgb+0.055)/1.055, 2.4)
}

// ContrastRatio returns the WCAG 2.2 contrast ratio in [1, 21] between two colors.
func ContrastRatio(a, b color.Color) float64 {
	la := RelativeLuminance(a)
	lb := RelativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// WCAGRequiredContrast returns the minimum contrast ratio required by WCAG 2.2
// for the given conformance level (AA or AAA) and element type.
func WCAGRequiredContrast(level, kind string) (float64, error) {
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl == "" {
		lvl = WCAGLevelAA
	}
	if lvl != WCAGLevelAA && lvl != WCAGLevelAAA {
		return 0, fmt.Errorf("invalid WCAG level %q (want AA or AAA)", level)
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		k = WCAGTypeTextNormal
	}
	switch k {
	case WCAGTypeTextNormal:
		if lvl == WCAGLevelAAA {
			return WCAGAAANormalText, nil
		}
		return WCAGAANormalText, nil
	case WCAGTypeTextLarge:
		if lvl == WCAGLevelAAA {
			return WCAGAAALargeText, nil
		}
		return WCAGAALargeText, nil
	case WCAGTypeUIControl, WCAGTypeUIComponent, WCAGTypeGraphic:
		return WCAGAAUIControl, nil
	default:
		return 0, fmt.Errorf("invalid WCAG element type %q (want text_normal, text_large, ui_control, ui_component, or graphic)", kind)
	}
}

// FormatHexColor formats a color as an uppercase #RRGGBB hex string.
func FormatHexColor(c color.Color) string {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return fmt.Sprintf("#%02X%02X%02X", n.R, n.G, n.B)
}

// AuditPNGContrast loads a PNG file in pure Go and audits all declared WCAG regions.
func AuditPNGContrast(pngPath, screen, mode string, cfg *WCAGScreenConfig) ([]WCAGCheckResult, []WCAGViolation, error) {
	if cfg == nil || len(cfg.Regions) == 0 {
		return nil, nil, nil
	}
	img, err := decodePNG(pngPath)
	if err != nil {
		return nil, nil, err
	}
	return AuditImageContrast(img, screen, mode, cfg)
}

// AuditImageContrast audits all declared WCAG regions on an in-memory image.
func AuditImageContrast(img image.Image, screen, mode string, cfg *WCAGScreenConfig) ([]WCAGCheckResult, []WCAGViolation, error) {
	if cfg == nil || len(cfg.Regions) == 0 {
		return nil, nil, nil
	}
	if img == nil {
		return nil, nil, fmt.Errorf("wcag contrast audit: nil image")
	}
	defaultLevel := strings.ToUpper(strings.TrimSpace(cfg.Level))
	if defaultLevel == "" {
		defaultLevel = WCAGLevelAA
	}
	results := make([]WCAGCheckResult, 0, len(cfg.Regions))
	var violations []WCAGViolation
	for i := range cfg.Regions {
		reg := &cfg.Regions[i]
		if wcagRegionExempt(reg, cfg.Exceptions) {
			continue
		}
		res, viol, err := auditSingleWCAGRegion(img, screen, mode, i, reg, defaultLevel)
		if err != nil {
			return nil, nil, err
		}
		results = append(results, res)
		if viol != nil {
			violations = append(violations, *viol)
		}
	}
	return results, violations, nil
}

func wcagRegionExempt(reg *WCAGRegion, exceptions []WCAGException) bool {
	for _, ex := range exceptions {
		if ex.Selector != "" && reg.Selector != "" && ex.Selector == reg.Selector {
			return true
		}
		if ex.Name != "" && (reg.Name == ex.Name || reg.Element == ex.Name) {
			return true
		}
	}
	return false
}

func auditSingleWCAGRegion(img image.Image, screen, mode string, idx int, reg *WCAGRegion, defaultLevel string) (WCAGCheckResult, *WCAGViolation, error) {
	level := strings.ToUpper(strings.TrimSpace(reg.Level))
	if level == "" {
		level = defaultLevel
	}
	kind := strings.ToLower(strings.TrimSpace(reg.Type))
	if kind == "" {
		kind = WCAGTypeTextNormal
	}
	required, err := WCAGRequiredContrast(level, kind)
	if err != nil {
		return WCAGCheckResult{}, nil, fmt.Errorf("wcag region[%d]: %w", idx, err)
	}
	fg, bg, err := sampleRegionColors(img, idx, reg)
	if err != nil {
		return WCAGCheckResult{}, nil, err
	}
	ratio := ContrastRatio(fg, bg)
	rounded := math.Round(ratio*100) / 100
	passed := ratio >= required-1e-9

	elem := wcagElementLabel(reg, idx)
	fgHex, bgHex := FormatHexColor(fg), FormatHexColor(bg)
	res := WCAGCheckResult{
		Element:    elem,
		Selector:   reg.Selector,
		Region:     append([]int(nil), reg.Region...),
		Foreground: fgHex,
		Background: bgHex,
		Contrast:   rounded,
		Required:   required,
		Type:       kind,
		Level:      level,
		Passed:     passed,
	}
	if passed {
		return res, nil, nil
	}
	viol := &WCAGViolation{
		Screen:     screen,
		Mode:       mode,
		Element:    elem,
		Selector:   reg.Selector,
		Region:     append([]int(nil), reg.Region...),
		Foreground: fgHex,
		Background: bgHex,
		Contrast:   rounded,
		Required:   required,
		Type:       kind,
		Level:      level,
		Message: fmt.Sprintf("WCAG 2.2 %s (%s) contrast %.2f:1 below required %.1f:1 for %s (fg %s on bg %s)",
			level, kind, rounded, required, elem, fgHex, bgHex),
	}
	return res, viol, nil
}

func wcagElementLabel(reg *WCAGRegion, idx int) string {
	switch {
	case strings.TrimSpace(reg.Element) != "":
		return strings.TrimSpace(reg.Element)
	case strings.TrimSpace(reg.Name) != "":
		return strings.TrimSpace(reg.Name)
	case strings.TrimSpace(reg.Selector) != "":
		return strings.TrimSpace(reg.Selector)
	default:
		return fmt.Sprintf("region[%d]", idx)
	}
}

func sampleRegionColors(img image.Image, idx int, reg *WCAGRegion) (fg, bg color.NRGBA, err error) {
	if len(reg.ForegroundRegion) > 0 || len(reg.BackgroundRegion) > 0 {
		fgRect, err := parseImageRect(img.Bounds(), reg.ForegroundRegion, fmt.Sprintf("wcag region[%d].foreground_region", idx))
		if err != nil {
			return color.NRGBA{}, color.NRGBA{}, err
		}
		bgRect, err := parseImageRect(img.Bounds(), reg.BackgroundRegion, fmt.Sprintf("wcag region[%d].background_region", idx))
		if err != nil {
			return color.NRGBA{}, color.NRGBA{}, err
		}
		return dominantColor(img, fgRect), dominantColor(img, bgRect), nil
	}
	rect, err := parseImageRect(img.Bounds(), reg.Region, fmt.Sprintf("wcag region[%d].region", idx))
	if err != nil {
		return color.NRGBA{}, color.NRGBA{}, err
	}
	return extractForegroundAndBackground(img, rect), dominantColor(img, rect), nil
}

func parseImageRect(bounds image.Rectangle, coords []int, label string) (image.Rectangle, error) {
	if len(coords) != 4 {
		return image.Rectangle{}, fmt.Errorf("%s must have 4 integers [x, y, width, height]", label)
	}
	x, y, w, h := coords[0], coords[1], coords[2], coords[3]
	if x < 0 || y < 0 || w <= 0 || h <= 0 {
		return image.Rectangle{}, fmt.Errorf("%s %v must have x>=0, y>=0, width>0, height>0", label, coords)
	}
	r := image.Rect(bounds.Min.X+x, bounds.Min.Y+y, bounds.Min.X+x+w, bounds.Min.Y+y+h)
	if !r.In(bounds) {
		return image.Rectangle{}, fmt.Errorf("%s %v exceeds image bounds %dx%d", label, coords, bounds.Dx(), bounds.Dy())
	}
	return r, nil
}

func packRGB(c color.NRGBA) uint32 {
	return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

func unpackRGB(v uint32) color.NRGBA {
	return color.NRGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 255,
	}
}

func colorHistogram(img image.Image, rect image.Rectangle) (hist map[uint32]int, bgKey uint32) {
	hist = make(map[uint32]int)
	bestCount := -1
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			k := packRGB(c)
			hist[k]++
			cnt := hist[k]
			if cnt > bestCount || (cnt == bestCount && k < bgKey) {
				bestCount = cnt
				bgKey = k
			}
		}
	}
	return hist, bgKey
}

func dominantColor(img image.Image, rect image.Rectangle) color.NRGBA {
	_, bgKey := colorHistogram(img, rect)
	return unpackRGB(bgKey)
}

// extractForegroundAndBackground finds the true foreground color against the
// dominant background color in rect. Because anti-aliasing interpolates
// linearly between foreground ink and background, anti-aliased fringe pixels
// lie strictly between them in luminance; selecting the highest-contrast
// supported non-background color recovers the ink color deterministically.
func extractForegroundAndBackground(img image.Image, rect image.Rectangle) color.NRGBA {
	hist, bgKey := colorHistogram(img, rect)
	bg := unpackRGB(bgKey)
	if len(hist) <= 1 {
		return bg
	}
	nonBgPixels := 0
	for k, cnt := range hist {
		if k != bgKey {
			nonBgPixels += cnt
		}
	}
	minSupport := nonBgPixels / 100
	if minSupport < 1 {
		minSupport = 1
	}
	fgKey, found := pickMaxContrastColor(hist, bgKey, bg, minSupport)
	if !found {
		fgKey, _ = pickMaxContrastColor(hist, bgKey, bg, 1)
	}
	return unpackRGB(fgKey)
}

func pickMaxContrastColor(hist map[uint32]int, bgKey uint32, bg color.NRGBA, minSupport int) (uint32, bool) {
	bestKey := bgKey
	bestContrast := -1.0
	bestCount := -1
	found := false
	for k, cnt := range hist {
		if k == bgKey || cnt < minSupport {
			continue
		}
		ratio := ContrastRatio(unpackRGB(k), bg)
		better := !found ||
			ratio > bestContrast+1e-9 ||
			(math.Abs(ratio-bestContrast) <= 1e-9 && (cnt > bestCount || (cnt == bestCount && k < bestKey)))
		if better {
			bestKey = k
			bestContrast = ratio
			bestCount = cnt
			found = true
		}
	}
	return bestKey, found
}
