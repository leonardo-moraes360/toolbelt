import type { Lang } from "../docs.config";

export interface LandingCopy {
  title: string;
  description: string;
  nav: { workflow: string; mcp: string; hood: string; install: string; docs: string };
  hero: {
    pill: string;
    h1: string;
    lede: string;
    ctaInstall: string;
    ctaWorkflow: string;
    compat: string;
    termTitle: string;
    termLines: [string, string, string][];
    termVerdict: string;
  };
  workflow: {
    eyebrow: string;
    title: string;
    lede: string;
    cards: { num: string; title: string; desc: string; cmd: string; accent: "cyan" | "ok" | "pink" }[];
  };
  mcp: {
    eyebrow: string;
    title: string;
    body: string;
    pills: { text: string; tone: "cyan" | "pink" | "ok" }[];
    codeLabel: string;
  };
  hood: {
    eyebrow: string;
    title: string;
    lede: string;
    cards: { tag: string; title: string; desc: string; tone: "cyan" | "pink" | "ok" }[];
  };
  install: {
    eyebrow: string;
    title: string;
    lede: string;
    leftLabel: string;
    rightLabel: string;
    releasesCta: string;
    docsCta: string;
  };
  footer: {
    copy: string;
    docsHeading: string;
    projectHeading: string;
    links: {
      cli: string;
      arch: string;
      adrs: string;
      brand: string;
      contributing: string;
      security: string;
      coc: string;
    };
  };
}

