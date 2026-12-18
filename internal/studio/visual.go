package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// VisualManifestScreen mirrors the subset of .toolbelt/screens.yaml needed by Studio.
type VisualManifestScreen struct {
	Name       string            `yaml:"name" json:"name"`
	Route      string            `yaml:"route" json:"route"`
	URL        string            `yaml:"url" json:"url"`
	Modes      []string          `yaml:"modes" json:"modes"`
	Viewport   []int             `yaml:"viewport" json:"viewport"`
	References map[string]string `yaml:"references" json:"references"`
}

// VisualManifest represents .toolbelt/screens.yaml on disk.
type VisualManifest struct {
	Version    int                    `yaml:"version" json:"version"`
	BaseURL    string                 `yaml:"base_url" json:"base_url"`
	Screens    []VisualManifestScreen `yaml:"screens" json:"screens"`
	Thresholds struct {
		MinSimilarity float64 `yaml:"min_similarity" json:"min_similarity"`
	} `yaml:"thresholds" json:"thresholds"`
}

// VisualSnapshot is returned by GET /api/visual and POST /api/visual/capture.
type VisualSnapshot struct {
	ManifestPath string          `json:"manifest_path"`
	HasManifest  bool            `json:"has_manifest"`
	Manifest     *VisualManifest `json:"manifest,omitempty"`
	Report       json.RawMessage `json:"report,omitempty"`
	RawOutput    string          `json:"raw_output,omitempty"`
	Command      *CommandEntry   `json:"command,omitempty"`
}

// LoadVisualManifest reads .toolbelt/screens.yaml if present.
func LoadVisualManifest(workDir string) (*VisualManifest, bool, error) {
	path := filepath.Join(workDir, ".toolbelt", "screens.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var m VisualManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, true, fmt.Errorf("parsing .toolbelt/screens.yaml: %w", err)
	}
	return &m, true, nil
}

// CaptureVisual runs `tb verify run --ruler visual --worktree --json` through Runner.
func CaptureVisual(ctx context.Context, runner *Runner) VisualSnapshot {
	manifest, hasManifest, _ := LoadVisualManifest(runner.WorkDir)
	res := runner.Run(ctx, "verify", "run", "--ruler", "visual", "--worktree", "--json")

	snap := VisualSnapshot{
		ManifestPath: ".toolbelt/screens.yaml",
		HasManifest:  hasManifest,
		Manifest:     manifest,
		Command:      &res.Entry,
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if json.Valid([]byte(trimmed)) {
		snap.Report = json.RawMessage(trimmed)
	} else {
		snap.RawOutput = firstNonEmpty(trimmed, strings.TrimSpace(res.Stderr))
	}
	return snap
}

// SafeVisualImagePath validates that a requested screenshot image path stays
// inside workDir and has an allowed raster image extension.
func SafeVisualImagePath(workDir, rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" || filepath.IsAbs(trimmed) || !filepath.IsLocal(filepath.FromSlash(trimmed)) {
		return "", fmt.Errorf("invalid image path %q", rel)
	}
	clean := filepath.ToSlash(filepath.Clean(trimmed))
	ext := strings.ToLower(filepath.Ext(clean))
	if ext != ".png" && ext != ".webp" && ext != ".jpg" && ext != ".jpeg" {
		return "", fmt.Errorf("unsupported image extension %q", ext)
	}
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	absTarget := filepath.Join(absRoot, filepath.FromSlash(clean))
	if pathEscapesRoot(absRoot, absTarget) {
		return "", fmt.Errorf("image path escapes repository root")
	}
	if err := rejectSymlinkEscape(absRoot, absTarget); err != nil {
		return "", err
	}
	return absTarget, nil
}
