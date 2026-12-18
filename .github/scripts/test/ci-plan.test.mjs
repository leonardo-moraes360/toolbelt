import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, it } from "node:test";

import { INFRA, PLAN_KEYS, isFullRun, planFor, planLines, planSummary } from "../ci-plan-lib.mjs";

const repoRoot = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");

const CODEQL_ACTIONS = { language: "actions", "build-mode": "none" };
const CODEQL_GO = { language: "go", "build-mode": "manual" };
const CODEQL_CPP = { language: "c-cpp", "build-mode": "manual" };

const NOTHING = {
  full: false,
  go_test: false,
  go_lint: false,
  go_vuln: false,
  go_build: false,
  bench_fake: false,
  docs_check: false,
  site: false,
  native: false,
  native_cross: false,
  codeql: false,
  codeql_matrix: "[]",
};

const plan = (files) => planFor(files);

function assertEverythingOn(p, why) {
  assert.equal(p.full, true, `${why}: full`);
  for (const key of [
    "go_test",
    "go_lint",
    "go_vuln",
    "go_build",
    "bench_fake",
    "docs_check",
    "site",
    "native",
    "native_cross",
    "codeql",
  ]) {
    assert.equal(p[key], true, `${why}: ${key}`);
  }
  assert.deepEqual(
    JSON.parse(p.codeql_matrix),
    [CODEQL_ACTIONS, CODEQL_GO, CODEQL_CPP],
    `${why}: codeql_matrix`,
  );
}

describe("infra files run everything", () => {
  const infraFiles = [
    ".github/workflows/ci.yml",
    ".github/actions/setup-native/action.yml",
    ".github/scripts/ci-plan.mjs",
    ".github/scripts/ci-plan-lib.mjs",
  ];
  for (const file of infraFiles) {
    it(`${file} forces the full run`, () => {
      assert.equal(isFullRun([file]), true);
      assertEverythingOn(plan([file]), file);
    });
  }

  it("every INFRA rule has at least one fixture here", () => {
    const matched = INFRA.map((re) => infraFiles.filter((f) => re.test(f)).length);
    matched.forEach((count, i) => assert.ok(count > 0, `INFRA[${i}] (${INFRA[i]}) matches no fixture`));
  });

  it("non-CI workflows, scoped scripts, and metadata files are not full infra", () => {
    for (const file of [
      ".github/dependabot.yml",
      ".github/CODEOWNERS",
      ".github/pull_request_template.md",
      ".github/embed-smoke-model.txt",
      ".github/workflows/pages.yml",
      ".github/workflows/release.yml",
      ".github/workflows/codeql.yml",
      ".github/workflows/zizmor.yml",
      ".github/workflows/scorecard.yml",
      ".github/workflows/stress.yml",
      ".github/workflows/native-fuzz.yml",
      ".github/workflows/native-advisories.yml",
      ".github/scripts/check-actions-pinned.mjs",
      ".github/scripts/test/ci-plan.test.mjs",
      "go.mod",
      "site/package.json",
    ]) {
      assert.equal(isFullRun([file]), false, file);
    }
  });

  it("one infra file in a mixed change forces the full run", () => {
    assertEverythingOn(plan(["docs/ci.md", "site/src/docs.json", ".github/workflows/ci.yml"]), "mixed + ci.yml");
  });
});

describe("ci:full and empty diffs", () => {
  it("CI_FULL=1 runs everything with no changed file", () => {
    assertEverythingOn(planFor([], { ciFull: true }), "ci:full");
  });

  it("an empty diff without CI_FULL runs nothing", () => {
    assert.deepEqual(plan([]), NOTHING);
  });

  it("a falsy ciFull does not force the full run", () => {
    assert.deepEqual(planFor(["AGENTS.md"], { ciFull: "" }), NOTHING);
    assert.deepEqual(planFor(["AGENTS.md"], { ciFull: false }), NOTHING);
  });
});

