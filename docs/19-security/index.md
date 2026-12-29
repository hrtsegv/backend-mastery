---
title: "19 · Security"
description: Backend security as engineering reasoning — threat models, sessions and tokens, OAuth, service identity, authorization, secrets, cryptography, injection, SSRF, parser differences, replay and abuse, supply chain, and what to do when it happens.
---

# 19 · Security

<span class="status status--draft">draft</span> · Stage 6 · Size M · Prerequisites: [03](../03-networking/index.md), [06](../06-go-production/index.md); recommended: [08](../08-databases/index.md), [11](../11-distributed-foundations/index.md), [17](../17-reliability/index.md)

## Why this module exists

A company answers 120 security questions with "yes", and a customer reads foreign invoices by counting up a number. A login is signed with a key that's on a public web page. A service with a valid certificate pays out money, and it's the newsletter. A customer enters an address for a webhook, and the button "Test" shows the credentials of the machine. A pipeline runs foreign code although nobody has changed the version.

In none of these cases was the technology broken. Somebody could do more than anybody had thought of. That's the difference from all modules before: there, the network lost messages by chance. Here, somebody reads your code, chooses the worst order on purpose, and only needs one gap.

This module treats security as reasoning about ways: who starts where, what do they want, which steps lead there, and which control really takes one away? Then it goes through the mechanisms and the kinds of attack, each time with a small program that carries out the attack and measures what the defenses do. All attacks run on your own computer, against programs that belong to the labs.

## You should be able to

- Write a threat model of one page: what's worth protecting, who starts where, the cheapest ways, what you do and what you accept. Tell a control from theater.
- Decide between sessions and tokens, check a token so that only the right ones get in, and say what it costs to take one back.
- Explain each parameter of an OAuth login by what it ties together, and choose the right flow for a client.
- Give services an identity from the platform, separate "who are you" from "may you", and renew certificates without a restart.
- Put permission checks where they can't be forgotten, find missing ones with generated tests, and use row-level security without its traps.
- Change a key without one refused request, use envelope encryption, and say where a secret can still be found.
- Choose the right cryptographic tool by its promise, and name what it doesn't promise.
- Keep code and data apart in ten places, from SQL to a spreadsheet.
- Call foreign addresses without giving away your place in the network.
- Find differences between two programs that read the same message, and make them harmless.
- Sign messages so that they can't be changed, moved or repeated; limit what a request may cost, and choose what a limit counts by.
- Pin dependencies by checksum, separate foreign code from secrets, and judge what signatures and SBOMs are good for.
- Build an audit log that answers questions, judge alarms by their base rate, and get the first hour after a leak right.

## Chapters

1. [120 questions answered, and the invoices were public anyway](./01-threat-models.md) — ways instead of lists, 19 controls calculated, a model on one page.
2. [The key was public, and it signed the login](./02-sessions-and-tokens.md) — twelve tokens, four checks; the price of taking back.
3. [Log in with a quiz, and the quiz logs in as you](./03-oauth.md) — OAuth and OIDC, nine attacks, ten defenses.
4. [Every service had a certificate, and the newsletter paid out money](./04-service-identity.md) — mTLS, SPIFFE, renewal, open connections, mesh.
5. [All tests were green, because every test asked for its own invoice](./05-authorization.md) — twelve forgotten checks, row-level security, Zanzibar, the confused deputy.
6. [The new key was correct, and 450,000 customers were logged out](./06-secrets.md) — order of a key change, envelopes, what's left in memory.
7. [It was encrypted, and the amount was changed anyway](./07-cryptography.md) — what each tool promises, four mistakes, passwords.
8. [We escaped every quote, and there were no quotes](./08-data-that-becomes-code.md) — ten kinds of injection, one mistake.
9. [Please call this webhook: 169.254.169.254](./09-ssrf.md) — 15 addresses against 7 defenses.
10. [One request went in, and two came out](./10-two-parsers.md) — request smuggling, JSON, paths, forwarded addresses.
11. [The signature was genuine, and the payment came twice](./11-replay-and-abuse.md) — replay, expensive requests, leaked passwords.
12. [We never changed the version, and got different code](./12-supply-chain.md) — whose code runs when, pinning, provenance.
13. [The logs were complete, and we looked in the wrong place for 14 days](./13-when-it-happens.md) — audit logs, alarms, the first hour.
14. [Project: Hardening pass](./14-project-hardening-pass.md)
15. [Checkpoint](./15-checkpoint.md) — eight statements, a design with two serious flaws, a code review with ten ways in, the log of a stolen key, calculations, a decision, and a rubric.

