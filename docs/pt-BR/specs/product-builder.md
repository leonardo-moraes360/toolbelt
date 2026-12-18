[🇺🇸 English](../../specs/product-builder.md) | 🇧🇷 Português

# Spec: caminho de Product Builder — roadmap em duas camadas (Fases 0–4)

Autor: toolbelt · Status: Rascunho (proposto, pós-1.0) · Data: 2026-12-18 · Decisão: [ADR-021](../adr/021-product-builder-layer.md) · Relacionados: [release-1.0.md](release-1.0.md), [ADR-004](../adr/004-sandbox-isolamento.md), [ADR-016](../adr/016-vault-fase-a.md), [ADR-020](../adr/020-agent-hierarchy-a2a.md)

## Visão geral

Esta especificação define o roadmap completo de alta ambição para levar o `toolbelt` ao caminho de **Product Builder** (conforme caracterizado em [productbuilder.net/pt](https://www.productbuilder.net/pt)) **sem perder nenhuma capacidade, garantia de segurança ou contrato 1.0** já construído no `tb`.

Ela formaliza a **arquitetura em duas camadas** proposta no [ADR-021](../adr/021-product-builder-layer.md):

- **Camada 1 (Core Engine `tb`):** preservada 100% local, sem rede, fail-closed, compatível com semver `1.x`, recebendo apenas ergonomia estritamente aditiva (sandboxes fail-closed multiplataforma, perfil builder no `init`, saída resumida em Markdown, modos Prototype/Ship e checagens locais de prontidão de lançamento).
- **Camada 2 (Superfície Product Builder):** construída de forma limpa acima dos envelopes JSON versionados do `tb` (`v: "<kind>/1.0"`), do `tb mcp --defer` e dos arquivos Markdown em `.toolbelt/` — composta por um Skill Pack oficial `SKILL.md`, bridges externos para SaaS, distribuição multiplataforma sem atrito, documentação em duas trilhas e uma UI visual companheira (**Toolbelt Studio**).

```mermaid
graph TB
    subgraph L2["Camada 2 — Superfície Product Builder (UI, rede, fluxos opinativos)"]
        STUDIO["Toolbelt Studio<br/>(UI local/desktop companheira)"]
        SKILLS["Skill Pack Oficial<br/>(SKILL.md p/ Claude/Cursor/Codex)"]
        BRIDGES["Bridges Externos<br/>(GitHub · Preview Deploy · Figma/Linear/Notion)"]
    end

    subgraph CONTRACT["Fronteira de Contrato Estável 1.x"]
        JSON["CLI + --json (envelopes v1.0)"]
        MCP["tb mcp --defer (formato concise)"]
        DISK[".toolbelt/ (vault, tickets, invariants) + rd.md"]
    end

    subgraph L1["Camada 1 — Core Engine tb (100% local, sem rede, fail-closed)"]
        SDD["Spec & Review<br/>egm · review · drift · vault · mem"]
        QUAL["Verificação & Guardrails<br/>verify (tests/cov/visual/launch) · guard · stack"]
        EXEC["Isolamento & Paralelismo<br/>sandbox (Linux/macOS/Win) · workspace · ticket · router · merge"]
        ADV["Engenharia & Segurança<br/>graph · bus · red/blue/lab · bench"]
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

## Estado atual e mapa de atrito (`v1.0.0-rc.8`)

| Dimensão | Estado atual no `tb` | Atrito para Product Builders | Estado alvo (esta spec) |
|---|---|---|---|
| **Identidade e rigor** | CLI adversarial de confiança zero para engenheiros seniores e AppSec | Freia prototipação descartável; terminologia intimidadora | Posicionamento em duas trilhas + modos explícitos **Prototype** vs. **Ship** |
| **Instalação** | `curl` + `cosign` + `tar`/`mv` manual ou `go install` | Barreira alta em macOS/Windows | Tap/cask Homebrew + instalador 1-linha com SHA-256 (mantendo `cosign`/SLSA) |
| **Sandbox (macOS/Win)** | Linux Landlock + seccomp; fail-closed nos demais | Bloqueia builders em macOS/Windows na primeira execução | Backends nativos fail-closed para macOS e Windows (ADR dedicado) |
| **Superfície CLI/MCP** | 26 comandos top-level, 52–58 tools MCP (`--defer` opt-in) | Sobrecarga cognitiva | `tb init --profile builder` ativa `--defer` + instala 7 `SKILL.md` orientadas à intenção |
| **Cobertura do ciclo** | Forte em Verify/Review; parcial em Spec (`egm`); zero em Ship/Launch | Falta loop de protótipo, launch checks e previews de deploy | Ciclo completo em 5 etapas: Ideia/Spec → Prototipar/Construir → Verificar → Ship → Aprender |
| **Serviços externos** | 100% local, exportação manual de `rd.md` via `gh` | Atrito diário de copiar/colar com Issues/PRs/Figma/Vercel | Bridges da Camada 2 + skills de composição MCP (`tb` segue 100% offline) |
| **Interface visual** | Apenas CLI + JSON (`tb md` descartado no ADR-016) | Difícil para PMs/designers revisarem diffs visuais e prontidão | UI companheira **Toolbelt Studio** sobre `tb --json` e `.toolbelt/` |

## Objetivos

- **G1. Preservar o core 1.0 por completo.** Zero quebras em comandos estáveis do `tb`, flags, códigos de saída, envelopes JSON, schemas MCP ou `.toolbelt/invariants.yaml`.
- **G2. Onboarding em cinco minutos no macOS, Linux e Windows.** Instalação em um comando, sandbox fail-closed nativo entre SOs e `tb init --profile builder` configurando automaticamente toolchains web, MCP (`--defer`) e Skills.
- **G3. Fluxo completo de 5 etapas para Product Builders.** Suportar prototipação exploratória rápida (modo *Prototype*) e promoção suave para guardrails de produção (modo *Ship*), incluindo checagens de prontidão de lançamento e resumos de PR.
- **G4. Skill Pack portátil.** Entregar fluxos oficiais em `SKILL.md` utilizáveis em Claude Code, Cursor, OpenAI Codex e Antigravity sem memorizar flags do `tb`.
- **G5. Fluxos externos sem copiar/colar via Bridges da Camada 2.** Conectar Issues/PRs do GitHub, deploys de preview e docs de produto/design ao `rd.md` e `.toolbelt/vault/` locais sem adicionar listeners de rede ou clientes de API ao `tb`.
- **G6. UI visual companheira (Toolbelt Studio).** Oferecer uma bancada visual acessível para specs, worktrees paralelos, diffs visuais/WCAG, prontidão de lançamento e o vault Markdown.
- **G7. Posicionamento em duas trilhas.** Apresentar uma narrativa clara de Product Builder na entrada mantendo toda a capacidade de Engenharia/AppSec/Bus/Benchmark em uma trilha avançada explícita.

## Não-objetivos

- Transformar o `tb` em um SaaS hospedado, gerador cloud de prompt-para-app ou substituto de IDE.
- Adicionar clientes HTTP de saída, fluxos OAuth ou sockets de escuta ao binário core `tb` (viola `.toolbelt/invariants.yaml` e [ADR-020](../adr/020-agent-hierarchy-a2a.md)).
- Adicionar fallback silencioso de `--allow-unsandboxed` (viola [ADR-004](../adr/004-sandbox-isolamento.md)).
- Ligar `tb graph` por padrão (viola [ADR-011](../adr/011-grafo-sob-demanda.md)).
- Remover, depreciar ou enfraquecer `red`/`blue`/`lab`, `bus`, `bench`, `egm` ou `guard`.
- Bloquear ou alterar o cronograma de release da `v1.0.0` ([release-1.0.md](release-1.0.md)).

## Jornadas críticas de usuário

1. **Setup em cinco minutos no macOS.** Um builder instala o `tb` via Homebrew, roda `tb init --profile builder` em um repo Next.js, recebe `.mcp.json` (com `--defer`), `.claude/skills/tb-*/SKILL.md`, detecção de toolchain (`test`/`build`/`typecheck`/`lint`) e um sandbox funcional no macOS sem editar YAML manualmente.
2. **Protótipo na terça, decisão na sexta.** O builder aciona `/tb-prototype` para subir um ou dois worktrees isolados com abordagens concorrentes de UI, inspeciona screenshots lado a lado no Toolbelt Studio, descarta a variante B e clica em **Promote to Ship** (gerando `rd.md` e rodando `tb stack --worktree`) para a variante A.
3. **Da Issue ao PR verificado.** Um bridge do GitHub transforma a Issue `#42` em `rd.md`; o agente implementa dentro do escopo; `tb stack --worktree --format md` gera um relatório humano de prontidão (testes, cobertura, diff visual, WCAG 2.2, checklist de lançamento, guard e drift); o bridge abre o PR com o checklist e os diffs de screenshot anexados.
4. **Checagem pré-lançamento em URL de preview.** O builder executa checagens de prontidão de lançamento (metadados SEO, tags OG, favicon/manifest, links quebrados, higiene de segredos, `tb blue check`, contraste WCAG e régua `visual` contra a URL de preview) antes de publicar.
5. **Memória de produto conectada ao código.** Hipóteses de produto, feedback de usuários e decisões guardados em `.toolbelt/vault/` se ligam via `[[wikilinks]]` e `refs:` a specs e símbolos no `tb graph`, permitindo rastrear em sessões futuras *por que* uma funcionalidade existe.

## Requisitos por frente de trabalho

### Frente 1 — Distribuição, Sandbox Multiplataforma e Onboarding

- **R1.1 Homebrew e instaladores em uma linha.** Estender `.goreleaser.yaml` com fórmula/cask Homebrew (`brew install`) e publicar scripts mínimos de shell/PowerShell que verificam os digests SHA-256 contra `checksums.txt` automaticamente. Manter instruções de `cosign` + atestação SLSA para CI e ambientes críticos de segurança.
- **R1.2 Sandbox fail-closed multiplataforma (requer ADR dedicado).** Implementar backends reais de isolamento em `internal/sandbox` além de Landlock/seccomp no Linux:
  - **macOS:** avaliar e escolher entre Seatbelt (perfil `sandbox-exec` confinando escrita de filesystem ao worktree + temp/home privados) e um driver leve de container rootless (Podman/Apple Container/Lima). Deve permanecer fail-closed quando o backend estiver indisponível.
  - **Windows:** avaliar Job Objects + Restricted Token / AppContainer vs. driver fail-closed via WSL2/Podman.
  - Mensagens de erro quando o isolamento não estiver disponível devem fornecer passos copiáveis de remediação por SO em vez de erros crus de kernel.
- **R1.3 `tb init --profile builder`.** Flag aditiva no `tb init` que:
  - Detecta toolchains web/app modernas (Next.js, Vite, Astro, SvelteKit, Nuxt, Remix, Playwright, Vitest, pnpm/bun/npm/yarn, Go, Python, Rust).
  - Grava `.mcp.json` usando `tb mcp --defer` (superfície bootstrap de 6 tools) e orientações de `response_format: concise` em `AGENTS.md` / `CLAUDE.md`.
  - Instala ou vincula o Skill Pack oficial em `.claude/skills/` e/ou `.agents/skills/` (nunca sobrescrevendo skills editadas pelo usuário sem confirmação explícita).
  - Opcionalmente cria um `.toolbelt/screens.yaml` inicial quando um script de servidor dev web é detectado.

### Frente 2 — Ciclo Completo de Produto em 5 Etapas

- **R2.1 Modos Prototype vs. Ship.** Introduzir semântica explícita de ciclo de vida para que o `tb` ajude em vez de atrapalhar a exploração inicial:
  - **Modo Prototype:** worktree efêmero leve (`tb workspace`), iteração exploratória relaxada em que ajustes não comitados de configuração não bloqueiam o feedback rápido, captura visual em um comando e transições explícitas de **descartar** ou **promover**.
  - **Modo Ship (comportamento padrão existente):** promove um protótipo para um `rd.md` formal (com `scope` inferido dos arquivos tocados, editável pelo builder) e executa todos os gates ancorados em `base_ref` do `tb stack verify guard review drift`.
  - Preservação de invariantes: o modo Ship nunca relaxa a ancoragem em `base_ref`, os caminhos protegidos do `guard` nem o sandbox fail-closed.
- **R2.2 Prototipação A/B paralela sobre os worktrees existentes.** Fornecer fluxo de alto nível (via comando de conveniência na CLI ou Skill sobre `tb workspace` + `tb ticket` + `tb router` + `tb verify --ruler visual` + `tb merge`) para rodar 2+ variantes em worktrees paralelos, comparar screenshots e testes lado a lado e fazer merge atômico da variante escolhida removendo de forma limpa as descartadas.
- **R2.3 Relatórios humanos de prontidão (`--format md`).** Adicionar opção de saída resumida em Markdown (aditiva ao texto e ao `--json`) para `tb stack` e `tb verify` gerando um checklist conciso pronto para PR cobrindo veredito, status de escopo/drift, contagem de testes e cobertura, similaridade visual e WCAG 2.2, achados de segurança/guard e próximos passos acionáveis em caso de falha.
- **R2.4 Checagens de prontidão de lançamento (régua/checklist `launch`).** Adicionar checagens locais e determinísticas pré-lançamento (régua opt-in ou pacote de checks para repositórios web/app) cobrindo:
  - Assets web e metadados: favicon, Apple touch icon, `manifest.json`, Open Graph / Twitter cards, URL canônica, `robots.txt`, `sitemap.xml`.
  - Qualidade e acessibilidade: contraste WCAG 2.2 (já na régua `visual`), links internos quebrados, checagens de `alt`/título ausentes.
  - Higiene de segurança e operação: varredura de segredos em saídas de build/config (`internal/secrets`), achados registrados do `tb blue check`, completude de variáveis de ambiente obrigatórias (`verify.require_env`), presença de arquivos legais/licença.
  - Orçamentos de performance (thresholds opt-in): limites de tamanho de imagens/assets e teto de bundle ancorados em `.toolbelt/thresholds.yaml`.
- **R2.5 Vault como Product Hub.** Estender as convenções de notas do `tb vault` com templates voltados a produto (`hypothesis`, `feedback`, `product-decision`, `spec-brief`) usando o frontmatter YAML existente (`type`, `tags`, `refs`, `source`, `confidence`) e `[[wikilinks]]`, indexando de forma limpa no `tb graph` junto aos símbolos de código.

### Frente 3 — Skill Pack Oficial (`SKILL.md`)

- **R3.1 Conjunto portátil de skills.** Escrever e versionar um pacote oficial de arquivos `SKILL.md` (seguindo o padrão aberto Agent Skills adotado por Claude Code, Cursor, OpenAI Codex e Antigravity):
  - `tb-idea-to-spec`: transforma uma ideia em linguagem natural (ou brief externo) em uma spec estruturada via `tb egm brainstorm` / `draft` e gera `rd.md`.
  - `tb-prototype`: cria um worktree isolado de protótipo, guia a iteração rápida e captura previews visuais.
  - `tb-promote-to-prod`: promove uma branch/worktree de protótipo para o modo Ship (geração de escopo em `rd.md`, checagem de invariantes, prompt de geração de testes e `tb stack --worktree`).
  - `tb-check`: roda `tb stack verify guard review drift --worktree` com `response_format: concise` e resume bloqueadores em linguagem simples.
  - `tb-visual-review`: conduz `tb verify --ruler visual` (viewports desktop/mobile + WCAG 2.2) e explica regressões visuais.
  - `tb-launch-checklist`: roda as checagens de Launch Readiness + `tb blue check` + higiene de segredos e produz um relatório go/no-go.
  - `tb-pr-ready`: compõe a saída do `tb stack --format md` em uma descrição limpa de pull request (e delega a criação do PR ao GitHub MCP/CLI ou Bridge do usuário).
- **R3.2 Eficiência de tokens.** Toda skill oficial deve preferir `tb mcp --defer` e `response_format: concise`, além de respeitar `.toolbelt/invariants.yaml` (`tb_mem_list` antes de editar; separação de revisão em contexto limpo).

### Frente 4 — Bridges Externos e Composição de MCP (Camada 2)

- **R4.1 Isolamento estrito do core `tb`.** Bridges vivem em binários/pacotes separados (ex.: <!-- tb:egm-planned --> `cmd/tb-bridge` ou um repositório irmão `toolbelt-bridges`) ou como skills de composição de MCP. O binário `tb` permanece 100% offline.
- **R4.2 Conectores prioritários:**
  1. **GitHub Bridge:** puxar metadados de Issue/PR → escrever `rd.md` (com `scope`/`acceptance` sugeridos); publicar resumo do `tb stack --format md` + artefatos de diff visual em PRs.
  2. **Deploy Preview Bridge (Vercel / Netlify / Cloudflare / GitHub Pages):** resolver a URL do deploy de preview e alimentá-la no `tb verify --ruler visual` e nas checagens de Launch Readiness (rodando navegador/checagens no processo externo configurado pelo humano).
  3. **Product & Design Context Bridge (Figma / Linear / Notion):** exportar specs, tickets ou contexto de design como notas Markdown em `.toolbelt/vault/` com frontmatter de proveniência (`source: extracted`).
- **R4.3 Bootstrap MCP-first.** Antes de escrever clientes REST/GraphQL customizados para cada SaaS, publicar Skills que compõem servidores MCP oficiais já existentes (GitHub MCP, Figma MCP, Notion MCP, Playwright MCP) diretamente com o `tb mcp`, gravando artefatos em `.toolbelt/vault/` e `rd.md`.

### Frente 5 — Toolbelt Studio (UI Visual Companheira, Camada 2)

- **R5.1 Restrição arquitetural.** O Toolbelt Studio roda como aplicação companheira separada (UI web em loopback local ou shell desktop como Wails/Tauri; nunca embutido como listener dentro do `tb`). Toda mutação de estado passa por comandos `tb ... --json` ou escritas atômicas nos arquivos Markdown editáveis por humanos (`.toolbelt/vault/`, `rd.md`).
- **R5.2 Cinco telas do MVP:**
  1. **Board de Pipeline de Produto:** visualiza ideias, specs (`docs/specs/`, `rd.md`), worktrees/tickets ativos (`tb board`, `tb workspace list`) e status de verificação.
  2. **Galeria de Diff Visual:** exibe screenshots baseline vs. atual do `tb verify --ruler visual` (lado a lado / slider / overlay de diff), troca de viewports e alertas de contraste WCAG 2.2.
  3. **Semáforo de Prontidão (`tb stack`):** status em um olhar de testes, cobertura, visual, checklist de lançamento, guard, drift, review e checagens de segurança, com cópia em 1 clique do relatório Markdown de PR.
  4. **Controle de Agentes e Merge:** monitoramento somente leitura de `tb router status`, `tb watchdog alerts` e `tb bus tree`, além de prévia `tb merge --dry-run` confirmada pelo humano e controles atômicos de `tb merge` / descarte de worktree.
  5. **Workspace de Vault e Invariantes:** editor/leitor Markdown limpo para `.toolbelt/vault/` (com navegação de wikilinks e backlinks) e `.toolbelt/invariants.yaml` (`tb mem`).
- **R5.3 Design visual.** Oferecer temas claro e escuro acessíveis adequados a trabalho prolongado de produto, carregando acentos Synthwave de [docs/pt-BR/identidade-visual.md](../identidade-visual.md) sem sacrificar legibilidade.

### Frente 6 — Narrativa em Duas Trilhas, Docs e Ecossistema

- **R6.1 Landing page e README em duas trilhas.** Reestruturar `site/index.html` e `README.md` (e `docs/pt-BR/README.md`) para que a primeira dobra conte a história de Product Builder (instalação em 1 linha, fluxo em 4 passos, screenshots/GIFs reais e Skills oficiais), enquanto uma seção dedicada *"Por baixo do capô: Engenharia, Segurança e Multi-Agente"* destaca o contrato 1.0, Landlock/seccomp, `tb bus`, `tb red`/`blue`/`lab`, `tb bench` e `cosign`/SLSA.
- **R6.2 Paridade bilíngue.** Toda nova documentação voltada ao usuário, atualização de ADR e spec é entregue em inglês e `pt-BR` no mesmo PR ([docs/pt-BR/TRANSLATION.md](../TRANSLATION.md)).
- **R6.3 Prontidão para diretórios.** Preparar metadados limpos, exemplos e evidências de verificação para submeter o `toolbelt` (como MCP Server, pacote oficial de Skills e Ferramenta de IA) a diretórios curados de Product Builders como [productbuilder.net/pt](https://www.productbuilder.net/pt).

## Plano de execução em fases

| Fase | Escopo | Critérios de saída |
|---|---|---|
| **Fase 0 — Publicar `v1.0.0`** | Fechar todos os critérios de saída da `v1.0.0` em [release-1.0.md](release-1.0.md); criar tag e publicar `v1.0.0`. | `v1.0.0` publicada; snapshot de contrato congelado; zero itens `blocker` abertos. |
| **Fase 1 — Fundação de adoção** | Tap Homebrew + instalador 1-linha SHA-256; ADR e implementação de sandbox fail-closed no macOS; `tb init --profile builder`; `tb stack --format md`; Skill Pack oficial (`SKILL.md`); renovação da landing e README em duas trilhas. | Um builder no macOS vai do zero até rodar `tb stack --worktree --format md` + Skills oficiais em < 5 minutos; `TestDocs*` e CI multiplataforma verdes. |
| **Fase 2 — Ciclo completo e bridges** | Fluxo Prototype vs. Ship; auxiliar de prototipação A/B paralela; checagens de Launch Readiness; templates de produto no Vault; bridges GitHub + Preview Deploy (mais skills de composição MCP); ADR/driver de sandbox no Windows. | Loop completo Ideia → Protótipo → Promover → Verificar → Lançar → PR testado de ponta a ponta em repositórios web reais. |
| **Fase 3 — MVP do Toolbelt Studio** | UI companheira separada implementando as 5 telas do MVP sobre `tb --json` e `.toolbelt/` com temas claro/escuro e empacotamento/assinatura multiplataforma. | Builders conseguem revisar diffs visuais, inspecionar prontidão do `tb stack`, navegar no Vault e aprovar `tb merge` sem tocar em flags de CLI. |
| **Fase 4 — Ecossistema e comunidade** | Submissão a diretórios curados (MCP Servers, Skills, Ferramentas de IA); publicação de playbooks ponta a ponta para builders (EN + `pt-BR`) e blueprints iniciais. | Listagens públicas no ar; validação de campo repetível em projetos externos de Product Builders. |

## Modelo de ameaças e fronteiras de confiança

| Ameaça | Mitigação |
|---|---|
| Bridge da Camada 2 ou UI Studio comprometidos por conteúdo malicioso de repo/issue | O core `tb` permanece estritamente offline e fail-closed; bridges rodam fora do `tb` com tokens de menor privilégio do usuário e nunca contornam o `guard` ou configs de verificação ancorados em `base_ref` |
| Modo Prototype enfraquecer acidentalmente merges de produção | Separação explícita entre worktrees de Prototype e modo Ship; `tb stack` / CI sempre impõem `.toolbelt/config.yaml`, `.toolbelt/guard.yaml` e `.toolbelt/thresholds.yaml` ancorados em `base_ref` |
| Sandbox de macOS/Windows degradar silenciosamente para execução sem sandbox | Todo novo backend de sandbox por SO deve obedecer à invariante fail-closed do ADR-004; execução sem sandbox exige opt-in explícito `--allow-unsandboxed` |
| UI local do Studio exposta na rede local ou abusada via DNS rebinding / CSRF | Studio escuta estritamente em `127.0.0.1` com token aleatório por sessão e validação estrita de `Origin`/`Host` (ou IPC desktop via Wails/Tauri sem porta HTTP) |
| Vazamento de segredos em resumos de PR, artefatos visuais ou exportações do Vault | Todos os relatórios Markdown, metadados de screenshots e exportações do vault passam pela redação de `internal/secrets` antes de sair do `tb` |

## Riscos e mitigações

1. **Multiplicador de manutenção (3×–5×):** manter a Camada 2 estritamente desacoplada da Camada 1 e priorizar skills de composição de MCP antes de escrever bridges SaaS customizados; congelar novas features nos módulos experimentais `red`/`blue`/`lab`, `bus` e `bench` durante as Fases 1–3, mantendo apenas correções de bugs.
2. **Competição de UIs nativas de agentes (Claude Code, Cursor, Codex):** ancorar a proposta de valor do `toolbelt` em neutralidade de fornecedor, verificação determinística anti-trapaça, réguas visuais/WCAG e vault Markdown local-first conectado ao grafo de código.
3. **Atrito de UX causado pelo rigor fail-closed:** investir cedo (Fase 1) em mensagens de erro claras e acionáveis, dicas de remediação no `tb doctor` e transições limpas entre Prototype e Ship.
4. **Sobrecarga de empacotamento e assinatura multiplataforma:** automatizar Homebrew e instaladores SHA-256 no GoReleaser primeiro (Fase 1); postergar complexidade de notarização/assinatura de app desktop para a Fase 3, quando o loop CLI + Skills já estiver validado com usuários reais.

## Questões em aberto para o mantenedor

1. **Q1 — Layout do repositório do Studio (Decidido em 2026-12-18):** vive neste monorepo em `studio/` + `internal/studio/` + `cmd/tb-studio` (Go puro stdlib com assets estáticos embutidos, zero cgo e zero dependências externas; ver [docs/pt-BR/studio.md](../studio.md)).
2. **Q2 — Backend de sandbox no macOS:** começar com `sandbox-exec` (Seatbelt) para zero dependências externas ou exigir um runtime leve de container (Podman / Apple Container) para isolamento mais forte?
3. **Q3 — Modelo de entrega do Studio (Decidido em 2026-12-18):** web app local em loopback (`127.0.0.1`) aberto no navegador do usuário primeiro (token de 256 bits por sessão + validação estrita de `Host`/`Origin`, zero custo de notarização); shell desktop nativo postergado após validação do MVP web.
4. **Q4 — Política de manutenção de módulos experimentais nas Fases 1–3:** colocar formalmente `red`/`blue`/`lab`, `bus` e `bench` em modo manutenção (somente bugfix) enquanto as Fases 1–3 são executadas?
5. **Q5 — Ordem da estratégia de Bridges:** começar apenas com Skills de composição de MCP para GitHub/Figma/Vercel (zero binários de bridge para manter) e só construir binários dedicados onde MCP for insuficiente (como automação headless/CI de PR)?

## Fontes

- [Product Builder (pt)](https://www.productbuilder.net/pt) — `/pt/learn/what-is-a-product-builder`, `/pt/learn/spec-driven-development`, `/pt/skills`, `/pt/mcp-servers`, `/pt/tools`
- [README.md](../README.md)
- [CHANGELOG.md](../CHANGELOG.md)
- [docs/pt-BR/arquitetura.md](../arquitetura.md)
- [docs/pt-BR/cli.md](../cli.md)
- [docs/pt-BR/identidade-visual.md](../identidade-visual.md)
- [docs/pt-BR/specs/release-1.0.md](release-1.0.md)
- [docs/pt-BR/adr/004-sandbox-isolamento.md](../adr/004-sandbox-isolamento.md)
- [docs/pt-BR/adr/016-vault-fase-a.md](../adr/016-vault-fase-a.md)
- [docs/pt-BR/adr/020-agent-hierarchy-a2a.md](../adr/020-agent-hierarchy-a2a.md)
- [.toolbelt/invariants.yaml](../../../.toolbelt/invariants.yaml)
- [.goreleaser.yaml](../../../.goreleaser.yaml)
