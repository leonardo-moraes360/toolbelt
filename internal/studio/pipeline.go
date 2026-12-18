package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ProductStage represents one of the 7 Dual-Track Product Lifecycle stages.
type ProductStage string

const (
	StageDiscovery ProductStage = "discovery"
	StageFraming   ProductStage = "framing"
	StageBacklog   ProductStage = "backlog"
	StageBuild     ProductStage = "build"
	StageQA        ProductStage = "qa"
	StageRollout   ProductStage = "rollout"
	StageLearn     ProductStage = "learn"
	StageKilled    ProductStage = "killed"
)

// PipelineItem is a card displayed in the 5-column Product Pipeline Board.
type PipelineItem struct {
	ID        string   `json:"id"`
	Code      string   `json:"code"`
	Title     string   `json:"title"`
	Stage     string   `json:"stage"`
	Column    string   `json:"column"`
	Track     string   `json:"track"` // "discovery" | "delivery"
	Badge     string   `json:"badge"`
	BadgeTone string   `json:"badge_tone"` // "ok" | "warn" | "err" | "cyan" | "pink" | "muted"
	Summary   string   `json:"summary"`
	Meta      string   `json:"meta,omitempty"`
	KPI       string   `json:"kpi,omitempty"`
	Owner     string   `json:"owner,omitempty"`
	Source    string   `json:"source"` // "vault" | "spec" | "board" | "workspace"
	Path      string   `json:"path,omitempty"`
	Editable  bool     `json:"editable"`
	Tags      []string `json:"tags,omitempty"`
}

// StageSummary counts items in each of the 7 Dual-Track lifecycle stages.
type StageSummary struct {
	ID       string `json:"id"`
	Number   string `json:"number"`
	Label    string `json:"label"`
	Subtitle string `json:"subtitle"`
	Track    string `json:"track"`
	Count    int    `json:"count"`
}

// PipelineResponse is returned by GET /api/pipeline.
type PipelineResponse struct {
	Stages  []StageSummary `json:"stages"`
	Items   []PipelineItem `json:"items"`
	Total   int            `json:"total"`
	Command *CommandEntry  `json:"command,omitempty"`
}

// CreatePipelineItemRequest creates a new product note in .toolbelt/vault/.
type CreatePipelineItemRequest struct {
	Title   string `json:"title"`
	Stage   string `json:"stage"`
	Owner   string `json:"owner"`
	KPI     string `json:"kpi"`
	Summary string `json:"summary"`
}

// MovePipelineItemRequest transitions an editable vault item's product stage.
type MovePipelineItemRequest struct {
	Path  string `json:"path"`
	Stage string `json:"stage"`
}

var reSlugNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// BuildPipeline collects Track 1 (Discovery/Framing/Backlog) from .toolbelt/vault/
// and docs/specs/, and Track 2 (Build/QA/Rollout/Learn) from tb board & workspace.
func BuildPipeline(ctx context.Context, runner *Runner) (*PipelineResponse, error) {
	notes, err := ListVaultNotes(runner.WorkDir)
	if err != nil {
		return nil, err
	}

	var items []PipelineItem
	seen := map[string]bool{}
	for i := range notes {
		item := noteToPipelineItem(&notes[i])
		items = append(items, item)
		seen[notes[i].Path] = true
	}

	items = append(items, readSpecPipelineItems(runner.WorkDir, seen)...)

	boardRes := runner.Run(ctx, "board", "list", "--json")
	items = append(items, parseBoardItems(boardRes.Stdout)...)

	wsRes := runner.Run(ctx, "workspace", "list", "--json")
	items = append(items, parseWorkspaceItems(wsRes.Stdout)...)

	stages := buildStageSummaries(items)
	return &PipelineResponse{
		Stages:  stages,
		Items:   items,
		Total:   len(items),
		Command: &wsRes.Entry,
	}, nil
}

