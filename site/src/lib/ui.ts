import type { Lang } from "../docs.config";

export interface UiStrings {
  other: Lang;
  otherShort: string;
  selfShort: string;
  otherLabel: string;
  docs: string;
  home: string;
  guide: string;
  cli: string;
  mcp: string;
  adrs: string;
  skip: string;
  search: string;
  searchLabel: string;
  noResults: string;
  menu: string;
  theme: string;
  nav: string;
  onThisPage: string;
  previous: string;
  next: string;
  edit: string;
  contractTitle: string;
  contractBody: string;
  homeTitle: string;
  homeLead: string;
  calloutTitle: string;
  calloutBody: string;
  step1Title: string;
  step1Body: string;
  step2Title: string;
  step2Body: string;
  step3Title: string;
  step3Body: string;
  tableTitle: string;
  tableCols: [string, string, string];
  tableRows: [string, "stable" | "experimental", string][];
  everything: string;
  copy: string;
  copied: string;
  description: string;
  ogAlt: string;
  footerLeft: string;
  contributing: string;
  security: string;
  securityPolicy: string;
  codeOfConduct: string;
  notFoundTitle: string;
  notFoundBody: string;
  notFoundCta: string;
  llms: {
    intro: string[];
    full: string;
    other: [string, string];
    optional: string;
  };
}

