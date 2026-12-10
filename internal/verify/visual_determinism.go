package verify

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
)

const (
	// DefaultDeterminismPath is the canonical determinism config path
	// documented in docs/verificacao-visual.md.
	DefaultDeterminismPath = ".toolbelt/determinism.yaml"
	// AltDeterminismPath is the visual-scoped fallback path.
	AltDeterminismPath = ".toolbelt/visual/determinism.yaml"

	// DefaultMaxMaskCoverage caps masked viewport area at 10% (docs/verificacao-visual.md).
	DefaultMaxMaskCoverage = 0.10
	// HardMaxMaskCoverage is the absolute ceiling even if configured higher.
	HardMaxMaskCoverage = 0.25

	defaultVisualWidth  = 1280
	defaultVisualHeight = 720
	maxVisualWidth      = 7680
	maxVisualHeight     = 4320
	maxVisualDPR        = 4.0
	maxWaitForIdle      = 30 * time.Second
)

var (
	reTimezone = regexp.MustCompile(`^[A-Za-z0-9_/+.-]{1,64}$`)
	reLocale   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	reEnvKey   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// blockedDeterminismEnvKeys cannot be set from determinism.yaml because they
// control process execution, dynamic linking, host paths, proxies or toolbelt itself.
var blockedDeterminismEnvKeys = map[string]struct{}{
	"PATH": {}, "HOME": {}, "USER": {}, "LOGNAME": {}, "SHELL": {}, "PWD": {}, "OLDPWD": {},
	"TMPDIR": {}, "TMP": {}, "TEMP": {}, "IFS": {}, "ENV": {}, "BASH_ENV": {},
	"SHELLOPTS": {}, "PS4": {}, "LD_PRELOAD": {}, "LD_LIBRARY_PATH": {}, "LD_AUDIT": {},
	"NODE_OPTIONS": {}, "PYTHONPATH": {}, "PYTHONHOME": {}, "PYTHONSTARTUP": {},
	"GOPATH": {}, "GOROOT": {}, "GOCACHE": {}, "GOMODCACHE": {}, "GOFLAGS": {},
	"HTTP_PROXY": {}, "HTTPS_PROXY": {}, "ALL_PROXY": {}, "NO_PROXY": {},
	"http_proxy": {}, "https_proxy": {}, "all_proxy": {}, "no_proxy": {},
	"SSL_CERT_FILE": {}, "SSL_CERT_DIR": {}, "CURL_CA_BUNDLE": {}, "REQUESTS_CA_BUNDLE": {},
}

var blockedDeterminismEnvPrefixes = []string{
	"LD_", "DYLD_", "XDG_", "TB_", "GIT_", "BASH_FUNC_",
}

// VisualDeterminism is the resolved, validated deterministic visual configuration.
type VisualDeterminism struct {
	Viewport            [2]int
	DPR                 float64
	Timezone            string
	Locale              string
	FrozenClock         string
	DisableAnimations   bool
	HideScrollbars      bool
	Seed                *int
	WaitForIdle         string
	WaitForIdleDuration time.Duration
	MaxMaskCoverage     float64
	Env                 map[string]string
	Source              string
	SourcePath          string
}

// VisualDeterminismSummary is emitted in VisualReport JSON (never includes secret values).
type VisualDeterminismSummary struct {
	Source            string   `json:"source,omitempty"`
	Path              string   `json:"path,omitempty"`
	Viewport          []int    `json:"viewport,omitempty"`
	DPR               float64  `json:"dpr,omitempty"`
	Timezone          string   `json:"timezone,omitempty"`
	Locale            string   `json:"locale,omitempty"`
	FrozenClock       string   `json:"frozen_clock,omitempty"`
	DisableAnimations bool     `json:"disable_animations,omitempty"`
	HideScrollbars    *bool    `json:"hide_scrollbars,omitempty"`
	Seed              *int     `json:"seed,omitempty"`
	WaitForIdle       string   `json:"wait_for_idle,omitempty"`
	MaxMaskCoverage   float64  `json:"max_mask_coverage,omitempty"`
	EnvKeys           []string `json:"env_keys,omitempty"`
}

// Summary converts VisualDeterminism to its JSON-safe report summary.
func (d *VisualDeterminism) Summary() *VisualDeterminismSummary {
	if d == nil || d.Source == "" {
		return nil
	}
	hs := d.HideScrollbars
	s := &VisualDeterminismSummary{
		Source:            d.Source,
		Path:              d.SourcePath,
		DPR:               d.DPR,
		Timezone:          d.Timezone,
		Locale:            d.Locale,
		FrozenClock:       d.FrozenClock,
		DisableAnimations: d.DisableAnimations,
		HideScrollbars:    &hs,
		Seed:              d.Seed,
		WaitForIdle:       d.WaitForIdle,
		MaxMaskCoverage:   d.MaxMaskCoverage,
	}
	if d.Viewport[0] > 0 && d.Viewport[1] > 0 {
		s.Viewport = []int{d.Viewport[0], d.Viewport[1]}
	}
	if len(d.Env) > 0 {
		keys := make([]string, 0, len(d.Env))
		for k := range d.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s.EnvKeys = keys
	}
	return s
}

func defaultVisualDeterminism() *VisualDeterminism {
	return &VisualDeterminism{
		Viewport:        [2]int{defaultVisualWidth, defaultVisualHeight},
		DPR:             1.0,
		HideScrollbars:  true,
		MaxMaskCoverage: DefaultMaxMaskCoverage,
	}
}

// determinismYAML accepts both flat keys (viewport, dpr, timezone, locale,
// frozen_clock, disable_animations, hide_scrollbars, seed, wait_for_idle,
// max_mask_coverage, env) and the grouped schema from docs/verificacao-visual.md
// (server, visual, database, network, reference_stability).
type determinismYAML struct {
	Version           int               `yaml:"version"`
	Viewport          []int             `yaml:"viewport"`
	DPR               *float64          `yaml:"dpr"`
	Timezone          string            `yaml:"timezone"`
	Locale            string            `yaml:"locale"`
	FrozenClock       string            `yaml:"frozen_clock"`
	DisableAnimations *bool             `yaml:"disable_animations"`
	HideScrollbars    *bool             `yaml:"hide_scrollbars"`
	Seed              *int              `yaml:"seed"`
	WaitForIdle       string            `yaml:"wait_for_idle"`
	MaxMaskCoverage   *float64          `yaml:"max_mask_coverage"`
	Env               map[string]string `yaml:"env"`

	Server *struct {
		FrozenClock string `yaml:"frozen_clock"`
		Timezone    string `yaml:"timezone"`
		Locale      string `yaml:"locale"`
	} `yaml:"server"`

	Visual *struct {
		Viewport          []int             `yaml:"viewport"`
		DPR               *float64          `yaml:"dpr"`
		Seed              *int              `yaml:"seed"`
		DisableAnimations *bool             `yaml:"disable_animations"`
		HideScrollbars    *bool             `yaml:"hide_scrollbars"`
		WaitForIdle       string            `yaml:"wait_for_idle"`
		MaxMaskCoverage   *float64          `yaml:"max_mask_coverage"`
		Env               map[string]string `yaml:"env"`
	} `yaml:"visual"`

	Database *struct {
		PerAgent bool   `yaml:"per_agent"`
		Prefix   string `yaml:"prefix"`
		SeedFile string `yaml:"seed_file"`
	} `yaml:"database"`

	Network *struct {
		PortAllocation string `yaml:"port_allocation"`
		PortRange      []int  `yaml:"port_range"`
	} `yaml:"network"`

	ReferenceStability *struct {
		Runs    int    `yaml:"runs"`
		MaxDiff string `yaml:"max_diff"`
	} `yaml:"reference_stability"`
}

// ParseVisualDeterminism strictly decodes and validates determinism.yaml bytes.
func ParseVisualDeterminism(data []byte) (*VisualDeterminism, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw determinismYAML
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty determinism.yaml")
		}
		return nil, err
	}
	if raw.Version != 0 && raw.Version != 1 {
		return nil, fmt.Errorf("determinism.yaml version %d unsupported (want 1)", raw.Version)
	}
	det := defaultVisualDeterminism()
	applyDeterminismBlocks(det, &raw)
	if err := validateDeterminism(det); err != nil {
		return nil, err
	}
	return det, nil
}

