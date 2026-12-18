🇺🇸 English | [🇧🇷 Português](../pt-BR/adr/021-product-builder-layer.md)

# ADR-021: Two-layer architecture for the Product Builder path (preserving the 1.0 local-first kernel)

## Status

proposed (2026-12-18). Post-1.0 initiative; does not change the `v1.0.0` freeze ([release-1.0.md](../specs/release-1.0.md)). Full phased plan and requirements: [`docs/specs/product-builder.md`](../specs/product-builder.md).

## Context

The **Product Builder** workflow (as framed in [productbuilder.net/pt](https://www.productbuilder.net/pt)) describes builders — founders, product managers, designers, domain experts, and full-stack engineers — who both decide what to build and ship working software themselves using AI coding agents (Claude Code, Cursor, OpenAI Codex), Spec-Driven Development (SDD), portable `SKILL.md` skills, and composable MCP servers. Their core loop compresses *"we should solve this"* to *"here, try it"* into hours rather than sprints across five stages:

1. **Discover & specify** (fast problem framing and Spec-Driven Development when moving to production).
2. **Prototype & build** (disposable prototypes to learn quickly, plus small direct PRs and internal tools).
3. **Verify & review** (tests, visual checks, scope checks, independent review before merging).
4. **Ship & launch** (assets, SEO, performance, security hygiene, preview deploys, launch checklists).
5. **Learn & retain product context** (notes, hypotheses, decisions linked to real code).

### Current fit and friction in `toolbelt` (`v1.0.0-rc.8`)

`toolbelt` (`tb`) already implements the hardest deterministic parts of Spec-Driven Development and agent governance:

- Unbiased spec drafting and fresh-context review (`tb egm brainstorm`, `tb egm draft`, `tb egm review`).
- Pre-PR working-tree verification (`tb stack verify guard review drift --worktree`).
- Deterministic visual regression and WCAG 2.2 contrast checks (`tb verify --ruler visual`).
- Obsidian-compatible Markdown vault (`tb vault`) and invariants pinned outside context compaction (`tb mem`).
- Agent onboarding and lean MCP ergonomics (`tb init --register-mcp --claude-hook --write-agents`, `tb mcp --defer`, `response_format: concise`, and `SKILL.md` indexing in `tb graph`).

However, taking `toolbelt` all the way onto the Product Builder path carries **high friction** across four dimensions:

1. **Identity and rigor mismatch:** `tb` was engineered as a zero-trust, adversarial-verification, and AppSec CLI. Its strictness (for example, `base_ref`-anchored verify configs and multi-round EGM gates) protects production repositories but slows down disposable prototyping and fast UI iteration.
2. **Onboarding, platform, and surface friction:** installation currently leads with `curl` + `cosign` + manual binary moves; Landlock/seccomp isolation is Linux-only while most Product Builders use macOS or Windows; the CLI exposes 26 top-level commands and 52–58 MCP tools with heavy systems/AppSec jargon (`epoch fencing`, `matched-rigor CMA`, `red`/`blue`/`lab`); and there is no visual UI (`tb md` was dropped in [ADR-016](016-vault-fase-a.md)).
3. **100% local-first invariant vs. connected SaaS workflows:** `tb` intentionally does not talk to GitHub or any external API ([docs/cli.md](../cli.md#local-first-no-github)), requiring manual creation of `rd.md`. Product Builders work continuously with GitHub Issues/PRs, Figma, Linear/Notion, and preview hosts (Vercel, Netlify, Cloudflare).
4. **Contract freeze and project invariants:** `.toolbelt/invariants.yaml` and [release-1.0.md](../specs/release-1.0.md) freeze the 1.0 stable CLI/MCP contract and enforce strict invariants:
   - `tb` is 100% local and opens no network; network belongs only to child processes or external programs configured by the human ([ADR-013](013-barramento-multi-vendor.md), [ADR-020](020-agent-hierarchy-a2a.md)).
   - The sandbox is fail-closed; never add a silent no-sandbox fallback ([ADR-004](004-sandbox-isolamento.md)).
   - The code graph stays on demand (`TB_GRAPH=on` / `--enable`) ([ADR-011](011-grafo-sob-demanda.md)).
   - Implementer and evaluator remain separate ([ADR-007](007-inspiracao-elephant-goldfish.md)).
   - `cgo` stays restricted to the allowlisted vendored native component ([ADR-018](018-cgo-componentes-nativos.md)).
   - English and `pt-BR` documentation stay synchronized ([docs/TRANSLATION.md](../TRANSLATION.md)).

Adding network calls, OAuth, a web server, or silent sandbox relaxation directly into the `tb` binary would violate these invariants and dilute the 1.0 contract. Conversely, doing nothing leaves `toolbelt` inaccessible to Product Builders.

## Decision

Adopt a **two-layer architecture** that commits to the full Product Builder path (distribution, cross-platform sandbox, full 5-stage lifecycle, official Skill Pack, external bridges, and a companion visual UI) **without modifying the 1.0 invariants or breaking the `tb` core contract**.

### 1. Layer 1 — `tb` Core Engine (preserved intact)

- `tb` remains a **100% local, zero-network-listener, fail-closed, deterministic engine** under semver `1.x`.
- All stable CLI commands, flags, exit codes, JSON envelopes (`v: "<kind>/1.0"`), and MCP schemas remain backwards-compatible.
- Only strictly additive `1.x` capabilities land inside `tb`:
  - **Cross-platform fail-closed sandbox backends** (separate follow-up ADR) so macOS and Windows users get real isolation without silent fallbacks.
  - **Builder onboarding preset** (`tb init --profile builder`) detecting modern web stacks, registering `.mcp.json` with `--defer`, and installing the official Skill Pack.
  - **Human-readable summary formatting** (e.g. Markdown/PR-checklist output on `tb stack`) alongside existing JSON envelopes.
  - **Explicit rigor modes** distinguishing fast exploratory prototyping (*Prototype* mode in isolated worktrees) from production promotion (*Ship* mode engaging the full `tb stack` / `rd.md` / `guard` gates).
  - **Opt-in launch readiness checks** (local, deterministic web/app hygiene checks complementing `tb verify --ruler visual`, `tb blue check`, and secret scanning).

### 2. Layer 2 — Product Builder Surface (separate components above `tb`)

All capabilities that require a GUI, outbound network/OAuth, hosted integrations, or opinionated multi-tool orchestration live **outside** the `tb` core binary and interact with `tb` exclusively through its stable contracts (`tb ... --json`, `tb mcp --defer`, and on-disk Markdown/YAML artifacts in `.toolbelt/`):

1. **Official Skill Pack (`SKILL.md`):** portable skills (compatible with Claude Code, Cursor, OpenAI Codex, and Antigravity) that hide CLI flags behind natural-language builder workflows (`/tb-idea-to-spec`, `/tb-prototype`, `/tb-promote-to-prod`, `/tb-check`, `/tb-visual-review`, `/tb-launch-checklist`, `/tb-pr-ready`).
2. **External Bridges / Connectors:** standalone programs or MCP-composition workflows following the exact trust boundary of [ADR-020](020-agent-hierarchy-a2a.md) — the bridge holds network credentials and translates GitHub Issues/PRs, preview deploy URLs (Vercel/Netlify/Cloudflare/GitHub Pages), and design/product docs (Figma/Linear/Notion) into local `rd.md`, `.toolbelt/vault/` notes, or `tb bus` messages. `tb` itself never opens external connections.
3. **Toolbelt Studio (companion UI):** a separate local/desktop application (either a separate companion entrypoint or sibling repository, decided before Phase 3) that reads `.toolbelt/` and executes `tb ... --json`. It reimplements zero core logic and surfaces five builder-focused views: product/spec pipeline, visual diff gallery (`tb verify --ruler visual` + WCAG 2.2), `tb stack` readiness dashboard, worktree/agent/merge control, and Markdown vault/invariants workspace.
4. **Frictionless distribution:** Homebrew tap/cask and one-line SHA-256-verified installers (Linux/macOS/Windows), while preserving `cosign` + SLSA provenance verification for CI and security-sensitive users.
5. **Dual-track positioning:** landing page and README lead with the Product Builder happy path (Idea/Spec → Parallel Build → Visual & Scope Check → Ship), while keeping the full engineering, security, AppSec (`red`/`blue`/`lab`), multi-vendor bus (`bus`), and benchmarking (`bench`) stack accessible under an explicit *"Under the hood / Engineering & Security"* track.

### 3. Sequencing gate

- **Phase 0 is mandatory:** `v1.0.0` of `tb` must finish its soak and ship first. No Product Builder feature work is mixed into the `v1.0.0` freeze branch or release criteria.
- Subsequent phases (Phases 1–4, detailed in [`docs/specs/product-builder.md`](../specs/product-builder.md)) deliver value incrementally: adoption foundation (Phase 1) → full CLI lifecycle & bridges (Phase 2) → Toolbelt Studio UI (Phase 3) → ecosystem publishing (Phase 4).

## Consequences

### Positive

- **Zero regression on existing guarantees:** every invariant in `.toolbelt/invariants.yaml` stays true; the `tb` binary keeps its minimal Go dependency tree, supply-chain auditability, and 1.0 semver contract.
- **Unlocks the Product Builder audience:** macOS/Windows users, PMs, designers, and solo founders gain a low-friction entry point (1-line install, Skills, visual feedback, GitHub/preview workflows) backed by real deterministic verification instead of prompt wrappers.
- **Strong differentiation:** while AI coding tools (Claude Code, Cursor, Codex) add native worktrees and prompts, `toolbelt` differentiates through vendor independence, adversarial anti-cheat verification, deterministic visual/WCAG rulers, and a local-first Markdown vault integrated with the code graph.
- **Clean separation of blast radius:** UI frameworks, OAuth tokens, and third-party API churn stay isolated in Layer 2 and cannot destabilize the `tb` verification engine.

### Negative

- **3×–5× maintenance surface:** supporting cross-platform sandboxes, Homebrew/installers, Skills, external bridges, and a companion UI (including macOS/Windows signing/notarization) adds substantial ongoing engineering effort.
- **UX tension between rigor and speed:** poorly designed transitions between *Prototype* and *Ship* modes — or cryptic fail-closed errors — can frustrate non-infrastructure builders.
- **Focus dispersion risk:** maintaining active feature velocity across `red`/`blue`/`lab`, `bus`, and `bench` simultaneously with Layer 2 is unrealistic for a solo maintainer; those experimental modules may need to stay in maintenance mode during Phases 1–3.
- **Moving competitive target:** native agent IDEs evolve rapidly, requiring Layer 2 to stay focused on vendor-neutral orchestration and objective verification rather than duplicating editor features.

## Alternatives Considered

### Alternative A: Direct pivot inside the `tb` binary (add HTTP UI, GitHub API, and relaxed sandbox directly to `tb`)

- **Description:** embed a web server, GitHub/Vercel clients, and automatic no-sandbox fallback directly inside `cmd/tb`.
- **Why not chosen:** violates core invariants (`tb` opens no network, fail-closed sandbox, minimal dependencies), breaks the trust boundary established in ADR-004, ADR-013, and ADR-020, and risks destabilizing the `v1.0.0` contract freeze.

### Alternative B: Lightweight façade only (Skill Pack + docs rewording, no macOS sandbox, no bridges, no UI)

- **Description:** keep `toolbelt` strictly a terminal tool and only publish 3–5 `SKILL.md` files and an updated README.
- **Why not chosen:** low friction to build, and in fact forms the core of Phase 1, but by itself does not solve the macOS sandbox blocker, manual `rd.md`/PR friction, launch readiness gap, or lack of visual feedback required to genuinely serve Product Builders end-to-end.

### Alternative C: Stay strictly an infrastructure/AppSec CLI for senior engineers

- **Description:** keep current positioning and ignore the Product Builder persona.
- **Why not chosen:** misses the broader market shift toward AI-native Product Builders adopting Spec-Driven Development, where `toolbelt`'s existing verification, visual ruler, EGM, and vault primitives are already a strong technical match.

## References

- [Product Builder (pt)](https://www.productbuilder.net/pt) — role definition, Spec-Driven Development guide, Skills directory, and MCP Servers directory.
- [Spec: Product Builder path (Phases 0–4)](../specs/product-builder.md)
- [1.0.0 readiness plan](../specs/release-1.0.md)
- [ADR-004: Sandbox isolation](004-sandbox-isolamento.md)
- [ADR-007: Elephant-Goldfish Model](007-inspiracao-elephant-goldfish.md)
- [ADR-011: On-demand code graph](011-grafo-sob-demanda.md)
- [ADR-013: Local multi-vendor agent bus](013-barramento-multi-vendor.md)
- [ADR-016: Markdown vault, Phase A](016-vault-fase-a.md)
- [ADR-018: cgo for native components](018-cgo-componentes-nativos.md)
- [ADR-020: Agent hierarchy and A2A](020-agent-hierarchy-a2a.md)