export const LANDING: Record<Lang, LandingCopy> = {
  en: {
    title: "toolbelt (tb) — Ship what your agents build, with proof.",
    description:
      "One local Go binary and stdio MCP server for coding agents. Draft specs, run isolated worktrees, and verify tests, coverage, screenshots, and scope before you merge.",
    nav: {
      workflow: "Workflow",
      mcp: "MCP",
      hood: "Under the hood",
      install: "Install",
      docs: "Docs",
    },
    hero: {
      pill: "v1.1.0 · 100% local · Apache-2.0",
      h1: "Ship what your agents build, with proof.",
      lede: "toolbelt (tb) is a local CLI and MCP server for coding agents. Draft specs, run isolated worktrees, and check tests, coverage, screenshots, and scope before you merge.",
      ctaInstall: "Install tb",
      ctaWorkflow: "See the 4-step workflow",
      compat: "Works with Claude Code, Cursor, Codex, and Antigravity · Linux, macOS, Windows",
      termTitle: "tb stack — local repo (zero network)",
      termLines: [
        ["PASS", "verify", "48 tests · 84.2% cov · 0 visual diffs · WCAG AA"],
        ["PASS", "guard", "0 violations (protected paths & skips clean)"],
        ["PASS", "drift", "4 files match rd.md scope (0 out of scope)"],
        ["PASS", "review", "fresh context · 16 invariants checked"],
      ],
      termVerdict: "verdict: PASS  (v: stack/1.0 · merge-base main · 1.8s)",
    },
    workflow: {
      eyebrow: "PRODUCT BUILDER WORKFLOW",
      title: "From rough idea to verified PR",
      lede: "Every check runs on your machine and reads plain files in your repo. No SaaS account, no outbound requests from tb.",
      cards: [
        {
          num: "01 · SPECIFY",
          title: "Write the spec before code",
          desc: "Turn a short brief into a scoped spec and an rd.md ticket with clear acceptance criteria and forbidden paths.",
          cmd: "tb egm brainstorm / draft",
          accent: "cyan",
        },
        {
          num: "02 · BUILD ISOLATED",
          title: "Run ideas in clean worktrees",
          desc: "Spin up separate git worktrees for competing UI prototypes or parallel tickets, then merge only what passes.",
          cmd: "tb workspace · tb ticket",
          accent: "cyan",
        },
        {
          num: "03 · VERIFY EVERYTHING",
          title: "Catch regressions and shortcuts",
          desc: "Stack tests, coverage floors, visual diffs, WCAG 2.2 contrast, scope drift, and anti-cheat checks in one pass.",
          cmd: "tb stack verify guard review drift --worktree",
          accent: "ok",
        },
        {
          num: "04 · REMEMBER CONTEXT",
          title: "Keep rules outside compaction",
          desc: "Store non-negotiable invariants in YAML and product decisions in an Obsidian-ready vault linked to code symbols.",
          cmd: "tb mem · tb vault · tb graph",
          accent: "pink",
        },
      ],
    },
    mcp: {
      eyebrow: "LOCAL MCP SERVER · STDIO",
      title: "62 tools, loaded only when needed",
      body: "tb mcp speaks MCP 2026-07-28 over stdio using the official Go SDK. Turn on --defer so your agent starts with a compact catalog and discovers tools on demand via tb_tools_search, and pass response_format: concise when you want compact replies.",
      pills: [
        { text: "tb_stack · tb_verify_run · tb_guard_check", tone: "cyan" },
        { text: "tb_graph_* (BM25 + local vectors)", tone: "cyan" },
        { text: "tb_mem_* · tb_vault_* · tb_egm_*", tone: "pink" },
        { text: "tb_ticket_* · tb_merge · tb_bus_*", tone: "ok" },
      ],
      codeLabel: ".mcp.json  (opt-in --defer; tb init --register-mcp writes bare mcp)",
    },
    hood: {
      eyebrow: "UNDER THE HOOD · ENGINEERING & SECURITY",
      title: "Deterministic guardrails for production repos",
      lede: "The same binary ships fail-closed isolation, multi-agent coordination, AppSec checks, and A/B benchmarks under a frozen 1.x contract.",
      cards: [
        {
          tag: "tb sandbox · stable",
          title: "Fail-closed isolation",
          desc: "Linux Landlock confines filesystem writes to the worktree, seccomp blocks sockets in the embedding child, and env vars use a strict allowlist.",
          tone: "cyan",
        },
        {
          tag: "tb bus · experimental",
          title: "Multi-vendor agent bus",
          desc: "Coordinate Claude, Codex, and local agents over a local SQLite bus (bus/0.1) with epoch-fenced leases, delegation trees, and zero idle tokens.",
          tone: "pink",
        },
        {
          tag: "tb merge · stable",
          title: "Semantic & verified merge",
          desc: "Merge finished tickets atomically with deterministic hunk rules (Go, JS, Python, Rust imports), post-merge --verify gates, and auditable receipts.",
          tone: "cyan",
        },
        {
          tag: "tb red · tb blue · tb lab",
          title: "AppSec playbooks & labs",
          desc: "Run defensive checks across your repo or practice across 8 isolated vulnerability labs, including a rootless Podman driver with egress deny.",
          tone: "pink",
        },
        {
          tag: "tb graph --vectors · stable",
          title: "On-demand hybrid code search",
          desc: "Combine BM25 lexical search with opt-in local llama.cpp embeddings (AVX2, sandboxed child) to trace callers, impact, and code paths without grepping.",
          tone: "cyan",
        },
        {
          tag: "tb bench · cosign + SLSA",
          title: "Benchmarks & signed releases",
          desc: "Run A/B evals with Wilson intervals and impossible anti-cheat tasks. Every release ships with cosign signatures, SLSA provenance, and an SBOM.",
          tone: "ok",
        },
      ],
    },
    install: {
      eyebrow: "INSTALL & QUICK START",
      title: "Up and running in one minute",
      lede: "Download a signed release binary for Linux, macOS, or Windows (amd64/arm64), or install with Go 1.27+.",
      leftLabel: "Verified GitHub Release (cosign + sha256sum)",
      rightLabel: "Via Go & first project check",
      releasesCta: "Open GitHub Releases",
      docsCta: "Read the documentation",
    },
    footer: {
      copy: "v1.1.0 · Apache License 2.0 · Copyright 2026 Leonardo Moraes",
      docsHeading: "DOCS",
      projectHeading: "PROJECT",
      links: {
        cli: "CLI Reference",
        arch: "Architecture",
        adrs: "ADRs",
        brand: "Visual Identity",
        contributing: "Contributing",
        security: "Security",
        coc: "Code of Conduct",
      },
    },
  },
  "pt-BR": {
    title: "toolbelt (tb) — Coloque em produção o que seus agentes constroem, com prova.",
    description:
      "Um binário Go local e servidor MCP sobre stdio para agentes de código. Escreva specs, isole worktrees e verifique testes, cobertura, screenshots e escopo antes do merge.",
    nav: {
      workflow: "Fluxo",
      mcp: "MCP",
      hood: "Por baixo do capô",
      install: "Instalar",
      docs: "Docs",
    },
    hero: {
      pill: "v1.1.0 · 100% local · Apache-2.0",
      h1: "Coloque em produção o que seus agentes constroem, com prova.",
      lede: "O toolbelt (tb) é uma CLI local e servidor MCP para agentes de código. Escreva specs, rode worktrees isoladas e verifique testes, cobertura, screenshots e escopo antes do merge.",
      ctaInstall: "Instalar tb",
      ctaWorkflow: "Ver fluxo em 4 etapas",
      compat: "Funciona com Claude Code, Cursor, Codex e Antigravity · Linux, macOS, Windows",
      termTitle: "tb stack — repositório local (zero rede)",
      termLines: [
        ["PASS", "verify", "48 testes · 84.2% cob · 0 diffs visuais · WCAG AA"],
        ["PASS", "guard", "0 violações (caminhos protegidos e skips limpos)"],
        ["PASS", "drift", "4 arquivos batem com escopo do rd.md"],
        ["PASS", "review", "contexto fresco · 16 invariantes conferidas"],
      ],
      termVerdict: "verdict: PASS  (v: stack/1.0 · merge-base main · 1.8s)",
    },
    workflow: {
      eyebrow: "FLUXO PRODUCT BUILDER",
      title: "Da ideia inicial ao PR verificado",
      lede: "Cada checagem roda na sua máquina e lê arquivos simples no repositório. Sem conta SaaS e sem chamadas externas saindo do tb.",
      cards: [
        {
          num: "01 · ESPECIFICAR",
          title: "Escreva a spec antes do código",
          desc: "Transforme um resumo curto em spec com escopo fechado e um ticket rd.md com critérios de aceite e caminhos proibidos.",
          cmd: "tb egm brainstorm / draft",
          accent: "cyan",
        },
        {
          num: "02 · ISOLAR",
          title: "Rode ideias em worktrees limpas",
          desc: "Suba git worktrees separadas para protótipos concorrentes ou tickets em paralelo, integrando só o que passar.",
          cmd: "tb workspace · tb ticket",
          accent: "cyan",
        },
        {
          num: "03 · VERIFICAR TUDO",
          title: "Pegue regressões e atalhos",
          desc: "Empilhe testes, pisos de cobertura, diffs visuais, contraste WCAG 2.2, drift de escopo e checagens anti-trapaça de uma vez.",
          cmd: "tb stack verify guard review drift --worktree",
          accent: "ok",
        },
        {
          num: "04 · LEMBRAR CONTEXTO",
          title: "Mantenha regras fora da compactação",
          desc: "Fixe invariantes em YAML e decisões de produto em um vault compatível com Obsidian ligado aos símbolos do código.",
          cmd: "tb mem · tb vault · tb graph",
          accent: "pink",
        },
      ],
    },
    mcp: {
      eyebrow: "SERVIDOR MCP LOCAL · STDIO",
      title: "62 ferramentas, carregadas só quando preciso",
      body: "O tb mcp fala MCP 2026-07-28 sobre stdio usando o SDK oficial em Go. Ligue --defer para o agente começar com um catálogo enxuto e descobrir ferramentas sob demanda via tb_tools_search.",
      pills: [
        { text: "tb_stack · tb_verify_run · tb_guard_check", tone: "cyan" },
        { text: "tb_graph_* (BM25 + vetores locais)", tone: "cyan" },
        { text: "tb_mem_* · tb_vault_* · tb_egm_*", tone: "pink" },
        { text: "tb_ticket_* · tb_merge · tb_bus_*", tone: "ok" },
      ],
      codeLabel: ".mcp.json  (--defer opcional; tb init --register-mcp grava mcp simples)",
    },
    hood: {
      eyebrow: "POR BAIXO DO CAPÔ · ENGENHARIA E SEGURANÇA",
      title: "Guardrails determinísticos para repositórios em produção",
      lede: "O mesmo binário entrega isolamento fail-closed, coordenação multi-agente, checagens AppSec e benchmarks A/B sob um contrato 1.x congelado.",
      cards: [
        {
          tag: "tb sandbox · stable",
          title: "Isolamento fail-closed",
          desc: "Landlock no Linux confina escritas à worktree, seccomp bloqueia sockets no filho de embeddings e variáveis de ambiente passam por allowlist.",
          tone: "cyan",
        },
        {
          tag: "tb bus · experimental",
          title: "Barramento multi-vendor",
          desc: "Coordene Claude, Codex e agentes locais em um barramento SQLite (bus/0.1) com leases por epoch, árvores de delegação e zero tokens em espera.",
          tone: "pink",
        },
        {
          tag: "tb merge · stable",
          title: "Merge semântico e verificado",
          desc: "Integre tickets concluídos de forma atômica com regras determinísticas (imports Go, JS, Python, Rust), gate --verify pós-merge e recibos.",
          tone: "cyan",
        },
        {
          tag: "tb red · tb blue · tb lab",
          title: "Playbooks e labs AppSec",
          desc: "Rode checagens defensivas no repositório ou pratique em 8 laboratórios isolados de vulnerabilidades, incluindo driver Podman rootless sem egress.",
          tone: "pink",
        },
        {
          tag: "tb graph --vectors · stable",
          title: "Busca híbrida sob demanda",
          desc: "Combine busca lexical BM25 com embeddings locais opt-in via llama.cpp (AVX2, filho em sandbox) para rastrear callers, impacto e caminhos sem grep.",
          tone: "cyan",
        },
        {
          tag: "tb bench · cosign + SLSA",
          title: "Benchmarks e releases assinados",
          desc: "Rode avaliações A/B com intervalos de Wilson e tarefas anti-trapaça. Todo release sai com assinatura cosign, proveniência SLSA e SBOM.",
          tone: "ok",
        },
      ],
    },
    install: {
      eyebrow: "INSTALAÇÃO E INÍCIO RÁPIDO",
      title: "Pronto para rodar em um minuto",
      lede: "Baixe o binário assinado para Linux, macOS ou Windows (amd64/arm64), ou instale com Go 1.27+.",
      leftLabel: "GitHub Release verificado (cosign + sha256sum)",
      rightLabel: "Via Go e primeira checagem",
      releasesCta: "Abrir GitHub Releases",
      docsCta: "Ler a documentação",
    },
    footer: {
      copy: "v1.1.0 · Apache License 2.0 · Copyright 2026 Leonardo Moraes",
      docsHeading: "DOCS",
      projectHeading: "PROJETO",
      links: {
        cli: "Referência CLI",
        arch: "Arquitetura",
        adrs: "ADRs",
        brand: "Identidade Visual",
        contributing: "Contribuindo",
        security: "Segurança",
        coc: "Código de Conduta",
      },
    },
  },
};