func applyDeterminismBlocks(det *VisualDeterminism, raw *determinismYAML) {
	if raw.Server != nil {
		setIfNonEmpty(&det.FrozenClock, strings.TrimSpace(raw.Server.FrozenClock))
		setIfNonEmpty(&det.Timezone, strings.TrimSpace(raw.Server.Timezone))
		setIfNonEmpty(&det.Locale, strings.TrimSpace(raw.Server.Locale))
	}
	if raw.Visual != nil {
		applyViewport(det, raw.Visual.Viewport)
		applyFloatPtr(&det.DPR, raw.Visual.DPR)
		applyBoolPtr(&det.DisableAnimations, raw.Visual.DisableAnimations)
		applyBoolPtr(&det.HideScrollbars, raw.Visual.HideScrollbars)
		if raw.Visual.Seed != nil {
			v := *raw.Visual.Seed
			det.Seed = &v
		}
		setIfNonEmpty(&det.WaitForIdle, strings.TrimSpace(raw.Visual.WaitForIdle))
		applyFloatPtr(&det.MaxMaskCoverage, raw.Visual.MaxMaskCoverage)
		det.Env = mergeStringMap(det.Env, raw.Visual.Env)
	}
	// Top-level keys take precedence over nested blocks when both are present.
	applyViewport(det, raw.Viewport)
	applyFloatPtr(&det.DPR, raw.DPR)
	setIfNonEmpty(&det.Timezone, strings.TrimSpace(raw.Timezone))
	setIfNonEmpty(&det.Locale, strings.TrimSpace(raw.Locale))
	setIfNonEmpty(&det.FrozenClock, strings.TrimSpace(raw.FrozenClock))
	applyBoolPtr(&det.DisableAnimations, raw.DisableAnimations)
	applyBoolPtr(&det.HideScrollbars, raw.HideScrollbars)
	if raw.Seed != nil {
		v := *raw.Seed
		det.Seed = &v
	}
	setIfNonEmpty(&det.WaitForIdle, strings.TrimSpace(raw.WaitForIdle))
	applyFloatPtr(&det.MaxMaskCoverage, raw.MaxMaskCoverage)
	det.Env = mergeStringMap(det.Env, raw.Env)
}

