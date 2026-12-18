🇺🇸 English | [🇧🇷 Português](pt-BR/site.md)

# Landing page and docs site (Astro + GitHub Pages)

The [`site/`](../site/) directory builds the public landing page and documentation portal for `toolbelt` (`tb`) as a static site.

Live URL: <https://leonardo-moraes360.github.io/toolbelt/>

## Stack and structure

- **Astro (static output)** with `build.format: "preserve"` and relative path helpers (`src/lib/paths.ts`) so every page works both locally and under the `/toolbelt/` GitHub Pages subpath.
- **Single source of truth for docs:** `src/docs.json` maps the repository's real Markdown files (`README.md`, `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, `docs/**/*.md`, and their `docs/pt-BR/` twins) into HTML pages via `marked` and `shiki`, plus matching raw `.md` routes, `/llms.txt`, `/llms-full.txt`, `/sitemap.xml`, and `/robots.txt`.
- **Offline full-text search:** `pagefind` indexes `site/dist` during the build (`Ctrl K` or `/` in the docs header).
- **Synthwave dark and light themes:** tokens aligned with [identidade-visual.md](identidade-visual.md), self-hosted `Inter` and `JetBrains Mono` fonts via `@fontsource`, and WCAG AA contrast.
- **Dual-track landing page ([ADR-021](adr/021-product-builder-layer.md)):** EN (`/`) and pt-BR (`/pt-BR/`), leading with the 4-step Product Builder workflow and local MCP setup, followed by an explicit *Under the hood* section.

## Local development

```bash
cd site
pnpm install
pnpm dev          # local dev server (http://localhost:4321)
pnpm site:build   # builds site/dist + Pagefind index
pnpm site:preview # previews the built static output
```

Check anchor links, EN/pt-BR switches, dark/light toggle, Copy buttons, Pagefind search in `/docs/`, and narrow viewports (390px) before pushing changes.

## Publishing

The [`.github/workflows/pages.yml`](../.github/workflows/pages.yml) workflow builds `site/dist` with `pnpm --dir site site:build` and deploys it to GitHub Pages:

- triggers on pushes to `main` touching `site/**`, `docs/**`, `assets/**`, root Markdown docs, or the workflow itself, plus manual `workflow_dispatch`;
- uses minimal permissions (`contents: read` on build; `pages: write`, `id-token: write` on deploy) and concurrency group `pages`;
- pins all GitHub Actions by commit SHA.

### First-time Pages setup

A repository admin enables GitHub Pages once under **Settings → Pages → Build and deployment → Source → GitHub Actions** (the workflow does not pass `enablement: true`).