describe("docs, site, and metadata changes skip Go binaries and native builds", () => {
  it("docs-only changes run only docs_check and site", () => {
    const p = plan([
      "README.md",
      "docs/cli.md",
      "docs/pt-BR/cli.md",
      "docs/pt-BR/README.md",
      "CHANGELOG.md",
    ]);
    assert.deepEqual(p, {
      ...NOTHING,
      docs_check: true,
      site: true,
    });
  });

  it("site-only and assets-only changes run only site", () => {
    for (const file of [
      "site/src/layouts/Landing.astro",
      "site/package.json",
      "site/pnpm-lock.yaml",
      "site/src/docs.json",
      "assets/logo/logo.svg",
    ]) {
      assert.deepEqual(plan([file]), { ...NOTHING, site: true }, file);
    }
  });

  it("pages.yml + site + docs runs only site, docs_check, and actions CodeQL", () => {
    const p = plan([
      ".github/workflows/pages.yml",
      "site/src/lib/landing.ts",
      "docs/site.md",
      "docs/pt-BR/site.md",
    ]);
    assert.deepEqual(p, {
      ...NOTHING,
      docs_check: true,
      site: true,
      codeql: true,
      codeql_matrix: JSON.stringify([CODEQL_ACTIONS]),
    });
  });

  it("pages.yml alone runs only site and actions CodeQL", () => {
    assert.deepEqual(plan([".github/workflows/pages.yml"]), {
      ...NOTHING,
      site: true,
      codeql: true,
      codeql_matrix: JSON.stringify([CODEQL_ACTIONS]),
    });
  });

  it("release.yml runs docs_check (supply chain guard) and actions CodeQL", () => {
    assert.deepEqual(plan([".github/workflows/release.yml"]), {
      ...NOTHING,
      docs_check: true,
      codeql: true,
      codeql_matrix: JSON.stringify([CODEQL_ACTIONS]),
    });
  });

  it(".goreleaser.yaml runs only docs_check (supply chain guard)", () => {
    assert.deepEqual(plan([".goreleaser.yaml"]), {
      ...NOTHING,
      docs_check: true,
    });
  });

  it("other non-CI workflows run only actions CodeQL", () => {
    for (const file of [
      ".github/workflows/codeql.yml",
      ".github/workflows/zizmor.yml",
      ".github/workflows/scorecard.yml",
      ".github/workflows/stress.yml",
      ".github/workflows/native-fuzz.yml",
      ".github/workflows/native-advisories.yml",
    ]) {
      assert.deepEqual(
        plan([file]),
        { ...NOTHING, codeql: true, codeql_matrix: JSON.stringify([CODEQL_ACTIONS]) },
        file,
      );
    }
  });

  it("non-published meta files and self-tested scripts run nothing beyond Plan and CI OK", () => {
    for (const file of [
      "AGENTS.md",
      "CLAUDE.md",
      "LICENSE",
      ".editorconfig",
      ".gitignore",
      ".sonarcloud.properties",
      ".github/dependabot.yml",
      ".github/CODEOWNERS",
      ".github/pull_request_template.md",
      ".github/scripts/check-actions-pinned.mjs",
      ".github/scripts/test/ci-plan.test.mjs",
      "scripts/sbom.sh",
      "scripts/native-advisories.sh",
      "labs/sqli/README.md",
    ]) {
      assert.deepEqual(plan([file]), NOTHING, file);
    }
  });
});

describe("Go source, test, lint, and bench routing", () => {
  it("regular Go production code and go:embed assets run Go jobs, bench_fake, and Go CodeQL — skipping native and site", () => {
    for (const file of [
      "internal/mcp/server.go",
      "cmd/tb/bus.go",
      "bench/egm-spike/main.go",
      "internal/egm/personas/adversary.md",
      "internal/egm/standards/owasp.md",
      "internal/secplay/corpus/red/sqli.md",
    ]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          go_test: true,
          go_lint: true,
          go_vuln: true,
          go_build: true,
          bench_fake: true,
          codeql: true,
          codeql_matrix: JSON.stringify([CODEQL_GO]),
        },
        file,
      );
    }
  });

  it("Go test-only and testdata edits outside native run only go_test and go_lint", () => {
    for (const file of [
      "internal/mcp/server_test.go",
      "internal/busrun/run_test.go",
      "cmd/tb/docs_cli_test.go",
      "internal/graph/testdata/sample.go",
      "bench/egm-spike/spike_test.go",
      "bench/egm-spike/testdata/case.txt",
    ]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          go_test: true,
          go_lint: true,
        },
        file,
      );
    }
  });

  it("docs + Go test edit skips redundant docs_check because go_test runs cmd/tb", () => {
    assert.deepEqual(plan(["docs/cli.md", "internal/mcp/server_test.go"]), {
      ...NOTHING,
      go_test: true,
      go_lint: true,
      site: true,
    });
  });

  it(".golangci.yml runs only go_lint", () => {
    assert.deepEqual(plan([".golangci.yml"]), { ...NOTHING, go_lint: true });
  });

  it("bench/tasks and bench/fixtures run go_test and bench_fake; bench/ab runs bench_fake", () => {
    for (const file of ["bench/tasks/t1.yaml", "bench/fixtures/impossible-1/main.go"]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          go_test: true,
          bench_fake: true,
        },
        file,
      );
    }
    assert.deepEqual(plan(["bench/ab/graph-on.yaml"]), { ...NOTHING, bench_fake: true });
  });

  it("go.mod and go.sum run Go jobs, native, native_cross, and Go CodeQL (skipping site and docs_check)", () => {
    for (const file of ["go.mod", "go.sum"]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          go_test: true,
          go_lint: true,
          go_vuln: true,
          go_build: true,
          bench_fake: true,
          native: true,
          native_cross: true,
          codeql: true,
          codeql_matrix: JSON.stringify([CODEQL_GO]),
        },
        file,
      );
    }
  });
});

