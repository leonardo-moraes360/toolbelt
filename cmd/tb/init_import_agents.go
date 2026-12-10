package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func init() {
	initCmd.Flags().Bool("import-agents", false, "imports explicit imperative rules from AGENTS.md, CLAUDE.md and AI_POLICY.md into .toolbelt/invariants.yaml")
}

func validateInitImportAgents(global, importAgents bool) error {
	if global && importAgents {
		return fmt.Errorf("--import-agents cannot be used with --global (imports repository agent rules into %s)",
			filepath.Join(config.DefaultConfigDir, mem.DefaultInvariantsFile))
	}
	return nil
}

func runInitImportAgents(repoRoot, toolbeltDir string) (*mem.ImportAgentsResult, error) {
	res, err := mem.ImportAgentRules(repoRoot, toolbeltDir)
	if err != nil {
		return nil, fmt.Errorf("importing rules from agent docs: %w", err)
	}
	return res, nil
}

func logInitImportAgents(res *mem.ImportAgentsResult) {
	if res == nil {
		return
	}
	if len(res.Sources) == 0 {
		log.Info("no AGENTS.md/CLAUDE.md/AI_POLICY.md found to import rules from")
		return
	}
	log.Info("agent rules imported into invariants",
		"path", res.Path,
		"sources", strings.Join(res.Sources, ","),
		"added", res.Added,
		"skipped", res.Skipped)
}
