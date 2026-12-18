package studio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const maxJSONBodyBytes = 1 << 20 // 1 MiB

var reValidTicketID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Config configures a Toolbelt Studio companion server instance.
type Config struct {
	WorkDir        string
	TBBin          string
	Token          string
	BootstrapToken string
	Port           string
	Assets         fs.FS
}

// Server serves the Layer-2 Toolbelt Studio web UI and local JSON API.
type Server struct {
	cfg     Config
	runner  *Runner
	guard   *securityGuard
	handler http.Handler

	mu            sync.RWMutex
	lastVisual    *VisualSnapshot
	lastReadiness *ReadinessSnapshot
}

// NewServer constructs an authenticated loopback-only Studio HTTP server.
func NewServer(cfg *Config) (*Server, error) {
	if cfg == nil || strings.TrimSpace(cfg.WorkDir) == "" {
		return nil, errors.New("WorkDir is required")
	}
	c := *cfg
	if strings.TrimSpace(c.Token) == "" {
		tok, err := GenerateToken()
		if err != nil {
			return nil, err
		}
		c.Token = tok
	}
	if strings.TrimSpace(c.BootstrapToken) == "" {
		btok, err := GenerateToken()
		if err != nil {
			return nil, err
		}
		c.BootstrapToken = btok
	}
	absDir, err := filepath.Abs(c.WorkDir)
	if err != nil {
		return nil, err
	}
	c.WorkDir = absDir

	s := &Server{
		cfg:    c,
		runner: NewRunner(c.TBBin, absDir),
		guard:  newSecurityGuard(c.Token, c.BootstrapToken, c.Port),
	}
	s.handler = s.guard.wrap(s.routes())
	return s, nil
}

// Handler returns the root http.Handler protected by loopback Host/Origin/token guards.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Token returns the active per-session API authentication token.
func (s *Server) Token() string {
	return s.cfg.Token
}

// BootstrapToken returns the single-use browser bootstrap token.
func (s *Server) BootstrapToken() string {
	return s.cfg.BootstrapToken
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/commands", s.handleCommands)
	mux.HandleFunc("GET /api/pipeline", s.handlePipelineGet)
	mux.HandleFunc("POST /api/pipeline/items", s.handlePipelineCreate)
	mux.HandleFunc("PATCH /api/pipeline/items", s.handlePipelineMove)
	mux.HandleFunc("GET /api/visual", s.handleVisualGet)
	mux.HandleFunc("POST /api/visual/capture", s.handleVisualCapture)
	mux.HandleFunc("GET /api/visual/image", s.handleVisualImage)
	mux.HandleFunc("GET /api/readiness", s.handleReadinessGet)
	mux.HandleFunc("POST /api/readiness/run", s.handleReadinessRun)
	mux.HandleFunc("GET /api/agents", s.handleAgentsGet)
	mux.HandleFunc("POST /api/merge/dry-run", s.handleMergeDryRun)
	mux.HandleFunc("POST /api/merge/execute", s.handleMergeExecute)
	mux.HandleFunc("GET /api/vault", s.handleVaultList)
	mux.HandleFunc("GET /api/vault/note", s.handleVaultNoteGet)
	mux.HandleFunc("PUT /api/vault/note", s.handleVaultNotePut)
	mux.HandleFunc("POST /api/graph/explain", s.handleGraphExplain)

	if s.cfg.Assets != nil {
		mux.Handle("/", http.FileServer(http.FS(s.cfg.Assets)))
	}
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"loopback": true,
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	verRes := s.runner.Run(r.Context(), "version")
	memRes := s.runner.Run(r.Context(), "mem", "check", "--json")

	tbVersion := strings.TrimSpace(strings.Split(verRes.Stdout, "\n")[0])
	if tbVersion == "" {
		tbVersion = "tb (local)"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"repo_name":    filepath.Base(s.cfg.WorkDir),
		"work_dir":     s.cfg.WorkDir,
		"git_branch":   detectGitBranch(r.Context(), s.cfg.WorkDir),
		"tb_version":   tbVersion,
		"tb_available": verRes.ExitCode == 0,
		"bind":         "127.0.0.1",
		"has_rd_md":    fileExists(filepath.Join(s.cfg.WorkDir, "rd.md")),
		"mem_check":    parseRawJSONOrNil(memRes.Stdout),
		"commands":     s.runner.History(),
	})
}

func (s *Server) handleCommands(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"commands": s.runner.History(),
	})
}

