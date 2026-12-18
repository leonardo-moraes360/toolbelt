🇺🇸 English | [🇧🇷 Português](docs/pt-BR/README.md)

<p align="center">
  <img src="assets/logo/toolbelt-logo-256.png" alt="Toolbelt Logo" width="200">
</p>

<h1 align="center">toolbelt (<code>tb</code>)</h1>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-blue.svg" alt="License"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white" alt="Go Version"></a>
  <a href="CHANGELOG.md"><img src="https://img.shields.io/badge/Release-v1.1.0-0CD7FF" alt="Release v1.1.0"></a>
  <a href="https://github.com/leonardo-moraes360/toolbelt/actions"><img src="https://github.com/leonardo-moraes360/toolbelt/actions/workflows/ci.yml/badge.svg?event=pull_request" alt="CI"></a>
  <a href="https://modelcontextprotocol.io/"><img src="https://img.shields.io/badge/Protocol-MCP-purple" alt="MCP"></a>
  <a href="https://m8ven.ai/mcp/leonardo-moraes360-toolbelt-fa03ue?s=readme"><img src="https://m8ven.ai/badge/mcp/leonardo-moraes360-toolbelt-fa03ue?v=ac65034c346c6c7522ef08b6df2496ef" alt="M8ven Score"></a>
  <a href="docs/identidade-visual.md"><img src="https://img.shields.io/badge/Theme-Synthwave-ff278c" alt="Theme"></a>
</p>

<p align="center">
  Ship what your coding agents build, with proof. One local binary and MCP server for specs, isolated worktrees, verification, and project memory.
</p>

---

AI coding agents move fast, burn tokens grepping files, forget rules after context compaction, and sometimes get tests to pass by editing the tests or drifting outside the task.

`toolbelt` (`tb`) puts the checks and context layer in one local binary. It works with Claude Code, Cursor, Codex, and Antigravity over the CLI or stdio MCP, and it stays **100% local**: `tb` does not talk to GitHub or any external API.

## How it works

You can use `tb` across four steps from rough idea to merged PR:

1. **Specify before coding.** Turn a short brief into a scoped spec with `tb egm brainstorm` and `tb egm draft`, or write a local `rd.md` ticket listing allowed paths (`## Scope`), forbidden paths (`## Forbidden`), and acceptance checks. To start from a GitHub issue or PR, export it outside `tb` with `gh issue view` or `gh pr view` ([details](docs/cli.md#local-first-no-github)).
2. **Build in isolated worktrees.** Spin up clean git worktrees with `tb workspace` or queue parallel tasks with `tb ticket` and `tb router`, so competing prototypes and agents never step on each other.
3. **Verify everything in one pass.** Run `tb stack verify guard review drift --worktree` to execute your build, typecheck, lint, test suite, coverage floor, headless visual/WCAG 2.2 checks, scope drift check, anti-cheat guard, and fresh-context review before opening a PR.
4. **Keep rules and product memory.** Pin non-negotiable rules in `.toolbelt/invariants.yaml` (`tb mem`) so context compaction never drops them, store product decisions and notes in an Obsidian-compatible Markdown vault (`tb vault`), and query code relationships on demand (`tb graph`).

## Quick start

Initialize your repository, register the MCP server, and run a health check:

```bash
tb init --register-mcp --claude-hook --write-agents
tb doctor
```

Run a full check against your uncommitted working tree:

```bash
tb stack verify guard review drift --worktree
```

To expose `tb` to an MCP client without loading all 62 tool schemas upfront, run `tb mcp --defer` so the agent discovers tools on demand with `tb_tools_search` and keeps responses compact with `response_format: concise`:

```json
{
  "mcpServers": {
    "toolbelt": {
      "command": "tb",
      "args": ["mcp", "--defer"],
      "env": {
        "TB_GRAPH": "on"
      }
    }
  }
}
```

## Installation

### Signed binaries (GitHub Releases)

Download the archive for your OS and architecture (`linux`, `darwin`, or `windows` × `amd64`/`arm64`) from [GitHub Releases](https://github.com/leonardo-moraes360/toolbelt/releases), verify the signature and checksum, then move `tb` onto your `PATH`. Signature verification requires [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/).

```bash
VERSION=v1.1.0
ASSET=toolbelt_1.1.0_linux_amd64.tar.gz
BASE="https://github.com/leonardo-moraes360/toolbelt/releases/download/${VERSION}"

curl -sLO "${BASE}/${ASSET}"
curl -sLO "${BASE}/checksums.txt"
curl -sLO "${BASE}/checksums.txt.sigstore.json"

cosign verify-blob \
  --certificate-identity "https://github.com/leonardo-moraes360/toolbelt/.github/workflows/release.yml@refs/tags/${VERSION}" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  --bundle checksums.txt.sigstore.json \
  checksums.txt

sha256sum -c --ignore-missing checksums.txt
tar -xzf "${ASSET}" tb
sudo mv tb /usr/local/bin/
tb version
```

Each release also publishes an SBOM (`.sbom.json`) and SLSA build provenance (`gh attestation verify`).

### Via Go

```bash
go install github.com/leonardo-moraes360/toolbelt/cmd/tb@latest
```

`go install` with a module version embeds the tagged release version via Go's `debug.ReadBuildInfo()`. Use the GitHub Release archive when you want cosign/SLSA verification and the native local embedding engine.

### Cloud and CI sessions (Claude Code hook)

Pin `min_version` in `.toolbelt/config.yaml` and generate the `SessionStart` hook:

```bash
tb init --claude-hook
```

This creates `.claude/hooks/ensure-tb.sh`, verifies SHA-256 checksums against GitHub Releases (falling back to `go install` if releases are unreachable), and adds the hook to `.claude/settings.json`. Run `tb doctor` to check the installed binary against `min_version`.

### Build from source

```bash
git clone https://github.com/leonardo-moraes360/toolbelt.git
cd toolbelt
make build
./bin/tb version
```

## Under the hood: engineering, security, and multi-agent

Beneath the day-to-day workflow, the same `tb` binary ships a frozen `1.x` core for high-rigor repositories:

- **Fail-closed isolation (`tb sandbox`).** On Linux, Landlock confines child processes to the worktree and a private `HOME`/`TMPDIR`, env vars go through an allowlist, and the local embedding child runs under a seccomp filter that blocks network sockets. Without Landlock, sandboxed commands refuse to run unless you opt in with `--allow-unsandboxed` ([ADR-004](docs/adr/004-sandbox-isolamento.md)).
- **Tamper-resistant verification (`tb verify`, `tb guard`).** Verification reads `verify.*`, `env.*`, `.toolbelt/guard.yaml`, and `.toolbelt/thresholds.yaml` from the committed base ref so a PR cannot relax its own tests or coverage floor. `tb guard` flags deleted tests, added skips, protected-path edits, and config tampering.
- **On-demand code graph and local vectors (`tb graph`).** Disabled by default (`TB_GRAPH=on` or `--enable`). Indexes Go, JavaScript/TypeScript, Python, Rust, frameworks, skills, and docs into `graph.json` with BM25 search, `callers`/`deps`/`impact`, `explain`/`path`, and optional local semantic/hybrid search powered by a vendored `llama.cpp` child ([ADR-011](docs/adr/011-grafo-sob-demanda.md), [ADR-018](docs/adr/018-cgo-componentes-nativos.md)).
- **Parallel delegation and atomic merge (`tb ticket`, `tb router`, `tb merge`).** Run worker agents in isolated worktrees with model tiers, spend accounting, waste-loop watchdogs, and atomic merge strategies (`fail`, `last_wins`, `semantic`, `prompt`) plus post-merge `--verify` gates and receipts.
- **Local multi-vendor bus (`tb bus`).** Coordinate agents from different providers over a local SQLite bus (`bus/0.1`) with single-use invites, epoch-fenced leases, delegation trees (`tb bus tree`), and zero tokens spent while idle ([ADR-013](docs/adr/013-barramento-multi-vendor.md), [ADR-020](docs/adr/020-agent-hierarchy-a2a.md)).
- **AppSec playbooks and isolated labs (`tb red`, `tb blue`, `tb lab`).** Run defensive checks against your repository or exercise 8 vulnerability classes in isolated local sandboxes and rootless Podman labs ([ADR-017](docs/adr/017-appsec-red-blue-labs.md)).
- **Benchmarks (`tb bench`).** Run A/B comparisons with `pass^k`, Wilson confidence intervals, Welch t-tests, Pareto frontiers, and `--impossible` anti-cheat fixtures ([docs/benchmark.md](docs/benchmark.md)).

### Common engineering commands

```bash
# Inspect code structure on demand without grepping
TB_GRAPH=on tb graph index
TB_GRAPH=on tb graph search HandleRequest
TB_GRAPH=on tb graph impact

# Manage tickets, parallel workers, and verified merges locally
tb ticket create --title "Create User model" --scope "src/models/**"
tb ticket create --title "JWT signing" --dep TKT-001
tb router run --agent-cmd "my-agent --task-file $TB_TICKET_FILE"
tb board list
tb merge --strategy semantic --verify --dry-run TKT-001 TKT-002

# Coordinate agents over the local bus (only a human creates channels and invites)
tb bus channel create feature-x --owner claude-main --ttl 2h
tb bus invite feature-x --role worker
tb bus join feature-x --invite K7Q2-9XMD --name codex-1 --vendor openai
tb bus recv --channel feature-x --as codex-1 --wait 20s

# Compare configs A/B
tb bench compare --config-a bench/ab/graph-off.yaml \
                 --config-b bench/ab/graph-on.yaml --fake
```

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                        Human Interface                          │
│  ┌─────────┐    ┌─────────────┐    ┌─────────────────────────┐  │
│  │ tb CLI  │    │ any editor  │    │ Obsidian (external vault)│  │
│  └────┬────┘    └──────┬──────┘    └────────────┬────────────┘  │
└───────┼────────────────┼───────────────────────┼────────────────┘
        │                │                       │
        ▼                ▼                       ▼
┌─────────────────────────────────────────────────────────────────┐
│                         Protocols                               │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────────────────┐  │
│  │ MCP Server  │  │ tb bus/0.1  │  │ JSON-RPC 2.0, local only│  │
│  └─────────────┘  └─────────────┘  └─────────────────────────┘  │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                           Core                                  │
│  ┌────────────┐  ┌────────────┐  ┌────────────┐  ┌───────────┐  │
│  │   Router   │  │  Memory    │  │  Verify    │  │   Graph   │  │
│  └────────────┘  └────────────┘  └────────────┘  └───────────┘  │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                      Storage                                    │
│  ┌─────────────────────┐    ┌─────────────────────────────────┐ │
│  │ Markdown Vault      │───▶│ graph.json (derived, BM25)      │ │
│  │ (read on demand)    │    │ bus.db (SQLite, bus only)       │ │
│  └─────────────────────┘    └─────────────────────────────────┘ │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                        Execution                                │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────────────────┐  │
│  │ Worktrees   │  │ Landlock    │  │ seccomp (embed: no net)│  │
│  │ Git         │  │ (files)     │  │                         │  │
│  └─────────────┘  └─────────────┘  └─────────────────────────┘  │
└─────────────────────────────────────────────────────────────────┘
```

Read the full breakdown in [docs/arquitetura.md](docs/arquitetura.md).

## Site

Landing page: [https://leonardo-moraes360.github.io/toolbelt/](https://leonardo-moraes360.github.io/toolbelt/) (source in [`site/`](site/), publishing notes in [docs/site.md](docs/site.md)).

## Documentation

| Document | Contents |
|----------|----------|
| [docs/cli.md](docs/cli.md) | Complete `tb` command tree with `stable` / `experimental` tiers and exit codes |
| [docs/arquitetura.md](docs/arquitetura.md) | System architecture and Mermaid diagrams |
| [docs/specs/product-builder.md](docs/specs/product-builder.md) | Post-1.0 two-layer Product Builder roadmap ([ADR-021](docs/adr/021-product-builder-layer.md)) |
| [docs/specs/release-1.0.md](docs/specs/release-1.0.md) | Frozen `1.x` stability contract |
| [docs/bus-protocolo.md](docs/bus-protocolo.md) · [docs/bus-harness.md](docs/bus-harness.md) | Local multi-vendor bus (`bus/0.1`) and `tb bus run` harness |
| [docs/benchmark.md](docs/benchmark.md) | KPIs and A/B evaluation methodology |
| [docs/release.md](docs/release.md) | Release verification, cosign, SLSA, and SBOM workflow |
| [docs/site.md](docs/site.md) | Static landing page and GitHub Pages setup |
| [docs/identidade-visual.md](docs/identidade-visual.md) | Logo, Synthwave palette, WCAG contrast tables, and design tokens |
| [docs/adr/](docs/adr/README.md) | Architecture Decision Records (ADR-001 through ADR-021) |
| [docs/campo/SINTESE.md](docs/campo/SINTESE.md) | Field study across 20 public repositories |
| [docs/pesquisa/](docs/pesquisa/) | Primary research sources and design findings |

## Project status and roadmap

`toolbelt` is at **`v1.1.0`** with a frozen `1.x` contract for stable commands, JSON envelopes (`v: "<kind>/1.0"`), exit codes, and MCP tools (62 tools over the official `modelcontextprotocol/go-sdk`, including MCP `2026-07-28` support).

### Shipped in 1.0 and 1.1

- **Core verification and memory:** `tb init`, `tb doctor`, `tb verify` (`tests`, `coverage`, deterministic `visual` + WCAG 2.2 rulers), `tb guard`, `tb review`, `tb drift`, `tb stack` (`--worktree`), `tb mem` (invariants, `snapshot`, `retention`), `tb sandbox` (Linux Landlock + seccomp).
- **Code graph and local search:** `tb graph` (BM25, `callers`/`deps`/`impact`/`explain`/`path`, Go method IDs and line ranges, `NodeSkill`, opt-in local `llama.cpp` vector index with recall@10 semantic 0.670 / hybrid 0.568 vs lexical 0.273 on 44 intent queries).
- **Spec review and knowledge vault:** `tb egm` (Phases A, A.2, B, and C: `brainstorm`, `draft`, `review`, `drift-report`, `bootstrap`, symbol-level drift, living-doc policies) and `tb vault` (Phases A and B: frontmatter, wikilinks, `[[inv:<id>]]`, `refs:`, ontology concepts).
- **Parallel delegation, merge, and bus:** `tb workspace`, `tb ticket`, `tb board`, `tb router` (model tiers, spend accounting, wave scheduling), `tb watchdog`, `tb merge` (`fail`, `last_wins`, `semantic`, `prompt`, `--verify`, `receipts`), and `tb bus` (B0–B5 including delegation trees, `tasks`, `release`, `--dep`, `--path`).
- **AppSec and benchmarking:** `tb red`, `tb blue`, `tb lab` (8 vulnerability classes + rootless Podman driver), and `tb bench` (`pass^k`, Wilson CIs, Welch t-test, `--impossible` anti-cheat mode).
- **MCP server:** `tb mcp` on `modelcontextprotocol/go-sdk` v1.9.1 with `--defer`, `tb_tools_search`, `response_format: concise`, batching, and `notifications/cancelled`.

### What is next (post-1.0)

Work after `v1.1.0` follows the two-layer **Product Builder** roadmap proposed in [ADR-021](docs/adr/021-product-builder-layer.md) and [docs/specs/product-builder.md](docs/specs/product-builder.md):

- **Layer 1 (`tb` core, strictly additive):** cross-platform fail-closed sandboxes for macOS and Windows, builder onboarding presets, Prototype vs. Ship lifecycle workflows, Markdown readiness reports (`--format md`), and local launch-readiness checks.
- **Layer 2 (outside `tb` core):** official portable `SKILL.md` pack, external SaaS bridges / MCP-composition workflows, and a separate visual companion UI (Toolbelt Studio) built over `tb --json` and `.toolbelt/`.
- **Remaining small items:** `tb run`, `tb proc`, and `tb serve` remain planned (use `tb sandbox run` and `tb mcp` today); `tb agent` and `tb md` were dropped ([ADR-020](docs/adr/020-agent-hierarchy-a2a.md)); bubblewrap, cgroups, and a SQLite/FTS5 code index are not planned.

### Command summary

| Command | Tier | What it does |
|---------|------|--------------|
| `tb init` | stable | Detects toolchain, writes `.toolbelt/config.yaml`, registers `.mcp.json` (`--register-mcp`), imports agent rules, installs Claude hook (`--claude-hook`) |
| `tb doctor` | stable | Checks git, config, `min_version`, toolchain, required env vars, invariants, sandbox, and MCP health |
| `tb version` | stable | Prints version, commit, build time, OS/arch, and native embedding engine |
| `tb verify` | stable | Runs `tests`, `coverage`, and `visual` (screenshot + WCAG 2.2) rulers anchored to the base ref |
| `tb guard` | stable | Checks diffs for anti-cheat patterns, deleted tests, added skips, protected paths, and verify-config edits |
| `tb review` | stable | Fresh-context review against local `rd.md` / ticket and project invariants |
| `tb drift` | stable | Detects out-of-scope edits, base-commit drift, and pinned-patch drift against `rd.md` |
| `tb stack` | stable | Runs verify, guard, review, and drift (plus optional vault/egm/seccheck/lab) with shared context |
| `tb mem` | stable | Pins invariants outside compaction (`add`/`list`/`show`/`edit`/`retire`/`search`/`check`/`snapshot`/`retention`) |
| `tb sandbox` | stable | Runs commands inside Landlock filesystem isolation (`check`/`run`) |
| `tb graph` | stable | On-demand code, docs, and skills graph with BM25 and opt-in local vector search (`TB_GRAPH=on`) |
| `tb workspace` | stable | Manages isolated git worktrees (`create`/`list`/`remove`; alias `ws`) |
| `tb ticket` | stable | Manages local work tickets in `.toolbelt/tickets/` |
| `tb merge` | stable | Atomically merges finished tickets (`fail`, `last_wins`, `semantic`, `prompt`) with `--verify` and receipts |
| `tb mcp` | stable | Stateless stdio MCP server (62 tools, `--defer`, `response_format: concise`, `--bus-as`) |
| `tb board` · `tb router` · `tb watchdog` | experimental | Local ticket board, foreground multi-worker scheduler, and health/waste watchdogs |
| `tb bus` | experimental | Local SQLite multi-vendor bus (`channel`/`invite`/`join`/`send`/`recv`/`claim`/`complete`/`tasks`/`release`/`tree`/`run`/`discover`) |
| `tb egm` | experimental | Spec brainstorming, drafting, review loops, drift reports, and CI trust receipts |
| `tb vault` | experimental | Obsidian-compatible Markdown vault with frontmatter, wikilinks, invariant links, and `refs:` |
| `tb red` · `tb blue` · `tb lab` | experimental | AppSec offensive/defensive playbooks, repo checks, and isolated vulnerability labs |
| `tb bench` | experimental | Benchmark runner and statistical A/B comparison harness |
| `tb tools` | experimental | BM25 search over the `tb` MCP tool catalog |

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the branch workflow, Conventional Commits, ADR process, development setup, and documentation translation rules.

## Inspirations

- [Graphify](https://github.com/Graphify-Labs/graphify) — mapping codebases into queryable knowledge graphs ([ADR-006](docs/adr/006-inspiracoes-graphify-obsidian.md), [ADR-014](docs/adr/014-graphify-reimplementacao.md))
- [Obsidian](https://obsidian.md/) — local-first Markdown vaults with wikilinks and backlinks ([ADR-006](docs/adr/006-inspiracoes-graphify-obsidian.md), [ADR-016](docs/adr/016-vault-fase-a.md))
- [Elephant-Goldfish Model](https://github.com/google/elephant-goldfish-model) — fresh-context review, author/reviewer separation, and drift detection ([ADR-007](docs/adr/007-inspiracao-elephant-goldfish.md), [ADR-015](docs/adr/015-egm-nativo.md))

## License

[Apache License 2.0](LICENSE) — Copyright 2026 Leonardo Moraes
