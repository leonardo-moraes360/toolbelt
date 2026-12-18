[🇺🇸 English](../../SECURITY.md) | 🇧🇷 Português

# Política de Segurança

## Versões suportadas

| Versão | Suportada |
| ------ | --------- |
| 1.1.x | Sim |
| < 1.1 | Não |

Correções de segurança saem na última versão minor da linha `1.x` e não são portadas para minors anteriores. Release candidates (`-rc.N`) não têm suporte. Consulte [docs/pt-BR/release.md](release.md) para verificar assinaturas, checksums, SBOMs e proveniência SLSA de um release.

## Como reportar uma vulnerabilidade

Reporte vulnerabilidades de segurança pelo **GitHub Private Vulnerability Reporting**:

1. Abra a aba **Security** do repositório.
2. Clique em **Report a vulnerability**.
3. Descreva o problema e envie o relatório privado.

**Não abra issues públicas para vulnerabilidades de segurança.**

### O que incluir

- Descrição clara da vulnerabilidade e do componente afetado
- Passos para reproduzir ou uma prova de conceito mínima
- Impacto esperado
- Versão afetada (`tb version`)
- Sugestão de mitigação, se tiver

### Metas de resposta

| Etapa | Meta |
|-------|------|
| Confirmação de recebimento | 48 horas |
| Triagem inicial | 7 dias |
| Correção para vulnerabilidades críticas | 14 dias |
| Correção para vulnerabilidades médias ou baixas | 30 dias |

Esses prazos são metas, não garantias. Problemas complexos podem levar mais tempo, e manteremos você atualizado durante o processo.

## Escopo

### Em escopo

O `tb` foi projetado como uma ferramenta 100% local e fail-closed de verificação e isolamento. Vulnerabilidades em qualquer uma das fronteiras abaixo entram no escopo:

- **Escape de sandbox:** sair do isolamento de filesystem via Landlock no Linux ou do filtro seccomp de rede usado pelo processo filho de embeddings (`tb __graph-embed`), ou acionar um fallback silencioso sem sandbox ([ADR-004](adr/004-sandbox-isolamento.md), [ADR-018](adr/018-cgo-componentes-nativos.md); bubblewrap não está implementado)
- **Bypass de verificação e guardrails:** contornar checagens anti-trapaça, a ancoragem de configuração na referência base (`.toolbelt/config.yaml`, `guard.yaml`, `thresholds.yaml`) ou limites de capacidade
- **Escalação de privilégios:** agente obter permissões além do seu papel ou identidade no barramento
- **Vazamento de segredos e dados:** expor segredos em logs, prompts, resumos de PR, referências do vault ou índices vetoriais
- **Injeção de comandos e travessia de caminhos:** executar comandos não autorizados ou escapar do repositório/worktree via symlinks ou entradas manipuladas
- **Segurança de memória no shim nativo:** corrupção de memória ou falhas na ponte `llama.cpp` vendorizada (`internal/embed/native`)
- **Adulteração de auditoria e recibos:** corromper logs de auditoria, recibos de merge ou recibos de CI do EGM
- **Manipulação de benchmarks:** falsificar resultados de benchmark ou contornar fixtures anti-trapaça
- **Negação de serviço (DoS):** entradas que derrubem ou travem `tb` ou `tb mcp`

### Fora de escopo

- Vulnerabilidades em dependências de terceiros (reporte primeiro aos mantenedores originais; ainda assim agradecemos o aviso se o `tb` for diretamente afetado)
- Ambientes mal configurados pelo usuário ou execuções explícitas com `--allow-unsandboxed`
- Ataques que exijam acesso físico à máquina
- Engenharia social
- Bugs comuns sem impacto de segurança (abra uma issue pública normalmente)

## Processo de divulgação

1. Recebemos o relatório pelo GitHub Private Vulnerability Reporting.
2. Confirmamos o recebimento em até 48 horas.
3. Reproduzimos o problema e avaliamos o impacto.
4. Desenvolvemos e testamos a correção em uma branch privada.
5. Coordenamos o cronograma de divulgação com quem reportou.
6. Publicamos o release corrigido.
7. Publicamos um GitHub Security Advisory.

## Créditos e safe harbor

Pesquisadores que reportarem vulnerabilidades válidas recebem crédito no advisory de segurança, a menos que prefiram permanecer anônimos.

Quando você reporta de boa fé seguindo esta política, não tomamos medidas legais contra sua pesquisa, trabalhamos com você para entender e corrigir o problema e mantemos você informado até a divulgação.

## Contato

Para dúvidas gerais sobre esta política (nunca para reportar vulnerabilidades), abra uma issue pública no repositório.
