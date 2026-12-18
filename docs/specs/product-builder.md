🇺🇸 English | [🇧🇷 Português](../pt-BR/specs/product-builder.md)

# Spec: Product Builder path — two-layer roadmap (Phases 0–4)

Author: toolbelt · Status: Draft (proposed, post-1.0) · Date: 2026-12-18 · Decision: [ADR-021](../adr/021-product-builder-layer.md) · Related: [release-1.0.md](release-1.0.md), [ADR-004](../adr/004-sandbox-isolamento.md), [ADR-016](../adr/016-vault-fase-a.md), [ADR-020](../adr/020-agent-hierarchy-a2a.md)

## Overview

This specification defines the complete, high-ambition roadmap to expand `toolbelt` onto the **Product Builder** path (as characterized by [productbuilder.net/pt](https://www.productbuilder.net/pt)) **without losing any capability, security guarantee, or 1.0 contract** already built into `tb`.

It formalizes the **two-layer architecture** proposed in [ADR-021](../adr/021-product-builder-layer.md):

- **Layer 1 (`tb` Core Engine):** preserved 100% local, zero-network, fail-closed, semver `1.x` compatible, receiving only strictly additive ergonomics (cross-platform fail-closed sandboxes, builder init profile, Markdown summary output, Prototype/Ship modes, and local launch-readiness checks).
- **Layer 2 (Product Builder Surface):** built cleanly above `tb`'s versioned JSON envelopes (`v: "<kind>/1.0"`), `tb mcp --defer`, and `.toolbelt/` Markdown files — consisting of an official `SKILL.md` pack, external SaaS bridges, frictionless cross-platform distribution, dual-track documentation, and a companion visual UI (**Toolbelt Studio**).

```mermaid
graph TB
    subgraph L2["Layer 2 — Product Builder Surface (UI, network, opinionated workflows)"]
        STUDIO["Toolbelt Studio<br/>(companion local/desktop UI)"]
        SKILLS["Official Skill Pack<br/>(SKILL.md for Claude/Cursor/Codex)"]
        BRIDGES["External Bridges<br/>(GitHub · Preview Deploy · Figma/Linear/Notion)"]
    end

    subgraph CONTRACT["Stable 1.x Contract Boundary"]
        JSON["CLI + --json (envelopes v1.0)"]
        MCP["tb mcp --defer (concise format)"]
        DISK[".toolbelt/ (vault, tickets, invariants) + rd.md"]
    end

    subgraph L1["Layer 1 — tb Core Engine (100% local, zero-network, fail-closed)"]
        SDD["Spec & Review<br/>egm · review · drift · vault · mem"]
        QUAL["Verification & Guardrails<br/>verify (tests/cov/visual/launch) · guard · stack"]
        EXEC["Isolation & Parallelism<br/>sandbox (Linux/macOS/Win) · workspace · ticket · router · merge"]
        ADV["Engineering & Security<br/>graph · bus · red/blue/lab · bench"]
    end

    STUDIO --> JSON
    STUDIO --> DISK
    SKILLS --> MCP
    SKILLS --> JSON
    BRIDGES --> DISK
    BRIDGES --> JSON

    JSON --> SDD
    JSON --> QUAL
    JSON --> EXEC
    MCP --> SDD
    MCP --> QUAL
    MCP --> ADV
    DISK --> SDD
    DISK --> EXEC
```

## Current state and friction map (`v1.0.0-rc.8`)

| Dimension | Current state in `tb` | Friction for Product Builders | Target state (this spec) |
|---|---|---|---|
| **Identity & rigor** | Zero-trust adversarial CLI for senior engineers & AppSec | Slows disposable prototyping; intimidating terminology | Dual-track positioning + explicit **Prototype** vs. **Ship** modes |
| **Installation** | `curl` + `cosign` + manual `tar`/`mv` or `go install` | High barrier on macOS/Windows | Homebrew tap/cask + 1-line SHA-256 installer (keeping `cosign`/SLSA) |
| **Sandbox (macOS/Win)** | Linux Landlock + seccomp; fail-closed elsewhere | Blocks macOS/Windows builders on first run | Native fail-closed sandbox backends for macOS & Windows (dedicated ADR) |
| **CLI/MCP surface** | 26 top-level commands, 52–58 MCP tools (`--defer` opt-in) | Cognitive overload | `tb init --profile builder` enables `--defer` + installs 7 intent-driven `SKILL.md`s |
| **Lifecycle coverage** | Strong in Verify/Review; partial in Spec (`egm`); zero in Ship/Launch | Missing prototype loop, launch checks, deploy previews | Full 5-stage loop: Idea/Spec → Prototype/Build → Verify → Ship → Learn |
| **External services** | 100% local, manual `rd.md` export from `gh` | Daily copy-paste friction with Issues/PRs/Figma/Vercel | Layer-2 Bridges + MCP-composition skills (`tb` stays 100% offline) |
| **User interface** | CLI + JSON only (`tb md` dropped in ADR-016) | Hard for PMs/designers to review visual diffs & readiness | Companion **Toolbelt Studio** UI over `tb --json` & `.toolbelt/` |

## Goals

- **G1. Preserve the 1.0 core completely.** Zero breaking changes to stable `tb` commands, flags, exit codes, JSON envelopes, MCP schemas, or `.toolbelt/invariants.yaml`.
- **G2. Five-minute onboarding on macOS, Linux, and Windows.** One-command installation, native fail-closed sandboxing across OSes, and `tb init --profile builder` auto-configuring web toolchains, MCP (`--defer`), and Skills.
- **G3. End-to-end 5-stage Product Builder workflow.** Support fast exploratory prototyping (*Prototype* mode) and smooth promotion to production guardrails (*Ship* mode), including launch readiness checks and PR summaries.
- **G4. Portable Skill Pack.** Ship official `SKILL.md` workflows usable across Claude Code, Cursor, OpenAI Codex, and Antigravity without memorizing `tb` flags.
- **G5. Zero-copy-paste external workflows via Layer-2 Bridges.** Connect GitHub Issues/PRs, preview deployments, and product/design docs into local `rd.md` and `.toolbelt/vault/` without adding network listeners or API clients to `tb`.
- **G6. Visual Companion UI (Toolbelt Studio).** Provide an accessible visual workbench for specs, parallel worktrees, visual/WCAG diffs, launch readiness, and the Markdown vault.
- **G7. Dual-track positioning.** Present a clear Product Builder narrative upfront while retaining the full Engineering/AppSec/Bus/Benchmark capabilities as an explicit advanced track.

## Non-Goals

- Turning `tb` into a hosted SaaS, prompt-to-app cloud generator, or IDE replacement.
- Adding outbound HTTP clients, OAuth flows, or listening sockets into the `tb` core binary (violates `.toolbelt/invariants.yaml` and [ADR-020](../adr/020-agent-hierarchy-a2a.md)).
- Adding silent `--allow-unsandboxed` fallbacks (violates [ADR-004](../adr/004-sandbox-isolamento.md)).
- Turning `tb graph` on by default (violates [ADR-011](../adr/011-grafo-sob-demanda.md)).
- Removing, deprecating, or weakening `red`/`blue`/`lab`, `bus`, `bench`, `egm`, or `guard`.
- Blocking or altering the `v1.0.0` release schedule ([release-1.0.md](release-1.0.md)).

## Critical user journeys

1. **Five-minute setup on macOS.** A builder installs `tb` via Homebrew, runs `tb init --profile builder` in a Next.js repo, gets `.mcp.json` (with `--defer`), `.claude/skills/tb-*/SKILL.md`, toolchain detection (`test`/`build`/`typecheck`/`lint`), and a working macOS sandbox with zero manual YAML editing.
2. **Tuesday prototype, Friday decision.** The builder invokes `/tb-prototype` to spin up one or two isolated worktrees for competing UI approaches, inspects side-by-side screenshots in Toolbelt Studio, discards variant B, and clicks **Promote to Ship** (generating `rd.md` and running `tb stack --worktree`) for variant A.
3. **Issue to verified PR.** A GitHub bridge turns Issue `#42` into `rd.md`; the agent implements against scope; `tb stack --worktree --format md` produces a human-readable readiness report (tests, coverage, visual diff, WCAG 2.2, launch checklist, guard, drift); the bridge opens a PR with the checklist and screenshot diffs attached.
4. **Pre-launch check on a preview URL.** A builder runs launch readiness checks (SEO metadata, OG tags, favicon/manifest, broken links, secret hygiene, `tb blue check`, WCAG contrast, and `visual` ruler against a preview deployment URL) before going live.
5. **Product memory connected to code.** Product hypotheses, user feedback, and decisions stored in `.toolbelt/vault/` link via `[[wikilinks]]` and `refs:` to specs and source symbols in `tb graph`, allowing future sessions (human or agent) to trace *why* a feature exists.

## Requirements by workstream

### Workstream 1 — Distribution, Cross-Platform Sandbox, and Onboarding

- **R1.1 Homebrew & one-line installers.** Extend `.goreleaser.yaml` with a Homebrew tap/cask formula (`brew install`) and publish minimal shell/PowerShell install scripts that verify SHA-256 digests against `checksums.txt` automatically. Retain `cosign` + SLSA attestation instructions for security-critical and CI environments.
- **R1.2 Cross-platform fail-closed sandbox (dedicated ADR required).** Implement real isolation backends in `internal/sandbox` beyond Linux Landlock/seccomp:
  - **macOS:** evaluate and select between Seatbelt (`sandbox-exec` profile confining filesystem writes to worktree + private temp/home) and a lightweight rootless container driver (Podman/Apple Container/Lima). Must stay fail-closed when the backend is unavailable.
  - **Windows:** evaluate Job Objects + Restricted Token / AppContainer vs. WSL2/Podman fail-closed driver.
  - Error messages when isolation is unavailable must give copy-paste remediation steps per OS instead of raw kernel errors.
- **R1.3 `tb init --profile builder`.** Additive flag on `tb init` that:
  - Detects modern web/app toolchains (Next.js, Vite, Astro, SvelteKit, Nuxt, Remix, Playwright, Vitest, pnpm/bun/npm/yarn, Go, Python, Rust).
  - Writes `.mcp.json` using `tb mcp --defer` (6-tool bootstrap surface) and `response_format: concise` guidance in `AGENTS.md` / `CLAUDE.md`.
  - Installs or links the official Skill Pack into `.claude/skills/` and/or `.agents/skills/` (never overwriting user-modified skills without explicit confirmation).
  - Optionally scaffolds `.toolbelt/screens.yaml` when a web dev server script is detected.

### Workstream 2 — Full 5-Stage Product Lifecycle

- **R2.1 Prototype vs. Ship modes.** Introduce explicit lifecycle semantics so `tb` helps rather than hinders early exploration:
  - **Prototype mode:** lightweight ephemeral worktree (`tb workspace`), relaxed exploratory iteration where uncommitted config tweaks do not block fast feedback, optional single-command visual capture, and explicit **discard** or **promote** transitions.
  - **Ship mode (default existing behavior):** promotes a prototype into a formal `rd.md` (with inferred `scope` from touched files, editable by the builder) and runs the full `base_ref`-anchored `tb stack verify guard review drift` gates.
  - Invariant preservation: Ship mode never relaxes `base_ref` anchoring, `guard` protected paths, or fail-closed sandbox rules.
- **R2.2 Parallel A/B prototyping over existing worktrees.** Provide a high-level workflow (via CLI convenience command or Skill over `tb workspace` + `tb ticket` + `tb router` + `tb verify --ruler visual` + `tb merge`) to run 2+ variants in parallel worktrees, compare screenshots and test results side by side, and atomically merge the chosen variant while cleanly removing discarded worktrees.
- **R2.3 Human-readable readiness reports (`--format md`).** Add a Markdown summary output option (additive to text and `--json`) for `tb stack` and `tb verify` that produces a concise, PR-ready checklist covering verdict, scope/drift status, test & coverage counts, visual similarity & WCAG 2.2 status, security/guard findings, and actionable next steps on failure.
- **R2.4 Launch Readiness checks (`launch` ruler / checklist).** Add deterministic, local-first pre-launch checks (opt-in ruler or check pack for web/app repositories) covering:
  - Web assets & metadata: favicon, Apple touch icon, `manifest.json`, Open Graph / Twitter cards, canonical URL, `robots.txt`, `sitemap.xml`.
  - Quality & accessibility: WCAG 2.2 contrast (already in `visual` ruler), broken internal links, missing `alt`/title checks.
  - Security & ops hygiene: secret scan across build outputs/config (`internal/secrets`), registered `tb blue check` findings, required env var completeness (`verify.require_env`), license/legal file presence.
  - Performance budgets (opt-in thresholds): image/asset size caps and bundle size ceilings anchored in `.toolbelt/thresholds.yaml`.
- **R2.5 Vault as Product Hub.** Extend `tb vault` note conventions with product-oriented templates (`hypothesis`, `feedback`, `product-decision`, `spec-brief`) using existing YAML frontmatter (`type`, `tags`, `refs`, `source`, `confidence`) and `[[wikilinks]]`, indexing cleanly into `tb graph` alongside code symbols.

### Workstream 3 — Official Skill Pack (`SKILL.md`)

- **R3.1 Portable skill set.** Author and version an official set of `SKILL.md` files (following the open Agent Skills convention used by Claude Code, Cursor, OpenAI Codex, and Antigravity):
  - `tb-idea-to-spec`: turns a natural-language idea (or external brief) into a structured spec via `tb egm brainstorm` / `draft` and generates `rd.md`.
  - `tb-prototype`: creates an isolated prototype worktree, guides fast iteration, and captures visual previews.
  - `tb-promote-to-prod`: promotes a prototype branch/worktree into Ship mode (`rd.md` scope generation, invariants check, test generation prompt, `tb stack --worktree`).
  - `tb-check`: runs `tb stack verify guard review drift --worktree` with `response_format: concise` and summarizes blockers in plain language.
  - `tb-visual-review`: drives `tb verify --ruler visual` (desktop/mobile viewports + WCAG 2.2) and explains visual regressions.
  - `tb-launch-checklist`: runs Launch Readiness checks + `tb blue check` + secret hygiene and produces a go/no-go report.
  - `tb-pr-ready`: composes `tb stack --format md` output into a clean pull request description (and delegates PR creation to the user's GitHub MCP/CLI or Bridge).
- **R3.2 Token efficiency.** Every official skill must prefer `tb mcp --defer` and `response_format: concise` and respect `.toolbelt/invariants.yaml` (`tb_mem_list` before edits; fresh-context review separation).

### Workstream 4 — External Bridges and MCP Composition (Layer 2)

- **R4.1 Strict isolation from `tb` core.** Bridges live in separate binaries/packages (e.g., <!-- tb:egm-planned --> `cmd/tb-bridge` or a sibling `toolbelt-bridges` repo) or as MCP-composition skills. The `tb` binary remains 100% offline.
- **R4.2 Priority connectors:**
  1. **GitHub Bridge:** pull Issue/PR metadata → write `rd.md` (with suggested `scope`/`acceptance`); post `tb stack --format md` summary + visual diff artifacts to PRs.
  2. **Deploy Preview Bridge (Vercel / Netlify / Cloudflare / GitHub Pages):** resolve preview deployment URL and feed it to `tb verify --ruler visual` and Launch Readiness checks (running browser/checks in the human-configured external process).
  3. **Product & Design Context Bridge (Figma / Linear / Notion):** export specs, tickets, or design context as Markdown notes into `.toolbelt/vault/` with provenance frontmatter (`source: extracted`).
- **R4.3 MCP-first bootstrap.** Before writing custom REST/GraphQL clients for each SaaS, ship Skills that compose existing official MCP servers (GitHub MCP, Figma MCP, Notion MCP, Playwright MCP) directly with `tb mcp`, writing artifacts to `.toolbelt/vault/` and `rd.md`.

### Workstream 5 — Toolbelt Studio (Companion Visual UI, Layer 2)

- **R5.1 Architecture constraint.** Toolbelt Studio runs as a separate companion application (local loopback web UI or desktop shell such as Wails/Tauri; never embedded as a listener inside `tb`). All state mutations flow through `tb ... --json` commands or atomic writes to human-authored Markdown files (`.toolbelt/vault/`, `rd.md`).
- **R5.2 Five MVP views:**
  1. **Product Pipeline Board:** visualizes ideas, specs (`docs/specs/`, `rd.md`), active worktrees/tickets (`tb board`, `tb workspace list`), and verification status.
  2. **Visual Diff Gallery:** displays baseline vs. current screenshots from `tb verify --ruler visual` (side-by-side / slider / diff overlay), viewport switches, and WCAG 2.2 contrast callouts.
  3. **Readiness Traffic Light (`tb stack`):** single-glance status across tests, coverage, visual, launch checklist, guard, drift, review, and security checks, with one-click copy of the Markdown PR report.
  4. **Agents & Merge Control:** read-only monitoring of `tb router status`, `tb watchdog alerts`, and `tb bus tree`, plus human-confirmed `tb merge --dry-run` preview and atomic `tb merge` / worktree discard controls.
  5. **Vault & Invariants Workspace:** clean Markdown editor/reader for `.toolbelt/vault/` (with wikilink navigation and backlinks) and `.toolbelt/invariants.yaml` (`tb mem`).
- **R5.3 Visual design.** Offer accessible light and dark themes suited for prolonged daily product work, carrying Synthwave accents from [docs/identidade-visual.md](../identidade-visual.md) without sacrificing legibility.

### Workstream 6 — Dual-Track Narrative, Docs, and Ecosystem

- **R6.1 Dual-track landing page & README.** Restructure `site/index.html` and `README.md` (and `docs/pt-BR/README.md`) so the primary entry point tells the Product Builder story (1-line install, 4-step workflow, real screenshots/GIFs, official Skills), while a dedicated *"Under the hood: Engineering, Security & Multi-Agent"* section highlights the 1.0 contract, Landlock/seccomp, `tb bus`, `tb red`/`blue`/`lab`, `tb bench`, and `cosign`/SLSA.
- **R6.2 Bilingual parity.** All new user-facing documentation, ADR updates, and specs ship in both English and `pt-BR` in the same PR ([docs/TRANSLATION.md](../TRANSLATION.md)).
- **R6.3 Directory readiness.** Prepare clean metadata, examples, and verification evidence to submit `toolbelt` (as MCP Server, official Skills pack, and AI Tool) to curated Product Builder directories such as [productbuilder.net/pt](https://www.productbuilder.net/pt).

## Phased execution plan

| Phase | Scope | Exit criteria |
|---|---|---|
| **Phase 0 — Ship `v1.0.0`** | Close all `v1.0.0` exit criteria in [release-1.0.md](release-1.0.md); tag and publish `v1.0.0`. | `v1.0.0` published; contract snapshot frozen; zero open `blocker` items. |
| **Phase 1 — Adoption foundation** | Homebrew tap + 1-line SHA-256 installer; ADR & implementation of macOS fail-closed sandbox; `tb init --profile builder`; `tb stack --format md`; official Skill Pack (`SKILL.md`); dual-track landing & README refresh. | A macOS builder goes from zero to running `tb stack --worktree --format md` + official Skills in < 5 minutes; `TestDocs*` and cross-platform CI green. |
| **Phase 2 — Full lifecycle & bridges** | Prototype vs. Ship workflow; parallel A/B prototyping helper; Launch Readiness checks; Vault product templates; GitHub + Preview Deploy bridges (plus MCP-composition skills); Windows sandbox ADR/driver. | Complete Idea → Prototype → Promote → Verify → Launch → PR loop tested end-to-end on real web repositories. |
| **Phase 3 — Toolbelt Studio MVP** | Separate companion UI implementing the 5 MVP views over `tb --json` and `.toolbelt/` with light/dark themes and cross-platform packaging/signing. | Builders can review visual diffs, inspect `tb stack` readiness, browse the Vault, and approve `tb merge` without touching CLI flags. |
| **Phase 4 — Ecosystem & community** | Submit to curated directories (MCP Servers, Skills, AI Tools); publish end-to-end builder playbooks (EN + `pt-BR`) and starter blueprints. | Public listings live; repeatable field validation across external Product Builder projects. |

## Threat model and trust boundaries

| Threat | Mitigation |
|---|---|
| Layer-2 Bridge or Studio UI compromised by malicious repo/issue content | `tb` core stays strictly offline and fail-closed; bridges run outside `tb` with user-scoped least-privilege tokens and never bypass `guard` or `base_ref`-anchored verification configs |
| Prototype mode accidentally weakens production merges | Explicit separation between Prototype worktrees and Ship mode; `tb stack` / CI always enforces `base_ref`-anchored `.toolbelt/config.yaml`, `.toolbelt/guard.yaml`, and `.toolbelt/thresholds.yaml` |
| macOS/Windows sandbox silently degrades to unsandboxed execution | Every new OS sandbox backend must obey ADR-004's fail-closed invariant; unsandboxed execution requires explicit `--allow-unsandboxed` opt-in |
| Local Studio UI exposed on LAN or abused via DNS rebinding / CSRF | Studio binds strictly to `127.0.0.1` with random per-session auth token and strict `Origin`/`Host` validation (or desktop IPC via Wails/Tauri with no HTTP port) |
| Secrets leaked into PR summaries, visual artifacts, or Vault exports | All Markdown reports, screenshots metadata, and vault exports pass through `internal/secrets` redaction before leaving `tb` |

## Risks and mitigations

1. **Maintenance multiplier (3×–5×):** keep Layer 2 strictly decoupled from Layer 1 and prefer MCP-composition skills before writing custom SaaS bridge code; freeze new feature work on experimental `red`/`blue`/`lab`, `bus`, and `bench` modules during Phases 1–3 unless fixing bugs.
2. **Competition from native agent UIs (Claude Code, Cursor, Codex):** anchor `toolbelt`'s value proposition on vendor neutrality, deterministic anti-cheat verification, visual/WCAG rulers, and a local-first Markdown vault connected to the code graph.
3. **UX friction from fail-closed rigor:** invest early (Phase 1) in clear, actionable error messages, `tb doctor` remediation hints, and clean Prototype ↔ Ship transitions.
4. **Cross-platform packaging & signing overhead:** automate Homebrew and SHA-256 installers in GoReleaser first (Phase 1); defer desktop app notarization/code-signing complexity until Phase 3 when the CLI + Skills loop is already validated with real users.

## Open questions for the owner

1. **Q1 — Studio repository layout (Decided 2026-12-18):** lives in this monorepo as `studio/` + `internal/studio/` + `cmd/tb-studio` (pure Go stdlib with embedded static assets, zero cgo and zero external dependencies; see [docs/studio.md](../studio.md)).
2. **Q2 — macOS sandbox backend:** start with `sandbox-exec` (Seatbelt) for zero external dependencies, or require a lightweight container runtime (Podman / Apple Container) for stronger isolation?
3. **Q3 — Studio delivery model (Decided 2026-12-18):** local loopback (`127.0.0.1`) web app opened in the user's browser first (per-session 256-bit token + strict `Host`/`Origin` validation, zero notarization overhead); native desktop shell deferred until after web MVP validation.
4. **Q4 — Maintenance policy for experimental modules during Phases 1–3:** formally place `red`/`blue`/`lab`, `bus`, and `bench` in bugfix-only maintenance mode while Phases 1–3 execute?
5. **Q5 — Bridge strategy order:** start with pure MCP-composition Skills for GitHub/Figma/Vercel (zero bridge binaries to maintain) and only build dedicated bridge binaries where MCP is insufficient (such as CI/headless PR automation)?

## Sources

- [Product Builder (pt)](https://www.productbuilder.net/pt) — `/pt/learn/what-is-a-product-builder`, `/pt/learn/spec-driven-development`, `/pt/skills`, `/pt/mcp-servers`, `/pt/tools`
- [README.md](../../README.md)
- [CHANGELOG.md](../../CHANGELOG.md)
- [docs/arquitetura.md](../arquitetura.md)
- [docs/cli.md](../cli.md)
- [docs/identidade-visual.md](../identidade-visual.md)
- [docs/specs/release-1.0.md](release-1.0.md)
- [docs/adr/004-sandbox-isolamento.md](../adr/004-sandbox-isolamento.md)
- [docs/adr/016-vault-fase-a.md](../adr/016-vault-fase-a.md)
- [docs/adr/020-agent-hierarchy-a2a.md](../adr/020-agent-hierarchy-a2a.md)
- [.toolbelt/invariants.yaml](../../.toolbelt/invariants.yaml)
- [.goreleaser.yaml](../../.goreleaser.yaml)
