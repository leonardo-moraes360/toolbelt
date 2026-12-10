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

func TestSemanticLangImportsResolve(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		base     string
		ours     string
		theirs   string
		wantRule string
		want     string
	}{
		{
			name:     "ts_imports_sort_and_dedupe",
			file:     "app.ts",
			base:     "import { base } from './base';\n\nexport const x = base;\n",
			ours:     "import { base } from './base';\nimport { zebra } from './zebra';\nimport type { Shared } from './shared';\n\nexport const x = base;\n",
			theirs:   "import { base } from './base';\nimport alpha from './alpha';\nimport type { Shared } from './shared';\n\nexport const x = base;\n",
			wantRule: ruleJSImports,
			want:     "import { base } from './base';\nimport alpha from './alpha';\nimport type { Shared } from './shared';\nimport { zebra } from './zebra';\n\nexport const x = base;\n",
		},
		{
			name:     "js_imports_removal_and_namespace",
			file:     "index.mjs",
			base:     "import a from './a';\nimport drop from './drop';\n\nconsole.log(a);\n",
			ours:     "import a from './a';\nimport * as ns from './ns';\n\nconsole.log(a);\n",
			theirs:   "import a from './a';\nimport def, { b as b2 } from './b';\n\nconsole.log(a);\n",
			wantRule: ruleJSImports,
			want:     "import a from './a';\nimport def, { b as b2 } from './b';\nimport * as ns from './ns';\n\nconsole.log(a);\n",
		},
		{
			name:     "python_imports_import_before_from",
			file:     "service.py",
			base:     "import os\n\ndef run():\n    return os.getcwd()\n",
			ours:     "import os\nfrom zmod import zfn\nimport sys\n\ndef run():\n    return os.getcwd()\n",
			theirs:   "import os\nfrom amod import afn as a_alias\nimport json\n\ndef run():\n    return os.getcwd()\n",
			wantRule: rulePyImports,
			want:     "import os\nimport json\nimport sys\nfrom amod import afn as a_alias\nfrom zmod import zfn\n\ndef run():\n    return os.getcwd()\n",
		},
		{
			name:     "rust_use_blocks",
			file:     "lib.rs",
			base:     "use std::fmt;\n\npub fn hi() {}\n",
			ours:     "use std::fmt;\nuse std::path::PathBuf;\nuse std::io::{Read, Write};\n\npub fn hi() {}\n",
			theirs:   "use std::fmt;\nuse std::collections::HashMap;\nuse std::io::{Read, Write};\n\npub fn hi() {}\n",
			wantRule: ruleRustImports,
			want:     "use std::fmt;\nuse std::collections::HashMap;\nuse std::io::{Read, Write};\nuse std::path::PathBuf;\n\npub fn hi() {}\n",
		},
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
	cases := []struct {
		name   string
		file   string
		base   string
		ours   string
		theirs string
	}{
		{
			name:   "js_side_effect_import",
			file:   "app.ts",
			base:   "import { a } from './a';\n\nexport const x = a;\n",
			ours:   "import { a } from './a';\nimport './polyfill-a';\n\nexport const x = a;\n",
			theirs: "import { a } from './a';\nimport './polyfill-b';\n\nexport const x = a;\n",
		},
		{
			name:   "js_multiline_import",
			file:   "app.ts",
			base:   "import { a } from './a';\n\nexport const x = a;\n",
			ours:   "import { a } from './a';\nimport {\n  b,\n} from './b';\n\nexport const x = a;\n",
			theirs: "import { a } from './a';\nimport { c } from './c';\n\nexport const x = a;\n",
		},
		{
			name:   "js_conflicting_binding",
			file:   "app.ts",
			base:   "import { a } from './a';\n\nexport const x = a;\n",
			ours:   "import { a } from './a';\nimport Foo from './one';\n\nexport const x = a;\n",
			theirs: "import { a } from './a';\nimport Foo from './two';\n\nexport const x = a;\n",
		},
		{
			name:   "js_comment_directive",
			file:   "app.ts",
			base:   "import { a } from './a';\n\nexport const x = a;\n",
			ours:   "import { a } from './a';\nimport { b } from './b'; // eslint-disable\n\nexport const x = a;\n",
			theirs: "import { a } from './a';\nimport { c } from './c';\n\nexport const x = a;\n",
		},
		{
			name:   "py_multiline_parens",
			file:   "mod.py",
			base:   "import os\n\nx = 1\n",
			ours:   "import os\nfrom pkg import (\n    a,\n)\n\nx = 1\n",
			theirs: "import os\nimport sys\n\nx = 1\n",
		},
		{
			name:   "py_wildcard_and_future",
			file:   "mod.py",
			base:   "import os\n\nx = 1\n",
			ours:   "import os\nfrom pkg import *\n\nx = 1\n",
			theirs: "import os\nimport sys\n\nx = 1\n",
		},
		{
			name:   "py_indented_conditional_import",
			file:   "mod.py",
			base:   "if True:\n    import os\n",
			ours:   "if True:\n    import os\n    import sys\n",
			theirs: "if True:\n    import os\n    import json\n",
		},
		{
			name:   "py_conflicting_binding",
			file:   "mod.py",
			base:   "import os\n\nx = 1\n",
			ours:   "import os\nfrom pkg1 import helper\n\nx = 1\n",
			theirs: "import os\nfrom pkg2 import helper\n\nx = 1\n",
		},
		{
			name:   "rust_glob_import",
			file:   "lib.rs",
			base:   "use std::fmt;\n\npub fn f() {}\n",
			ours:   "use std::fmt;\nuse std::io::*;\n\npub fn f() {}\n",
			theirs: "use std::fmt;\nuse std::fs;\n\npub fn f() {}\n",
		},
		{
			name:   "rust_conflicting_binding",
			file:   "lib.rs",
			base:   "use std::fmt;\n\npub fn f() {}\n",
			ours:   "use std::fmt;\nuse a::Item;\n\npub fn f() {}\n",
			theirs: "use std::fmt;\nuse b::Item;\n\npub fn f() {}\n",
		},
		{
			name:   "rust_nested_braces",
			file:   "lib.rs",
			base:   "use std::fmt;\n\npub fn f() {}\n",
			ours:   "use std::fmt;\nuse std::{io::{Read, Write}};\n\npub fn f() {}\n",
			theirs: "use std::fmt;\nuse std::fs;\n\npub fn f() {}\n",
		},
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
			"{\"id\":1}",
			"{\"id\":1}\n{\"id\":2}",
			"{\"id\":1}\n{\"id\":3}",
			"",
			"{\"id\":1}\n{\"id\":2}\n{\"id\":3}",
		)
	})

	t.Run("changelog_modify_existing_fails_closed", func(t *testing.T) {
		_, _, err := runSemanticPair(t, "CHANGELOG.md",
			"# Changelog\n\n- Old entry\n",
			"# Changelog\n\n- Edited A\n",
			"# Changelog\n\n- Edited B\n",
			"",
		)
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
