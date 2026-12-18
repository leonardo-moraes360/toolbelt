[🇺🇸 English](../../adr/021-product-builder-layer.md) | 🇧🇷 Português

# ADR-021: Arquitetura em duas camadas para o caminho de Product Builder (preservando o kernel local-first 1.0)

## Status

proposed (2026-12-18). Iniciativa pós-1.0; não altera o freeze da `v1.0.0` ([release-1.0.md](../specs/release-1.0.md)). Plano completo em fases e requisitos: [`docs/pt-BR/specs/product-builder.md`](../specs/product-builder.md).

## Contexto

O fluxo de trabalho de **Product Builder** (conforme enquadrado em [productbuilder.net/pt](https://www.productbuilder.net/pt)) descreve pessoas que constroem produtos — fundadores, gerentes de produto, designers, especialistas de domínio e engenheiros full-stack — que decidem o que construir e entregam software funcionando por conta própria usando agentes de codificação de IA (Claude Code, Cursor, OpenAI Codex), Spec-Driven Development (SDD), skills portáteis `SKILL.md` e servidores MCP combináveis. O ciclo central comprime *"deveríamos resolver isto"* até *"aqui, experimente"* em horas em vez de sprints, atravessando cinco etapas:

1. **Descobrir e especificar** (enquadramento rápido do problema e Spec-Driven Development ao levar para produção).
2. **Prototipar e construir** (protótipos descartáveis para aprender rápido, além de PRs pequenos diretos e ferramentas internas).
3. **Verificar e revisar** (testes, checagens visuais, verificação de escopo e revisão independente antes do merge).
4. **Lançar (Ship)** (assets, SEO, performance, higiene de segurança, deploys de preview e checklists de lançamento).
5. **Aprender e reter contexto de produto** (notas, hipóteses e decisões ligadas ao código real).

### Encaixe atual e atritos no `toolbelt` (`v1.0.0-rc.8`)

O `toolbelt` (`tb`) já implementa as partes determinísticas mais difíceis de Spec-Driven Development e governança de agentes:

- Redação de specs sem viés e revisão com contexto limpo (`tb egm brainstorm`, `tb egm draft`, `tb egm review`).
- Verificação pré-PR direto no working tree (`tb stack verify guard review drift --worktree`).
- Regressão visual determinística e checagem de contraste WCAG 2.2 (`tb verify --ruler visual`).
- Vault Markdown compatível com Obsidian (`tb vault`) e invariantes fixados fora da compactação de contexto (`tb mem`).
- Onboarding de agentes e ergonomia enxuta de MCP (`tb init --register-mcp --claude-hook --write-agents`, `tb mcp --defer`, `response_format: concise` e indexação de `SKILL.md` no `tb graph`).

Contudo, levar o `toolbelt` por completo para o caminho de Product Builder envolve **atrito alto** em quatro dimensões:

1. **Descompasso de identidade e rigor:** o `tb` foi projetado como uma CLI de verificação adversarial, confiança zero e AppSec. Seu rigor (por exemplo, configs de `verify` ancorados no `base_ref` e gates de múltiplos rounds no EGM) protege repositórios de produção, mas freia prototipação descartável e iteração rápida de UI.
2. **Atrito de onboarding, plataforma e superfície:** a instalação hoje abre com `curl` + `cosign` + movimentação manual de binário; o isolamento com Landlock/seccomp é exclusivo de Linux enquanto a maioria dos Product Builders usa macOS ou Windows; a CLI expõe 26 comandos top-level e 52–58 tools MCP com jargão pesado de sistemas/AppSec (`epoch fencing`, `matched-rigor CMA`, `red`/`blue`/`lab`); e não há UI visual (`tb md` foi descartado no [ADR-016](016-vault-fase-a.md)).
3. **Invariante 100% local-first vs. fluxos SaaS conectados:** o `tb` intencionalmente não fala com GitHub nem com nenhuma API externa ([docs/pt-BR/cli.md](../cli.md)), exigindo criação manual de `rd.md`. Product Builders trabalham continuamente com Issues/PRs do GitHub, Figma, Linear/Notion e hosts de preview (Vercel, Netlify, Cloudflare).
4. **Freeze de contrato e invariantes do projeto:** `.toolbelt/invariants.yaml` e [release-1.0.md](../specs/release-1.0.md) congelam o contrato estável `1.0` de CLI/MCP e impõem invariantes rígidos:
   - o `tb` é 100% local e não abre rede; rede existe apenas em processos filhos ou programas externos configurados pelo humano ([ADR-013](013-barramento-multi-vendor.md), [ADR-020](020-agent-hierarchy-a2a.md));
   - o sandbox é fail-closed; nunca adicionar fallback silencioso sem sandbox ([ADR-004](004-sandbox-isolamento.md));
   - o grafo de código permanece sob demanda (`TB_GRAPH=on` / `--enable`) ([ADR-011](011-grafo-sob-demanda.md));
   - implementador e avaliador permanecem separados ([ADR-007](007-inspiracao-elephant-goldfish.md));
   - `cgo` permanece restrito ao componente nativo vendorizado na allowlist ([ADR-018](018-cgo-componentes-nativos.md));
   - documentação em inglês e `pt-BR` evoluem juntas ([docs/pt-BR/TRANSLATION.md](../TRANSLATION.md)).

Adicionar chamadas de rede, OAuth, servidor web ou relaxamento silencioso de sandbox diretamente no binário `tb` violaria essas invariantes e diluiria o contrato 1.0. Por outro lado, não fazer nada mantém o `toolbelt` inacessível para Product Builders.

## Decisão

Adotar uma **arquitetura em duas camadas** que assume o caminho completo de Product Builder (distribuição, sandbox multiplataforma, ciclo completo de 5 etapas, Skill Pack oficial, bridges externos e uma UI visual companheira) **sem modificar as invariantes da 1.0 nem quebrar o contrato do core `tb`**.

### 1. Camada 1 — Core Engine `tb` (preservado intacto)

- O `tb` permanece um **motor determinístico, 100% local, sem listener de rede e fail-closed** sob semver `1.x`.
- Todos os comandos estáveis de CLI, flags, códigos de saída, envelopes JSON (`v: "<kind>/1.0"`) e schemas MCP mantêm compatibilidade retroativa.
- Apenas capacidades estritamente aditivas da `1.x` entram no `tb`:
  - **Backends fail-closed de sandbox multiplataforma** (ADR dedicado posterior) para que usuários de macOS e Windows tenham isolamento real sem fallback silencioso.
  - **Preset de onboarding para builders** (`tb init --profile builder`) detectando stacks web modernas, registrando `.mcp.json` com `--defer` e instalando o Skill Pack oficial.
  - **Formatação de resumo legível para humanos** (ex.: saída em Markdown / checklist de PR no `tb stack`) ao lado dos envelopes JSON existentes.
  - **Modos explícitos de rigor** distinguindo prototipação exploratória rápida (modo *Prototype* em worktrees isolados) de promoção para produção (modo *Ship* ativando todos os gates `tb stack` / `rd.md` / `guard`).
  - **Checagens locais opt-in de prontidão de lançamento** (higiene determinística web/app complementando `tb verify --ruler visual`, `tb blue check` e varredura de segredos).

### 2. Camada 2 — Superfície Product Builder (componentes separados acima do `tb`)

Tudo o que exige GUI, rede de saída/OAuth, integrações hospedadas ou orquestração opinativa multi-ferramenta vive **fora** do binário core `tb` e interage com o `tb` exclusivamente pelos contratos estáveis (`tb ... --json`, `tb mcp --defer` e artefatos Markdown/YAML em `.toolbelt/`):

1. **Skill Pack oficial (`SKILL.md`):** skills portáteis (compatíveis com Claude Code, Cursor, OpenAI Codex e Antigravity) que escondem flags de CLI atrás de fluxos orientados à intenção (`/tb-idea-to-spec`, `/tb-prototype`, `/tb-promote-to-prod`, `/tb-check`, `/tb-visual-review`, `/tb-launch-checklist`, `/tb-pr-ready`).
2. **Bridges / Conectores externos:** programas independentes ou fluxos de composição de MCP seguindo exatamente a fronteira de confiança do [ADR-020](020-agent-hierarchy-a2a.md) — o bridge detém credenciais de rede e traduz Issues/PRs do GitHub, URLs de preview deploy (Vercel/Netlify/Cloudflare/GitHub Pages) e docs de produto/design (Figma/Linear/Notion) em `rd.md`, notas em `.toolbelt/vault/` ou mensagens do `tb bus`. O `tb` em si nunca abre conexões externas.
3. **Toolbelt Studio (UI companheira):** aplicação local/desktop separada (entrypoint companheiro separado ou repositório irmão, a decidir antes da Fase 3) que lê `.toolbelt/` e executa `tb ... --json`. Não reimplementa nenhuma lógica de negócio e expõe cinco visões voltadas a builders: pipeline de produto/specs, galeria de diff visual (`tb verify --ruler visual` + WCAG 2.2), painel de prontidão do `tb stack`, controle de worktrees/agentes/merge e workspace do vault Markdown/invariantes.
4. **Distribuição sem atrito:** tap/cask Homebrew e instaladores de 1 linha com verificação SHA-256 (Linux/macOS/Windows), preservando `cosign` + proveniência SLSA para CI e ambientes sensíveis a segurança.
5. **Posicionamento em duas trilhas:** landing page e README abrem com o caminho feliz de Product Builder (Ideia/Spec → Build paralelo → Verificação visual e de escopo → Ship), mantendo toda a pilha de engenharia, segurança, AppSec (`red`/`blue`/`lab`), barramento multi-vendor (`bus`) e benchmarks (`bench`) acessível em uma trilha explícita *"Por baixo do capô / Engenharia e Segurança"*.

### 3. Gate de sequenciamento

- **A Fase 0 é obrigatória:** a `v1.0.0` do `tb` precisa concluir o soak e ser publicada primeiro. Nenhum trabalho de Product Builder se mistura ao freeze ou aos critérios de release da `v1.0.0`.
- As fases seguintes (Fases 1–4, detalhadas em [`docs/pt-BR/specs/product-builder.md`](../specs/product-builder.md)) entregam valor incrementalmente: fundação de adoção (Fase 1) → ciclo completo na CLI e bridges (Fase 2) → UI Toolbelt Studio (Fase 3) → publicação no ecossistema (Fase 4).

## Consequências

### Positivas

- **Zero regressão nas garantias existentes:** cada invariante em `.toolbelt/invariants.yaml` continua verdadeira; o binário `tb` mantém sua árvore mínima de dependências Go, auditabilidade de supply chain e contrato semver 1.0.
- **Destrava o público Product Builder:** usuários de macOS/Windows, PMs, designers e fundadores ganham uma entrada de baixo atrito (instalação em 1 linha, Skills, feedback visual, fluxos de GitHub/preview) sustentada por verificação determinística real em vez de wrappers de prompt.
- **Diferenciação defensável:** enquanto agentes nativos (Claude Code, Cursor, Codex) adicionam worktrees e prompts próprios, o `toolbelt` se diferencia por independência de fornecedor, verificação adversarial anti-trapaça, réguas visuais/WCAG determinísticas e um vault Markdown local-first integrado ao grafo de código.
- **Separação limpa do raio de impacto:** frameworks de UI, tokens OAuth e instabilidade de APIs de terceiros ficam isolados na Camada 2 e não podem desestabilizar o motor de verificação do `tb`.

### Negativas

- **Superfície de manutenção 3×–5× maior:** sustentar sandboxes multiplataforma, Homebrew/instaladores, Skills, bridges externos e uma UI companheira (incluindo assinatura/notarização em macOS/Windows) adiciona esforço contínuo relevante.
- **Tensão de UX entre rigor e velocidade:** transições mal desenhadas entre os modos *Prototype* e *Ship* — ou erros fail-closed crípticos — podem frustrar builders não-infraestrutura.
- **Risco de dispersão de foco:** manter velocidade ativa de novas features em `red`/`blue`/`lab`, `bus` e `bench` ao mesmo tempo que a Camada 2 é irrealista para um único mantenedor; esses módulos experimentais podem precisar ficar em modo manutenção durante as Fases 1–3.
- **Alvo competitivo em movimento:** IDEs de agentes evoluem rápido, exigindo que a Camada 2 foque em orquestração neutra de fornecedor e verificação objetiva em vez de duplicar recursos de editor.

## Alternativas Consideradas

### Alternativa A: Pivô direto dentro do binário `tb` (adicionar UI HTTP, API do GitHub e sandbox relaxado direto no `tb`)

- **Descrição:** embutir servidor web, clientes GitHub/Vercel e fallback automático sem sandbox diretamente em `cmd/tb`.
- **Por que não foi escolhida:** viola invariantes centrais (`tb` não abre rede, sandbox fail-closed, dependências mínimas), quebra a fronteira de confiança dos ADR-004, ADR-013 e ADR-020 e ameaça o freeze do contrato `v1.0.0`.

### Alternativa B: Apenas fachada leve (Skill Pack + reescrita de docs, sem sandbox macOS, sem bridges e sem UI)

- **Descrição:** manter o `toolbelt` estritamente no terminal e publicar apenas 3–5 arquivos `SKILL.md` e um README atualizado.
- **Por que não foi escolhida:** tem baixo atrito e de fato forma o núcleo da Fase 1, mas sozinha não resolve o bloqueio do sandbox no macOS, o atrito manual de `rd.md`/PR, a lacuna de prontidão de lançamento nem a falta de feedback visual necessários para atender Product Builders de ponta a ponta.

### Alternativa C: Permanecer estritamente uma CLI de infraestrutura/AppSec para engenheiros seniores

- **Descrição:** manter o posicionamento atual e ignorar a persona de Product Builder.
- **Por que não foi escolhida:** perde o movimento mais amplo de Product Builders nativos de IA adotando Spec-Driven Development, onde as primitivas já construídas do `toolbelt` (verificação, régua visual, EGM e vault) já oferecem um encaixe técnico forte.

## Referências

- [Product Builder (pt)](https://www.productbuilder.net/pt) — definição do papel, guia de Spec-Driven Development, diretório de Skills e diretório de MCP Servers.
- [Spec: caminho de Product Builder (Fases 0–4)](../specs/product-builder.md)
- [Plano de prontidão 1.0.0](../specs/release-1.0.md)
- [ADR-004: Isolamento em sandbox](004-sandbox-isolamento.md)
- [ADR-007: Elephant-Goldfish Model](007-inspiracao-elephant-goldfish.md)
- [ADR-011: Grafo de código sob demanda](011-grafo-sob-demanda.md)
- [ADR-013: Barramento local multi-vendor](013-barramento-multi-vendor.md)
- [ADR-016: Vault Markdown, Fase A](016-vault-fase-a.md)
- [ADR-018: cgo para componentes nativos](018-cgo-componentes-nativos.md)
- [ADR-020: Hierarquia de agentes e A2A](020-agent-hierarchy-a2a.md)
