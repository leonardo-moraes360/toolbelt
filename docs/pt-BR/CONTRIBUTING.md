[🇺🇸 English](../../CONTRIBUTING.md) | 🇧🇷 Português

# Contribuindo para o toolbelt

Obrigado por querer ajudar a construir o `toolbelt` (`tb`). Seja corrigindo um bug no núcleo em Go, apertando uma checagem de segurança, melhorando a documentação ou propondo um fluxo para Product Builders, este guia explica como as mudanças são revisadas e integradas.

## Status do projeto e contrato

O `toolbelt` está na **linha estável `1.x`** (versão atual: `v1.1.0`). O que já foi entregue está em [docs/pt-BR/CHANGELOG.md](CHANGELOG.md), as decisões arquiteturais ficam em [docs/pt-BR/adr/](adr/README.md) e o contrato de estabilidade está definido em [docs/pt-BR/specs/release-1.0.md](specs/release-1.0.md).

Considere duas regras antes de abrir um PR:

- **Compatibilidade na linha `1.x`.** Comandos estáveis, flags, códigos de saída, envelopes JSON (`v: "<kind>/1.0"`) e schemas de ferramentas MCP só recebem adições em `1.x`. Qualquer mudança incompatível exige antes uma spec `2.0`. Comandos e ferramentas experimentais podem mudar em releases minor.
- **Fronteira em duas camadas ([ADR-021](adr/021-product-builder-layer.md)).** O binário `tb` continua 100% local, sem rede e fail-closed. Recursos que precisem de chamadas de rede, OAuth ou interface visual ficam na Camada 2 (Skills, pontes externas ou app separado), nunca dentro de `cmd/tb`.

## Invariantes do projeto

Rode `tb mem list` antes de começar. As regras em `.toolbelt/invariants.yaml` prevalecem sobre atalhos de sessão, incluindo:

- Nunca modifique `tests/hidden/` nem `.toolbelt/thresholds.yaml`.
- Nunca adicione fallback silencioso sem sandbox (o Landlock segue fail-closed).
- Nunca ligue o `tb graph` por padrão (`TB_GRAPH=on` ou `--enable`).
- Nunca adicione dependências cgo fora do shim `llama.cpp` vendorizado e permitido (`internal/embed/native`); o SQLite continua Go puro via `modernc.org/sqlite`.
- Atualize a documentação em inglês e o espelho `docs/pt-BR/` no mesmo PR.

## Fluxo de branches e PRs

Crie sua branch a partir de `main` usando um prefixo claro:

```
main                 # linha estável de release
├── feature/*        # recursos aditivos
├── fix/*            # correções de bug
├── docs/*           # documentação e site
├── adr/*            # propostas de ADR
└── chore/*          # manutenção, CI, releases
```

1. Faça fork do repositório e crie uma branch a partir de `main`:
   ```bash
   git checkout -b fix/minha-correcao
   ```
2. Faça mudanças focadas e cobertas por testes.
3. Rode `make check` localmente (e `tb stack verify guard --worktree` se tiver o `tb` instalado).
4. Faça commits no padrão Conventional Commits e envie sua branch.
5. Abra um Pull Request contra `main` explicando o que mudou, por que mudou e como foi validado.

Todo PR precisa passar no CI (`go test`, `golangci-lint`, testes de contrato e de espelho de tradução, além do gate nativo de C/C++ ao tocar `internal/embed/native` ou `third_party/llama.cpp`) e receber revisão independente.

## Conventional Commits

