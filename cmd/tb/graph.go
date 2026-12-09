package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/graph"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
	"github.com/leonardo-moraes360/toolbelt/internal/vecsearch"
)

var graphCmd = &cobra.Command{
	Use:   "graph",
	Short: "On-demand code graph (ADR-011)",
	Long: `Queries and indexes the code graph on demand.

Disabled by default. Enable with TB_GRAPH=on (or --enable) to
measure ROI via A/B (bench/ab/graph-on.yaml vs graph-off.yaml).

Vault notes (tb vault) become note:<path> nodes with their headings as
sections, resolved wikilinks as links edges and tags as tag:<tag> nodes;
the vault is read without following symlinks, and vault.graph: false
keeps it out.`,
}

var graphEnable bool

func init() {
	graphCmd.PersistentFlags().BoolVar(&graphEnable, "enable", false, "enables the graph for this invocation")
	graphCmd.AddCommand(graphIndexCmd, graphRebuildCmd, graphSearchCmd, graphCallersCmd, graphDepsCmd, graphImpactCmd, graphExplainCmd, graphPathCmd, graphStatsCmd)
}

func graphStore() (*graph.Store, error) {
	if graphEnable {
		_ = os.Setenv(graph.EnvEnable, "on")
	}
	s := graph.NewStore("")
	if err := s.RequireEnabled(); err != nil {
		return nil, err
	}
	cwd, _ := os.Getwd()
	dir := mem.LocateRepoToolbeltDir(cwd)
	s = graph.NewStore(graph.DefaultPath(dir))
	_ = s.Load()
	return s, nil
}

func graphStoreFresh() (*graph.Store, error) {
	s, err := graphStore()
	if err != nil {
		return nil, err
	}
	opts := graphBuildOptions()
	indexOnChange := true
	if cfg, err := config.Load(); err == nil {
		indexOnChange = cfg.Graph.IndexOnChange
	}
	refreshed, err := s.EnsureFresh(".", &opts, indexOnChange)
	if err != nil {
		return nil, err
	}
	if !jsonOutput {
		switch {
		case refreshed:
			fmt.Fprintln(os.Stderr, "graph reindexed (was stale)")
		case s.Stale():
			fmt.Fprintln(os.Stderr, "warning: graph is stale; run tb graph rebuild")
		}
	}
	return s, nil
}

var graphIndexCmd = &cobra.Command{
	Use:   "index [path]",
	Short: "Indexes code on demand",
	RunE: func(cmd *cobra.Command, args []string) error {
		root := "."
		if len(args) > 0 {
			root = args[0]
		}
		s, err := graphStore()
		if err != nil {
			return err
		}
		vectors, _ := cmd.Flags().GetBool("vectors")
		if vectors {
			if err := vecsearch.CheckVectorRoot(s, root); err != nil {
				return err
			}
		}
		opts := graphBuildOptions()
		idx, err := s.RebuildOpts(root, &opts)
		if err != nil {
			return err
		}
		s.SetStale(false)
		var vst *graph.VectorStats
		if vectors {
			var warnings []string
			vst, warnings, err = buildGraphVectors(cmd.Context(), s, idx)
			for _, w := range warnings {
				fmt.Fprintln(os.Stderr, "warning:", w)
			}
			if err != nil {
				return err
			}
		}
		if jsonOutput {
			payload := graphStatsPayload(s)
			if vst != nil {
				payload["vectors"] = vst
			}
			return emitJSON(graphIndexKind(cmd), payload)
		}
		fmt.Printf("graph indexed: %d nodes, %d edges → %s\n", len(idx.Nodes), len(idx.Edges), s.Path())
		if vst != nil {
			fmt.Printf("vectors: %d units (%d embedded, %d reused, %d dropped, %d denied files) → %s\n",
				vst.Units, vst.Embedded, vst.Reused, vst.Dropped, vst.Denied, vst.Path)
		}
		return nil
	},
}

var graphRebuildCmd = &cobra.Command{
	Use:   "rebuild [path]",
	Short: "Rebuilds the full graph",
	RunE:  graphIndexCmd.RunE,
}

var graphSearchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Searches the graph",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		limit, _ := cmd.Flags().GetInt("limit")
		mode, _ := cmd.Flags().GetString("mode")
		if err := validSearchMode(mode); err != nil {
			return err
		}
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		if mode != modeLexical {
			return runVectorSearch(cmd, s, mode, args[0], limit)
		}
		hits := s.Search(args[0], limit)
		return printGraphNodes(envelope.GraphSearch, s, hits)
	},
}

var graphCallersCmd = &cobra.Command{
	Use:   "callers",
	Short: "Finds callers of a function",
	RunE: func(cmd *cobra.Command, args []string) error {
		fn, _ := cmd.Flags().GetString("function")
		depth, _ := cmd.Flags().GetInt("depth")
		if fn == "" {
			return fmt.Errorf("--function is required")
		}
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		nodes := s.Callers(fn, depth)
		if len(nodes) == 0 {
			if reason := s.EmptyCallersReason(fn); reason != nil {
				return reason
			}
		}
		return printGraphNodes(envelope.GraphCallers, s, nodes)
	},
}

var graphDepsCmd = &cobra.Command{
	Use:   "deps",
	Short: "Shows dependencies",
	RunE: func(cmd *cobra.Command, args []string) error {
		mod, _ := cmd.Flags().GetString("module")
		file, _ := cmd.Flags().GetString("file")
		transitive, _ := cmd.Flags().GetBool("transitive")
		target := mod
		if target == "" {
			target = file
		}
		if target == "" {
			return fmt.Errorf("--module or --file is required")
		}
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		return printGraphNodes(envelope.GraphDeps, s, s.Deps(target, transitive))
	},
}

var graphImpactCmd = &cobra.Command{
	Use:   "impact",
	Short: "Analyzes the impact of changes",
	RunE: func(cmd *cobra.Command, args []string) error {
		file, _ := cmd.Flags().GetString("file")
		depth, _ := cmd.Flags().GetInt("depth")
		if file == "" {
			return fmt.Errorf("--file is required")
		}
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		nodes := s.Impact(file, depth)
		if len(nodes) == 0 {
			if reason := s.EmptyImpactReason(file); reason != nil {
				return reason
			}
		}
		return printGraphNodes(envelope.GraphImpact, s, nodes)
	},
}

var graphExplainCmd = &cobra.Command{
	Use:   "explain <node>",
	Short: "Explains a node: incoming/outgoing edges with provenance",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		limit, _ := cmd.Flags().GetInt("limit")
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		exps, err := s.Explain(args[0], limit)
		if err != nil {
			return err
		}
		if jsonOutput {
			return emitJSON(envelope.GraphExplain, map[string]any{
				"stale": s.Stale(),
				"nodes": exps,
			})
		}
		for i, ex := range exps {
			if i > 0 {
				fmt.Println()
			}
			fmt.Printf("%s  %s  %s\n", ex.Node.ID, ex.Node.Type, nodeLocation(&ex.Node))
			fmt.Printf("  output (%d):\n", ex.OutDegree)
			printNeighbors(ex.Outgoing, ex.TruncatedOut, "→")
			if ex.UnresolvedOut > 0 {
				fmt.Printf("    (+%d calls with no node in the index: stdlib/unresolved receiver)\n", ex.UnresolvedOut)
			}
			fmt.Printf("  input (%d):\n", ex.InDegree)
			printNeighbors(ex.Incoming, ex.TruncatedIn, "←")
		}
		return nil
	},
}

func nodeLocation(n *graph.Node) string {
	if n.Path == "" || n.StartLine <= 0 {
		return n.Path
	}
	if n.EndLine >= n.StartLine {
		return fmt.Sprintf("%s:%d-%d", n.Path, n.StartLine, n.EndLine)
	}
	return fmt.Sprintf("%s:%d", n.Path, n.StartLine)
}

func printNeighbors(ns []graph.Neighbor, truncated int, arrow string) {
	for i := range ns {
		n := &ns[i]
		fmt.Printf("    %s %-9s %-40s %s %.2f\n", arrow, n.Edge, n.Node.ID, n.Source, n.Confidence)
	}
	if truncated > 0 {
		fmt.Printf("    … +%d omitted\n", truncated)
	}
}