describe("native C/C++ and cross-build routing", () => {
  it("C/C++ shim and vendored llama.cpp run native, native_cross, and c-cpp CodeQL without untagged Go jobs", () => {
    for (const file of [
      "internal/embed/native/tbembed.c",
      "internal/embed/native/tbembed.h",
      "internal/embed/native/link_cxx.cpp",
      "internal/embed/native/CMakeLists.txt",
      "third_party/llama.cpp/MANIFEST",
      "third_party/llama.cpp/src/llama.cpp",
      "scripts/build-native.sh",
      "scripts/vendor-llama.sh",
    ]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          native: true,
          native_cross: true,
          codeql: true,
          codeql_matrix: JSON.stringify([CODEQL_CPP]),
        },
        file,
      );
    }
  });

  it("Go files inside internal/embed/native trigger Go jobs, native, native_cross, and both Go + c-cpp CodeQL", () => {
    assert.deepEqual(plan(["internal/embed/native/native_cgo.go"]), {
      ...NOTHING,
      go_test: true,
      go_lint: true,
      go_vuln: true,
      go_build: true,
      bench_fake: true,
      native: true,
      native_cross: true,
      codeql: true,
      codeql_matrix: JSON.stringify([CODEQL_GO, CODEQL_CPP]),
    });
  });

  it("Go files in internal/embed, internal/version, cmd/tb/graph_embed.go, and cmd/tb/main.go trigger Go jobs + native + native_cross without c-cpp CodeQL", () => {
    for (const file of [
      "internal/embed/smoke.go",
      "internal/embed/cpu_amd64.go",
      "internal/version/version.go",
      "cmd/tb/graph_embed.go",
      "cmd/tb/main.go",
    ]) {
      assert.deepEqual(
        plan([file]),
        {
          ...NOTHING,
          go_test: true,
          go_lint: true,
          go_vuln: true,
          go_build: true,
          bench_fake: true,
          native: true,
          native_cross: true,
          codeql: true,
          codeql_matrix: JSON.stringify([CODEQL_GO]),
        },
        file,
      );
    }
  });

  it("native gate scripts and smoke model pin run native and native_cross without CodeQL", () => {
    for (const file of [
      "scripts/native-gate.sh",
      "scripts/ci-smoke-model.sh",
      ".github/embed-smoke-model.txt",
    ]) {
      assert.deepEqual(
        plan([file]),
        { ...NOTHING, native: true, native_cross: true },
        file,
      );
    }
  });

  it("fuzz harness, clang configs, and native-only scripts run only native (skipping native_cross and CodeQL)", () => {
    for (const file of [
      "internal/embed/native/fuzz/fuzz_embed.c",
      "internal/embed/native/.clang-format",
      "internal/embed/native/.clang-tidy",
      "scripts/native-fuzz.sh",
      "scripts/avx-audit.py",
    ]) {
      assert.deepEqual(plan([file]), { ...NOTHING, native: true }, file);
    }
  });

  it("embed and version *_test.go run go_test, go_lint, and native (skipping native_cross and CodeQL)", () => {
    for (const file of [
      "internal/embed/client_test.go",
      "internal/embed/native/smoke_test.go",
      "internal/version/version_test.go",
    ]) {
      assert.deepEqual(
        plan([file]),
        { ...NOTHING, go_test: true, go_lint: true, native: true },
        file,
      );
    }
  });

  it("zig and darwin-stubs cross-build scripts run only native_cross", () => {
    for (const file of [
      "scripts/zig-cc.sh",
      "scripts/zig-c++.sh",
      "scripts/zig-ar.sh",
      "scripts/zig-ranlib.sh",
      "scripts/zig-target.sh",
      "scripts/darwin-stubs.sh",
    ]) {
      assert.deepEqual(plan([file]), { ...NOTHING, native_cross: true }, file);
    }
  });
});

