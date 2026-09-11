---
title: "19 · Security"
description: Backend security as engineering reasoning — threat modeling, authentication and authorization, transport security and service identity, secrets, cryptography for engineers, input attacks, replay and abuse, supply chain, security operations.
---

# 19 · Security

<span class="status status--planned">planned</span> · Stage 6 · Size M · Prerequisites: [03](../03-networking/index.md), [06](../06-go-production/index.md)

## Why this module exists

A service fetches a URL supplied by a user and returns the cloud metadata endpoint's credentials. A JWT signed with `alg: none` is accepted. An internal service trusts any caller on the network because "it's behind the firewall". A proxy and a backend disagree about where a request ends and an attacker's request begins. An idempotency key is replayed to re-execute an operation. A dependency three levels deep exfiltrates environment variables in CI.

Security is not a checklist of vulnerabilities; it is reasoning about who can do what, from where, and what it would cost them. This module teaches threat modeling as the core skill, then the mechanisms (authn, authz, transport security, secrets, crypto) and the attack classes that matter for backend services — each with the engineering reasoning behind the defense.

## You should be able to

- Threat-model a service: assets, trust boundaries, entry points, attacker capabilities and motivation, and the controls that actually change the attacker's options; write it down in a page.
- Explain sessions vs. tokens, JWT structure and its footguns (algorithm confusion, no expiry, key management, revocation), OAuth2 flows and OIDC, PKCE, token lifetimes and rotation; choose the right flow for a given client.
- Design service-to-service authentication and identity (mTLS, SPIFFE/SPIRE, workload identity, signed tokens) and explain the trade-offs of a service mesh.
- Design authorization: RBAC, ABAC, ReBAC (Zanzibar model), policy engines (OPA), authz in a multi-service system, and the confused-deputy problem.
- Configure TLS correctly, manage certificates and rotation, and explain what a certificate proves and what it does not.
- Manage secrets: storage, injection, rotation, envelope encryption with a KMS, and what happens to secrets in process memory, logs, and crash dumps.
- Use cryptography correctly as an engineer: hashing vs. MAC vs. signature vs. encryption, AEAD, nonce misuse, randomness, password hashing (argon2id/bcrypt), and why you do not roll your own.
- Recognize and prevent input attacks: SQL injection, SSRF, path traversal, deserialization, request smuggling, header injection, XSS and CSRF conceptually; treat parsing as attack surface.
- Design against replay and abuse: nonces and timestamps, idempotency-key security, rate limiting as a control, bot and abuse patterns, DoS resilience.
- Secure the supply chain: dependency policy, `govulncheck`, SBOMs, reproducible builds, artifact signing, CI hardening.
- Run security operations: audit logging, logging without leaking, secure defaults in Go, security incident handling.

## Planned chapters

1. **Threat modeling** — assets, trust boundaries, attacker models, STRIDE as a prompt, controls vs. theater; a worked model of P2.1.
2. **Authentication** — sessions vs. tokens, JWT and its footguns, OAuth2/OIDC/PKCE, token lifecycle, service identity (mTLS, SPIFFE, workload identity).
3. **Authorization** — models, policy engines, Zanzibar, authz across services, confused deputy, testing authz.
4. **Transport security** — TLS configuration, certificates, rotation, mTLS at scale, service-mesh trade-offs.
5. **Secrets** — storage, injection, rotation, KMS and envelope encryption, secrets in memory and logs.
6. **Cryptography for engineers** — the primitives and their contracts, AEAD, nonces, randomness, password hashing, key management; the "do not" list with reasons.
7. **Input attacks** — injection, SSRF, path traversal, deserialization, smuggling, header injection, XSS/CSRF conceptually; parsing as attack surface; Go-specific pitfalls.
8. **Replay, abuse, and DoS** — replay attacks, idempotency-key security, nonces, rate limiting as a control, abuse prevention, DoS resilience.
9. **Supply chain** — dependency policy, `govulncheck`, SBOM, reproducible builds, signing, CI hardening.
10. **Security operations** — audit logs, logging without leaking, secure defaults, security incident response.
11. **Checkpoint.**

## Projects

**Hardening pass on P4.2 (API gateway):** authentication (OIDC for users, mTLS for services), authorization with a policy engine, distributed rate limiting as an abuse control, SSRF-safe outbound requests, request-smuggling-resistant parsing, secrets via envelope encryption, and a written threat model.

## Source expedition

`crypto/tls`'s handshake state machine at the level of what is verified when; a JWT library's algorithm handling. Question: "what does this code trust, and where did that trust come from?"

## Interview perspective

Security questions at backend interviews are usually design-embedded: "how do services authenticate to each other?", "how do you store secrets?", "what could an attacker do with this endpoint?". Strong answers reason from trust boundaries; weak answers list OWASP items.

## Checkpoint

Theme: threat-model a provided design and find the two serious flaws (an SSRF path and an authz gap); then review a service's code and find the vulnerabilities (a JWT mistake, a smuggling vector, a replayable operation).