// CreatePipelineItem writes a new Markdown product item atomically in .toolbelt/vault/.
func CreatePipelineItem(workDir string, req *CreatePipelineItemRequest) (*PipelineItem, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	stage := normalizeStage(req.Stage)
	dir, noteType, prefix := stageDefaults(stage)
	slug := slugify(title)
	if slug == "" {
		slug = fmt.Sprintf("item-%d", time.Now().Unix())
	}
	rel := fmt.Sprintf("%s/%s/%s.md", defaultVaultRelDir, dir, slug)
	abs, clean, err := SafeVaultWritePath(workDir, rel)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(abs); err == nil {
		rel = fmt.Sprintf("%s/%s/%s-%d.md", defaultVaultRelDir, dir, slug, time.Now().Unix()%10000)
		abs, clean, err = SafeVaultWritePath(workDir, rel)
		if err != nil {
			return nil, err
		}
	}

	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = defaultOwnerForStage(stage)
	}
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		summary = "Captured via Toolbelt Studio."
	}
	code := fmt.Sprintf("%s-%02d", prefix, time.Now().Unix()%90+10)
	today := time.Now().UTC().Format("2006-01-02")

	fm := map[string]any{
		"id":      code,
		"title":   title,
		"type":    noteType,
		"stage":   string(stage),
		"owner":   owner,
		"source":  "manual",
		"updated": today,
	}
	if kpi := strings.TrimSpace(req.KPI); kpi != "" {
		fm["kpi"] = kpi
	}
	encodedFM, err := yaml.Marshal(fm)
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.Write(encodedFM)
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s\n\n%s\n", title, summary)

	if err := AtomicWriteFile(abs, []byte(b.String())); err != nil {
		return nil, err
	}
	s, _ := parseNoteContent(clean, b.String(), time.Now().UTC())
	item := noteToPipelineItem(&s)
	return &item, nil
}

// MovePipelineItem updates the stage frontmatter of an existing vault note.
func MovePipelineItem(workDir string, req MovePipelineItemRequest) error {
	stage := normalizeStage(req.Stage)
	return UpdateNoteFrontmatterField(workDir, req.Path, "stage", string(stage))
}

func noteToPipelineItem(n *VaultNoteSummary) PipelineItem {
	stage := inferStageFromNote(n)
	col, track := stageToColumnAndTrack(stage)
	code := n.Front["id"]
	if code == "" {
		_, _, prefix := stageDefaults(stage)
		code = prefix + "-" + strings.ToUpper(truncateStr(n.Name, 8))
	}
	badge, tone := badgeForStage(stage, n.Owner)
	summary := firstNonEmpty(n.Front["summary"], n.KPI, n.Path)
	return PipelineItem{
		ID:        n.Path,
		Code:      code,
		Title:     n.Title,
		Stage:     string(stage),
		Column:    col,
		Track:     track,
		Badge:     badge,
		BadgeTone: tone,
		Summary:   summary,
		Meta:      n.Path,
		KPI:       n.KPI,
		Owner:     n.Owner,
		Source:    "vault",
		Path:      n.Path,
		Editable:  true,
		Tags:      n.Tags,
	}
}

func readSpecPipelineItems(workDir string, seen map[string]bool) []PipelineItem {
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return nil
	}
	specsDir := filepath.Join(absRoot, "docs", "specs")
	entries, err := os.ReadDir(specsDir)
	if err != nil {
		return nil
	}
	var out []PipelineItem
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := "docs/specs/" + e.Name()
		if seen[rel] {
			continue
		}
		fullPath := filepath.Join(specsDir, e.Name())
		if err := rejectSymlinkEscape(absRoot, fullPath); err != nil {
			continue
		}
		raw, _, rerr := readBoundedRegularFile(fullPath)
		if rerr != nil {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".md")
		title := extractTitle(nil, string(raw), stem)
		out = append(out, PipelineItem{
			ID:        rel,
			Code:      "SPEC",
			Title:     title,
			Stage:     string(StageBacklog),
			Column:    "backlog",
			Track:     "discovery",
			Badge:     "Spec",
			BadgeTone: "cyan",
			Summary:   rel,
			Meta:      "docs/specs",
			Source:    "spec",
			Path:      rel,
			Editable:  false,
		})
		if len(out) >= 6 {
			break
		}
	}
	return out
}

