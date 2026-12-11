package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/gitref"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
)

var driftCmd = &cobra.Command{
	Use:   "drift [ticket]",
	Short: "Detects scope and base commit drift",
	Long: `Compares files changed in base...head (three-dot / merge-base) — or uncommitted
working-tree changes with --worktree — against the scope declared in ticket/rd.md
and checks that the base is an ancestor of head.

Accepted ticket/rd.md formats:
  - YAML frontmatter (--- ... --- or ...): title, base_commit, scope, forbidden, acceptance
  - Markdown headings (with or without frontmatter): ## Scope / ## Escopo (including
    variants like "## Escopo (arquivos)", "## Scope:", "### Arquivos no escopo"),
    ## Forbidden / ## Proibido, bullet/numbered lists, inline backticks, notes after
    "—" or " - ", Markdown tables (File/Arquivo/Path column), label lists ("Scope: ..."),
    and "- [ ]" acceptance checkboxes (code fences are ignored).`,
	Args: cobra.MaximumNArgs(1),
	RunE: runDrift,
}

func init() {
	driftCmd.Flags().String("base", "HEAD~1", "base commit/ref")
	driftCmd.Flags().String("head", "HEAD", "head commit/ref")
	driftCmd.Flags().Bool("worktree", false, "evaluate uncommitted working-tree changes (staged, unstaged, and untracked) against --base instead of --head")
	driftCmd.Flags().String("approved-sha", "", "approved SHA; compares verbatim patch-id (whitespace-sensitive) with head")
	driftCmd.Flags().String("approved-base", "", "base of the approved range; default: merge-base(approved, base)")
	driftCmd.Flags().Bool("require-approved-sha", false, "fails if --approved-sha is missing (or review.require_approved_sha)")
	driftCmd.Flags().String("ticket", "rd.md", "path to the ticket/rd.md")
	driftCmd.Flags().String("output", "", "JSON output file")
}

func runDrift(cmd *cobra.Command, args []string) error {
	cfg, err := driftConfigFromFlags(cmd, args)
	if err != nil {
		return err
	}
	rep, err := review.Run(cfg)
	if err != nil {
		return err
	}
	if err := emitDrift(cmd, rep.Drift); err != nil {
		return err
	}
	return driftBlockingError(rep.Drift)
}

func driftConfigFromFlags(cmd *cobra.Command, args []string) (*review.Config, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	ticketPath, _ := cmd.Flags().GetString("ticket")
	if len(args) > 0 {
		ticketPath = args[0]
	}
	base, _ := cmd.Flags().GetString("base")
	head, _ := cmd.Flags().GetString("head")
	worktree, _ := cmd.Flags().GetBool("worktree")
	approved, _ := cmd.Flags().GetString("approved-sha")
	approvedBase, _ := cmd.Flags().GetString("approved-base")
	requireApproved := requireApprovedSHAFrom(cmd)
	baseSet := cmd.Flags().Changed("base")

	if err := validateReviewWorktreeFlags(cmd, worktree, approved, requireApproved); err != nil {
		return nil, err
	}

	ticket, err := review.LoadTicket(ticketPath)
	if err != nil {
		return nil, err
	}
	if !baseSet {
		switch {
		case ticket != nil && ticket.BaseCommit != "":
			base = ticket.BaseCommit
		case worktree:
			if mb, ok := gitref.DefaultBranchMergeBase(cwd, "HEAD"); ok {
				base = mb
			} else {
				base = "HEAD"
			}
		}
	}

	cfg := review.DefaultConfig(cwd)
	cfg.BaseRef = base
	cfg.BaseExplicit = baseSet
	cfg.HeadRef = head
	cfg.Worktree = worktree
	cfg.ApprovedSHA = approved
	cfg.ApprovedBase = approvedBase
	cfg.RequireApprovedSHA = requireApproved
	cfg.TicketPath = ticketPath
	cfg.Reviewers = 1
	cfg.Standards = []string{"scope"}
	return &cfg, nil
}

func emitDrift(cmd *cobra.Command, drift *review.DriftReport) error {
	outPath, _ := cmd.Flags().GetString("output")
	if jsonOutput || outPath != "" {
		return emitJSONOrFile(envelope.Drift, drift, outPath)
	}
	printDriftReport(drift)
	return nil
}

func printDriftReport(drift *review.DriftReport) {
	fmt.Println("═══════════════════════════════════════════════════════════")
	fmt.Println(" DRIFT REPORT")
	fmt.Println("═══════════════════════════════════════════════════════════")
	if drift == nil {
		fmt.Println("No drift data.")
		return
	}
	printPinnedApproval(drift.PinnedApproval)
	fmt.Printf("Base: declared=%s actual=%s merge_base=%s\n", drift.DeclaredBase, drift.ActualBase, drift.MergeBase)
	if drift.BaseMismatch {
		fmt.Println("⚠ base_commit/base is not an ancestor of head (merge-base --is-ancestor)")
	}
	fmt.Printf("Out of scope (%d):\n", len(drift.OutOfScope))
	for _, f := range drift.OutOfScope {
		fmt.Printf("  - %s\n", f)
	}
	fmt.Printf("Forbidden touched (%d):\n", len(drift.ForbiddenHit))
	for _, f := range drift.ForbiddenHit {
		fmt.Printf("  - %s\n", f)
	}
	for _, w := range drift.Warnings {
		fmt.Printf("⚠ %s\n", w)
	}
	printVaultDecisions(drift.VaultDecisions)
	if len(drift.OutOfScope) == 0 && len(drift.ForbiddenHit) == 0 && !drift.BaseMismatch &&
		!pinnedApprovalMismatch(drift.PinnedApproval) {
		fmt.Println("OK: no scope/base drift")
	}
}

func driftBlockingError(drift *review.DriftReport) error {
	if drift == nil {
		return nil
	}
	if pinnedApprovalMismatch(drift.PinnedApproval) {
		return fmt.Errorf("head patch diverges from the approved SHA")
	}
	if len(drift.OutOfScope) > 0 || len(drift.ForbiddenHit) > 0 || drift.BaseMismatch {
		return fmt.Errorf("drift detected")
	}
	return nil
}