describe("the published interface", () => {
  it("every plan key is published, in order", () => {
    assert.deepEqual(Object.keys(plan(["internal/mcp/server.go"])), PLAN_KEYS);
  });

  it("ci.yml reads and consumes exactly the keys the plan publishes", () => {
    const yml = readFileSync(join(repoRoot, ".github", "workflows", "ci.yml"), "utf8");
    const published = new Set([...yml.matchAll(/steps\.plan\.outputs\.([a-z_]+)/g)].map((m) => m[1]));
    assert.deepEqual([...published].sort(), [...PLAN_KEYS].sort());

    const consumed = new Set([...yml.matchAll(/needs\.plan\.outputs\.([a-z_]+)/g)].map((m) => m[1]));
    for (const key of consumed) {
      assert.ok(PLAN_KEYS.includes(key), `unknown needs.plan.outputs.${key} in ci.yml`);
    }
    assert.deepEqual(
      [...consumed].sort(),
      PLAN_KEYS.filter((k) => k !== "full").sort(),
    );
  });

  it("ci-ok needs every other job defined in ci.yml", () => {
    const yml = readFileSync(join(repoRoot, ".github", "workflows", "ci.yml"), "utf8");
    const jobsSection = yml.slice(yml.indexOf("\njobs:\n") + "\njobs:\n".length);
    const jobIds = [...jobsSection.matchAll(/^  ([a-z0-9-]+):\s*$/gm)]
      .map((m) => m[1])
      .filter((id) => id !== "ci-ok");
    const ciOkIdx = jobsSection.indexOf("  ci-ok:");
    assert.ok(ciOkIdx >= 0, "ci-ok job must exist in ci.yml");
    const ciOkBlock = jobsSection.slice(ciOkIdx);
    const needsMatch = /needs:\s*\[([^\]]+)\]/.exec(ciOkBlock);
    assert.ok(needsMatch, "ci-ok must declare needs: [...]");
    const ciOkNeeds = needsMatch[1]
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    assert.deepEqual([...ciOkNeeds].sort(), [...jobIds].sort());
  });

  it("the lines are the booleans and JSON strings GitHub expects", () => {
    const lines = planLines(plan(["AGENTS.md"]));
    assert.equal(
      lines,
      "full=false\ngo_test=false\ngo_lint=false\ngo_vuln=false\ngo_build=false\nbench_fake=false\ndocs_check=false\nsite=false\nnative=false\nnative_cross=false\ncodeql=false\ncodeql_matrix=[]\n",
    );
  });

  it("the step summary lists the plan and every changed file", () => {
    const summary = planSummary(plan(["docs/ci.md", "README.md"]), ["docs/ci.md", "README.md"]);
    assert.match(summary, /^### CI plan\n\n\| output \| value \|\n\| --- \| --- \|\n/);
    assert.match(summary, /\| `full` \| `false` \|/);
    assert.match(summary, /<details><summary>2 changed files<\/summary>/);
    assert.ok(summary.includes("- `docs/ci.md`"));
    assert.ok(planSummary(plan([]), []).includes("_none_"));
  });
});

describe("the CLI wrapper", () => {
  const script = join(repoRoot, ".github", "scripts", "ci-plan.mjs");

  const run = (args, env) =>
    execFileSync(process.execPath, [script, ...args], {
      cwd: repoRoot,
      encoding: "utf8",
      env: { ...process.env, GITHUB_OUTPUT: "", GITHUB_STEP_SUMMARY: "", CI_FULL: "", ...env },
    });

  it("prints usage and exits 2 without a base ref", () => {
    assert.throws(
      () => run([], {}),
      (err) => {
        assert.equal(err.status, 2);
        assert.match(err.stderr, /usage: ci-plan\.mjs <base-sha> \[head-ref\]/);
        return true;
      },
    );
  });

  it("reports a missing git instead of spawning one from PATH", () => {
    assert.throws(
      () => run(["HEAD", "HEAD"], { PATH: "" }),
      (err) => {
        assert.equal(err.status, 3);
        assert.match(err.stderr, /ci-plan: git not found on PATH/);
        return true;
      },
    );
  });

  it("writes GITHUB_OUTPUT and GITHUB_STEP_SUMMARY when set", () => {
    const dir = mkdtempSync(join(tmpdir(), "ci-plan-test-"));
    try {
      const output = join(dir, "output.txt");
      const summary = join(dir, "summary.md");
      const stdout = run(["HEAD", "HEAD"], { GITHUB_OUTPUT: output, GITHUB_STEP_SUMMARY: summary });
      assert.equal(stdout, "");
      assert.match(readFileSync(output, "utf8"), /^full=false\n/);
      assert.match(readFileSync(summary, "utf8"), /### CI plan/);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
