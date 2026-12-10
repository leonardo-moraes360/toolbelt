package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ClaudeDir is the project-level Claude Code configuration directory.
	ClaudeDir = ".claude"
	// ClaudeHooksSubdir is the hooks directory under .claude.
	ClaudeHooksSubdir = "hooks"
	// ClaudeEnsureScriptName is the SessionStart bootstrap script filename.
	ClaudeEnsureScriptName = "ensure-tb.sh"
	// ClaudeSettingsFile is the project-level Claude Code settings file.
	ClaudeSettingsFile = "settings.json"

	// ClaudeEnsureScriptRel is the repository-relative path of the hook script.
	ClaudeEnsureScriptRel = ".claude/hooks/ensure-tb.sh"
	// ClaudeHookCommand is the SessionStart command written to .claude/settings.json.
	ClaudeHookCommand = `"${CLAUDE_PROJECT_DIR:-.}/.claude/hooks/ensure-tb.sh"`

	claudeScriptMode       os.FileMode = 0o755
	maxClaudeSettingsBytes             = 4 << 20
)

// ClaudeHookResult describes the files written or preserved by `tb init --claude-hook`.
type ClaudeHookResult struct {
	ScriptPath     string `json:"script_path"`
	ScriptStatus   string `json:"script_status"`
	SettingsPath   string `json:"settings_path"`
	SettingsStatus string `json:"settings_status"`
}

type claudeHookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type claudeHookMatcher struct {
	Matcher string              `json:"matcher"`
	Hooks   []claudeHookCommand `json:"hooks"`
}

// InstallClaudeHook generates <repoRoot>/.claude/hooks/ensure-tb.sh (0755) and
// safely merges a SessionStart hook entry into <repoRoot>/.claude/settings.json.
// Existing settings and hooks are preserved, repeated calls are idempotent, and
// symlinks along .claude, .claude/hooks, ensure-tb.sh or settings.json are refused.
func InstallClaudeHook(repoRoot string) (*ClaudeHookResult, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return nil, errors.New("repository root is empty")
	}

	claudeDir := filepath.Join(repoRoot, ClaudeDir)
	if err := ensureSafeDir(claudeDir); err != nil {
		return nil, err
	}
	hooksDir := filepath.Join(claudeDir, ClaudeHooksSubdir)
	if err := ensureSafeDir(hooksDir); err != nil {
		return nil, err
	}

	scriptPath := filepath.Join(hooksDir, ClaudeEnsureScriptName)
	scriptStatus, err := writeEnsureTBScript(scriptPath)
	if err != nil {
		return nil, err
	}

	settingsPath := filepath.Join(claudeDir, ClaudeSettingsFile)
	settingsStatus, err := mergeClaudeSettings(settingsPath)
	if err != nil {
		return nil, err
	}

	return &ClaudeHookResult{
		ScriptPath:     scriptPath,
		ScriptStatus:   scriptStatus,
		SettingsPath:   settingsPath,
		SettingsStatus: settingsStatus,
	}, nil
}

func ensureSafeDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Mkdir(dir, 0o755)
	}
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("refusing to follow symlinked directory %s", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to use non-directory %s", dir)
	}
	return nil
}

func checkRegularNoSymlink(path string, maxBytes int64) (info os.FileInfo, exists bool, err error) {
	info, err = os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("inspecting %s: %w", path, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("refusing to modify symlinked %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("refusing to modify non-regular %s", path)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, false, fmt.Errorf("%s exceeds %d bytes", path, maxBytes)
	}
	return info, true, nil
}

func writeEnsureTBScript(scriptPath string) (string, error) {
	info, exists, err := checkRegularNoSymlink(scriptPath, maxClaudeSettingsBytes)
	if err != nil {
		return "", err
	}
	want := []byte(ensureTBScriptContent)
	if exists {
		cur, err := os.ReadFile(scriptPath)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", scriptPath, err)
		}
		if bytes.Equal(cur, want) && info.Mode().Perm()&0o100 != 0 {
			return MCPStatusKept, nil
		}
	}
	if err := os.WriteFile(scriptPath, want, claudeScriptMode); err != nil { //nolint:gosec // executable hook script (0755) intended to be versioned
		return "", fmt.Errorf("writing %s: %w", scriptPath, err)
	}
	if err := os.Chmod(scriptPath, claudeScriptMode); err != nil { //nolint:gosec // ensure +x even when overwriting an existing 0644 file
		return "", fmt.Errorf("setting mode on %s: %w", scriptPath, err)
	}
	if exists {
		return MCPStatusUpdated, nil
	}
	return MCPStatusCreated, nil
}

