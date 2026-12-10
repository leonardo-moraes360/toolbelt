package main

import (
	"fmt"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
)

func init() {
	initCmd.Flags().Bool("claude-hook", false, "generates .claude/hooks/ensure-tb.sh and merges the SessionStart hook into .claude/settings.json")
}

func validateInitClaudeHook(global, claudeHook bool) error {
	if global && claudeHook {
		return fmt.Errorf("--claude-hook cannot be used with --global (writes %s at the repository root)", config.ClaudeEnsureScriptRel)
	}
	return nil
}

func runInitClaudeHook(repoRoot string) (*config.ClaudeHookResult, error) {
	res, err := config.InstallClaudeHook(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("installing Claude hook: %w", err)
	}
	return res, nil
}

func logInitClaudeHook(res *config.ClaudeHookResult) {
	if res == nil {
		return
	}
	log.Info("Claude SessionStart hook processed",
		"script", res.ScriptPath,
		"script_status", res.ScriptStatus,
		"settings", res.SettingsPath,
		"settings_status", res.SettingsStatus)
}