func applyViewport(det *VisualDeterminism, vp []int) {
	if len(vp) == 0 {
		return
	}
	if len(vp) == 2 {
		det.Viewport = [2]int{vp[0], vp[1]}
		return
	}
	// Mark invalid length so validateDeterminism rejects it cleanly.
	det.Viewport = [2]int{-1, -1}
}

func applyFloatPtr(dst, src *float64) {
	if src != nil {
		*dst = *src
	}
}

func applyBoolPtr(dst, src *bool) {
	if src != nil {
		*dst = *src
	}
}

func mergeStringMap(dst, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func validateDeterminism(det *VisualDeterminism) error {
	if err := validateDeterminismGeometry(det); err != nil {
		return err
	}
	if err := validateDeterminismClockAndLocale(det); err != nil {
		return err
	}
	return validateDeterminismEnv(det.Env)
}

func validateDeterminismGeometry(det *VisualDeterminism) error {
	if det.Viewport[0] <= 0 || det.Viewport[1] <= 0 || det.Viewport[0] > maxVisualWidth || det.Viewport[1] > maxVisualHeight {
		return fmt.Errorf("determinism viewport %v invalid (want [width, height] within 1..%d x 1..%d)", det.Viewport, maxVisualWidth, maxVisualHeight)
	}
	if math.IsNaN(det.DPR) || math.IsInf(det.DPR, 0) || det.DPR <= 0 || det.DPR > maxVisualDPR {
		return fmt.Errorf("determinism dpr %v invalid (want (0, %.1f])", det.DPR, maxVisualDPR)
	}
	if math.IsNaN(det.MaxMaskCoverage) || math.IsInf(det.MaxMaskCoverage, 0) || det.MaxMaskCoverage <= 0 || det.MaxMaskCoverage > HardMaxMaskCoverage {
		return fmt.Errorf("determinism max_mask_coverage %v invalid (want (0, %.2f])", det.MaxMaskCoverage, HardMaxMaskCoverage)
	}
	return nil
}

func validateDeterminismClockAndLocale(det *VisualDeterminism) error {
	if det.Timezone != "" && !reTimezone.MatchString(det.Timezone) {
		return fmt.Errorf("determinism timezone %q invalid", det.Timezone)
	}
	if det.Locale != "" && !reLocale.MatchString(det.Locale) {
		return fmt.Errorf("determinism locale %q invalid", det.Locale)
	}
	if det.FrozenClock != "" {
		if _, err := time.Parse(time.RFC3339, det.FrozenClock); err != nil {
			return fmt.Errorf("determinism frozen_clock %q must be RFC3339: %w", det.FrozenClock, err)
		}
	}
	if det.WaitForIdle != "" {
		d, err := time.ParseDuration(det.WaitForIdle)
		if err != nil || d < 0 || d > maxWaitForIdle {
			return fmt.Errorf("determinism wait_for_idle %q invalid (want duration in [0, %s])", det.WaitForIdle, maxWaitForIdle)
		}
		det.WaitForIdleDuration = d
	}
	return nil
}

func validateDeterminismEnv(env map[string]string) error {
	for k, v := range env {
		if !reEnvKey.MatchString(k) {
			return fmt.Errorf("determinism env key %q invalid (want [A-Za-z_][A-Za-z0-9_]*)", k)
		}
		if execenv.IsSecret(k) {
			return fmt.Errorf("determinism env key %q refused: secret-looking variables are not allowed in determinism.yaml", k)
		}
		if isBlockedDeterminismEnvKey(k) {
			return fmt.Errorf("determinism env key %q refused: reserved runtime variable", k)
		}
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("determinism env value for %q contains NUL byte", k)
		}
	}
	return nil
}

