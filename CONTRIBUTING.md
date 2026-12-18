🇺🇸 English | [🇧🇷 Português](docs/pt-BR/CONTRIBUTING.md)

# Contributing to toolbelt

Thanks for wanting to help build `toolbelt` (`tb`). Whether you are fixing a bug in the Go core, tightening a security check, improving onboarding docs, or proposing a Product Builder workflow, this guide covers how changes get reviewed and merged.

## Project status and contract

`toolbelt` is on the **`1.x` stable line** (current release: `v1.1.0`). What has shipped lives in [CHANGELOG.md](CHANGELOG.md), architectural decisions live in [docs/adr/](docs/adr/README.md), and the stability contract is defined in [docs/specs/release-1.0.md](docs/specs/release-1.0.md).

Keep two rules in mind before opening a PR:

- **Stable `1.x` compatibility.** Stable commands, flags, exit codes, JSON envelopes (`v: "<kind>/1.0"`), and MCP tool schemas only grow additively in `1.x`. Any breaking change requires a `2.0` spec first. Experimental commands and tools may change in a minor release.
- **Two-layer boundary ([ADR-021](docs/adr/021-product-builder-layer.md)).** The `tb` binary stays 100% local, zero-network, and fail-closed. Features that need outbound network calls, OAuth, or a visual UI belong in Layer 2 (Skills, external bridges, or a companion app) rather than inside `cmd/tb`.

## Project invariants

Run `tb mem list` before starting work. The rules in `.toolbelt/invariants.yaml` take precedence over ad-hoc shortcuts, including:

- Never modify `tests/hidden/` or `.toolbelt/thresholds.yaml`.
- Never add a silent no-sandbox fallback (Landlock stays fail-closed).
- Never enable `tb graph` by default (`TB_GRAPH=on` or `--enable`).
- Never add cgo dependencies outside the allowlisted vendored `llama.cpp` shim (`internal/embed/native`); SQLite stays pure Go via `modernc.org/sqlite`.
- Update English docs and their `docs/pt-BR/` translations in the same PR.

## Branch and PR workflow

Branch off `main` using a descriptive prefix:

```
main                 # stable release line
├── feature/*        # additive features
├── fix/*            # bug fixes
├── docs/*           # documentation and site updates
├── adr/*            # ADR proposals
└── chore/*          # maintenance, CI, releases
```

1. Fork the repository and create a branch from `main`:
   ```bash
   git checkout -b fix/my-change
   ```
2. Make focused changes with tests.
3. Run `make check` locally (plus `tb stack verify guard --worktree` if you have `tb` installed).
4. Commit with Conventional Commits and push your branch.
5. Open a Pull Request against `main` describing the change, why it is needed, and how you verified it.

Every PR must pass CI (`go test`, `golangci-lint`, contract and documentation mirror tests, plus the native C/C++ gate when touching `internal/embed/native` or `third_party/llama.cpp`) and receive an independent review.

## Conventional Commits

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) in English:

```
<type>[optional scope]: <description>

[optional body]

[optional footer]
```

| Type | Use |
|------|-----|
| `feat` | New additive feature |
| `fix` | Bug fix |
| `docs` | Documentation changes |
| `style` | Formatting without behavior changes |
| `refactor` | Internal restructuring without behavior changes |
| `test` | Adding or updating tests |
| `chore` | Build, dependencies, CI, or release chores |
| `adr` | ADR proposal or status update |

Examples:

```bash
feat(graph): add callers query
fix(sandbox): reject missing Landlock kernel support cleanly
docs(readme): reposition around dual-track workflow
chore(ci): update golangci-lint pin
```

## Proposing an ADR

Write an Architecture Decision Record whenever a change affects multiple packages, introduces a significant trade-off, changes a trust boundary, or adds a new architectural component.