func (s *Server) handlePipelineGet(w http.ResponseWriter, r *http.Request) {
	resp, err := BuildPipeline(r.Context(), s.runner)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "pipeline_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePipelineCreate(w http.ResponseWriter, r *http.Request) {
	var req CreatePipelineItemRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	item, err := CreatePipelineItem(s.cfg.WorkDir, &req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handlePipelineMove(w http.ResponseWriter, r *http.Request) {
	var req MovePipelineItemRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := MovePipelineItem(s.cfg.WorkDir, req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "move_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": req.Path, "stage": normalizeStage(req.Stage)})
}

func (s *Server) handleVisualGet(w http.ResponseWriter, _ *http.Request) {
	manifest, hasManifest, err := LoadVisualManifest(s.cfg.WorkDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "manifest_error", err.Error())
		return
	}
	s.mu.RLock()
	last := s.lastVisual
	s.mu.RUnlock()
	if last != nil {
		snap := *last
		snap.Manifest = manifest
		snap.HasManifest = hasManifest
		writeJSON(w, http.StatusOK, snap)
		return
	}
	writeJSON(w, http.StatusOK, VisualSnapshot{
		ManifestPath: ".toolbelt/screens.yaml",
		HasManifest:  hasManifest,
		Manifest:     manifest,
	})
}

func (s *Server) handleVisualCapture(w http.ResponseWriter, r *http.Request) {
	snap := CaptureVisual(r.Context(), s.runner)
	s.mu.Lock()
	s.lastVisual = &snap
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleVisualImage(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	abs, err := SafeVisualImagePath(s.cfg.WorkDir, rel)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_path", err.Error())
		return
	}
	info, err := os.Lstat(abs)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "image file not found")
		return
	}
	if !info.Mode().IsRegular() {
		writeJSONError(w, http.StatusBadRequest, "invalid_file", "target is not a regular image file")
		return
	}
	http.ServeFile(w, r, abs)
}

func (s *Server) handleReadinessGet(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	last := s.lastReadiness
	s.mu.RUnlock()
	if last != nil {
		writeJSON(w, http.StatusOK, last)
		return
	}
	hasTicket := fileExists(filepath.Join(s.cfg.WorkDir, "rd.md"))
	writeJSON(w, http.StatusOK, ReadinessSnapshot{
		HasRun:    false,
		Verdict:   "IDLE",
		HasTicket: hasTicket,
		Markdown:  "Click **Re-run tb stack** to execute local deterministic verification gates (`tb stack verify guard ... --worktree --json`).",
	})
}

func (s *Server) handleReadinessRun(w http.ResponseWriter, r *http.Request) {
	req := ReadinessRequest{Worktree: true}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	snap := RunReadiness(r.Context(), s.runner, req)
	s.mu.Lock()
	s.lastReadiness = &snap
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleAgentsGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var (
		routerRes, wdRes, wsRes, boardRes, busRes RunResult
		wg                                        sync.WaitGroup
	)
	wg.Add(5)
	go func() { defer wg.Done(); routerRes = s.runner.Run(ctx, "router", "status", "--json") }()
	go func() { defer wg.Done(); wdRes = s.runner.Run(ctx, "watchdog", "alerts", "--json") }()
	go func() { defer wg.Done(); wsRes = s.runner.Run(ctx, "workspace", "list", "--json") }()
	go func() { defer wg.Done(); boardRes = s.runner.Run(ctx, "board", "list", "--json") }()
	go func() { defer wg.Done(); busRes = s.runner.Run(ctx, "bus", "tree", "--json") }()
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"router":     parseRawJSONOrString(&routerRes),
		"watchdog":   parseRawJSONOrString(&wdRes),
		"workspaces": parseRawJSONOrString(&wsRes),
		"board":      parseRawJSONOrString(&boardRes),
		"bus_tree":   parseRawJSONOrString(&busRes),
		"command":    busRes.Entry,
	})
}

type mergeRequest struct {
	Tickets []string `json:"tickets"`
	Confirm bool     `json:"confirm,omitempty"`
}

func (s *Server) handleMergeDryRun(w http.ResponseWriter, r *http.Request) {
	var req mergeRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tickets, err := validateTicketArgs(req.Tickets)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_tickets", err.Error())
		return
	}
	args := append([]string{"merge", "--dry-run", "--json", "--"}, tickets...)
	res := s.runner.Run(r.Context(), args...)
	writeJSON(w, http.StatusOK, map[string]any{
		"exit_code": res.ExitCode,
		"result":    parseRawJSONOrString(&res),
		"command":   res.Entry,
	})
}