type boardJSON struct {
	Running []boardTicket  `json:"running"`
	Ready   []boardTicket  `json:"ready"`
	Blocked []blockedEntry `json:"blocked"`
	Done    []boardTicket  `json:"done"`
	Failed  []boardTicket  `json:"failed"`
}

type blockedEntry struct {
	Ticket    boardTicket `json:"ticket"`
	WaitingOn []string    `json:"waiting_on"`
	Reasons   []string    `json:"reasons"`
}

type boardTicket struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Branch string `json:"branch"`
}

func parseBoardItems(stdout string) []PipelineItem {
	var b boardJSON
	if err := json.Unmarshal([]byte(stdout), &b); err != nil {
		return nil
	}
	var out []PipelineItem
	appendList := func(list []boardTicket, stage ProductStage, badge, tone string) {
		col, track := stageToColumnAndTrack(stage)
		for _, t := range list {
			title := firstNonEmpty(t.Title, t.ID)
			out = append(out, PipelineItem{
				ID:        "board:" + t.ID,
				Code:      t.ID,
				Title:     title,
				Stage:     string(stage),
				Column:    col,
				Track:     track,
				Badge:     badge,
				BadgeTone: tone,
				Summary:   firstNonEmpty(t.Branch, "tb board ticket"),
				Source:    "board",
				Editable:  false,
			})
		}
	}
	appendList(b.Ready, StageBacklog, "Ready", "ok")
	appendList(b.Running, StageBuild, "Build", "cyan")
	for _, blk := range b.Blocked {
		t := blk.Ticket
		title := firstNonEmpty(t.Title, t.ID)
		summary := firstNonEmpty(strings.Join(blk.Reasons, "; "), strings.Join(blk.WaitingOn, ", "), "Blocked ticket")
		out = append(out, PipelineItem{
			ID:        "board:" + t.ID,
			Code:      t.ID,
			Title:     title,
			Stage:     string(StageQA),
			Column:    "build_qa",
			Track:     "delivery",
			Badge:     "Blocked",
			BadgeTone: "warn",
			Summary:   summary,
			Source:    "board",
			Editable:  false,
		})
	}
	appendList(b.Failed, StageQA, "Failed", "err")
	appendList(b.Done, StageRollout, "RC PASS", "ok")
	return out
}

type workspaceJSON struct {
	Workspaces []struct {
		ID      string `json:"id"`
		Branch  string `json:"branch"`
		Path    string `json:"path"`
		BaseRef string `json:"base_ref"`
	} `json:"workspaces"`
}

func parseWorkspaceItems(stdout string) []PipelineItem {
	var w workspaceJSON
	if err := json.Unmarshal([]byte(stdout), &w); err != nil {
		return nil
	}
	var out []PipelineItem
	for _, ws := range w.Workspaces {
		label := firstNonEmpty(ws.Branch, ws.ID, filepath.Base(ws.Path))
		summary := firstNonEmpty(ws.Path, ws.BaseRef)
		out = append(out, PipelineItem{
			ID:        "ws:" + firstNonEmpty(ws.ID, label),
			Code:      "WT",
			Title:     label,
			Stage:     string(StageBuild),
			Column:    "build_qa",
			Track:     "delivery",
			Badge:     "Worktree",
			BadgeTone: "cyan",
			Summary:   summary,
			Source:    "workspace",
			Editable:  false,
		})
	}
	return out
}

