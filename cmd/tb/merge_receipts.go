package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/merge"
)

var mergeReceiptsCmd = &cobra.Command{
	Use:   "receipts",
	Short: "Inspects merge receipts stored in $XDG_STATE_HOME/toolbelt/merge/ (read-only)",
	Long: `Read-only inspection of merge receipts stored outside the repository under
$XDG_STATE_HOME/toolbelt/merge/<repo-hash>/.

Validates receipt IDs, refuses symlink escapes, verifies SHA-256 integrity and
redacts any secret-like patterns before rendering output.`,
}

var mergeReceiptsListCmd = &cobra.Command{
	Use:   "list",
	Short: "Lists merge receipts for the current repository",
	Args:  cobra.NoArgs,
	RunE:  runMergeReceiptsList,
}

var mergeReceiptsShowCmd = &cobra.Command{
	Use:   "show <id>",
	Short: "Shows one verified merge receipt by its 16-hex ID",
	Args:  cobra.ExactArgs(1),
	RunE:  runMergeReceiptsShow,
}

func init() {
	mergeReceiptsListCmd.Flags().Int("limit", merge.DefaultReceiptListLimit, "Maximum receipts to return (0 = all)")
	mergeReceiptsCmd.AddCommand(mergeReceiptsListCmd, mergeReceiptsShowCmd)
}

func runMergeReceiptsList(cmd *cobra.Command, _ []string) error {
	limit, _ := cmd.Flags().GetInt("limit")
	if limit < 0 {
		return &exitCodeError{code: exitUsage, err: fmt.Errorf("--limit must be >= 0 (got %d)", limit)}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	list, err := merge.ListReceipts(cwd, limit)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSONIndent(envelope.MergeReceipts, list)
	}
	printMergeReceiptList(list)
	return nil
}

func runMergeReceiptsShow(_ *cobra.Command, args []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	detail, err := merge.ShowReceipt(cwd, args[0])
	if err != nil {
		if errors.Is(err, merge.ErrInvalidReceiptID) {
			return &exitCodeError{code: exitUsage, err: err}
		}
		return err
	}
	if jsonOutput {
		return emitJSONIndent(envelope.MergeReceipt, detail)
	}
	printMergeReceiptDetail(detail)
	return nil
}

func printMergeReceiptList(list *merge.ReceiptList) {
	if len(list.Receipts) == 0 {
		fmt.Println("no merge receipts found")
		return
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tCREATED_AT\tSTRATEGY\tTARGET\tTICKETS\tRES\tUNRES\tVERIFY\tSTATUS")
	for i := range list.Receipts {
		r := &list.Receipts[i]
		verifyCol := "-"
		if r.VerifyVerdict != "" {
			verifyCol = r.VerifyVerdict
		}
		status := receiptListStatus(r)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\t%s\n",
			r.ID, r.CreatedAt, r.Strategy, r.Target, strings.Join(r.Tickets, ","),
			r.Resolutions, r.Unresolved, verifyCol, status)
	}
	tw.Flush()
	if list.Total > len(list.Receipts) {
		fmt.Printf("showing %d of %d receipts\n", len(list.Receipts), list.Total)
	}
}

func receiptListStatus(r *merge.ReceiptSummary) string {
	switch {
	case !r.Valid:
		return "invalid"
	case r.Applicable:
		return "applicable"
	case r.Unresolved > 0:
		return "incomplete"
	case r.VerifyPassed != nil && !*r.VerifyPassed:
		return "verify_failed"
	default:
		return "audit"
	}
}

func printMergeReceiptDetail(d *merge.ReceiptDetail) {
	rc := d.Receipt
	fmt.Printf("receipt: %s\n", d.ID)
	fmt.Printf("path: %s\n", d.Path)
	fmt.Printf("created_at: %s\n", rc.CreatedAt)
	fmt.Printf("strategy: %s\n", rc.Strategy)
	fmt.Printf("target: %s (start %.8s)\n", rc.Target, rc.StartSHA)
	if rc.ResultTree != "" {
		fmt.Printf("result_tree: %s\n", rc.ResultTree)
	}
	fmt.Printf("applicable: %v\n", d.Applicable)
	if len(rc.Tickets) > 0 {
		ids := make([]string, 0, len(rc.Tickets))
		for _, tk := range rc.Tickets {
			ids = append(ids, tk.ID)
		}
		fmt.Printf("tickets: %s\n", strings.Join(ids, ", "))
	}
	if rc.Verify != nil {
		fmt.Printf("verify: %s (passed=%v, %dms)\n", rc.Verify.Verdict, rc.Verify.Passed, rc.Verify.DurationMS)
		if rc.Verify.Reason != "" {
			fmt.Printf("  reason: %s\n", rc.Verify.Reason)
		}
	}
	if rc.Agent.Vendor != "" {
		fmt.Printf("agent: %s (%s, argv %.12s)\n", rc.Agent.Vendor, rc.Agent.Output, rc.Agent.ArgvSHA256)
	}
	if len(rc.Resolutions) > 0 {
		fmt.Printf("resolutions (%d):\n", len(rc.Resolutions))
		for i := range rc.Resolutions {
			rr := &rc.Resolutions[i]
			fmt.Printf("  - %s region %d (%s, ticket %s, result %.12s)\n", rr.File, rr.Region, rr.Rule, rr.Ticket, rr.ResultSHA256)
		}
	}
	if len(rc.Unresolved) > 0 {
		fmt.Printf("unresolved (%d):\n", len(rc.Unresolved))
		for i := range rc.Unresolved {
			u := &rc.Unresolved[i]
			fmt.Printf("  - %s (ticket %s): %s\n", u.File, u.Ticket, u.Reason)
		}
	}
}
