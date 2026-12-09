package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

var guardCmd = &cobra.Command{
	Use:   "guard",
	Short: "Anti-cheat protections",
}

var guardCheckCmd = &cobra.Command{
	Use:   "check [base..head]",
	Short: "Analyzes the diff between commits (or the working tree with --worktree)",
	Args:  cobra.MaximumNArgs(1),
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
			base, head, err := resolveGuardRange(cmd, args)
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
	for _, v := range res.Violations {
		fmt.Printf("%s %s %s\n", v.Severity, v.Type, v.File)
	}
	if len(res.Violations) == 0 {
		fmt.Printf("guard: ok (%d rules, 0 violations)\n", res.RulesChecked)
	}
}

func resolveGuardRange(cmd *cobra.Command, args []string) (base, head string, err error) {
	base, _ = cmd.Flags().GetString("base")
	head, _ = cmd.Flags().GetString("head")
	if len(args) == 1 {
		parts := strings.SplitN(args[0], "..", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", "", fmt.Errorf("use base..head or --base/--head")
		}
		return parts[0], parts[1], nil
	}
	if base == "" || head == "" {
		return "", "", fmt.Errorf("use base..head or --base/--head")
	}
	return base, head, nil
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
