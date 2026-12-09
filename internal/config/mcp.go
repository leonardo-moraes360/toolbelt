package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// MCPConfigFile is the project-level MCP configuration file at repo root.
	MCPConfigFile = ".mcp.json"
	// MCPServerName is the key written under mcpServers for toolbelt.
	MCPServerName = "toolbelt"

	maxMCPConfigBytes = 4 << 20
)

// MCPRegisterStatus reports what RegisterMCP did to .mcp.json.
const (
	MCPStatusCreated = "created"
	MCPStatusUpdated = "updated"
	MCPStatusKept    = "kept"
)

// MCPRegisterResult describes the outcome of registering toolbelt in .mcp.json.
type MCPRegisterResult struct {
	Path   string `json:"path"`
	Server string `json:"server"`
	Status string `json:"status"`
}

// toolbeltMCPServer is the default stdio MCP entry written by tb init
// --register-mcp. It deliberately omits TB_GRAPH=on because the code graph is
// opt-in (ADR-011).
type toolbeltMCPServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// RegisterMCP safely creates or updates <repoRoot>/.mcp.json to register the
// toolbelt stdio MCP server. Existing top-level keys and other mcpServers
// entries are preserved; an existing "toolbelt" entry is kept untouched so
// repeated runs are idempotent and user customizations (e.g. env or --bus-as)
// are never overwritten.
func RegisterMCP(repoRoot string) (*MCPRegisterResult, error) {
	if repoRoot == "" {
		return nil, errors.New("repository root is empty")
	}
	mcpPath := filepath.Join(repoRoot, MCPConfigFile)
	res := &MCPRegisterResult{Path: mcpPath, Server: MCPServerName}

	info, err := os.Lstat(mcpPath)
	if errors.Is(err, fs.ErrNotExist) {
		doc := map[string]any{
			"mcpServers": map[string]any{
				MCPServerName: toolbeltMCPServer{Command: "tb", Args: []string{"mcp"}},
			},
		}
		if err := writeMCPJSON(mcpPath, doc, VersionedFileMode); err != nil {
			return nil, err
		}
		res.Status = MCPStatusCreated
		return res, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspecting %s: %w", mcpPath, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to modify symlinked %s", mcpPath)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing to modify non-regular %s", mcpPath)
	}
	if info.Size() > maxMCPConfigBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", mcpPath, maxMCPConfigBytes)
	}

	raw, err := os.ReadFile(mcpPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", mcpPath, err)
	}
	top, servers, err := parseMCPDoc(mcpPath, raw)
	if err != nil {
		return nil, err
	}
	if _, exists := servers[MCPServerName]; exists {
		res.Status = MCPStatusKept
		return res, nil
	}

	entryBytes, err := json.Marshal(toolbeltMCPServer{Command: "tb", Args: []string{"mcp"}})
	if err != nil {
		return nil, fmt.Errorf("marshaling toolbelt MCP entry: %w", err)
	}
	servers[MCPServerName] = entryBytes
	serversBytes, err := json.Marshal(servers)
	if err != nil {
		return nil, fmt.Errorf("marshaling mcpServers: %w", err)
	}
	top["mcpServers"] = serversBytes

	perm := info.Mode().Perm()
	if perm == 0 {
		perm = VersionedFileMode
	}
	if err := writeMCPJSON(mcpPath, top, perm); err != nil {
		return nil, err
	}
	res.Status = MCPStatusUpdated
	return res, nil
}

func parseMCPDoc(path string, raw []byte) (top, servers map[string]json.RawMessage, err error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("%s must contain a JSON object", path)
	}
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if top == nil {
		return nil, nil, fmt.Errorf("%s must contain a JSON object", path)
	}
	servers = map[string]json.RawMessage{}
	rawServers, has := top["mcpServers"]
	if !has {
		return top, servers, nil
	}
	ts := bytes.TrimSpace(rawServers)
	if bytes.Equal(ts, []byte("null")) {
		return top, servers, nil
	}
	if len(ts) == 0 || ts[0] != '{' {
		return nil, nil, fmt.Errorf("%s: mcpServers must be a JSON object", path)
	}
	if err := json.Unmarshal(ts, &servers); err != nil {
		return nil, nil, fmt.Errorf("parsing mcpServers in %s: %w", path, err)
	}
	if servers == nil {
		servers = map[string]json.RawMessage{}
	}
	return top, servers, nil
}

func writeMCPJSON(path string, doc any, perm os.FileMode) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	return os.WriteFile(path, buf.Bytes(), perm) //nolint:gosec // .mcp.json is a versionable project config without secrets
}
