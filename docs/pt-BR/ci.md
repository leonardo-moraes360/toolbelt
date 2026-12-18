[🇺🇸 English](../ci.md) | 🇧🇷 Português

# CI

O CI de PR roda em `pull_request` (`opened`, `synchronize`, `reopened`, `ready_for_review`) contra `main`, guiado por um planner baseado em caminhos alterados para que mudanças em documentação, site ou Go puro não disparem builds C/C++ multi-OS/arch nem análises CodeQL irrelevantes. Um novo push no mesmo PR cancela a execução em andamento.

O CI de PR fica em [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml), comandado por [`.github/scripts/ci-plan.mjs`](../../.github/scripts/ci-plan.mjs) e [`.github/scripts/ci-plan-lib.mjs`](../../.github/scripts/ci-plan-lib.mjs).

## Jobs

| Job | O que verifica | Roda quando o PR toca |
| --- | --- | --- |
| Plan (changed files) | Roda os testes dos scripts de CI ([`.github/scripts/test/`](../../.github/scripts/test/)), verifica se toda action de terceiros está fixada por SHA de 40 caracteres com comentário de versão ([`check-actions-pinned.mjs`](../../.github/scripts/check-actions-pinned.mjs)), lista os arquivos alterados e publica o plano de jobs. | sempre |
| Test | Roda `go test -v -race -timeout=20m` em todos os pacotes (excluindo `bench/fixtures`) e envia cobertura. | código Go, assets `//go:embed`, testes e `testdata/` (`cmd/`, `internal/`, `bench/egm-spike/`, excluindo arquivos C em `internal/embed/native/`), `go.mod`, `go.sum`, `bench/tasks/`, `bench/fixtures/` |
| Lint | Roda `golangci-lint` v2 ([`.golangci.yml`](../../.golangci.yml)). | código Go/assets/testes/`testdata/` (excluindo arquivos C em `internal/embed/native/`), `go.mod`, `go.sum`, `.golangci.yml` |
| govulncheck | Verifica vulnerabilidades conhecidas alcançáveis pelo código Go. | código Go de produção e assets `//go:embed`, `go.mod`, `go.sum` |
| Build | Compila `tb` e `fake-agent`, faz cross-build dos 6 alvos de release (`GOOS`/`GOARCH`) e valida `tb version` / `tb help`. | código Go de produção e assets `//go:embed`, `go.mod`, `go.sum` |
| Benchmark (Fake Agent) | Roda `./bin/tb bench run --fake -r 1` e publica `bench/results/`. | código Go de produção e assets `//go:embed`, `go.mod`, `go.sum`, `bench/tasks/`, `bench/fixtures/`, `bench/ab/` |
| Docs & supply-chain checks | Subconjunto rápido de `go test` (`./cmd/tb`, `./internal/egm`, `./internal/graph/eval`) que valida espelhamento EN/pt-BR, exemplos CLI contra o Cobra, tabelas de exit codes, árvore de tiers, asserções de spec/ADR do EGM, caminhos de docs do eval de grafo e guardas de supply chain do release. | `docs/**/*.md`, docs Markdown da raiz, `.goreleaser.yaml`, `.github/workflows/release.yml` (ignorado quando `Test` já roda todos os pacotes Go, exceto em execução completa) |
| Site build (Astro + Pagefind) | Roda `pnpm --dir site install --frozen-lockfile` e `pnpm --dir site site:build`. | `site/`, `docs/`, `assets/`, docs Markdown da raiz, `.github/workflows/pages.yml` |
| Native gate (`ubuntu-24.04`, `ubuntu-24.04-arm`) | Gate C/C++ do ADR-018: lint do shim (`gcc`/`clang` `-Werror`, `clang-format`, `clang-tidy`, `cppcheck`), hash da árvore vendorizada, testes `-tags embednative`, auditoria AVX, teste QEMU Nehalem, checagem `strace` de inicializadores estáticos, ASan+UBSan e `libFuzzer` de 5 minutos. | `third_party/llama.cpp/`, `internal/embed/`, `internal/version/`, `cmd/tb/graph_embed.go`, `cmd/tb/main.go`, `.github/embed-smoke-model.txt`, `scripts/{build-native,native-gate,native-fuzz,vendor-llama,ci-smoke-model}.sh`, `scripts/avx-audit.py`, `go.mod`, `go.sum` |
| Native cross-build + Native run (6 alvos OS/arch) | Compila `tb` com `embednative` + Zig fixado em Linux/macOS/Windows (`amd64`/`arm64`), valida PIE/RELRO/piso glibc 2.28 no Linux e executa `tb version` + `__graph-embed --smoke` no runner de cada SO. | `third_party/llama.cpp/`, código de produção em `internal/embed/` e `internal/version/` (excluindo `internal/embed/native/{fuzz/,.clang-format,.clang-tidy}`), `cmd/tb/{graph_embed,main}.go`, `.github/embed-smoke-model.txt`, `scripts/{build-native,native-gate,vendor-llama,ci-smoke-model,zig-*,darwin-stubs}.sh`, `go.mod`, `go.sum` |
| CodeQL (`actions`, `go`, `c-cpp`) | Roda análise `security-extended` apenas para as linguagens afetadas (`c-cpp` bloqueia alertas no shim e ignora o código vendorizado em `third_party/`). | `actions`: `.github/{workflows,actions}/`; `go`: código Go de produção, `go.mod`, `go.sum`; `c-cpp`: `third_party/llama.cpp/`, `internal/embed/native/` (fora fuzz/testes), `scripts/{build-native,vendor-llama}.sh` |
| CI OK | Job único de gate: passa quando `Plan` passou e todos os jobs agendados passaram (jobs pulados pelo plano são esperados). | sempre |

