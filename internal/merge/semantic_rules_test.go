package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

func runSemanticPair(t *testing.T, file, base, ours, theirs, cfgPath string) (*Result, string, error) {
	t.Helper()
	dir := newRepo(t)
	commitFiles(t, dir, map[string]string{file: base})
	addTicket(t, dir, nil, map[string]string{file: ours})
	addTicket(t, dir, nil, map[string]string{file: theirs})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	res, err := Run(&Options{
		Repo: dir, Store: ticket.Open(dir), IDs: []string{"TKT-001", "TKT-002"},
		Strategy: StrategySemantic, Config: cfgPath,
	})
	return res, dir, err
}

// langFile wraps an import block with a language-appropriate trailing body so
// git merge-file places the conflict strictly inside the import header.
func langFile(header, body string) string { return header + "\n" + body + "\n" }

type importCase struct {
	name, file, base, ours, theirs, wantRule, want string
}

func makeImportCase(name, file, baseHdr, oursHdr, theirsHdr, body, rule, wantHdr string) importCase {
	return importCase{
		name: name, file: file, wantRule: rule,
		base:   langFile(baseHdr, body),
		ours:   langFile(oursHdr, body),
		theirs: langFile(theirsHdr, body),
		want:   langFile(wantHdr, body),
	}
}

func TestSemanticLangImportsResolve(t *testing.T) {
	cases := []importCase{
		makeImportCase("ts_sort_dedupe", "app.ts",
			"import { base } from './base';\n",
			"import { base } from './base';\nimport { zebra } from './zebra';\nimport type { Shared } from './shared';\n",
			"import { base } from './base';\nimport alpha from './alpha';\nimport type { Shared } from './shared';\n",
			"export const x = base;", ruleJSImports,
			"import { base } from './base';\nimport alpha from './alpha';\nimport type { Shared } from './shared';\nimport { zebra } from './zebra';\n"),
		makeImportCase("js_removal_ns", "index.mjs",
			"import a from './a';\nimport drop from './drop';\n",
			"import a from './a';\nimport * as ns from './ns';\n",
			"import a from './a';\nimport def, { b as b2 } from './b';\n",
			"console.log(a);", ruleJSImports,
			"import a from './a';\nimport def, { b as b2 } from './b';\nimport * as ns from './ns';\n"),
		makeImportCase("py_import_before_from", "service.py",
			"import os\n",
			"import os\nfrom zmod import zfn\nimport sys\n",
			"import os\nfrom amod import afn as a_alias\nimport json\n",
			"x = os.getcwd()", rulePyImports,
			"import os\nimport json\nimport sys\nfrom amod import afn as a_alias\nfrom zmod import zfn\n"),
		makeImportCase("py_dotted_same_root", "dotted.py",
			"import os\n",
			"import os\nimport foo.baz\n",
			"import os\nimport foo.bar\n",
			"x = os.getcwd()", rulePyImports,
			"import os\nimport foo.bar\nimport foo.baz\n"),
		makeImportCase("rust_use_blocks", "lib.rs",
			"use std::fmt;\n",
			"use std::fmt;\nuse std::path::PathBuf;\nuse std::io::{Read, Write};\n",
			"use std::fmt;\nuse std::collections::HashMap;\nuse std::io::{Read, Write};\n",
			"pub fn hi() {}", ruleRustImports,
			"use std::fmt;\nuse std::collections::HashMap;\nuse std::io::{Read, Write};\nuse std::path::PathBuf;\n"),
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, dir, err := runSemanticPair(t, tc.file, tc.base, tc.ours, tc.theirs, "")
			if err != nil {
				t.Fatalf("unexpected error: %v (res=%+v)", err, res)
			}
			if got := readFile(t, dir, tc.file); got != tc.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, tc.want)
			}
			if len(res.Resolutions) != 1 || res.Resolutions[0].Rule != tc.wantRule {
				t.Fatalf("resolutions = %+v, want rule %q", res.Resolutions, tc.wantRule)
			}
		})
	}
}