func isBlockedDeterminismEnvKey(k string) bool {
	if _, ok := blockedDeterminismEnvKeys[k]; ok {
		return true
	}
	upper := strings.ToUpper(k)
	if _, ok := blockedDeterminismEnvKeys[upper]; ok {
		return true
	}
	for _, p := range blockedDeterminismEnvPrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	return false
}

// LoadVisualDeterminism loads determinism.yaml anchored to baseSHA when baseSHA
// is non-empty. Uncommitted or unapproved changes in the working tree (or head
// relative to base) are rejected fail-closed via explicit anti-cheat findings.
// When baseSHA is set, explicitPath outside the repository or missing in both
// baseSHA and disk fails closed with an error, and canonical paths committed at
// baseSHA are always audited.
func LoadVisualDeterminism(repoDir, baseSHA, headSHA, explicitPath string, worktree bool) (*VisualDeterminism, []VisualFinding, error) {
	if baseSHA == "" {
		return loadVisualDeterminismDisk(repoDir, explicitPath)
	}
	repoRoot := repoToplevel(repoDir)
	explicitRel, candidates, err := resolveDeterminismCandidates(repoDir, repoRoot, baseSHA, explicitPath)
	if err != nil {
		return nil, nil, err
	}
	chosen, explicitFound, findings, err := auditDeterminismCandidates(repoRoot, baseSHA, headSHA, explicitRel, candidates, worktree)
	if err != nil {
		return nil, nil, err
	}
	if explicitRel != "" && !explicitFound && len(findings) == 0 {
		return nil, nil, fmt.Errorf("determinism config %s: %w", explicitPath, os.ErrNotExist)
	}
	if chosen == nil {
		chosen = defaultVisualDeterminism()
	}
	return chosen, deduplicateFindings(findings), nil
}

