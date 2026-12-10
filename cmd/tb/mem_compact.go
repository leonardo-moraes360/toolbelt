package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

const maxRetentionInputBytes = 4 << 20

var memSnapshotCmd = &cobra.Command{
	Use:   "snapshot",
	Short: "Extracts mechanical pre-compaction state snapshot (ADR-010)",
	Long: `Extracts a compact, deterministic, secret-redacted state snapshot directly
from disk and git (active invariants, working tree, open tickets, matching Vault
decisions) ready to pin outside LLM compaction.`,
	Args: cobra.NoArgs,
	RunE: runMemSnapshot,
}

var memRetentionCmd = &cobra.Command{
	Use:   "retention",
	Short: "Measures post-compaction invariant retention in a summary (ADR-010)",
	Long: `Deterministically measures Compact-Bench constraint retention of active
invariants in .toolbelt/invariants.yaml against a compacted summary or handoff
document supplied via --file, --text, or stdin.

Exits 0 when retention_rate >= --min-rate (default 1.0) and 1 when below.`,
	Args: cobra.NoArgs,
	RunE: runMemRetention,
}

func runMemSnapshot(cmd *cobra.Command, _ []string) error {
	cwd, _ := os.Getwd()
	tbDir := mem.LocateRepoToolbeltDir(cwd)
	repoRoot := filepath.Dir(tbDir)

	savePath, _ := cmd.Flags().GetString("save")
	expectSHA, _ := cmd.Flags().GetString("expect-sha")
	maxFiles, _ := cmd.Flags().GetInt("max-files")
	if maxFiles <= 0 {
		return &exitCodeError{code: exitUsage, err: fmt.Errorf("--max-files must be > 0 (got %d)", maxFiles)}
	}

	s := mem.NewStore(tbDir)
	snap, err := s.Snapshot(context.Background(), mem.SnapshotOptions{
		RepoRoot:  repoRoot,
		ExpectSHA: expectSHA,
		MaxFiles:  maxFiles,
	})
	if err != nil {
		return err
	}

	if jsonOutput {
		if savePath != "" {
			b, err := stampedJSON(envelope.MemSnapshot, snap, true)
			if err != nil {
				return err
			}
			return writeSnapshotFile(savePath, b)
		}
		return emitJSON(envelope.MemSnapshot, snap)
	}

	md := mem.FormatSnapshotMarkdown(snap)
	if savePath != "" {
		if err := writeSnapshotFile(savePath, []byte(md)); err != nil {
			return err
		}
		fmt.Printf("snapshot saved to %s\n", savePath)
		return nil
	}
	fmt.Print(md)
	return nil
}

// writeSnapshotFile writes data to savePath while refusing existing or dangling
// symlinks and non-regular targets (directories, FIFOs, devices) to prevent
// symlink overwrite attacks (CWE-59).
func writeSnapshotFile(savePath string, data []byte) error {
	if fi, err := os.Lstat(savePath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("invalid_path: refusing to write --save to symlink %s", savePath)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("invalid_path: refusing to write --save to non-regular file %s", savePath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(savePath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(savePath, data, 0o600)
}

func runMemRetention(cmd *cobra.Command, _ []string) error {
	fileFlag := cmd.Flags().Changed("file")
	textFlag := cmd.Flags().Changed("text")
	if fileFlag && textFlag {
		return &exitCodeError{code: exitUsage, err: fmt.Errorf("--file and --text are mutually exclusive")}
	}

	filePath, _ := cmd.Flags().GetString("file")
	textArg, _ := cmd.Flags().GetString("text")
	minRate, _ := cmd.Flags().GetFloat64("min-rate")
	expectSHA, _ := cmd.Flags().GetString("expect-sha")

	summary, err := readRetentionInput(cmd, fileFlag, filePath, textFlag, textArg)
	if err != nil {
		return err
	}

	s := memStoreFromCWD()
	rep, err := s.CheckRetention(summary, mem.RetentionOptions{
		MinRate:   minRate,
		ExpectSHA: expectSHA,
	})
	if err != nil {
		if mem.IsInvalidSnapshotInput(err) {
			return &exitCodeError{code: exitUsage, err: err}
		}
		return err
	}

	if jsonOutput {
		if err := emitJSON(envelope.MemRetention, rep); err != nil {
			return err
		}
	} else {
		fmt.Print(mem.FormatRetentionText(rep))
	}

	if !rep.Passed {
		return fmt.Errorf("invariant retention %.2f below --min-rate %.2f (%d/%d retained)",
			rep.RetentionRate, rep.MinRate, rep.RetainedCount, rep.ActiveCount)
	}
	return nil
}

func readRetentionInput(cmd *cobra.Command, fileFlag bool, filePath string, textFlag bool, textArg string) (string, error) {
	if textFlag {
		return textArg, nil
	}
	if fileFlag {
		if filePath == "" {
			return "", &exitCodeError{code: exitUsage, err: fmt.Errorf("--file requires a non-empty path")}
		}
		data, err := readLimitedFile(filePath, maxRetentionInputBytes)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	data, err := readLimitedReader(cmd.InOrStdin(), maxRetentionInputBytes)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func readLimitedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readLimitedReader(f, maxBytes)
}

func readLimitedReader(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("input exceeds maximum size of %d bytes", maxBytes)
	}
	return data, nil
}

func init() {
	memSnapshotCmd.Flags().String("save", "", "write snapshot output to a file path instead of stdout")
	memSnapshotCmd.Flags().String("expect-sha", "", "expected SHA256 of .toolbelt/invariants.yaml")
	memSnapshotCmd.Flags().Int("max-files", mem.DefaultSnapshotMaxFiles, "maximum changed git file paths to include")

	memRetentionCmd.Flags().String("file", "", "path to compacted summary or handoff document")
	memRetentionCmd.Flags().String("text", "", "inline compacted summary text to check")
	memRetentionCmd.Flags().Float64("min-rate", mem.DefaultRetentionMinRate, "minimum retention rate in [0, 1] (exit 1 when below; 0 for informational)")
	memRetentionCmd.Flags().String("expect-sha", "", "expected SHA256 of .toolbelt/invariants.yaml")
}