var graphPathCmd = &cobra.Command{
	Use:   "path <from> <to>",
	Short: "Shortest path between two nodes (edges in both directions)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		maxDepth, _ := cmd.Flags().GetInt("max-depth")
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		steps, err := s.ShortestPath(args[0], args[1], maxDepth)
		if err != nil {
			return err
		}
		if jsonOutput {
			return emitJSON(envelope.GraphPath, map[string]any{
				"stale": s.Stale(),
				"hops":  len(steps) - 1,
				"steps": steps,
			})
		}
		for i, st := range steps {
			if i == 0 {
				fmt.Printf("%s\n", st.Node.ID)
				continue
			}
			arrow := "→"
			if st.Direction == graph.DirBackward {
				arrow = "←"
			}
			fmt.Printf("  %s %-9s %s  (%s %.2f)\n", arrow, st.Edge, st.Node.ID, st.Source, st.Confidence)
		}
		return nil
	},
}

var graphStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Graph statistics",
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := graphStoreFresh()
		if err != nil {
			return err
		}
		if jsonOutput {
			return emitJSON(envelope.GraphStats, graphStatsPayload(s))
		}
		if s.Stale() {
			fmt.Println("stale: true")
		}
		for k, v := range s.Stats() {
			fmt.Printf("%s: %d\n", k, v)
		}
		return nil
	},
}

func init() {
	graphSearchCmd.Flags().Int("limit", 20, "maximum results")
	graphSearchCmd.Flags().String("mode", modeLexical, "lexical | semantic | hybrid (semantic and hybrid need graph.vector.enabled and tb graph index --vectors)")
	graphIndexCmd.Flags().Bool("vectors", false, "also build or update the vector index (.toolbelt/graph.vec; needs graph.vector.enabled)")
	graphRebuildCmd.Flags().Bool("vectors", false, "also build or update the vector index (.toolbelt/graph.vec; needs graph.vector.enabled)")
	graphCallersCmd.Flags().String("function", "", "function name")
	graphCallersCmd.Flags().Int("depth", 1, "depth")
	graphDepsCmd.Flags().String("module", "", "module/package")
	graphDepsCmd.Flags().String("file", "", "file")
	graphDepsCmd.Flags().Bool("transitive", false, "includes transitive dependencies")
	graphImpactCmd.Flags().String("file", "", "modified file")
	graphImpactCmd.Flags().Int("depth", 2, "depth")
	graphExplainCmd.Flags().Int("limit", graph.DefaultExplainLimit, "maximum explained nodes")
	graphPathCmd.Flags().Int("max-depth", graph.DefaultPathMaxDepth, "maximum hops")
}

func graphBuildOptions() graph.BuildOptions {
	opts := graph.DefaultBuildOptions()
	cfg, err := config.Load()
	if err != nil {
		return opts
	}
	if len(cfg.Graph.Languages) > 0 {
		opts.Languages = cfg.Graph.Languages
	}
	if len(cfg.Graph.Docs) > 0 {
		opts.Docs = cfg.Graph.Docs
	}
	if len(cfg.Graph.Frameworks) > 0 {
		opts.Frameworks = cfg.Graph.Frameworks
	}
	if cfg.Graph.MaxFileBytes > 0 {
		opts.MaxFileBytes = cfg.Graph.MaxFileBytes
	}
	return opts
}

func graphIndexKind(cmd *cobra.Command) string {
	if cmd.Name() == "rebuild" {
		return envelope.GraphRebuild
	}
	return envelope.GraphIndex
}

func graphStatsPayload(s *graph.Store) map[string]any {
	out := map[string]any{"stale": s.Stale()}
	for k, v := range s.Stats() {
		out[k] = v
	}
	return out
}

func printGraphNodes(kind string, s *graph.Store, nodes []graph.Node) error {
	if jsonOutput {
		return emitJSON(kind, map[string]any{
			"stale": s.Stale(),
			"nodes": nodes,
		})
	}
	if len(nodes) == 0 {
		fmt.Println("(empty)")
		return nil
	}
	for _, n := range nodes {
		fmt.Printf("%-28s %-10s %s\n", n.ID, n.Type, n.Path)
	}
	return nil
}