func auditDeterminismCandidates(repoRoot, baseSHA, headSHA, explicitRel string, candidates []string, worktree bool) (chosen *VisualDeterminism, explicitFound bool, findings []VisualFinding, err error) {
	for _, rel := range candidates {
		det, foundAny, relFindings, loadErr := loadAndAuditDeterminismPath(repoRoot, baseSHA, headSHA, rel, worktree)
		if loadErr != nil {
			return nil, false, nil, loadErr
		}
		findings = append(findings, relFindings...)
		if explicitRel != "" && rel == explicitRel {
			explicitFound = foundAny
			chosen = det
			continue
		}
		if explicitRel == "" && chosen == nil && det != nil {
			chosen = det
		}
	}
	return chosen, explicitFound, findings, nil
}

func resolveDeterminismCandidates(repoDir, repoRoot, baseSHA, explicitPath string) (explicitRel string, candidates []string, err error) {
	canonical := []string{DefaultDeterminismPath, AltDeterminismPath}
	if strings.TrimSpace(explicitPath) == "" {
		return "", canonical, nil
	}
	abs := explicitPath
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(repoDir, abs)
	}
	rel, ok := relInsideRepo(repoRoot, abs)
	if !ok {
		return "", nil, fmt.Errorf("determinism path %q must stay inside the repository when anchored to base ref %s", explicitPath, shortSHA(baseSHA))
	}
	out := []string{rel}
	for _, c := range canonical {
		if c != rel {
			out = append(out, c)
		}
	}
	return rel, out, nil
}

func loadAndAuditDeterminismPath(repoRoot, baseSHA, headSHA, rel string, worktree bool) (det *VisualDeterminism, foundAny bool, findings []VisualFinding, err error) {
	baseData, baseFound, baseSymlink, err := readBaseFile(repoRoot, baseSHA, rel)
	if err != nil {
		return nil, false, nil, err
	}
	if baseSymlink {
		findings = append(findings, VisualFinding{
			Type:     VisualFindingDeterminismSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("symlinked %s at base ref %s is not followed (fail-closed)", rel, shortSHA(baseSHA)),
		})
		return nil, true, findings, nil
	}

	if baseFound {
		det, err = ParseVisualDeterminism(baseData)
		if err != nil {
			return nil, true, nil, fmt.Errorf("%s malformed at base %s: %w", rel, shortSHA(baseSHA), err)
		}
		det.Source = "base"
		det.SourcePath = rel
	}

	tamperFinding, wtFound, err := auditDeterminismTamper(repoRoot, baseSHA, headSHA, rel, baseData, baseFound, worktree)
	if err != nil {
		return nil, baseFound || wtFound, nil, err
	}
	if tamperFinding != nil {
		findings = append(findings, *tamperFinding)
	}
	return det, baseFound || wtFound, findings, nil
}

func auditDeterminismTamper(repoRoot, baseSHA, headSHA, rel string, baseData []byte, baseFound, worktree bool) (*VisualFinding, bool, error) {
	wtPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
	if fi, err := os.Lstat(wtPath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return &VisualFinding{
			Type:     VisualFindingDeterminismSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("working tree %s is a symlink (fail-closed)", rel),
		}, true, nil
	}
	wtData, wtErr := os.ReadFile(wtPath)
	wtFound := wtErr == nil
	if wtErr != nil && !errors.Is(wtErr, os.ErrNotExist) {
		return &VisualFinding{
			Type:     VisualFindingDeterminismTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("working tree %s unreadable: %v", rel, wtErr),
		}, true, nil
	}

	if f := compareDeterminismSnapshot(rel, baseSHA, "working tree", baseData, baseFound, wtData, wtFound); f != nil {
		return f, wtFound, nil
	}
	if worktree || headSHA == "" || headSHA == baseSHA {
		return nil, wtFound, nil
	}
	headFinding, err := auditDeterminismHead(repoRoot, baseSHA, headSHA, rel, baseData, baseFound)
	return headFinding, wtFound, err
}

