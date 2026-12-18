[🇺🇸 English](../site.md) | 🇧🇷 Português

# Landing page e portal de documentação (Astro + GitHub Pages)

O diretório [`site/`](../../site/) gera a landing pública e o portal de documentação do `toolbelt` (`tb`) como site estático.

URL publicada: <https://leonardo-moraes360.github.io/toolbelt/>

## Stack e estrutura

- **Astro (saída estática)** com `build.format: "preserve"` e helpers de caminhos relativos (`src/lib/paths.ts`) para que todas as páginas funcionem localmente e no subpath `/toolbelt/` do GitHub Pages.
- **Fonte única de verdade para docs:** `src/docs.json` mapeia os arquivos Markdown reais do repositório (`README.md`, `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, `docs/**/*.md` e seus espelhos em `docs/pt-BR/`) para HTML via `marked` e `shiki`, além de rotas `.md` puras, `/llms.txt`, `/llms-full.txt`, `/sitemap.xml` e `/robots.txt`.
- **Busca full-text offline:** o `pagefind` indexa `site/dist` no build (`Ctrl K` ou `/` no cabeçalho das docs).
- **Temas Synthwave escuro e claro:** tokens alinhados a [identidade-visual.md](identidade-visual.md), fontes `Inter` e `JetBrains Mono` hospedadas localmente via `@fontsource` e contraste WCAG AA.
- **Landing dual-track ([ADR-021](adr/021-product-builder-layer.md)):** EN (`/`) e pt-BR (`/pt-BR/`), abrindo com o fluxo em 4 etapas para Product Builders e o setup local de MCP, seguido pela seção *Por baixo do capô*.

## Desenvolvimento local

```bash
cd site
pnpm install
pnpm dev          # servidor local de desenvolvimento (http://localhost:4321)
pnpm site:build   # gera site/dist + índice Pagefind
pnpm site:preview # pré-visualiza o build estático final
```

Verifique âncoras, troca EN/pt-BR, alternador claro/escuro, botões de copiar, busca Pagefind em `/docs/` e larguras mobile (390px) antes de subir alterações.

## Publicação

O workflow [`.github/workflows/pages.yml`](../../.github/workflows/pages.yml) compila `site/dist` com `pnpm --dir site site:build` e publica no GitHub Pages:

- roda em pushes para `main` que alterem `site/**`, `docs/**`, `assets/**`, os Markdown da raiz ou o próprio workflow, além de `workflow_dispatch` manual;
- usa permissões mínimas (`contents: read` no build; `pages: write` e `id-token: write` no deploy) e grupo de concorrência `pages`;
- fixa todas as GitHub Actions por SHA de commit.

### Configuração inicial do Pages

Um admin do repositório habilita o GitHub Pages uma vez em **Settings → Pages → Build and deployment → Source → GitHub Actions** (o workflow não usa `enablement: true`).