func mergeClaudeSettings(settingsPath string) (string, error) {
	info, exists, err := checkRegularNoSymlink(settingsPath, maxClaudeSettingsBytes)
	if err != nil {
		return "", err
	}
	entry := claudeHookMatcher{
		Matcher: "",
		Hooks: []claudeHookCommand{
			{Type: "command", Command: ClaudeHookCommand},
		},
	}
	if !exists {
		doc := map[string]any{
			"hooks": map[string]any{
				"SessionStart": []claudeHookMatcher{entry},
			},
		}
		if err := writeMCPJSON(settingsPath, doc, VersionedFileMode); err != nil {
			return "", err
		}
		return MCPStatusCreated, nil
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", settingsPath, err)
	}
	top, hooksObj, sessionStart, err := parseClaudeSettings(settingsPath, raw)
	if err != nil {
		return "", err
	}
	if hasEnsureTBHook(sessionStart) {
		return MCPStatusKept, nil
	}

	entryRaw, err := json.Marshal(entry)
	if err != nil {
		return "", fmt.Errorf("marshaling SessionStart hook: %w", err)
	}
	sessionStart = append(sessionStart, entryRaw)
	sessionRaw, err := json.Marshal(sessionStart)
	if err != nil {
		return "", fmt.Errorf("marshaling SessionStart hooks: %w", err)
	}
	hooksObj["SessionStart"] = sessionRaw
	hooksRaw, err := json.Marshal(hooksObj)
	if err != nil {
		return "", fmt.Errorf("marshaling hooks section: %w", err)
	}
	top["hooks"] = hooksRaw

	perm := info.Mode().Perm()
	if perm == 0 {
		perm = VersionedFileMode
	}
	if err := writeMCPJSON(settingsPath, top, perm); err != nil {
		return "", err
	}
	return MCPStatusUpdated, nil
}

func parseClaudeSettings(path string, raw []byte) (top, hooks map[string]json.RawMessage, sessionStart []json.RawMessage, err error) {
	top, err = unmarshalJSONObject(path, raw, path)
	if err != nil {
		return nil, nil, nil, err
	}
	hooks = map[string]json.RawMessage{}
	if rawHooks, has := top["hooks"]; has && !isJSONNull(rawHooks) {
		hooks, err = unmarshalJSONObject(path+": hooks", rawHooks, path)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	rawSS, hasSS := hooks["SessionStart"]
	if !hasSS || isJSONNull(rawSS) {
		return top, hooks, nil, nil
	}
	ts := bytes.TrimSpace(rawSS)
	if len(ts) == 0 || ts[0] != '[' {
		return nil, nil, nil, fmt.Errorf("%s: hooks.SessionStart must be a JSON array", path)
	}
	if err := json.Unmarshal(ts, &sessionStart); err != nil {
		return nil, nil, nil, fmt.Errorf("parsing hooks.SessionStart in %s: %w", path, err)
	}
	return top, hooks, sessionStart, nil
}

func unmarshalJSONObject(label string, raw []byte, path string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s must contain a JSON object", label)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if out == nil {
		return nil, fmt.Errorf("%s must contain a JSON object", label)
	}
	return out, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func hasEnsureTBHook(entries []json.RawMessage) bool {
	for _, raw := range entries {
		var m struct {
			Command string `json:"command"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if strings.Contains(m.Command, ClaudeEnsureScriptRel) {
			return true
		}
		for _, h := range m.Hooks {
			if strings.Contains(h.Command, ClaudeEnsureScriptRel) {
				return true
			}
		}
	}
	return false
}

// ensureTBScriptContent is the official Claude Code SessionStart hook script
// generated by `tb init --claude-hook`.
const ensureTBScriptContent = `#!/usr/bin/env bash
# Generated by ` + "`tb init --claude-hook`" + ` — ensures ` + "`tb`" + ` (toolbelt) is installed
# and satisfies min_version from .toolbelt/config.yaml (or $TB_VERSION).
set -euo pipefail

REPO="leonardo-moraes360/toolbelt"
PROJECT_DIR="${CLAUDE_PROJECT_DIR:-$(pwd)}"
CONFIG_FILE="${PROJECT_DIR}/.toolbelt/config.yaml"
INSTALL_DIR="${HOME}/.local/bin"

export_path_dir() {
  local dir="$1"
  case ":${PATH}:" in
    *":${dir}:"*) ;;
    *) export PATH="${dir}:${PATH}" ;;
  esac
  if [ -n "${CLAUDE_ENV_FILE:-}" ]; then
    local line="export PATH=\"${dir}:\$PATH\""
    if [ ! -f "${CLAUDE_ENV_FILE}" ] || ! grep -Fqx "${line}" "${CLAUDE_ENV_FILE}" 2>/dev/null; then
      printf '%s\n' "${line}" >> "${CLAUDE_ENV_FILE}"
    fi
  fi
}

read_min_version() {
  if [ -n "${TB_VERSION:-}" ]; then
    printf '%s\n' "${TB_VERSION#v}"
    return 0
  fi
  if [ ! -f "${CONFIG_FILE}" ]; then
    return 0
  fi
  local line val
  while IFS= read -r line || [ -n "${line}" ]; do
    case "${line}" in
      min_version:*)
        val="${line#min_version:}"
        val="${val%%#*}"
        val="${val#"${val%%[![:space:]]*}"}"
        val="${val%"${val##*[![:space:]]}"}"
        val="${val#\"}"
        val="${val%\"}"
        val="${val#\'}"
        val="${val%\'}"
        printf '%s\n' "${val#v}"
        return 0
        ;;
    esac
  done < "${CONFIG_FILE}"
}

valid_semver() {
  case "$1" in
    *$'\n'*|*$'\r'*) return 1 ;;
  esac
  [[ "$1" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]
}

cmp_pre_ident() {
  local a="$1" b="$2" num_a=0 num_b=0
  case "$a" in ''|*[!0-9]*) ;; *) num_a=1 ;; esac
  case "$b" in ''|*[!0-9]*) ;; *) num_b=1 ;; esac
  if [ "$num_a" -eq 1 ] && [ "$num_b" -eq 1 ]; then
    if [ "$a" -lt "$b" ]; then echo -1; elif [ "$a" -gt "$b" ]; then echo 1; else echo 0; fi
  elif [ "$num_a" -eq 1 ]; then
    echo -1
  elif [ "$num_b" -eq 1 ]; then
    echo 1
  elif [ "$a" = "$b" ]; then
    echo 0
  elif [ "$a" \< "$b" ]; then
    echo -1
  else
    echo 1
  fi
}