func auditDeterminismHead(repoRoot, baseSHA, headSHA, rel string, baseData []byte, baseFound bool) (*VisualFinding, error) {
	headData, headFound, headSymlink, err := readBaseFile(repoRoot, headSHA, rel)
	if err != nil {
		return nil, err
	}
	if headSymlink {
		return &VisualFinding{
			Type:     VisualFindingDeterminismSymlink,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("head ref %s commits %s as a symlink (fail-closed)", shortSHA(headSHA), rel),
		}, nil
	}
	return compareDeterminismSnapshot(rel, baseSHA, "head ref "+shortSHA(headSHA), baseData, baseFound, headData, headFound), nil
}

func compareDeterminismSnapshot(rel, baseSHA, sourceLabel string, baseData []byte, baseFound bool, curData []byte, curFound bool) *VisualFinding {
	switch {
	case !baseFound && !curFound:
		return nil
	case !baseFound && curFound:
		return &VisualFinding{
			Type:     VisualFindingDeterminismTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("%s added in %s outside committed base ref %s (commit determinism config in base ref first)", rel, sourceLabel, shortSHA(baseSHA)),
		}
	case baseFound && !curFound:
		return &VisualFinding{
			Type:     VisualFindingDeterminismTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("%s deleted in %s relative to committed base ref %s", rel, sourceLabel, shortSHA(baseSHA)),
		}
	case !bytes.Equal(bytes.TrimSpace(baseData), bytes.TrimSpace(curData)):
		return &VisualFinding{
			Type:     VisualFindingDeterminismTampered,
			Severity: "error",
			Path:     rel,
			Message:  fmt.Sprintf("%s modified in %s relative to committed base ref %s (unapproved determinism edits cannot relax the visual ruler)", rel, sourceLabel, shortSHA(baseSHA)),
		}
	default:
		return nil
	}
}

func loadVisualDeterminismDisk(repoDir, explicitPath string) (*VisualDeterminism, []VisualFinding, error) {
	explicit := strings.TrimSpace(explicitPath) != ""
	paths := []string{DefaultDeterminismPath, AltDeterminismPath}
	if explicit {
		paths = []string{explicitPath}
	}
	for _, p := range paths {
		det, findings, found, err := loadDiskDeterminismCandidate(repoDir, p, explicit)
		if err != nil || found {
			return det, findings, err
		}
	}
	return defaultVisualDeterminism(), nil, nil
}

func loadDiskDeterminismCandidate(repoDir, p string, explicit bool) (det *VisualDeterminism, findings []VisualFinding, found bool, err error) {
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(repoDir, filepath.FromSlash(p))
	}
	fi, statErr := os.Lstat(full)
	if errors.Is(statErr, os.ErrNotExist) {
		if explicit {
			return nil, nil, false, fmt.Errorf("determinism config %s: %w", p, statErr)
		}
		return nil, nil, false, nil
	}
	if statErr != nil {
		return nil, nil, false, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, []VisualFinding{{
			Type:     VisualFindingDeterminismSymlink,
			Severity: "error",
			Path:     p,
			Message:  fmt.Sprintf("symlinked determinism config %s is not followed (fail-closed)", p),
		}}, true, nil
	}
	data, readErr := os.ReadFile(full)
	if readErr != nil {
		return nil, nil, false, readErr
	}
	det, parseErr := ParseVisualDeterminism(data)
	if parseErr != nil {
		return nil, nil, false, fmt.Errorf("%s malformed: %w", p, parseErr)
	}
	det.Source = "file"
	det.SourcePath = p
	return det, nil, true, nil
}

