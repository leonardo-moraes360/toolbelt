package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/registry"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

var toolsCmd = &cobra.Command{
	Use:   "tools",
	Short: "Inspect and search the MCP tool catalog",
	Long: `Inspect and search the registered MCP tool catalog.

Use tb tools search to discover deferred tools by name, description,
category, stability tier, or parameter name.`,
}

var toolsSearchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Searches registered MCP tools by name, description, category, tier, or parameter",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		limit, _ := cmd.Flags().GetInt("limit")
		tier, _ := cmd.Flags().GetString("tier")

		res, err := registry.Default().Search(args[0], registry.ToolSearchOptions{
			Limit: limit,
			Tier:  tier,
		})
		if err != nil {
			if envelope.ReasonOf(err) == "usage" {
				return &verify.UsageError{Msg: err.Error()}
			}
			return err
		}

		if jsonOutput {
			return emitJSONIndent(envelope.ToolsSearch, res)
		}

		printToolSearchResult(res)
		return nil
	},
}

func printToolSearchResult(res *registry.ToolSearchResult) {
	if len(res.Matches) == 0 {
		fmt.Printf("No matching tools for %q (tier=%s, catalog=%d)\n", res.Query, res.Tier, res.TotalTools)
		return
	}
	fmt.Printf("Tools matching %q (%d shown / %d matched / %d in %s catalog):\n",
		res.Query, len(res.Matches), res.Matched, res.TotalTools, res.Tier)
	for _, m := range res.Matches {
		fmt.Printf("- %s [%s/%s] (score %.2f) — %s\n", m.Name, m.Tier, m.Category, m.Score, m.Description)
		if params := formatToolParams(m.InputSchema); params != "" {
			fmt.Printf("  params: %s\n", params)
		}
	}
}

func formatToolParams(schema *registry.InputSchema) string {
	if schema == nil || len(schema.Properties) == 0 {
		return ""
	}
	req := make(map[string]bool, len(schema.Required))
	for _, r := range schema.Required {
		req[r] = true
	}
	keys := make([]string, 0, len(schema.Properties))
	for k := range schema.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		label := k
		if req[k] {
			label += "*"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

func init() {
	toolsSearchCmd.Flags().Int("limit", registry.DefaultToolSearchLimit, "maximum number of matching tools to return")
	toolsSearchCmd.Flags().String("tier", registry.TierAll, "filter by stability tier: all, stable, or experimental")
	toolsCmd.AddCommand(toolsSearchCmd)
}