export const UI: Record<Lang, UiStrings> = {
  en: {
    other: "pt-BR",
    otherShort: "PT",
    selfShort: "EN",
    otherLabel: "Português (BR)",
    docs: "docs",
    home: "Home",
    guide: "Guide",
    cli: "CLI",
    mcp: "MCP",
    adrs: "ADRs",
    skip: "Skip to content",
    search: "Search commands, flags, ADRs...",
    searchLabel: "Search documentation",
    noResults: "No results for",
    menu: "Toggle menu",
    theme: "Switch light or dark theme",
    nav: "Documentation navigation",
    onThisPage: "On this page",
    previous: "Previous",
    next: "Next",
    edit: "Edit this page on GitHub",
    contractTitle: "Frozen 1.x contract",
    contractBody: "Stable commands keep flags, JSON envelopes (v1.0), and exit codes across 1.x.",
    homeTitle: "Quick start",
    homeLead: "Set up toolbelt (tb) in a git repository, connect your coding agent over stdio MCP, and run a full verification pass before opening a PR.",
    calloutTitle: "100% local · zero network",
    calloutBody: "tb never talks to GitHub or external APIs. Review, drift, and verify read git refs, working-tree files, and local rd.md tickets on disk.",
    step1Title: "1. Initialize your repository",
    step1Body: "Run tb init from your repo root. It detects your toolchain (Go, Node/TypeScript, Python, or Rust), writes .toolbelt/config.yaml, registers .mcp.json, and installs the Claude Code SessionStart hook.",
    step2Title: "2. Connect your agent over MCP",
    step2Body: "tb mcp runs over stdio using the official Go SDK (MCP 2026-07-28). Pass --defer so Claude Code, Cursor, Codex, or Antigravity start with a compact catalog and discover all 62 tools on demand via tb_tools_search.",
    step3Title: "3. Verify uncommitted changes",
    step3Body: "Before opening a PR, run tb stack with --worktree. Verification configs, guard rules, and coverage floors are read from the committed base ref so a change cannot relax its own gate.",
    tableTitle: "Key commands & stability tiers",
    tableCols: ["Command", "Tier", "Purpose"],
    tableRows: [
      ["tb stack", "stable", "Run verify, guard, review, and drift with shared context"],
      ["tb verify", "stable", "Run tests, coverage floor, and headless visual + WCAG 2.2 checks"],
      ["tb mcp --defer", "stable", "Expose 62 tools over stdio with on-demand catalog search"],
      ["tb bus · tb egm", "experimental", "Local multi-vendor agent bus and spec drafting/review loops"],
    ],
    everything: "All documentation",
    copy: "Copy",
    copied: "Copied",
    description: "One local Go binary and stdio MCP server for coding agents: specs, isolated worktrees, tests, coverage, visual/WCAG checks, anti-cheat guards, and project memory.",
    ogAlt: "toolbelt (tb) — local CLI and MCP server for coding agents",
    footerLeft: "toolbelt docs · v1.1.0 · Apache License 2.0 · English source of truth + pt-BR mirror",
    contributing: "Contributing",
    security: "Security",
    securityPolicy: "Security Policy",
    codeOfConduct: "Code of Conduct",
    notFoundTitle: "Page not found",
    notFoundBody: "That link does not match any page in toolbelt.",
    notFoundCta: "Back to home",
    llms: {
      intro: ["100% local CLI and MCP server (v1.1.0) for coding agents. Every page below is served as raw Markdown alongside the HTML docs."],
      full: "All docs concatenated",
      other: ["Portuguese docs (llms.txt)", "pt-BR/llms.txt"],
      optional: "Optional",
    },
  },
  "pt-BR": {
    other: "en",
    otherShort: "EN",
    selfShort: "PT",
    otherLabel: "English",
    docs: "docs",
    home: "Início",
    guide: "Guia",
    cli: "CLI",
    mcp: "MCP",
    adrs: "ADRs",
    skip: "Pular para o conteúdo",
    search: "Buscar comandos, flags, ADRs...",
    searchLabel: "Buscar na documentação",
    noResults: "Nenhum resultado para",
    menu: "Abrir menu",
    theme: "Alternar tema claro ou escuro",
    nav: "Navegação da documentação",
    onThisPage: "Nesta página",
    previous: "Anterior",
    next: "Próxima",
    edit: "Editar esta página no GitHub",
    contractTitle: "Contrato 1.x congelado",
    contractBody: "Comandos estáveis mantêm flags, envelopes JSON (v1.0) e códigos de saída na linha 1.x.",
    homeTitle: "Início rápido",
    homeLead: "Configure o toolbelt (tb) em um repositório git, conecte seu agente de código via MCP sobre stdio e rode a verificação completa antes de abrir um PR.",
    calloutTitle: "100% local · zero rede",
    calloutBody: "O tb nunca fala com o GitHub nem com APIs externas. Review, drift e verify leem refs git, arquivos da árvore de trabalho e tickets rd.md locais no disco.",
    step1Title: "1. Inicialize o repositório",
    step1Body: "Rode tb init na raiz do projeto. Ele detecta a toolchain (Go, Node/TypeScript, Python ou Rust), grava .toolbelt/config.yaml, registra .mcp.json e instala o hook SessionStart do Claude Code.",
    step2Title: "2. Conecte seu agente via MCP",
    step2Body: "O tb mcp roda sobre stdio usando o SDK oficial em Go (MCP 2026-07-28). Passe --defer para que Claude Code, Cursor, Codex ou Antigravity comecem com catálogo enxuto e descubram as 62 ferramentas sob demanda via tb_tools_search.",
    step3Title: "3. Verifique alterações antes do PR",
    step3Body: "Antes de abrir um PR, rode tb stack com --worktree. As configs de verify, regras de guard e pisos de cobertura são lidos da referência base commitada para impedir que um PR afrouxe o próprio gate.",
    tableTitle: "Comandos principais e tiers de estabilidade",
    tableCols: ["Comando", "Tier", "Função"],
    tableRows: [
      ["tb stack", "stable", "Empilha verify, guard, review e drift com contexto compartilhado"],
      ["tb verify", "stable", "Roda testes, piso de cobertura e checagem visual headless + WCAG 2.2"],
      ["tb mcp --defer", "stable", "Expõe 62 ferramentas via stdio com busca de catálogo sob demanda"],
      ["tb bus · tb egm", "experimental", "Barramento local multi-vendor e loops de escrita/revisão de specs"],
    ],
    everything: "Toda a documentação",
    copy: "Copiar",
    copied: "Copiado",
    description: "Um binário Go local e servidor MCP sobre stdio para agentes de código: specs, worktrees isoladas, testes, cobertura, checagem visual/WCAG, guard anti-trapaça e memória de projeto.",
    ogAlt: "toolbelt (tb) — CLI local e servidor MCP para agentes de código",
    footerLeft: "toolbelt docs · v1.1.0 · Apache License 2.0 · Fonte em inglês + espelho pt-BR",
    contributing: "Contribuindo",
    security: "Segurança",
    securityPolicy: "Política de Segurança",
    codeOfConduct: "Código de Conduta",
    notFoundTitle: "Página não encontrada",
    notFoundBody: "Esse endereço não corresponde a nenhuma página do toolbelt.",
    notFoundCta: "Voltar ao início",
    llms: {
      intro: ["CLI 100% local e servidor MCP (v1.1.0) para agentes de código. Cada página abaixo também está disponível em Markdown puro."],
      full: "Toda a documentação concatenada",
      other: ["Documentação em inglês (llms.txt)", "llms.txt"],
      optional: "Opcional",
    },
  },
};