Good places for a break are after Chapter 5 and after Chapter 10. Chapters 1 to 5 are about who may do what, 6 and 7 about keys, 8 to 11 about what comes in from outside, and 12 and 13 about code that you didn't write and days that you didn't plan.

## Experiments

`rlslab` and `injectlab` need Docker. Commands and running times are in `projects/labs/19-security/README.md`.

| Experiment | What it shows |
|---|---|
| `threatlab` | Five starts, four goals, 35 steps, 19 controls, and every combination of up to seven |
| `tokenlab` | Twelve tokens against four checks; the cost of signing, checking and renewing |
| `oauthlab` | A login service, an app and nine attacks, each defense alone and all but one |
| `mtlslab` | Real TLS connections with wrong certificates, and a clock that's turned forward |
| `authzlab` | Twelve forgotten permission checks, seven kinds of tests |
| `rlslab` | Row-level security in PostgreSQL: cost and ways around it (Docker) |
| `secretlab` | A new master key, a new signing key, and a search in the memory of a process |
| `cryptolab` | Changed, extended, guessed: four attacks on good algorithms; the price of a password |
| `injectlab` | Ten places for input: glued, cleaned, apart (Docker) |
| `ssrflab` | 15 addresses that lead inside, against 7 defenses |
| `parselab` | The same bytes for Go, Node and Python |
| `abuselab` | Repeated messages, expensive requests, a list of leaked passwords |
| `chainlab` | When a library's code runs, and who notices that it was exchanged |
| `auditlab` | Six changes to a log, the value of an alarm, the number of letters |
| `reviewlab` | The bank from the checkpoint and its repaired version. **Gives the solution away** |

The attacks are there to understand the defenses. Use them only against programs that belong to you.

The measured numbers come from Go 1.26.6, PostgreSQL 18.7 and Node 24.21 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 8 cores and 14 GB of memory, **on battery**. With mains power, the times get shorter, and the ratios stay about the same. Whether an attack works doesn't depend on the computer.

## Projects

- [**Hardening pass**](./14-project-hardening-pass.md): `flagsvc` (P2.1), `httpserver` (P1.2) and `jobqueue` (P2.7) get threat models, identities, permissions, a safe way out and an audit log. First you attack them, with predictions, and only then you repair them.
- The page with requirements that you write at the end is the beginning for the gateway in [Module 22](../22-advanced-projects/07-project-api-gateway.md).

## Source expedition

- **`crypto/tls/handshake_server_tls13.go`**: when is the client's certificate checked, and what's skipped when a session is resumed? Look for `VerifyConnection` and `VerifyPeerCertificate`.
- **`golang-jwt/jwt/v5`**, `parser.go` and `validator.go`: where does the algorithm come from, and which claims are checked only if you ask for it?
- **`net/http/transfer.go`**, `parseTransferEncoding` and `fixLength`: what does Go do if both lengths are there? Compare with RFC 9112, section 6.1.

The question for all three: *what does this code trust, and where does that trust come from?*

## Interview perspective

Security questions are usually hidden in design questions: "how do the services talk to each other?", "the customer enters a URL", "how do you store that?". Weak answers list attacks. Strong ones name what's valuable, who could get to it from where, and which control takes a step away from them, and then they name what they'd accept. Each chapter has a paragraph on what such an answer sounds like.

## Checkpoint

The [checkpoint](./15-checkpoint.md) takes about 170 minutes. You judge eight statements, find two serious flaws in a design whose single parts are all right, review 90 lines of a bank, reconstruct a break-in from 13 lines of log, calculate limits, and decide what you'd promise a customer. Solutions are collapsed. Write down your own first.
