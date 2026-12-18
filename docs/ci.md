🇺🇸 English | [🇧🇷 Português](pt-BR/ci.md)

# CI

PR CI runs on `pull_request` (`opened`, `synchronize`, `reopened`, `ready_for_review`) against `main`, gated by a path-based planner so documentation, site, or pure-Go changes do not trigger multi-OS/arch C/C++ builds or unrelated CodeQL scans. A new push to the same PR cancels any run still in progress.

PR CI lives in [`.github/workflows/ci.yml`](../.github/workflows/ci.yml), driven by [`.github/scripts/ci-plan.mjs`](../.github/scripts/ci-plan.mjs) and [`.github/scripts/ci-plan-lib.mjs`](../.github/scripts/ci-plan-lib.mjs).

## Jobs

| Job | What it checks | Runs when the PR touches |
| --- | --- | --- |
| Plan (changed files) | Runs CI script tests ([`.github/scripts/test/`](../.github/scripts/test/)), verifies every third-party action is pinned to a 40-char commit SHA with a version comment ([`check-actions-pinned.mjs`](../.github/scripts/check-actions-pinned.mjs)), lists changed files, and outputs the job plan. | always |
| Test | Runs `go test -v -race -timeout=20m` across all packages (excluding `bench/fixtures`) and uploads coverage. | Go source, `//go:embed` assets, tests, and `testdata/` (`cmd/`, `internal/`, `bench/egm-spike/`, excluding C-only files in `internal/embed/native/`), `go.mod`, `go.sum`, `bench/tasks/`, `bench/fixtures/` |
| Lint | Runs `golangci-lint` v2 ([`.golangci.yml`](../.golangci.yml)). | Go source/assets/tests/`testdata/` (excluding C-only files in `internal/embed/native/`), `go.mod`, `go.sum`, `.golangci.yml` |
| govulncheck | Checks for known vulnerabilities reachable from Go code. | non-test Go source and `//go:embed` assets, `go.mod`, `go.sum` |
| Build | Builds `tb` and `fake-agent`, cross-builds all 6 release OS/arch targets (`GOOS`/`GOARCH`), and runs `tb version` / `tb help`. | non-test Go source and `//go:embed` assets, `go.mod`, `go.sum` |
| Benchmark (Fake Agent) | Runs `./bin/tb bench run --fake -r 1` and uploads `bench/results/`. | non-test Go source and `//go:embed` assets, `go.mod`, `go.sum`, `bench/tasks/`, `bench/fixtures/`, `bench/ab/` |
| Docs & supply-chain checks | Fast `go test` subset (`./cmd/tb`, `./internal/egm`, `./internal/graph/eval`) validating EN/pt-BR doc mirrors, Cobra CLI examples, exit-code tables, command tiers, EGM spec/ADR assertions, graph eval doc paths, and release supply-chain guards. | `docs/**/*.md`, root Markdown docs, `.goreleaser.yaml`, `.github/workflows/release.yml` (skipped when `Test` already runs all Go packages, except on full runs) |
| Site build (Astro + Pagefind) | Runs `pnpm --dir site install --frozen-lockfile` and `pnpm --dir site site:build`. | `site/`, `docs/`, `assets/`, root Markdown docs, `.github/workflows/pages.yml` |
| Native gate (`ubuntu-24.04`, `ubuntu-24.04-arm`) | ADR-018 C/C++ quality gate: shim lint (`gcc`/`clang` `-Werror`, `clang-format`, `clang-tidy`, `cppcheck`), vendored tree hash, `-tags embednative` tests, AVX audit, QEMU Nehalem check, `strace` static-init check, ASan+UBSan, and 5-minute `libFuzzer`. | `third_party/llama.cpp/`, `internal/embed/`, `internal/version/`, `cmd/tb/graph_embed.go`, `cmd/tb/main.go`, `.github/embed-smoke-model.txt`, `scripts/{build-native,native-gate,native-fuzz,vendor-llama,ci-smoke-model}.sh`, `scripts/avx-audit.py`, `go.mod`, `go.sum` |
| Native cross-build + Native run (6 OS/arch targets) | Builds `tb` with `embednative` + pinned Zig across Linux/macOS/Windows (`amd64`/`arm64`), checks Linux PIE/RELRO/glibc 2.28 floor, and runs `tb version` + `__graph-embed --smoke` on each target OS runner. | `third_party/llama.cpp/`, non-test `internal/embed/` & `internal/version/` (excluding `internal/embed/native/{fuzz/,.clang-format,.clang-tidy}`), `cmd/tb/{graph_embed,main}.go`, `.github/embed-smoke-model.txt`, `scripts/{build-native,native-gate,vendor-llama,ci-smoke-model,zig-*,darwin-stubs}.sh`, `go.mod`, `go.sum` |
| CodeQL (`actions`, `go`, `c-cpp`) | Runs `security-extended` CodeQL analysis only for touched languages (`c-cpp` gates alerts in the shim and ignores vendored `third_party/`). | `actions`: `.github/{workflows,actions}/`; `go`: non-test Go source, `go.mod`, `go.sum`; `c-cpp`: `third_party/llama.cpp/`, non-fuzz/non-test `internal/embed/native/`, `scripts/{build-native,vendor-llama}.sh` |
| CI OK | Single gate job: passes when `Plan` succeeded and every scheduled job passed (skipped jobs are expected). | always |