func TestSemanticLangImportsFailClosed(t *testing.T) {
	const (
		jsBase = "import { a } from './a';\n"
		jsBody = "export const x = a;"
		pyBase = "import os\n"
		pyBody = "x = 1"
		rsBase = "use std::fmt;\n"
		rsBody = "pub fn f() {}"
	)
	cases := []importCase{
		makeImportCase("js_side_effect", "app.ts", jsBase, jsBase+"import './polyfill-a';\n", jsBase+"import './polyfill-b';\n", jsBody, "", ""),
		makeImportCase("js_multiline", "app.ts", jsBase, jsBase+"import {\n  b,\n} from './b';\n", jsBase+"import { c } from './c';\n", jsBody, "", ""),
		makeImportCase("js_conflicting_binding", "app.ts", jsBase, jsBase+"import Foo from './one';\n", jsBase+"import Foo from './two';\n", jsBody, "", ""),
		makeImportCase("js_comment", "app.ts", jsBase, jsBase+"import { b } from './b'; // eslint-disable\n", jsBase+"import { c } from './c';\n", jsBody, "", ""),
		makeImportCase("py_multiline", "mod.py", pyBase, pyBase+"from pkg import (\n    a,\n)\n", pyBase+"import sys\n", pyBody, "", ""),
		makeImportCase("py_wildcard", "mod.py", pyBase, pyBase+"from pkg import *\n", pyBase+"import sys\n", pyBody, "", ""),
		makeImportCase("py_indented", "mod.py", "if True:\n    import os\n", "if True:\n    import os\n    import sys\n", "if True:\n    import os\n    import json\n", pyBody, "", ""),
		makeImportCase("py_conflicting_binding", "mod.py", pyBase, pyBase+"from pkg1 import helper\n", pyBase+"from pkg2 import helper\n", pyBody, "", ""),
		makeImportCase("py_dotted_vs_from_root", "mod.py", pyBase, pyBase+"import foo.bar\n", pyBase+"from other import foo\n", pyBody, "", ""),
		makeImportCase("py_dotted_vs_alias_root", "mod.py", pyBase, pyBase+"import foo.bar\n", pyBase+"import other as foo\n", pyBody, "", ""),
		makeImportCase("rust_glob", "lib.rs", rsBase, rsBase+"use std::io::*;\n", rsBase+"use std::fs;\n", rsBody, "", ""),
		makeImportCase("rust_conflicting_binding", "lib.rs", rsBase, rsBase+"use a::Item;\n", rsBase+"use b::Item;\n", rsBody, "", ""),
		makeImportCase("rust_nested_braces", "lib.rs", rsBase, rsBase+"use std::{io::{Read, Write}};\n", rsBase+"use std::fs;\n", rsBody, "", ""),
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runSemanticPair(t, tc.file, tc.base, tc.ours, tc.theirs, "")
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("expected ErrConflict, got err=%v res=%+v", err, res)
			}
		})
	}
}

func assertAppendBothPass(t *testing.T, file, base, ours, theirs, cfg, want string) {
	t.Helper()
	res, dir, err := runSemanticPair(t, file, base, ours, theirs, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := readFile(t, dir, file); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
	if len(res.Resolutions) != 1 || res.Resolutions[0].Rule != ruleAppendBoth {
		t.Fatalf("resolutions = %+v", res.Resolutions)
	}
}

func TestSemanticAppendBoth(t *testing.T) {
	t.Run("changelog_append", func(t *testing.T) {
		assertAppendBothPass(t, "CHANGELOG.md",
			"# Changelog\n\n## [Unreleased]\n\n- Initial\n",
			"# Changelog\n\n## [Unreleased]\n\n- Initial\n- Ticket A\n",
			"# Changelog\n\n## [Unreleased]\n\n- Initial\n- Ticket B\n",
			"",
			"# Changelog\n\n## [Unreleased]\n\n- Initial\n- Ticket A\n- Ticket B\n",
		)
	})

	t.Run("jsonl_append_eof_no_trailing_newline", func(t *testing.T) {
		assertAppendBothPass(t, "events.jsonl",
			"{\"id\":1}", "{\"id\":1}\n{\"id\":2}", "{\"id\":1}\n{\"id\":3}", "",
			"{\"id\":1}\n{\"id\":2}\n{\"id\":3}",
		)
	})

	t.Run("changelog_modify_existing_fails_closed", func(t *testing.T) {
		_, _, err := runSemanticPair(t, "CHANGELOG.md",
			"# Changelog\n\n- Old entry\n", "# Changelog\n\n- Edited A\n", "# Changelog\n\n- Edited B\n", "")
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("expected ErrConflict when modifying existing base line, got %v", err)
		}
	})

	t.Run("user_configured_append_only_pattern", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "user.yaml")
		if err := os.WriteFile(cfg, []byte("merge:\n  semantic:\n    append_only:\n      - \"lists/*.txt\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		assertAppendBothPass(t, "lists/entries.txt", "one\n", "one\ntwo\n", "one\nthree\n", cfg, "one\ntwo\nthree\n")
	})

	t.Run("repo_config_append_only_ignored", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, ".toolbelt/config.yaml", "merge:\n  semantic:\n    append_only:\n      - \"lists/*.txt\"\n")
		commitFiles(t, dir, map[string]string{"lists/entries.txt": "one\n"})
		addTicket(t, dir, nil, map[string]string{"lists/entries.txt": "one\ntwo\n"})
		addTicket(t, dir, nil, map[string]string{"lists/entries.txt": "one\nthree\n"})
		res, err := semanticRun(t, dir, StrategySemantic, true, "TKT-001", "TKT-002")
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("expected ErrConflict when append_only is only in repo config, got %v", err)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0].Message, "merge.semantic.append_only") {
			t.Fatalf("expected config_untrusted warning, got %+v", res.Warnings)
		}
	})
}
