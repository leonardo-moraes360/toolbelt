🇺🇸 English | [🇧🇷 Português](docs/pt-BR/SECURITY.md)

# Security Policy

## Supported versions

| Version | Supported |
| ------- | --------- |
| 1.1.x | Yes |
| < 1.1 | No |

Security fixes ship on the latest minor release of the `1.x` line and are not backported to older minors. Release candidates (`-rc.N`) are not supported. See [docs/release.md](docs/release.md) to verify release signatures, checksums, SBOMs, and SLSA provenance.

## Reporting a vulnerability

Report security vulnerabilities through **GitHub Private Vulnerability Reporting**:

1. Open the repository **Security** tab.
2. Select **Report a vulnerability**.
3. Describe the issue and submit the private report.

**Do not open public issues for security vulnerabilities.**

### What to include

- Clear description of the vulnerability and the affected component
- Steps to reproduce or a minimal proof of concept
- Expected impact
- Affected version (`tb version`)
- Suggested mitigation, if you have one

### Target response times

| Step | Target |
|------|--------|
| Receipt acknowledgment | 48 hours |
| Initial triage | 7 days |
| Fix for critical vulnerabilities | 14 days |
| Fix for medium or low vulnerabilities | 30 days |

These are targets, not guarantees. Complex issues may take longer, and we will keep you updated as we work through them.

## Scope

### In scope

`tb` is designed as a 100% local, fail-closed verification and isolation tool. Vulnerabilities in any of the following boundaries are in scope:

- **Sandbox escape:** breaking out of Linux Landlock filesystem confinement or the seccomp network filter used by the local embedding child (`tb __graph-embed`), or triggering a silent unsandboxed fallback ([ADR-004](docs/adr/004-sandbox-isolamento.md), [ADR-018](docs/adr/018-cgo-componentes-nativos.md); bubblewrap is not implemented)
- **Verification and guardrail bypass:** evading anti-cheat checks, base-ref config anchoring (`.toolbelt/config.yaml`, `guard.yaml`, `thresholds.yaml`), or capability limits
- **Privilege escalation:** an agent gaining permissions outside its assigned role or bus identity
- **Secret and data leaks:** exposing secrets in logs, prompts, PR summaries, vault refs, or vector indexes
- **Command injection and path traversal:** executing unauthorized commands or escaping repository/worktree paths via symlinks or crafted inputs
- **Native shim memory safety:** memory corruption or crashes in the vendored `llama.cpp` embedding bridge (`internal/embed/native`)
- **Audit and receipt tampering:** corrupting audit logs, merge receipts, or EGM CI receipts
- **Benchmark manipulation:** falsifying benchmark outcomes or bypassing anti-cheat fixtures
- **Denial of Service:** inputs that crash or hang `tb` or `tb mcp`

### Out of scope

- Vulnerabilities in third-party dependencies (report them to the upstream maintainers first; we still appreciate a note if `tb` is directly affected)
- Misconfigured user environments or explicit `--allow-unsandboxed` runs
- Attacks requiring physical access to the host machine
- Social engineering
- General bugs with no security impact (open a regular GitHub issue instead)

## Disclosure process

1. We receive your report through GitHub Private Vulnerability Reporting.
2. We acknowledge receipt within 48 hours.
3. We reproduce the issue and assess its impact.
4. We prepare and test a fix on a private branch.
5. We coordinate the disclosure timeline with you.
6. We ship the patched release.
7. We publish a GitHub Security Advisory.

## Credits and safe harbor

Researchers who report valid vulnerabilities are credited in the security advisory unless they ask to remain anonymous.

When you report in good faith and follow this policy, we will not take legal action against your research, will work with you to understand and resolve the issue, and will keep you informed through disclosure.

## Contact

For general questions about this policy (not vulnerability reports), open a public issue in this repository.
