package registry

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

const maxMCPRetentionInputBytes = 4 << 20

func init() {
	registerMemCompactionTools()
}

func registerMemCompactionTools() {
	Register(&Tool{
		Name:        "tb_mem_snapshot",
		Description: "Extracts a mechanical pre-compaction state snapshot from disk and git (invariants, working tree, open tickets, matching Vault decisions; parity with tb mem snapshot)",
		InputSchema: &InputSchema{
			Type: "object",
			Properties: map[string]Property{
				"cwd":        {Type: "string", Description: "Repository directory"},
				"expect_sha": {Type: "string", Description: "Expected SHA256 of .toolbelt/invariants.yaml"},
				"max_files":  {Type: "integer", Description: "Maximum changed git file paths to include", Default: mem.DefaultSnapshotMaxFiles},
			},
		},
		Handler: handleMemSnapshot,
	})
	Register(&Tool{
		Name:        "tb_mem_retention",
		Description: "Measures post-compaction invariant retention against a summary or handoff document (Compact-Bench, ADR-010; parity with tb mem retention)",
		InputSchema: &InputSchema{
			Type: "object",
			Properties: map[string]Property{
				"text":       {Type: "string", Description: "Inline compacted summary text to check"},
				"file":       {Type: "string", Description: "Path to compacted summary or handoff document"},
				"min_rate":   {Type: "number", Description: "Minimum retention rate in [0, 1]", Default: mem.DefaultRetentionMinRate},
				"expect_sha": {Type: "string", Description: "Expected SHA256 of .toolbelt/invariants.yaml"},
				"cwd":        {Type: "string", Description: "Repository directory"},
			},
		},
		Handler: handleMemRetention,
	})
}

func handleMemSnapshot(ctx context.Context, args map[string]any) (any, error) {
	s, tbDir, err := memStoreFromArgs(args)
	if err != nil {
		return nil, err
	}
	maxFiles := IntArg(args, "max_files", mem.DefaultSnapshotMaxFiles)
	if HasArg(args, "max_files") && maxFiles <= 0 {
		return nil, fmt.Errorf("max_files must be > 0 (got %d)", maxFiles)
	}
	return s.Snapshot(ctx, mem.SnapshotOptions{
		RepoRoot:  filepath.Dir(tbDir),
		ExpectSHA: StringArg(args, "expect_sha"),
		MaxFiles:  maxFiles,
	})
}

func handleMemRetention(_ context.Context, args map[string]any) (any, error) {
	s, _, err := memStoreFromArgs(args)
	if err != nil {
		return nil, err
	}
	cwd, err := resolveToolCWD(args)
	if err != nil {
		return nil, err
	}
	textVal, hasText := stringArgPresent(args, "text")
	fileVal, hasFile := stringArgPresent(args, "file")
	if hasText && hasFile {
		return nil, fmt.Errorf("text and file are mutually exclusive")
	}
	if !hasText && !hasFile {
		return nil, fmt.Errorf("either text or file is required")
	}

	summary := textVal
	if hasFile {
		if fileVal == "" {
			return nil, fmt.Errorf("file path cannot be empty")
		}
		target := fileVal
		if !filepath.IsAbs(target) {
			target = filepath.Join(cwd, target)
		}
		data, err := readMCPLimitedFile(target, maxMCPRetentionInputBytes)
		if err != nil {
			return nil, err
		}
		summary = string(data)
	}

	minRate := FloatArg(args, "min_rate", mem.DefaultRetentionMinRate)
	return s.CheckRetention(summary, mem.RetentionOptions{
		MinRate:   minRate,
		ExpectSHA: StringArg(args, "expect_sha"),
	})
}

func readMCPLimitedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file exceeds maximum size of %d bytes", maxBytes)
	}
	return data, nil
}
