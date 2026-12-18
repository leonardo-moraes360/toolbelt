[🇺🇸 English](../../README.md) | 🇧🇷 Português

<p align="center">
  <img src="../../assets/logo/toolbelt-logo-256.png" alt="Logo do Toolbelt" width="200">
</p>

<h1 align="center">toolbelt (<code>tb</code>)</h1>

<p align="center">
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-blue.svg" alt="License"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white" alt="Go Version"></a>
  <a href="CHANGELOG.md"><img src="https://img.shields.io/badge/Release-v1.1.0-0CD7FF" alt="Release v1.1.0"></a>
  <a href="https://github.com/leonardo-moraes360/toolbelt/actions"><img src="https://github.com/leonardo-moraes360/toolbelt/actions/workflows/ci.yml/badge.svg?event=pull_request" alt="CI"></a>
  <a href="https://modelcontextprotocol.io/"><img src="https://img.shields.io/badge/Protocol-MCP-purple" alt="MCP"></a>
  <a href="https://m8ven.ai/mcp/leonardo-moraes360-toolbelt-fa03ue?s=readme"><img src="https://m8ven.ai/badge/mcp/leonardo-moraes360-toolbelt-fa03ue?v=ac65034c346c6c7522ef08b6df2496ef" alt="M8ven Score"></a>
  <a href="identidade-visual.md"><img src="https://img.shields.io/badge/Theme-Synthwave-ff278c" alt="Theme"></a>
</p>

<p align="center">
  Coloque em produção o que seus agentes de código constroem, com prova. Um único binário local e servidor MCP para specs, worktrees isoladas, verificação e memória de projeto.
</p>

---

Agentes de código com IA trabalham rápido, gastam tokens fazendo grep às cegas, esquecem regras depois da compactação de contexto e às vezes fazem os testes passarem alterando os próprios testes ou saindo do escopo da tarefa.

O `toolbelt` (`tb`) reúne as checagens e a camada de contexto em um único binário local. Ele funciona com Claude Code, Cursor, Codex e Antigravity via CLI ou MCP sobre stdio, e continua **100% local**: o `tb` não fala com o GitHub nem com nenhuma API externa.

## Como funciona

Você pode usar o `tb` em quatro etapas, da ideia inicial até o PR pronto para merge:

1. **Especifique antes de codar.** Transforme um resumo curto em uma spec com escopo fechado usando `tb egm brainstorm` e `tb egm draft`, ou escreva um ticket local `rd.md` com caminhos permitidos (`## Scope`), caminhos proibidos (`## Forbidden`) e critérios de aceite. Para partir de uma issue ou PR do GitHub, exporte o texto fora do `tb` com `gh issue view` ou `gh pr view` ([detalhes](cli.md#local-first-sem-github)).
2. **Construa em worktrees isoladas.** Crie worktrees limpas com `tb workspace` ou enfileire tarefas paralelas com `tb ticket` e `tb router`, para que protótipos concorrentes e agentes não briguem pelos mesmos arquivos.
3. **Verifique tudo de uma vez.** Rode `tb stack verify guard review drift --worktree` para checar build, typecheck, lint, testes, piso de cobertura, regressão visual e contraste WCAG 2.2 em navegador headless, drift de escopo, guard anti-trapaça e revisão em contexto fresco antes de abrir o PR.
4. **Mantenha regras e memória de produto.** Fixe regras inegociáveis em `.toolbelt/invariants.yaml` (`tb mem`) para que a compactação nunca as apague, guarde decisões de produto em um vault Markdown compatível com Obsidian (`tb vault`) e consulte o grafo de código sob demanda (`tb graph`).

## Início rápido

Inicialize o repositório, registre o servidor MCP e cheque o ambiente:

```bash
tb init --register-mcp --claude-hook --write-agents
tb doctor
```

Rode a pilha completa sobre as alterações ainda não commitadas da sua árvore de trabalho:

```bash
tb stack verify guard review drift --worktree
```

Para expor o `tb` a um cliente MCP sem carregar os 62 schemas de ferramentas logo de cara, use `tb mcp --defer` para que o agente descubra ferramentas sob demanda com `tb_tools_search` e receba respostas enxutas com `response_format: concise`:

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

## Instalação

### Binários assinados (GitHub Releases)

Baixe o arquivo para o seu sistema e arquitetura (`linux`, `darwin` ou `windows` × `amd64`/`arm64`) na [página de Releases](https://github.com/leonardo-moraes360/toolbelt/releases), valide a assinatura e o checksum e mova o `tb` para o `PATH`. A verificação de assinatura exige [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/).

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

Cada release publica também um SBOM (`.sbom.json`) e atestação de proveniência SLSA (`gh attestation verify`).

### Via Go

```bash
go install github.com/leonardo-moraes360/toolbelt/cmd/tb@latest
```

`go install` com uma versão de módulo embute a versão real da tag via `debug.ReadBuildInfo()` do Go. Prefira o binário do GitHub Release quando quiser verificação cosign/SLSA e o motor nativo de embeddings locais.

### Sessões na nuvem e CI (hook do Claude Code)

Defina `min_version` em `.toolbelt/config.yaml` e gere o hook de `SessionStart`:

```bash
tb init --claude-hook
```

O comando cria `.claude/hooks/ensure-tb.sh`, valida o checksum SHA-256 nos GitHub Releases (com fallback para `go install` se os releases estiverem bloqueados) e registra o hook em `.claude/settings.json`. Rode `tb doctor` para conferir o binário instalado contra `min_version`.

### Compilar a partir do código-fonte

```bash
git clone https://github.com/leonardo-moraes360/toolbelt.git
cd toolbelt
make build
./bin/tb version
```

## Por baixo do capô: engenharia, segurança e multi-agente

Por trás do fluxo diário, o mesmo binário `tb` entrega um núcleo `1.x` congelado para repositórios de alto rigor:

- **Isolamento fail-closed (`tb sandbox`).** No Linux, o Landlock restringe processos filhos à worktree e a um `HOME`/`TMPDIR` privado, variáveis de ambiente passam por allowlist e o processo filho de embeddings roda sob filtro seccomp que bloqueia sockets de rede. Sem Landlock, comandos isolados recusam rodar a menos que você passe `--allow-unsandboxed` explicitamente ([ADR-004](adr/004-sandbox-isolamento.md)).
- **Verificação resistente a adulteração (`tb verify`, `tb guard`).** O verify lê `verify.*`, `env.*`, `.toolbelt/guard.yaml` e `.toolbelt/thresholds.yaml` da referência base commitada, impedindo que um PR afrouxe os próprios testes ou o piso de cobertura. O `tb guard` acusa testes removidos, skips adicionados, edições em caminhos protegidos e alterações de configuração do verify.
- **Grafo de código sob demanda e vetores locais (`tb graph`).** Desligado por padrão (`TB_GRAPH=on` ou `--enable`). Indexa Go, JavaScript/TypeScript, Python, Rust, frameworks, skills e docs em `graph.json` com busca BM25, `callers`/`deps`/`impact`, `explain`/`path` e busca semântica/híbrida opcional em um processo filho `llama.cpp` vendorizado ([ADR-011](adr/011-grafo-sob-demanda.md), [ADR-018](adr/018-cgo-componentes-nativos.md)).
- **Delegação paralela e merge atômico (`tb ticket`, `tb router`, `tb merge`).** Executa workers em worktrees isoladas com tiers de modelo, contabilização de gasto, watchdogs contra loops de desperdício e estratégias de merge atômico (`fail`, `last_wins`, `semantic`, `prompt`) com gate pós-merge `--verify` e recibos auditáveis.
- **Barramento local multi-vendor (`tb bus`).** Coordena agentes de provedores diferentes em um barramento SQLite local (`bus/0.1`) com convites de uso único, leases com fencing por epoch, árvores de delegação (`tb bus tree`) e zero tokens gastos enquanto o agente espera ([ADR-013](adr/013-barramento-multi-vendor.md), [ADR-020](adr/020-agent-hierarchy-a2a.md)).
- **Playbooks de AppSec e laboratórios isolados (`tb red`, `tb blue`, `tb lab`).** Executa checagens defensivas no repositório ou exercita 8 classes de vulnerabilidade em sandboxes locais e laboratórios Podman rootless ([ADR-017](adr/017-appsec-red-blue-labs.md)).
- **Benchmarks (`tb bench`).** Faz comparações A/B com `pass^k`, intervalos de confiança de Wilson, teste t de Welch, fronteira de Pareto e fixtures anti-trapaça `--impossible` ([docs/pt-BR/benchmark.md](benchmark.md)).

### Comandos comuns de engenharia

```bash
# Inspecionar estrutura do código sob demanda sem grep
TB_GRAPH=on tb graph index
TB_GRAPH=on tb graph search HandleRequest
TB_GRAPH=on tb graph impact

# Gerenciar tickets, workers paralelos e merges verificados localmente
tb ticket create --title "Criar modelo User" --scope "src/models/**"
tb ticket create --title "JWT signing" --dep TKT-001
tb router run --agent-cmd "meu-agente --task-file $TB_TICKET_FILE"
tb board list
tb merge --strategy semantic --verify --dry-run TKT-001 TKT-002

# Coordenar agentes pelo barramento local (só o humano cria canais e convites)
tb bus channel create feature-x --owner claude-main --ttl 2h
tb bus invite feature-x --role worker
tb bus join feature-x --invite K7Q2-9XMD --name codex-1 --vendor openai
tb bus recv --channel feature-x --as codex-1 --wait 20s

# Comparar configurações A/B
tb bench compare --config-a bench/ab/graph-off.yaml \
                 --config-b bench/ab/graph-on.yaml --fake
```

## Arquitetura

```
┌─────────────────────────────────────────────────────────────────┐
│                        Interface Humana                         │
│  ┌─────────┐    ┌─────────────┐    ┌─────────────────────────┐  │
│  │ tb CLI  │    │ editor livre│    │ Obsidian (vault externo)│  │
│  └────┬────┘    └──────┬──────┘    └────────────┬────────────┘  │
└───────┼────────────────┼───────────────────────┼────────────────┘
        │                │                       │
        ▼                ▼                       ▼
┌─────────────────────────────────────────────────────────────────┐
│                         Protocolos                              │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────────────────┐  │
│  │ MCP Server  │  │ tb bus/0.1  │  │ JSON-RPC 2.0, só local  │  │
│  └─────────────┘  └─────────────┘  └─────────────────────────┘  │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                           Núcleo                                │
│  ┌────────────┐  ┌────────────┐  ┌────────────┐  ┌───────────┐  │
│  │   Router   │  │  Memória   │  │  Verify    │  │   Grafo   │  │
│  └────────────┘  └────────────┘  └────────────┘  └───────────┘  │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                      Armazenamento                              │
│  ┌─────────────────────┐    ┌─────────────────────────────────┐ │
│  │ Vault Markdown      │───▶│ graph.json (derivado, BM25)     │ │
│  │ (lido sob demanda)  │    │ bus.db (SQLite, só o bus)       │ │
│  └─────────────────────┘    └─────────────────────────────────┘ │
└─────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────┐
│                        Execução                                 │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────────────────┐  │
│  │ Worktrees   │  │ Landlock    │  │ seccomp (embed: s/ rede)│  │
│  │ Git         │  │ (arquivos)  │  │                         │  │
│  └─────────────┘  └─────────────┘  └─────────────────────────┘  │
└─────────────────────────────────────────────────────────────────┘
```

Veja o detalhamento completo em [docs/pt-BR/arquitetura.md](arquitetura.md).

## Site

Landing pública: [https://leonardo-moraes360.github.io/toolbelt/](https://leonardo-moraes360.github.io/toolbelt/) (código em [`site/`](../../site/), notas de publicação em [docs/pt-BR/site.md](site.md)).

## Documentação

| Documento | Conteúdo |
|-----------|----------|
| [docs/pt-BR/cli.md](cli.md) | Árvore completa de comandos `tb` com tiers `stable` / `experimental` e códigos de saída |
| [docs/pt-BR/arquitetura.md](arquitetura.md) | Arquitetura do sistema e diagramas Mermaid |
| [docs/pt-BR/specs/product-builder.md](specs/product-builder.md) | Roadmap pós-1.0 em duas camadas para Product Builders ([ADR-021](adr/021-product-builder-layer.md)) |
| [docs/pt-BR/specs/release-1.0.md](specs/release-1.0.md) | Contrato congelado da linha `1.x` |
| [docs/pt-BR/bus-protocolo.md](bus-protocolo.md) · [docs/pt-BR/bus-harness.md](bus-harness.md) | Barramento local multi-vendor (`bus/0.1`) e harness `tb bus run` |
| [docs/pt-BR/benchmark.md](benchmark.md) | KPIs e metodologia de avaliação A/B |
| [docs/pt-BR/release.md](release.md) | Verificação de releases, cosign, SLSA e SBOM |
| [docs/pt-BR/site.md](site.md) | Landing page estática e publicação no GitHub Pages |
| [docs/pt-BR/identidade-visual.md](identidade-visual.md) | Logo, paleta Synthwave, tabelas WCAG e design tokens |
| [docs/pt-BR/adr/](adr/README.md) | Registros de Decisão Arquitetural (ADR-001 a ADR-021) |
| [docs/pt-BR/campo/SINTESE.md](campo/SINTESE.md) | Estudo de campo em 20 repositórios públicos |
| [docs/pt-BR/pesquisa/](pesquisa/) | Fontes primárias e achados de pesquisa |

## Status do projeto e roadmap

O `toolbelt` está na **`v1.1.0`** com contrato congelado na linha `1.x` para comandos estáveis, envelopes JSON (`v: "<kind>/1.0"`), códigos de saída e ferramentas MCP (62 ferramentas sobre o SDK oficial `modelcontextprotocol/go-sdk`, incluindo suporte ao MCP `2026-07-28`).

### Entregue nas versões 1.0 e 1.1

- **Verificação e memória:** `tb init`, `tb doctor`, `tb verify` (réguas `tests`, `coverage` e `visual` determinística + WCAG 2.2), `tb guard`, `tb review`, `tb drift`, `tb stack` (`--worktree`), `tb mem` (invariantes, `snapshot`, `retention`), `tb sandbox` (Linux Landlock + seccomp).
- **Grafo de código e busca local:** `tb graph` (BM25, `callers`/`deps`/`impact`/`explain`/`path`, IDs de método Go e intervalos de linha, `NodeSkill`, índice vetorial local opt-in com `llama.cpp` — recall@10 semantic 0,670 e hybrid 0,568 contra lexical 0,273 em 44 consultas de intenção).
- **Revisão de specs e vault:** `tb egm` (Fases A, A.2, B e C: `brainstorm`, `draft`, `review`, `drift-report`, `bootstrap`, drift por símbolo e política de living docs) e `tb vault` (Fases A e B: frontmatter, wikilinks, `[[inv:<id>]]`, `refs:` e conceitos de ontologia).
- **Delegação paralela, merge e barramento:** `tb workspace`, `tb ticket`, `tb board`, `tb router` (tiers de modelo, contabilização de gasto, waves sem sobreposição), `tb watchdog`, `tb merge` (`fail`, `last_wins`, `semantic`, `prompt`, `--verify`, `receipts`) e `tb bus` (B0–B5 incluindo árvores de delegação, `tasks`, `release`, `--dep`, `--path`).
- **AppSec e benchmarks:** `tb red`, `tb blue`, `tb lab` (8 classes de vulnerabilidade + driver Podman rootless) e `tb bench` (`pass^k`, intervalos de Wilson, teste t de Welch e modo anti-trapaça `--impossible`).
- **Servidor MCP:** `tb mcp` sobre `modelcontextprotocol/go-sdk` v1.9.1 com `--defer`, `tb_tools_search`, `response_format: concise`, batching e `notifications/cancelled`.

### Próximos passos (pós-1.0)

O trabalho depois da `v1.1.0` segue o roadmap em duas camadas para **Product Builders** proposto no [ADR-021](adr/021-product-builder-layer.md) e em [docs/pt-BR/specs/product-builder.md](specs/product-builder.md):

- **Camada 1 (núcleo `tb`, estritamente aditiva):** sandboxes fail-closed para macOS e Windows, preset de inicialização builder, fluxos Prototype vs. Ship, relatórios de prontidão em Markdown (`--format md`) e checagens locais de prontidão de lançamento.
- **Camada 2 (fora do binário `tb`):** pacote oficial de skills `SKILL.md`, pontes SaaS externas ou fluxos de composição MCP, e uma interface visual separada (Toolbelt Studio) sobre `tb --json` e `.toolbelt/`.
- **Itens menores pendentes:** `tb run`, `tb proc` e `tb serve` seguem planejados (hoje use `tb sandbox run` e `tb mcp`); `tb agent` e `tb md` foram descartados ([ADR-020](adr/020-agent-hierarchy-a2a.md)); bubblewrap, cgroups e índice de código SQLite/FTS5 não estão planejados.

### Resumo de comandos

| Comando | Tier | O que faz |
|---------|------|-----------|
| `tb init` | stable | Detecta toolchain, grava `.toolbelt/config.yaml`, registra `.mcp.json` (`--register-mcp`), importa regras de agentes e instala o hook do Claude (`--claude-hook`) |
| `tb doctor` | stable | Verifica git, config, `min_version`, toolchain, variáveis obrigatórias, invariantes, sandbox e saúde do MCP |
| `tb version` | stable | Mostra versão, commit, build time, SO/arch e motor nativo de embeddings |
| `tb verify` | stable | Executa réguas `tests`, `coverage` e `visual` (screenshot + WCAG 2.2) ancoradas na referência base |
| `tb guard` | stable | Checa diffs contra trapaças, testes apagados, skips adicionados, caminhos protegidos e edição da config de verify |
| `tb review` | stable | Revisão em contexto fresco contra `rd.md` / ticket local e invariantes do projeto |
| `tb drift` | stable | Detecta edições fora de escopo, drift de commit base e drift de patch fixado contra `rd.md` |
| `tb stack` | stable | Empilha verify, guard, review e drift (mais vault/egm/seccheck/lab opcionais) com contexto compartilhado |
| `tb mem` | stable | Fixa invariantes fora da compactação (`add`/`list`/`show`/`edit`/`retire`/`search`/`check`/`snapshot`/`retention`) |
| `tb sandbox` | stable | Executa comandos com isolamento de filesystem via Landlock (`check`/`run`) |
| `tb graph` | stable | Grafo sob demanda de código, docs e skills com BM25 e busca vetorial local opt-in (`TB_GRAPH=on`) |
| `tb workspace` | stable | Gerencia git worktrees isoladas (`create`/`list`/`remove`; alias `ws`) |
| `tb ticket` | stable | Gerencia tickets locais em `.toolbelt/tickets/` |
| `tb merge` | stable | Faz merge atômico de tickets concluídos (`fail`, `last_wins`, `semantic`, `prompt`) com `--verify` e recibos |
| `tb mcp` | stable | Servidor MCP stateless sobre stdio (62 ferramentas, `--defer`, `response_format: concise`, `--bus-as`) |
| `tb board` · `tb router` · `tb watchdog` | experimental | Quadro local de tickets, agendador multi-worker em primeiro plano e watchdogs de saúde e desperdício |
| `tb bus` | experimental | Barramento SQLite local multi-vendor (`channel`/`invite`/`join`/`send`/`recv`/`claim`/`complete`/`tasks`/`release`/`tree`/`run`/`discover`) |
| `tb egm` | experimental | Brainstorm, rascunho e revisão de specs, relatórios de drift e recibos de confiança para CI |
| `tb vault` | experimental | Vault Markdown compatível com Obsidian com frontmatter, wikilinks, links de invariantes e `refs:` |
| `tb red` · `tb blue` · `tb lab` | experimental | Playbooks ofensivos/defensivos de AppSec, checagens no repositório e laboratórios isolados de vulnerabilidades |
| `tb bench` | experimental | Runner de benchmarks e comparações estatísticas A/B |
| `tb tools` | experimental | Busca BM25 no catálogo de ferramentas MCP do `tb` |

## Contribuindo

Leia [docs/pt-BR/CONTRIBUTING.md](CONTRIBUTING.md) para ver o fluxo de branches, Conventional Commits, processo de ADRs, setup local e regras de tradução.

## Inspirações

- [Graphify](https://github.com/Graphify-Labs/graphify) — mapeamento de bases de código em grafos consultáveis ([ADR-006](adr/006-inspiracoes-graphify-obsidian.md), [ADR-014](adr/014-graphify-reimplementacao.md))
- [Obsidian](https://obsidian.md/) — vaults Markdown local-first com wikilinks e backlinks ([ADR-006](adr/006-inspiracoes-graphify-obsidian.md), [ADR-016](adr/016-vault-fase-a.md))
- [Elephant-Goldfish Model](https://github.com/google/elephant-goldfish-model) — revisão em contexto fresco, separação autor/revisor e detecção de drift ([ADR-007](adr/007-inspiracao-elephant-goldfish.md), [ADR-015](adr/015-egm-nativo.md))

## Licença

[Apache License 2.0](../../LICENSE) — Copyright 2026 Leonardo Moraes
