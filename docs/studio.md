🇺🇸 English | [🇧🇷 Português](pt-BR/studio.md)

# Toolbelt Studio (`tb-studio`)

**Toolbelt Studio** is the Layer-2 visual companion workbench for `toolbelt` (defined in [ADR-021](adr/021-product-builder-layer.md) and [docs/specs/product-builder.md](specs/product-builder.md)).

It runs as a **separate companion binary** (`cmd/tb-studio`) that embeds the static web app (`studio/`) and interacts with the Layer-1 `tb` core exclusively over `tb ... --json` and atomic reads/writes to `.toolbelt/vault/` and `rd.md`. The `tb` binary itself remains 100% local and opens zero network listeners.

## Running Toolbelt Studio

```bash
make build
./bin/tb-studio --dir .
```

Useful flags:

- `--dir <path>` — repository root to inspect (default `.`).
- `--addr <host:port>` — loopback bind address (default `127.0.0.1:0`; non-loopback addresses are rejected fail-closed).
- `--tb <path>` — path to the Layer-1 `tb` binary (default `tb`).
- `--no-open` — print the authenticated loopback URL without auto-launching the browser.

## Security & Trust Boundary

- **Loopback only:** binds strictly to `127.0.0.1` or `[::1]` and refuses wildcard or LAN addresses (`0.0.0.0`, external IPs).
- **Per-session authentication:** generates a single-use 256-bit bootstrap nonce (`crypto/rand`) exchanged once on `/` into a distinct `HttpOnly; SameSite=Strict` session cookie (with `X-Studio-Token` header support for API calls).
- **Anti-DNS-rebinding & CSRF:** validates `Host` and `Origin` against the exact loopback port and sends strict CSP, `X-Frame-Options: DENY`, and `Referrer-Policy: no-referrer` headers.
- **Secret redaction:** all `tb` stdout/stderr passes through `internal/secrets.Redact` before reaching the browser or command audit log.
- **Zero core logic duplication:** all verification, guard, drift, merge, memory, and on-demand graph queries execute through `tb --json`.

## Five MVP Views

1. **Product Pipeline Board:** Dual-Track 7-stage product lifecycle (**Track 1 · Discovery, Framing & Go/No-Go, Backlog/PRD** before **Track 2 · Build, QA & Security, Rollout, Post-Deploy Learn**) with 5 product-first columns backed by `.toolbelt/vault/`, `docs/specs/`, `tb board list --json`, and `tb workspace list --json`.
2. **Visual Diff Gallery:** Side-by-Side, Split Slider, and Diff Overlay comparison of baseline vs. current screenshots plus WCAG 2.2 contrast audit via `tb verify run --ruler visual --json`.
3. **Readiness Traffic Light (`tb stack`):** Single-glance verdict banner, 8 verification gate cards, base-ref anchoring audit, and one-click copy of the PR Markdown readiness checklist.
4. **Agents & Merge Control:** Read-only telemetry for `tb bus tree`, `tb router status`, and `tb watchdog alerts`, paired with a human-confirmed Merge Gate (`tb merge --dry-run` preview + explicit confirmation for atomic `tb merge`).
5. **Vault & Invariants Workspace:** Three-pane Obsidian-compatible reader/editor for `.toolbelt/vault/` and `rd.md` (with clickable `[[wikilinks]]`, backlinks, and atomic writes), fail-closed project invariants (`tb mem`), and opt-in on-demand symbol lookup (`TB_GRAPH=on tb graph explain`).

Both **Dark** and **Light** WCAG AA themes are built in using the Toolbelt Synthwave/Obsidian palette ([identidade-visual.md](identidade-visual.md)).