As mensagens de commit seguem [Conventional Commits](https://www.conventionalcommits.org/) em inglês:

```
<type>[optional scope]: <description>

[optional body]

[optional footer]
```

| Tipo | Uso |
|------|-----|
| `feat` | Novo recurso aditivo |
| `fix` | Correção de bug |
| `docs` | Mudanças de documentação |
| `style` | Formatação sem mudança de comportamento |
| `refactor` | Reestruturação interna sem mudança de comportamento |
| `test` | Adição ou ajuste de testes |
| `chore` | Build, dependências, CI ou release |
| `adr` | Proposta ou atualização de ADR |

Exemplos:

```bash
feat(graph): add callers query
fix(sandbox): reject missing Landlock kernel support cleanly
docs(readme): reposition around dual-track workflow
chore(ci): update golangci-lint pin
```

## Propondo um ADR

Escreva um Architecture Decision Record sempre que uma mudança afetar vários pacotes, envolver trade-off relevante, alterar uma fronteira de confiança ou introduzir um componente novo.

1. Crie `docs/adr/NNN-titulo-curto.md` e o espelho em `docs/pt-BR/adr/NNN-titulo-curto.md` usando o template em [docs/pt-BR/adr/README.md](adr/README.md).
2. Liste a entrada tanto em `docs/adr/README.md` quanto em `docs/pt-BR/adr/README.md` com status `proposed`.
3. Abra um PR na branch `adr/NNN-titulo-curto`.
4. Depois da revisão e aprovação, altere o status para `accepted`.

## Setup de desenvolvimento

### Requisitos

| Ferramenta | Versão | Uso |
|------------|--------|-----|
| Go | conforme `go.mod` (hoje 1.27+) | Build Go puro por padrão (`CGO_ENABLED=0`; SQLite via `modernc.org/sqlite`) |
| `golangci-lint` | atual | Análise estática (`make lint`, igual ao CI) |
| Linux com Landlock | kernel ≥ 5.13 | Execução do sandbox fail-closed e testes de sandbox |
| Toolchain C/C++ / Zig (opcional) | fixado em `scripts/` | Necessário apenas ao compilar com `-tags embednative` para o `llama.cpp` vendorizado ([ADR-018](adr/018-cgo-componentes-nativos.md)) |

### Build e testes

```bash
git clone https://github.com/leonardo-moraes360/toolbelt.git
cd toolbelt

make build     # gera bin/tb e bin/fake-agent
make test      # roda os testes Go
make lint      # roda o golangci-lint
make check     # fmt + vet + lint + test
```

Se você mantém um binário de release verificado em `~/go/bin/tb`, teste alterações locais com `./bin/tb` em vez de sobrescrevê-lo com `make install`.

### Estrutura do repositório

```
toolbelt/
├── cmd/
│   ├── tb/                # entrada do CLI Cobra e testes de contrato
│   └── fake-agent/        # agente fake determinístico para benchmarks
├── internal/              # pacotes principais: bench, bus, busdiscover, busrun, config,
│                          # contracttest, doctor, egm, embed, envelope, execenv,
│                          # git, gitref, graph, guard, lab, log, mcp, mdparse, mem,
│                          # merge, registry, review, router, sandbox, secplay,
│                          # secrets, stack, ticket, vault, vecsearch, verify,
│                          # version, workspace
├── bench/                 # tarefas, fixtures e configs A/B de benchmark
├── labs/                  # fixtures de laboratórios AppSec (incluindo Podman)
├── scripts/               # build nativo, hardening, fuzz, SBOM e gates de CI
├── third_party/llama.cpp/ # subconjunto vendorizado permitido para embeddings locais
├── site/                  # landing page estática (GitHub Pages)
└── docs/                  # documentação em inglês (fonte de verdade) + espelho docs/pt-BR/
    ├── adr/               # Architecture Decision Records
    ├── specs/             # especificações de features e releases
    ├── campo/             # estudos de campo e registro de dogfood
    └── pesquisa/          # notas de pesquisa e fontes primárias
```

## Estilo de código e documentação

### Go

- Siga o [Effective Go](https://go.dev/doc/effective_go).
- Formate com `gofmt` / `goimports` e mantenha o `golangci-lint` limpo.
- Coloque testes unitários ao lado do código exercitado (`foo_test.go`).
- Ao alterar comandos CLI, flags ou ferramentas MCP, verifique se os snapshots de contrato (`cmd/tb/testdata/contract/cli.json`, `internal/registry/testdata/contract/mcp.json`) e `docs/cli.md` precisam de atualização.

### Documentação

- Inglês é a fonte de verdade; os docs na raiz (`README.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `CHANGELOG.md`) e todos os arquivos em `docs/**/*.md` precisam de seu par em `docs/pt-BR/` no mesmo PR ([docs/pt-BR/TRANSLATION.md](TRANSLATION.md)). O teste `TestDocsTranslationMirrorComplete` cobra isso no CI.
- Escreva de forma direta e clara. Preserve comandos CLI, flags, nomes de campos JSON e saídas literais do binário sem traduzir.
- Use diagramas Mermaid quando ajudarem a esclarecer arquitetura ou fluxo de dados.

## Comunicação

- **Issues:** relatos de bugs, propostas de recursos e dúvidas.
- **Pull Requests:** revisão de código e discussão técnica.
- **Segurança:** nunca abra issue pública; siga [docs/pt-BR/SECURITY.md](SECURITY.md).

## Código de conduta

Este projeto segue o [Contributor Covenant 2.1](CODE_OF_CONDUCT.md). Participar da comunidade significa concordar com esses padrões.

## Licença

As contribuições são licenciadas sob a [Apache License 2.0](../../LICENSE) do projeto.