func buildStageSummaries(items []PipelineItem) []StageSummary {
	counts := map[string]int{}
	for i := range items {
		counts[items[i].Stage]++
	}
	return []StageSummary{
		{ID: string(StageDiscovery), Number: "01", Label: "Discovery", Subtitle: "Problem & KPIs", Track: "discovery", Count: counts[string(StageDiscovery)]},
		{ID: string(StageFraming), Number: "02", Label: "Framing", Subtitle: "Proto & Go/No-Go", Track: "discovery", Count: counts[string(StageFraming)]},
		{ID: string(StageBacklog), Number: "03", Label: "Backlog", Subtitle: "PRD, DoD & rd.md", Track: "discovery", Count: counts[string(StageBacklog)]},
		{ID: string(StageBuild), Number: "04", Label: "Build", Subtitle: "Prod code & tests", Track: "delivery", Count: counts[string(StageBuild)]},
		{ID: string(StageQA), Number: "05", Label: "QA & Sec", Subtitle: "tb stack & WCAG", Track: "delivery", Count: counts[string(StageQA)]},
		{ID: string(StageRollout), Number: "06", Label: "Rollout", Subtitle: "Canary & rollback", Track: "delivery", Count: counts[string(StageRollout)]},
		{ID: string(StageLearn), Number: "07", Label: "Learn", Subtitle: "Scale, tweak, kill", Track: "delivery", Count: counts[string(StageLearn)] + counts[string(StageKilled)]},
	}
}

func normalizeStage(raw string) ProductStage {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "discovery", "idea", "opportunity":
		return StageDiscovery
	case "framing", "proto", "prototype":
		return StageFraming
	case "backlog", "prd", "spec", "refinement":
		return StageBacklog
	case "build", "implement":
		return StageBuild
	case "qa", "verify", "security":
		return StageQA
	case "rollout", "release", "deploy":
		return StageRollout
	case "learn", "post-deploy", "outcome":
		return StageLearn
	case "killed", "kill":
		return StageKilled
	default:
		return StageDiscovery
	}
}

func inferStageFromNote(n *VaultNoteSummary) ProductStage {
	if n.Stage != "" {
		return normalizeStage(n.Stage)
	}
	if n.Path == "rd.md" {
		return StageBacklog
	}
	switch strings.ToLower(n.Type) {
	case "prototype", "experiment", "framing":
		return StageFraming
	case "prd", "spec", "spec-brief", "story":
		return StageBacklog
	case "release", "rollout":
		return StageRollout
	case "learning", "outcome", "retro":
		return StageLearn
	default:
		return StageDiscovery
	}
}

func stageToColumnAndTrack(s ProductStage) (column, track string) {
	switch s {
	case StageDiscovery:
		return "discovery", "discovery"
	case StageFraming:
		return "framing", "discovery"
	case StageBacklog:
		return "backlog", "discovery"
	case StageBuild, StageQA:
		return "build_qa", "delivery"
	default:
		return "rollout_learn", "delivery"
	}
}

func stageDefaults(s ProductStage) (dir, noteType, prefix string) {
	switch s {
	case StageFraming:
		return "prototypes", "prototype", "PROTO"
	case StageBacklog:
		return "specs", "prd", "PRD"
	case StageBuild, StageQA:
		return "delivery", "story", "US"
	case StageRollout:
		return "releases", "rollout", "REL"
	case StageLearn, StageKilled:
		return "learnings", "learning", "OUT"
	default:
		return "hypotheses", "hypothesis", "OPP"
	}
}

func defaultOwnerForStage(s ProductStage) string {
	switch s {
	case StageDiscovery:
		return "PM"
	case StageFraming:
		return "Builder"
	case StageBacklog:
		return "PO"
	case StageBuild, StageQA:
		return "Eng"
	default:
		return "PM/PO"
	}
}

func badgeForStage(s ProductStage, owner string) (label, tone string) {
	switch s {
	case StageFraming:
		return "Go?", "ok"
	case StageBacklog:
		return "Ready", "ok"
	case StageBuild:
		return "Build", "cyan"
	case StageQA:
		return "QA", "warn"
	case StageRollout:
		return "Canary", "ok"
	case StageKilled:
		return "Kill", "err"
	case StageLearn:
		return "Learn", "cyan"
	default:
		return firstNonEmpty(owner, "PM"), "pink"
	}
}

func slugify(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	slug := strings.Trim(reSlugNonAlnum.ReplaceAllString(lower, "-"), "-")
	if len(slug) > 48 {
		slug = strings.TrimRight(slug[:48], "-")
	}
	return slug
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