1. Create `docs/adr/NNN-short-title.md` and its mirror at `docs/pt-BR/adr/NNN-short-title.md` using the template in [docs/adr/README.md](docs/adr/README.md).
2. Add the entry to both `docs/adr/README.md` and `docs/pt-BR/adr/README.md` with status `proposed`.
3. Open a PR on `adr/NNN-short-title`.
4. After review and approval, update the status to `accepted`.

## Development setup

### Requirements

| Tool | Version | Purpose |
|------|---------|---------|
| Go | per `go.mod` (currently 1.27+) | Pure Go build by default (`CGO_ENABLED=0`; SQLite via `modernc.org/sqlite`) |
| `golangci-lint` | current | Static analysis (`make lint`, matching CI) |
| Linux with Landlock | kernel ≥ 5.13 | Fail-closed sandbox execution and sandbox tests |
| C/C++ toolchain / Zig (optional) | pinned in `scripts/` | Only needed when building with `-tags embednative` for vendored `llama.cpp` ([ADR-018](docs/adr/018-cgo-componentes-nativos.md)) |

### Build and test

```bash
git clone https://github.com/leonardo-moraes360/toolbelt.git
cd toolbelt

make build     # produces bin/tb and bin/fake-agent
make test      # runs Go tests
make lint      # runs golangci-lint
make check     # fmt + vet + lint + test
```

If you keep a verified release binary in `~/go/bin/tb`, test local changes with `./bin/tb` instead of running `make install`.

### Repository layout

```
toolbelt/
├── cmd/
│   ├── tb/                # Cobra CLI entrypoint and contract tests
│   └── fake-agent/        # Deterministic fake agent for benchmarks
├── internal/              # Core packages: bench, bus, busdiscover, busrun, config,
│                          # contracttest, doctor, egm, embed, envelope, execenv,
│                          # git, gitref, graph, guard, lab, log, mcp, mdparse, mem,
│                          # merge, registry, review, router, sandbox, secplay,
│                          # secrets, stack, ticket, vault, vecsearch, verify,
│                          # version, workspace
├── bench/                 # Benchmark tasks, fixtures, and A/B configs
├── labs/                  # Isolated AppSec lab fixtures (including Podman)
├── scripts/               # Native build, hardening, fuzz, SBOM, and CI gates
├── third_party/llama.cpp/ # Allowlisted vendored subset for local embeddings
├── site/                  # Static landing page (GitHub Pages)
└── docs/                  # English docs (source of truth) + docs/pt-BR/ mirror
    ├── adr/               # Architecture Decision Records
    ├── specs/             # Feature and release specifications
    ├── campo/             # Field studies and dogfood log
    └── pesquisa/          # Research notes and primary sources
```

## Code and documentation style

### Go

- Follow [Effective Go](https://go.dev/doc/effective_go).
- Format with `gofmt` / `goimports` and keep `golangci-lint` clean.
- Place unit tests next to the code they exercise (`foo_test.go`).
- When modifying CLI commands, flags, or MCP tools, check whether contract snapshots (`cmd/tb/testdata/contract/cli.json`, `internal/registry/testdata/contract/mcp.json`) and `docs/cli.md` need updating.

### Documentation

- English is the source of truth; root docs (`README.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `CHANGELOG.md`) and `docs/**/*.md` must have matching Brazilian Portuguese files under `docs/pt-BR/` in the same PR ([docs/TRANSLATION.md](docs/TRANSLATION.md)). `TestDocsTranslationMirrorComplete` enforces this in CI.
- Keep prose plain and direct. Preserve CLI commands, flags, JSON field names, and literal output verbatim across translations.
- Use Mermaid diagrams when they clarify architecture or data flow.

## Communication

- **Issues:** bug reports, feature proposals, and questions.
- **Pull Requests:** code review and technical discussion.
- **Security issues:** never open a public issue; follow [SECURITY.md](SECURITY.md).

## Code of Conduct

This project follows the [Contributor Covenant 2.1](CODE_OF_CONDUCT.md). Participating here means agreeing to those standards.

## License

Contributions are licensed under the project's [Apache License 2.0](LICENSE).