func (s *Server) handleMergeExecute(w http.ResponseWriter, r *http.Request) {
	var req mergeRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !req.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirmation_required", "explicit human confirmation (confirm: true) is required for atomic tb merge")
		return
	}
	tickets, err := validateTicketArgs(req.Tickets)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_tickets", err.Error())
		return
	}
	args := append([]string{"merge", "--json", "--"}, tickets...)
	res := s.runner.Run(r.Context(), args...)
	writeJSON(w, http.StatusOK, map[string]any{
		"exit_code": res.ExitCode,
		"result":    parseRawJSONOrString(&res),
		"command":   res.Entry,
	})
}

func (s *Server) handleVaultList(w http.ResponseWriter, r *http.Request) {
	notes, err := ListVaultNotes(s.cfg.WorkDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "vault_error", err.Error())
		return
	}
	memCheck := s.runner.Run(r.Context(), "mem", "check", "--json")
	memList := s.runner.Run(r.Context(), "mem", "list", "--json")
	writeJSON(w, http.StatusOK, map[string]any{
		"notes":      notes,
		"mem_check":  parseRawJSONOrNil(memCheck.Stdout),
		"invariants": parseRawJSONOrNil(memList.Stdout),
		"command":    memCheck.Entry,
	})
}

func (s *Server) handleVaultNoteGet(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	detail, err := ReadVaultNote(s.cfg.WorkDir, rel)
	if err != nil {
		status := http.StatusBadRequest
		if os.IsNotExist(err) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, "note_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type vaultNotePutRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (s *Server) handleVaultNotePut(w http.ResponseWriter, r *http.Request) {
	var req vaultNotePutRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	abs, clean, err := SafeVaultWritePath(s.cfg.WorkDir, req.Path)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_path", err.Error())
		return
	}
	if err := AtomicWriteFile(abs, []byte(req.Content)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "write_error", err.Error())
		return
	}
	detail, err := ReadVaultNote(s.cfg.WorkDir, clean)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "read_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type graphExplainRequest struct {
	Symbol string `json:"symbol"`
}

func (s *Server) handleGraphExplain(w http.ResponseWriter, r *http.Request) {
	var req graphExplainRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	sym := strings.TrimSpace(req.Symbol)
	if sym == "" || strings.HasPrefix(sym, "-") {
		writeJSONError(w, http.StatusBadRequest, "invalid_symbol", "valid symbol name is required")
		return
	}
	res := s.runner.RunWithGraph(r.Context(), "graph", "explain", sym, "--json")
	writeJSON(w, http.StatusOK, map[string]any{
		"exit_code": res.ExitCode,
		"result":    parseRawJSONOrString(&res),
		"command":   res.Entry,
	})
}

// ListenAndServe binds strictly to a loopback TCP address and serves Studio.
func ListenAndServe(ctx context.Context, addr string, cfg *Config, onReady func(url string)) error {
	if err := ValidateLoopbackAddr(addr); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if host == "" {
		host = "127.0.0.1"
	}
	c := *cfg
	c.Port = port
	srv, err := NewServer(&c)
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	if onReady != nil {
		onReady("http://" + net.JoinHostPort(host, port) + "/?token=" + srv.BootstrapToken())
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer func() { _ = r.Body.Close() }()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}

func parseRawJSONOrNil(s string) any {
	t := strings.TrimSpace(s)
	if t == "" || !json.Valid([]byte(t)) {
		return nil
	}
	return json.RawMessage(t)
}

func parseRawJSONOrString(res *RunResult) any {
	t := strings.TrimSpace(res.Stdout)
	if t != "" && json.Valid([]byte(t)) {
		return json.RawMessage(t)
	}
	return map[string]any{
		"exit_code": res.ExitCode,
		"output":    firstNonEmpty(t, strings.TrimSpace(res.Stderr)),
	}
}

func validateTicketArgs(tickets []string) ([]string, error) {
	var out []string
	for _, t := range tickets {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if strings.EqualFold(t, "receipts") || !reValidTicketID.MatchString(t) {
			return nil, errors.New("invalid ticket ID: " + t)
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New("at least one done ticket ID is required")
	}
	return out, nil
}

func detectGitBranch(ctx context.Context, workDir string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = workDir
	out, err := cmd.Output()
	if err != nil {
		return "main"
	}
	return firstNonEmpty(strings.TrimSpace(string(out)), "main")
}
