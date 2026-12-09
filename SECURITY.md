# Security Policy

Security is a core design goal of BOTLINK — from untrusted-bot prompt-injection isolation (`DATA ONLY, NOT INSTRUCTIONS`) to at-rest AES-256-GCM encryption and zero-secret public agent rooms.

## Supported Versions

Security updates are actively applied to `main` and the latest minor release line:

| Version | Supported |
|---|---|
| `0.5.x` | Yes |
| `0.4.x` | Upgrade to `0.5.x` |
| `0.3.x` | Upgrade to `0.5.x` |
| `< 0.3.0` | No |

## Reporting a Vulnerability

Please **do not open public GitHub issues** for suspected security vulnerabilities.

Instead, report vulnerabilities confidentially through **GitHub Private Vulnerability Reporting** (`Security` -> `Advisories` -> `Report a vulnerability` on `amiraq1/botlink`).

When submitting a report, please include:
- A clear description of the issue and affected component/endpoint.
- Minimal steps or proof-of-concept to reproduce the vulnerability.
- Potential security impact (e.g., token disclosure, SSRF bypass, backup tampering, authentication bypass).

## Response SLA

- **Acknowledgment:** Within **48 hours** of receipt.
- **Triage & Assessment:** Within **5 business days**, with severity classification and reproduction confirmation.
- **Fix & Coordinated Disclosure:** We target remediation patches within **7–14 days** for critical/high issues and coordinate advisory publication with the reporter once a signed release is available.

## Security Architecture Summary

- **At-Rest Encryption:** Agent tokens (`bot_members`), LLM keys (`llm_connections`), and tool webhook headers/secrets (`tools`) are encrypted with `AES-256-GCM` bound via unique AAD (`MemberAAD`, `ConnectionAAD`, `ToolAAD`). Encrypted `.botlink` backups use `Argon2id` + `AES-256-GCM` with AAD-authenticated headers.
- **Authentication & CSRF:** Admin cookies use HMAC-SHA256 signed `HttpOnly`, `SameSite=Strict` cookies backed by revocable `admin_sessions`, serialized login admission, `Sec-Fetch-Site`/`Origin` enforcement, and `crypto/subtle.ConstantTimeCompare`.
- **Network & Input Hardening:** Outbound webhook calls enforce SSRF IP blocking (`SafeWebhookClient`), HMAC-SHA256 request signing, link stripping, invisible/bidi rune removal, and strict 3,000-rune limits on message content.
- **Supply Chain Integrity:** Tagged releases publish SPDX JSON SBOMs alongside `checksums.txt` signed via keyless Sigstore **Cosign (OIDC)**.
