package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/gitref"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

var guardCmd = &cobra.Command{
	Use:   "guard",
	Short: "Anti-cheat protections",
}

var guardCheckCmd = &cobra.Command{
	Use:   "check [base..head|base...head]",
	Short: "Analyzes the diff between commits (or the working tree with --worktree)",
	Long: `Analyzes a diff for anti-cheat violations (deleted tests, skipped tests,
protected paths, verify config tampering, guard config tampering).

Range formats:
  base..head   — direct two-dot diff between base and head
  base...head  — three-dot diff anchored at merge-base(base, head)

Without a positional range or explicit --base (and without --worktree), resolves
merge-base against the default branch (origin/HEAD, origin/main, origin/master,
main, master) and falls back to HEAD~1 when HEAD is on the default branch or no
default branch exists.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		worktree, _ := cmd.Flags().GetBool("worktree")
		var res *guard.CheckResult
		if worktree {
			base, err := resolveGuardWorktreeBase(cmd, args)
			if err != nil {
				return err
			}
			res, err = guard.NewChecker(cwd).CheckWorktree(base)
			if err != nil {
				return err
			}
		} else {
			base, head, err := resolveGuardRefs(cwd, cmd, args)
			if err != nil {
				return err
			}
			res, err = guard.NewChecker(cwd).Check(base, head)
			if err != nil {
				return err
			}
		}
		if jsonOutput {
			if err := emitJSON(envelope.Guard, res); err != nil {
				return err
			}
		} else {
			printGuardText(res)
		}
		warnOnly, _ := cmd.Flags().GetBool("warn-only")
		if hasStrictError(res.Violations) && !warnOnly {
			os.Exit(1)
		}
		return nil
	},
}

func resolveGuardWorktreeBase(cmd *cobra.Command, args []string) (string, error) {
	if len(args) > 0 {
		return "", &verify.UsageError{Msg: "--worktree cannot be combined with a positional base..head range; use --base <ref>"}
	}
	if cmd.Flags().Changed("head") {
		return "", &verify.UsageError{Msg: "--worktree cannot be combined with --head"}
	}
	base, _ := cmd.Flags().GetString("base")
	if !cmd.Flags().Changed("base") {
		base = "HEAD"
	}
	if strings.TrimSpace(base) == "" {
		return "", &verify.UsageError{Msg: "--base must not be empty"}
	}
	return base, nil
}

func printGuardText(res *guard.CheckResult) {
	for _, ad := range res.AllowedDeletions {
		fmt.Printf("allowed_test_deletion %s (pattern=%s, reason=%s, source=%s)\n", ad.File, ad.Pattern, ad.Reason, ad.Source)
	}
	for _, v := range res.Violations {
		fmt.Printf("%s %s %s\n", v.Severity, v.Type, v.File)
	}
	if len(res.Violations) == 0 {
		fmt.Printf("guard: ok (%d rules, 0 violations)\n", res.RulesChecked)
	}
}

func resolveGuardRange(cmd *cobra.Command, args []string) (base, head string, err error) {
	base, head, _, _, err = resolveGuardRangeSpec(cmd, args)
	return base, head, err
}

func resolveGuardRefs(repo string, cmd *cobra.Command, args []string) (base, head string, err error) {
	base, head, threeDot, baseExplicit, err := resolveGuardRangeSpec(cmd, args)
	if err != nil {
		return "", "", err
	}
	if threeDot {
		mb, err := gitref.MergeBase(repo, base, head)
		if err != nil {
			return "", "", err
		}
		return mb, head, nil
	}
	if len(args) == 0 && !baseExplicit {
		if mb, ok := gitref.DefaultBranchMergeBase(repo, head); ok {
			return mb, head, nil
		}
	}
	return base, head, nil
}

func resolveGuardRangeSpec(cmd *cobra.Command, args []string) (base, head string, threeDot, baseExplicit bool, err error) {
	if len(args) == 1 {
		base, head, threeDot, err = parseGuardRangeArg(args[0])
		return base, head, threeDot, true, err
	}
	base, _ = cmd.Flags().GetString("base")
	head, _ = cmd.Flags().GetString("head")
	baseExplicit = cmd.Flags().Changed("base")
	if base == "" || head == "" {
		return "", "", false, baseExplicit, fmt.Errorf("use base..head, base...head or --base/--head")
	}
	return base, head, false, baseExplicit, nil
}

func parseGuardRangeArg(raw string) (base, head string, threeDot bool, err error) {
	sep := ".."
	if strings.Contains(raw, "...") {
		sep = "..."
		threeDot = true
	}
	a, b, ok := strings.Cut(raw, sep)
	if !ok || a == "" || b == "" || strings.HasPrefix(b, ".") || strings.HasSuffix(a, ".") {
		return "", "", false, fmt.Errorf("use base..head, base...head or --base/--head")
	}
	return a, b, threeDot, nil
}

func hasStrictError(violations []guard.Violation) bool {
	for _, v := range violations {
		if v.Severity == guard.SeverityError {
			return true
		}
	}
	return false
}

func init() {
	guardCheckCmd.Flags().Bool("warn-only", false, "do not fail the exit code on SeverityError (opt-out of the CI-safe default)")
	guardCheckCmd.Flags().String("base", "HEAD~1", "base ref (defaults to HEAD with --worktree)")
	guardCheckCmd.Flags().String("head", "HEAD", "head ref")
	guardCheckCmd.Flags().Bool("worktree", false, "evaluate uncommitted working-tree changes (staged, unstaged, and untracked) against --base instead of --head")
	guardCmd.AddCommand(guardCheckCmd)
}