## Full runs and overrides

- Changes to `.github/workflows/ci.yml`, `.github/actions/`, or planner scripts under `.github/scripts/` (outside `check-actions-pinned.mjs` and `.github/scripts/test/`) set `full=true` and run every job.
- Adding the `ci:full` label to a PR forces a full run on the next push, ignoring path detection.
- Non-CI workflows (`pages.yml`, `release.yml`, `codeql.yml`, `zizmor.yml`, `scorecard.yml`, `stress.yml`, `native-fuzz.yml`, `native-advisories.yml`) are scoped so they only trigger `CodeQL (actions)` plus any job that reads them (`Site build` for `pages.yml`, `Docs & supply-chain checks` for `release.yml`).
- Pure Go test-only and `testdata/` edits (outside `internal/embed` and `internal/version`) run only `Test` and `Lint`.
- Because `ci.yml` runs on `pull_request` (never on `push` to `main`), the README CI badge uses `?event=pull_request`, while `codeql.yml`, `stress.yml`, `native-fuzz.yml`, `native-advisories.yml`, and `scorecard.yml` cover scheduled checks on `main`.

## Previewing and testing locally

Preview what CI would run for the current branch:

```bash
node .github/scripts/ci-plan.mjs origin/main HEAD
```

Run the planner and action-pin tests locally (no dependencies required):

```bash
node --test .github/scripts/test/*.mjs
node .github/scripts/check-actions-pinned.mjs
```

## Other workflows

Scheduled, deployment, and release workflows run outside PR gating:

- [`.github/workflows/codeql.yml`](../.github/workflows/codeql.yml) — weekly (Monday 06:27 UTC) and manual full-repo CodeQL baseline (`go`, `actions`, `c-cpp`), including tracking issues for upstream alerts in vendored `llama.cpp`.
- [`.github/workflows/pages.yml`](../.github/workflows/pages.yml) — deploys `site/dist` to GitHub Pages on pushes to `main` touching the site, docs, or assets.
- [`.github/workflows/zizmor.yml`](../.github/workflows/zizmor.yml) — audits GitHub Actions workflows on PRs touching `.github/workflows/**` or `.github/actions/**`.
- [`.github/workflows/native-advisories.yml`](../.github/workflows/native-advisories.yml) — daily + PR check on `third_party/llama.cpp/**` and `scripts/native-advisories.sh` advisories.
- [`.github/workflows/native-fuzz.yml`](../.github/workflows/native-fuzz.yml) — nightly 1-hour `libFuzzer` run.
- [`.github/workflows/stress.yml`](../.github/workflows/stress.yml) — nightly `go test -race -count=10` stress suite.
- [`.github/workflows/scorecard.yml`](../.github/workflows/scorecard.yml) — weekly OpenSSF Scorecard analysis.
- [`.github/workflows/release.yml`](../.github/workflows/release.yml) — signed GoReleaser draft, 6-OS smoke matrix, glibc 2.28/Nehalem floor checks, and publish on `v*` tags.

## Branch protection

Require the **CI OK** status check on `main` (in **Settings → Rules**) so every scheduled job must pass while intentionally skipped jobs stay green.