semver_ge() {
  local a="${1#v}" b="${2#v}"
  a="${a%%+*}"
  b="${b%%+*}"
  local a_core="${a%%-*}" b_core="${b%%-*}"
  local a_pre="" b_pre=""
  [ "$a_core" != "$a" ] && a_pre="${a#*-}"
  [ "$b_core" != "$b" ] && b_pre="${b#*-}"

  local a_maj a_min a_pat b_maj b_min b_pat
  IFS='.' read -r a_maj a_min a_pat <<< "${a_core}"
  IFS='.' read -r b_maj b_min b_pat <<< "${b_core}"

  if [ "${a_maj}" -ne "${b_maj}" ]; then [ "${a_maj}" -gt "${b_maj}" ]; return; fi
  if [ "${a_min}" -ne "${b_min}" ]; then [ "${a_min}" -gt "${b_min}" ]; return; fi
  if [ "${a_pat}" -ne "${b_pat}" ]; then [ "${a_pat}" -gt "${b_pat}" ]; return; fi

  if [ -z "${a_pre}" ] && [ -z "${b_pre}" ]; then return 0; fi
  if [ -z "${a_pre}" ]; then return 0; fi
  if [ -z "${b_pre}" ]; then return 1; fi

  local -a pa pb
  IFS='.' read -r -a pa <<< "${a_pre}"
  IFS='.' read -r -a pb <<< "${b_pre}"
  local i=0 len_a="${#pa[@]}" len_b="${#pb[@]}" cmp
  while [ "$i" -lt "$len_a" ] && [ "$i" -lt "$len_b" ]; do
    cmp="$(cmp_pre_ident "${pa[$i]}" "${pb[$i]}")"
    if [ "$cmp" -ne 0 ]; then
      [ "$cmp" -gt 0 ]
      return
    fi
    i=$((i + 1))
  done
  [ "$len_a" -ge "$len_b" ]
}

find_existing_tb() {
  if command -v tb >/dev/null 2>&1; then
    command -v tb
    return 0
  fi
  local candidate
  for candidate in "${INSTALL_DIR}/tb" "${HOME}/go/bin/tb"; do
    if [ -x "${candidate}" ]; then
      printf '%s\n' "${candidate}"
      return 0
    fi
  done
  return 1
}

