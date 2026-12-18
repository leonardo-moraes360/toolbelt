[🇺🇸 English](../studio.md) | 🇧🇷 Português

# Toolbelt Studio (`tb-studio`)

O **Toolbelt Studio** é o workbench visual companheiro da Camada 2 do `toolbelt` (definido na [ADR-021](adr/021-product-builder-layer.md) e em [docs/pt-BR/specs/product-builder.md](specs/product-builder.md)).

Ele roda como um **binário companheiro separado** (`cmd/tb-studio`) que embute o app web estático (`studio/`) e interage com o núcleo `tb` (Camada 1) exclusivamente via `tb ... --json` e leituras/escritas atômicas em `.toolbelt/vault/` e `rd.md`. O binário `tb` continua 100% local e sem abrir portas de rede.

## Executando o Toolbelt Studio

```bash
make build
./bin/tb-studio --dir .
```

Flags úteis:

- `--dir <caminho>` — raiz do repositório a inspecionar (padrão `.`).
- `--addr <host:porta>` — endereço loopback de escuta (padrão `127.0.0.1:0`; endereços não-loopback são recusados fail-closed).
- `--tb <caminho>` — caminho para o binário `tb` da Camada 1 (padrão `tb`).
- `--no-open` — imprime a URL autenticada em loopback sem abrir o navegador automaticamente.

## Segurança e Fronteira de Confiança

- **Somente loopback:** faz bind estritamente em `127.0.0.1` ou `[::1]` e recusa endereços curinga ou de LAN (`0.0.0.0`, IPs externos).
- **Autenticação por sessão:** gera um nonce bootstrap de uso único de 256 bits (`crypto/rand`) trocado uma vez em `/` por um cookie de sessão `HttpOnly; SameSite=Strict` distinto (com suporte ao header `X-Studio-Token` na API).
- **Anti-DNS-rebinding e CSRF:** valida `Host` e `Origin` contra a porta loopback exata e envia headers estritos de CSP, `X-Frame-Options: DENY` e `Referrer-Policy: no-referrer`.
- **Redação de segredos:** toda saída stdout/stderr do `tb` passa por `internal/secrets.Redact` antes de chegar ao navegador ou ao log de auditoria de comandos.
- **Zero duplicação do núcleo:** todas as checagens de verificação, guard, drift, merge, invariantes e grafo sob demanda executam via `tb --json`.

## Cinco Telas do MVP

1. **Product Pipeline Board:** ciclo de produto Dual-Track em 7 etapas (**Track 1 · Discovery, Framing & Go/No-Go, Backlog/PRD** antes da **Track 2 · Build, QA & Segurança, Rollout, Aprendizado Pós-Deploy**) com 5 colunas centradas em produto apoiadas em `.toolbelt/vault/`, `docs/specs/`, `tb board list --json` e `tb workspace list --json`.
2. **Visual Diff Gallery:** comparação *Side-by-Side*, *Split Slider* e *Overlay* entre screenshots baseline e atuais mais auditoria WCAG 2.2 via `tb verify run --ruler visual --json`.
3. **Readiness Traffic Light (`tb stack`):** banner de veredito, grade de 8 gates de verificação, auditoria de ancoragem em `base_ref` e cópia em um clique do checklist Markdown de PR.
4. **Agents & Merge Control:** telemetria read-only de `tb bus tree`, `tb router status` e `tb watchdog alerts`, junto a um Merge Gate com confirmação humana (`tb merge --dry-run` + confirmação explícita para `tb merge` atômico).
5. **Vault & Invariants Workspace:** leitor/editor em 3 painéis compatível com Obsidian para `.toolbelt/vault/` e `rd.md` (com `[[wikilinks]]` clicáveis, backlinks e escrita atômica), invariantes fail-closed (`tb mem`) e consulta sob demanda de símbolos (`TB_GRAPH=on tb graph explain`).

Os temas **Dark** e **Light** com contraste WCAG AA verificado vêm integrados usando a paleta Synthwave/Obsidian do Toolbelt ([identidade-visual.md](identidade-visual.md)).
