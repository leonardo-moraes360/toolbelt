/**
 * Files whose change can affect every job in PR CI (`full = true`).
 *
 * Non-CI workflows (pages, release, codeql, zizmor, scorecard, stress,
 * native-fuzz, native-advisories) and self-tested/pinned-check scripts are
 * routed specifically below instead of forcing every Go, site, native, and
 * CodeQL job.
 */
export const INFRA = [
  /^\.github\/workflows\/ci\.yml$/,
  /^\.github\/actions\//,
  /^\.github\/scripts\/(?!check-actions-pinned\.mjs$|test\/)/,
];

export const PLAN_KEYS = [
  "full",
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
  "codeql_matrix",
];

const ROOT_DOCS = /^(README|CONTRIBUTING|CODE_OF_CONDUCT|SECURITY|CHANGELOG)\.md$/;
const DOCS_MD = /^docs\/.*\.md$/;
const SUPPLY_CHAIN_GUARD = /^(\.goreleaser\.yaml|\.github\/workflows\/release\.yml)$/;

const SITE_INPUTS = [
  /^site\//,
  /^docs\//,
  /^assets\//,
  ROOT_DOCS,
  /^\.github\/workflows\/pages\.yml$/,
];

const GO_MOD = /^go\.(mod|sum)$/;
const GO_LINT_CONFIG = /^\.golangci\.yml$/;
const GO_CODE_ROOTS = /^(cmd|internal|bench\/egm-spike)\//;
const NATIVE_C_ONLY = /^internal\/embed\/native\/(?!.*\.go$)/;
const GO_TEST_OR_DATA = /^(cmd|internal|bench\/egm-spike)\/(?:.*_test\.go$|(?:.*\/)?testdata\/)/;

const BENCH_TEST_INPUTS = /^bench\/(tasks|fixtures)\//;
const BENCH_INPUTS = /^bench\/(tasks|fixtures|ab)\//;

const NATIVE_FUZZ_OR_LINT =
  /^internal\/embed\/native\/(fuzz\/|\.(?:clang-format|clang-tidy)$)/;
const NATIVE_TEST_GO = /^internal\/(embed|version)\/.*_test\.go$/;
const NATIVE_ONLY_SCRIPTS = /^scripts\/(native-fuzz\.sh|avx-audit\.py)$/;
const NATIVE_CROSS_ONLY_SCRIPTS = /^scripts\/(zig-(?:cc|c\+\+|ar|ranlib|target)|darwin-stubs)\.sh$/;
const NATIVE_CODEQL_SCRIPTS = /^scripts\/(build-native|vendor-llama)\.sh$/;
const NATIVE_SHARED_FILES = [
  /^third_party\/llama\.cpp\//,
  /^\.github\/embed-smoke-model\.txt$/,
  /^scripts\/(build-native|native-gate|vendor-llama|ci-smoke-model)\.sh$/,
  /^cmd\/tb\/(graph_embed|main)\.go$/,
];

export function isFullRun(files, ciFull = false) {
  return Boolean(ciFull) || files.some((f) => INFRA.some((re) => re.test(f)));
}

function isGoProdFile(f) {
  if (!GO_CODE_ROOTS.test(f)) return false;
  if (NATIVE_C_ONLY.test(f)) return false;
  if (GO_TEST_OR_DATA.test(f)) return false;
  return true;
}

function isGoTestOnlyFile(f) {
  return GO_TEST_OR_DATA.test(f) && !NATIVE_C_ONLY.test(f);
}

function isNativeSharedFile(f) {
  if (NATIVE_SHARED_FILES.some((re) => re.test(f))) return true;
  if (/^internal\/embed\/native\//.test(f)) {
    return !NATIVE_FUZZ_OR_LINT.test(f) && !NATIVE_TEST_GO.test(f);
  }
  if (/^internal\/(embed|version)\//.test(f)) {
    return !NATIVE_TEST_GO.test(f);
  }
  return false;
}

function isCodeqlCppFile(f) {
  if (/^third_party\/llama\.cpp\//.test(f)) return true;
  if (NATIVE_CODEQL_SCRIPTS.test(f)) return true;
  if (/^internal\/embed\/native\//.test(f)) {
    return !NATIVE_FUZZ_OR_LINT.test(f) && !NATIVE_TEST_GO.test(f);
  }
  return false;
}

export function planFor(files, { ciFull = false } = {}) {
  const touched = (re) => files.some((f) => re.test(f));
  const full = isFullRun(files, ciFull);

  const goMod = touched(GO_MOD);
  const goLintConfig = touched(GO_LINT_CONFIG);
  const goProd = files.some(isGoProdFile);
  const goTestOnly = files.some(isGoTestOnlyFile);
  const benchTests = touched(BENCH_TEST_INPUTS);
  const benchInputs = touched(BENCH_INPUTS);

  const goTest = full || goMod || goProd || goTestOnly || benchTests;
  const goLint = full || goMod || goProd || goTestOnly || goLintConfig;
  const goVuln = full || goMod || goProd;
  const goBuild = full || goMod || goProd;
  const benchFake = full || goMod || goProd || benchInputs;

  const docsGuard = touched(ROOT_DOCS) || touched(DOCS_MD) || touched(SUPPLY_CHAIN_GUARD);
  const docsCheck = full || (docsGuard && !goTest);

  const site = full || files.some((f) => SITE_INPUTS.some((re) => re.test(f)));

  const nativeShared = files.some(isNativeSharedFile);
  const nativeOnly =
    touched(NATIVE_FUZZ_OR_LINT) || touched(NATIVE_TEST_GO) || touched(NATIVE_ONLY_SCRIPTS);
  const nativeCrossOnly = touched(NATIVE_CROSS_ONLY_SCRIPTS);

  const native = full || goMod || nativeShared || nativeOnly;
  const nativeCross = full || goMod || nativeShared || nativeCrossOnly;

  const codeqlMatrix = [];
  if (full || touched(/^\.github\/(workflows|actions)\//)) {
    codeqlMatrix.push({ language: "actions", "build-mode": "none" });
  }
  if (full || goMod || goProd) {
    codeqlMatrix.push({ language: "go", "build-mode": "manual" });
  }
  if (full || files.some(isCodeqlCppFile)) {
    codeqlMatrix.push({ language: "c-cpp", "build-mode": "manual" });
  }

  return {
    full,
    go_test: goTest,
    go_lint: goLint,
    go_vuln: goVuln,
    go_build: goBuild,
    bench_fake: benchFake,
    docs_check: docsCheck,
    site,
    native,
    native_cross: nativeCross,
    codeql: codeqlMatrix.length > 0,
    codeql_matrix: JSON.stringify(codeqlMatrix),
  };
}

export function planLines(plan) {
  return Object.entries(plan)
    .map(([k, v]) => `${k}=${v}`)
    .join("\n")
    .concat("\n");
}

export function planSummary(plan, files) {
  const rows = Object.entries(plan)
    .map(([k, v]) => `| \`${k}\` | \`${v}\` |`)
    .join("\n");
  const list = files.length ? files.map((f) => `- \`${f}\``).join("\n") : "_none_";
  return `### CI plan\n\n| output | value |\n| --- | --- |\n${rows}\n\n<details><summary>${files.length} changed files</summary>\n\n${list}\n</details>\n`;
}