check_tb_satisfies() {
  local tb_bin="$1" target="$2" cur=""
  read -r _ cur _ < <("${tb_bin}" version 2>/dev/null || true)
  cur="${cur#v}"
  if [ -z "${target}" ]; then
    [ -n "${cur}" ]
    return
  fi
  if [ "${cur}" = "dev" ] || [ "${cur}" = "(devel)" ]; then
    if [ -z "${TB_VERSION:-}" ]; then
      echo "ensure-tb: using local development build (${cur}); skipping min_version ${target} check" >&2
      return 0
    fi
    return 1
  fi
  if ! valid_semver "${cur}"; then
    return 1
  fi
  semver_ge "${cur}" "${target}"
}

compute_sha256() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file}" | awk '{print $1}'
    return 0
  fi
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${file}" | awk '{print $1}'
    return 0
  fi
  return 1
}

install_from_release() {
  local ver="$1" os arch asset base tmp_dir expected actual
  case "$(uname -s)" in
    Linux)  os="linux" ;;
    Darwin) os="darwin" ;;
    *)      return 2 ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64)  arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *)             return 2 ;;
  esac
  if ! command -v curl >/dev/null 2>&1 || ! command -v tar >/dev/null 2>&1; then
    return 2
  fi

  asset="toolbelt_${ver}_${os}_${arch}.tar.gz"
  base="https://github.com/${REPO}/releases/download/v${ver}"
  tmp_dir="$(mktemp -d)" || return 1
  trap 'rm -rf "${tmp_dir}"' RETURN

  if ! curl -fsSL --connect-timeout 10 --max-time 60 "${base}/${asset}" -o "${tmp_dir}/${asset}"; then
    return 2
  fi
  if ! curl -fsSL --connect-timeout 10 --max-time 30 "${base}/checksums.txt" -o "${tmp_dir}/checksums.txt"; then
    return 2
  fi

  expected="$(awk -v f="${asset}" '$2 == f || $2 == ("*" f) { print $1; exit }' "${tmp_dir}/checksums.txt")"
  if [ -z "${expected}" ]; then
    echo "ensure-tb: SHA-256 entry for ${asset} missing in checksums.txt (refusing unverified binary)" >&2
    return 1
  fi
  if ! actual="$(compute_sha256 "${tmp_dir}/${asset}")"; then
    echo "ensure-tb: neither sha256sum nor shasum found; refusing unverified binary" >&2
    return 1
  fi
  if [ "${actual}" != "${expected}" ]; then
    echo "ensure-tb: SHA-256 mismatch for ${asset}: expected ${expected}, got ${actual}" >&2
    return 1
  fi

  tar -xzf "${tmp_dir}/${asset}" -C "${tmp_dir}" tb || return 1
  mkdir -p "${INSTALL_DIR}" || return 1
  install -m 0755 "${tmp_dir}/tb" "${INSTALL_DIR}/tb" 2>/dev/null || {
    cp "${tmp_dir}/tb" "${INSTALL_DIR}/tb" && chmod 0755 "${INSTALL_DIR}/tb"
  } || return 1
  export_path_dir "${INSTALL_DIR}"
  return 0
}

install_from_go() {
  local ver="$1" ref="latest" gobin
  if ! command -v go >/dev/null 2>&1; then
    return 1
  fi
  if [ -n "${ver}" ]; then
    ref="v${ver}"
  fi
  echo "ensure-tb: GitHub Releases unavailable; falling back to go install github.com/${REPO}/cmd/tb@${ref}" >&2
  go install "github.com/${REPO}/cmd/tb@${ref}" || return 1
  gobin="$(go env GOBIN 2>/dev/null || true)"
  if [ -z "${gobin}" ]; then
    gobin="$(go env GOPATH 2>/dev/null || printf '%s' "${HOME}/go")/bin"
  fi
  export_path_dir "${gobin}"
}

main() {
  local target="" existing="" rc=0
  target="$(read_min_version)"
  if [ -n "${target}" ] && ! valid_semver "${target}"; then
    echo "ensure-tb: invalid target version '${target}'" >&2
    exit 1
  fi

  if existing="$(find_existing_tb)"; then
    if check_tb_satisfies "${existing}" "${target}"; then
      export_path_dir "$(dirname "${existing}")"
      exit 0
    fi
  fi

  if [ -n "${target}" ]; then
    set +e
    install_from_release "${target}"
    rc=$?
    set -e
    if [ "${rc}" -eq 0 ]; then
      exit 0
    fi
    if [ "${rc}" -eq 1 ]; then
      # Fail closed on checksum verification failure — never fall back.
      exit 1
    fi
  fi

  if install_from_go "${target}"; then
    exit 0
  fi

  echo "ensure-tb: failed to install tb${target:+ v${target}} (GitHub Releases unreachable and 'go' not available)" >&2
  exit 1
}

main "$@"
`