## Execuções completas e override

- Mudanças em `.github/workflows/ci.yml`, `.github/actions/` ou nos scripts do planner em `.github/scripts/` (exceto `check-actions-pinned.mjs` e `.github/scripts/test/`) ativam `full=true` e rodam todos os jobs.
- Adicionar a label `ci:full` ao PR força uma execução completa no próximo push, ignorando a detecção por caminhos.
- Outros workflows (`pages.yml`, `release.yml`, `codeql.yml`, `zizmor.yml`, `scorecard.yml`, `stress.yml`, `native-fuzz.yml`, `native-advisories.yml`) são escopados para disparar apenas `CodeQL (actions)` mais o job que depende deles (`Site build` para `pages.yml`, `Docs & supply-chain checks` para `release.yml`).
- Edições apenas em testes Go e `testdata/` (fora de `internal/embed` e `internal/version`) rodam somente `Test` e `Lint`.
- Como o `ci.yml` roda em `pull_request` (nunca em `push` para `main`), o badge de CI no README usa `?event=pull_request`, enquanto `codeql.yml`, `stress.yml`, `native-fuzz.yml`, `native-advisories.yml` e `scorecard.yml` cobrem as checagens agendadas na `main`.

## Pré-visualização e testes locais

Veja o que o CI rodaria para a branch atual:

```bash
node .github/scripts/ci-plan.mjs origin/main HEAD
```

Rode os testes do planner e do verificador de actions fixadas localmente (sem dependências externas):

```bash
node --test .github/scripts/test/*.mjs
node .github/scripts/check-actions-pinned.mjs
```

## Outros workflows

Workflows agendados, de deploy e de release rodam fora do gate de PR:

- [`.github/workflows/codeql.yml`](../../.github/workflows/codeql.yml) — baseline semanal (segunda 06:27 UTC) e manual de CodeQL no repositório completo (`go`, `actions`, `c-cpp`), incluindo abertura/atualização de issue de acompanhamento para alertas upstream no `llama.cpp` vendorizado.
- [`.github/workflows/pages.yml`](../../.github/workflows/pages.yml) — publica `site/dist` no GitHub Pages em pushes para `main` que alterem site, docs ou assets.
- [`.github/workflows/zizmor.yml`](../../.github/workflows/zizmor.yml) — audita os workflows de GitHub Actions em PRs que toquem `.github/workflows/**` ou `.github/actions/**`.
- [`.github/workflows/native-advisories.yml`](../../.github/workflows/native-advisories.yml) — checagem diária e em PRs de advisories em `third_party/llama.cpp/**` e `scripts/native-advisories.sh`.
- [`.github/workflows/native-fuzz.yml`](../../.github/workflows/native-fuzz.yml) — `libFuzzer` noturno de 1 hora.
- [`.github/workflows/stress.yml`](../../.github/workflows/stress.yml) — suíte noturna `go test -race -count=10`.
- [`.github/workflows/scorecard.yml`](../../.github/workflows/scorecard.yml) — análise semanal do OpenSSF Scorecard.
- [`.github/workflows/release.yml`](../../.github/workflows/release.yml) — draft assinado com GoReleaser, matriz de smoke em 6 SOs, piso glibc 2.28/Nehalem e publicação em tags `v*`.

## Proteção de branch

Exija o status check **CI OK** na `main` (em **Settings → Rules**) para garantir que todos os jobs agendados passem enquanto os jobs pulados propositalmente permanecem verdes.