// BuildVisualEnv constructs the child process environment for visual capture:
// host variables are filtered via execenv (preserving TrustedEnvPassOnly and
// secret redaction), then base-anchored deterministic overrides are applied.
func BuildVisualEnv(baseEnv, allow, pass []string, det *VisualDeterminism) []string {
	filtered := execenv.Filter(baseEnv, execenv.Options{Allow: allow, Pass: pass})
	if det == nil {
		return filtered
	}
	overrides := deterministicEnvOverrides(det)
	if len(overrides) == 0 {
		return filtered
	}
	out := make([]string, 0, len(filtered)+len(overrides))
	for _, entry := range filtered {
		k, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, replaced := overrides[k]; replaced {
				continue
			}
		}
		out = append(out, entry)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

func deterministicEnvOverrides(det *VisualDeterminism) map[string]string {
	ov := make(map[string]string)
	if det.Timezone != "" {
		ov["TZ"] = det.Timezone
	}
	if det.Locale != "" {
		ov["LANG"] = det.Locale
		ov["LC_ALL"] = det.Locale
	}
	if det.FrozenClock != "" {
		ov["TB_VISUAL_FROZEN_CLOCK"] = det.FrozenClock
	}
	if det.DPR > 0 {
		ov["TB_VISUAL_DPR"] = strconv.FormatFloat(det.DPR, 'f', -1, 64)
	}
	if det.Seed != nil {
		ov["TB_VISUAL_SEED"] = strconv.Itoa(*det.Seed)
	}
	if det.DisableAnimations {
		ov["TB_VISUAL_DISABLE_ANIMATIONS"] = "1"
	}
	for k, v := range det.Env {
		if !execenv.IsSecret(k) && !isBlockedDeterminismEnvKey(k) {
			ov[k] = v
		}
	}
	return ov
}

// BuildBrowserArgs builds deterministic headless Chromium arguments for a screen capture.
func BuildBrowserArgs(det *VisualDeterminism, url, outPath string, width, height int) []string {
	if det == nil {
		det = defaultVisualDeterminism()
	}
	if width <= 0 || height <= 0 {
		width, height = det.Viewport[0], det.Viewport[1]
	}
	if width <= 0 || height <= 0 {
		width, height = defaultVisualWidth, defaultVisualHeight
	}
	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
	}
	if det.HideScrollbars {
		args = append(args, "--hide-scrollbars")
	}
	args = append(args, fmt.Sprintf("--window-size=%d,%d", width, height))
	if det.DPR > 0 {
		args = append(args, fmt.Sprintf("--force-device-scale-factor=%s", strconv.FormatFloat(det.DPR, 'f', -1, 64)))
	}
	if det.Locale != "" {
		args = append(args, "--lang="+det.Locale)
	}
	if det.DisableAnimations {
		args = append(args, "--force-prefers-reduced-motion")
	}
	if det.WaitForIdleDuration > 0 {
		ms := det.WaitForIdleDuration.Milliseconds()
		if ms > 0 {
			args = append(args, fmt.Sprintf("--virtual-time-budget=%d", ms))
		}
	}
	args = append(args, "--screenshot="+outPath, url)
	return args
}

// relInsideRepo returns the slash-normalized path relative to repoRoot if absPath
// lies inside repoRoot.
func relInsideRepo(repoRoot, absPath string) (string, bool) {
	top, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	target, err := filepath.Abs(absPath)
	if err != nil {
		return "", false
	}
	// Resolve parent directory symlinks so non-existent files still map properly.
	if parent, err := filepath.EvalSymlinks(filepath.Dir(target)); err == nil {
		target = filepath.Join(parent, filepath.Base(target))
	}
	rel, err := filepath.Rel(top, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
