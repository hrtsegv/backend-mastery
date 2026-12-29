---
title: "Project: Hardening pass"
sidebar_label: "Project: Hardening pass"
description: "Your flag service, HTTP server and job queue get a threat model, identities, permissions, a safe way out, and an audit log. Then you change sides and attack them, with a list, and write down what worked before you repaired it."
---

# Project: Hardening pass

**Module:** 19 · Security · **Level:** 3 · **Builds on:** P2.1 (`flagsvc`), P1.2 (`httpserver`) and P2.7 (`jobqueue`), as far as you've built them · **Code:** in the projects themselves, plus one `SECURITY.md` for each

Like the [reliability pass](../17-reliability/13-project-reliability-pass.md), this project has no number, because it creates no new system. If you've built only one of the three, take that one, and do it completely.

## Why are we building this?

Your flag service decides whether a payment is checked, and everybody who reaches its port may switch that off. Your HTTP server has its own parser, and you've never asked what it makes of a message that Go's or nginx's parser would read differently. Your job queue carries out what's in a row, for whoever can write it.

These aren't mistakes. It wasn't their subject back then. Now you'll do what's done to every internal tool on the day on which somebody else is to use it.

**You'll play both sides.** First you write down what you expect, then you attack, and only then you repair. At least one attack has to succeed that you'd considered impossible. If none does, you've been too kind to yourself.

## What concepts does it teach?

- **Thinking in ways** instead of lists: who reaches what, and which control takes a step away
- **Identity and permission as two things**, with two tests
- **Parsers under attack**, your own and in a pair with others
- **Proof instead of assertion:** each control has a test that fails without it
- **Traces for the bad day**, tried out with a real question

## What are we deliberately NOT implementing?

- **No login for people.** Take tokens that a small tool issues, or an existing login service in a container. You've seen in [Chapter 3](./03-oauth.md) how many places there are to make a mistake.
- **No own cryptography.** Everything comes from the [short list](./07-cryptography.md#the-short-list).
- **No mesh and no policy engine.** Three services don't need them. In `SECURITY.md`, write at which size you'd change your mind.
- **No scanner as a replacement for thinking.** `govulncheck` and `gosec` run in CI, but they aren't the result.

## What assumptions are we making?

- You attack **only your own programs, on your own computer**. No tool from this project is pointed at anything else.
- The network between the services belongs to somebody else. That's the point of view, even if everything runs on `localhost`.
- The database and the operating system are trusted. Write down who, in reality, could reach them.

## What would break at larger scale?

- **Your list of permissions is a file.** With 200 services and five teams, it becomes a system with owners, reviews and a history.
- **Your CA is a folder.** In reality, it's a part of production with its own on-call ([Chapter 4](./04-service-identity.md#how-short-should-they-live)).
- **You know the code.** A stranger finds other things. Give your service to somebody for an evening, and don't say what you've secured.

## How could we evolve it?

- The gateway in [Module 22](../22-advanced-projects/07-project-api-gateway.md) puts most of this in front of many services. The requirements that you write in milestone 7 are its beginning, and a [case study in Module 20](../20-system-design/21-api-gateway.md) turns them into a design.
- The attacks become a fixed part of CI. Then a control can't disappear by accident.

---

## Specification

### 1. The threat model

One page for each project, in the [form from Chapter 1](./01-threat-models.md#written-down-in-a-page): what's worth protecting, at least three starts (one of them on the *inside*), the cheapest way for each, what you do, what you accept, with a date.

### 2. The controls

| Project | Must hold afterwards |
|---|---|
| **P2.1** `flagsvc` | mTLS, or tokens with an audience. Reading and writing are different rights, *per flag*. Certificates are renewed without a restart. Every change is in an audit log |
| **P1.2** `httpserver` | Refuses every message whose length is ambiguous. Limits for the header, the body, the number of headers, the time. Never answers a request twice |
| **P2.7** `jobqueue` | A job contains on whose behalf it runs, and that's checked when it's *carried out*. The webhook handler only reaches public addresses. Incoming signed messages work once |

You choose the rest from your threat model. **Each control needs a sentence: from whom does it take which step?**

### 3. The attacks

Write them as tests that run against the *unchanged* project first. For each, note your prediction beforehand.

| No. | Attack | Against |
|---:|---|---|
| 1 | A valid identity of the *wrong* service | P2.1, P2.7 |
| 2 | A certificate that has expired, on a connection that's still open | P2.1 |
| 3 | A token made for another service, or by the test system | P2.1 |
| 4 | Every recorded request as another customer, and with one number swapped | P2.1, P2.7 |
| 5 | The eight messages from [Chapter 10](./10-two-parsers.md#http-where-does-a-request-end), and eight of your own, with nginx or Go's proxy in front | P1.2 |
| 6 | 10,000 headers; one byte per second; a body that never ends | P1.2 |
| 7 | The 15 addresses from [Chapter 9](./09-ssrf.md#15-addresses-7-defenses), with a DNS server of your own that changes its answer | P2.7 |
| 8 | A signed message: repeated, moved, late, with a different ID | P2.7 |
| 9 | A job written directly into the table, for another customer | P2.7 |
| 10 | A key change under load | all |
| 11 | Your own | the one that worries you most |

### 4. The question on the bad day

Let somebody else (or a script with a random number) act as a thief for ten minutes: with a stolen but valid identity, in the middle of ordinary load. Afterwards, answer *only from the logs*: since when, which identity, what was read, what was changed, what was refused? Compare with the truth.

### Guarantees

| Guarantee | Verified by |
|---|---|
| Each control works | a test that's red if the control is switched off |
| No request without an identity gets anywhere | a test goes through *all* routes, also future ones |
| Every difference between your parser and the one in front ends in a 400 | attack 5, plus an hour of fuzzing, with Go's parser as the comparison |
| Nothing secret is in logs, errors or metrics | secrets with a mark (`SECRET-7f3a`), and a search in all outputs after the test run |
| A key change costs no request | attack 10: 0 errors in 100,000 |
| The log answers the five questions | section 4: no thing overlooked, none invented |

## Design

### The order

The threat model comes first, and the attacks come *before* the repairs. This feels slow. But a repair without a red test beforehand is an assumption.

### Where does the permission check go?

It has three candidates: a wrapper around the router, the handler, the data layer. Decide for each project, and write down which of the [twelve forgotten checks](./05-authorization.md#twelve-forgotten-checks) your place *doesn't* prevent.

### The report

`SECURITY.md` begins with this table. It's meant for a person who wants to use your service and doesn't trust you:

```markdown
# <Project>: what is it protected against?

| Who | Wants | Way | Before | Now | Test |
|---|---|---|---|---|---|

## What we accept, and why
## How to report a hole
```

## Build guide

### Milestone 1: three pages

The threat models. Show one to somebody who doesn't know the project, and ask for a way that's missing. Add it.

### Milestone 2: attack

Attacks 1 to 9, against the unchanged projects. Write predictions in the table first. Don't repair anything yet, even if it itches.

### Milestone 3: who are you, and may you?

Identity and permission for P2.1 and P2.7. A small tool as the CA with lifetimes of an hour. Then renew *during* the load.

> **Hint:** the health check of your orchestrator has no certificate. Decide deliberately what it may see.

### Milestone 4: the parser

P1.2 against Go's parser as the comparison: generate messages, give them to both, and compare the number of requests and their bodies. Every difference is a find. Decide for each: does yours refuse it, or is yours right?

### Milestone 5: the way out, and the way in

The client for foreign addresses, and the signed messages, with a table of IDs in the same transaction as the effect.

### Milestone 6: the thief

Section 4. If a question can't be answered, repair the log, and repeat it with a new random number.

### Milestone 7: requirements for a gateway

Write one page: which of these controls would you like to have *in front of* all services, and which can never be there because they need the object? You'll need this page in [Module 22](../22-advanced-projects/07-project-api-gateway.md#milestone-0-paper).

## Testing

- All attacks run in CI, against the repaired version. They stay forever.
- **The counter-test:** a switch (only in tests!) turns off one control at a time. The attacks that belong to it have to turn red. If none does, you have a control without a test, or without a use.
- The projects' old tests stay green. If one of them needed an exception, then write down why.

## Measurement

| Project | Attack | Predicted | Before | After | Which control |
|---|---|---|---|---|---|
| | | | | | |

And what it costs, measured with the load from the [performance pass](../16-performance/12-project-performance-pass.md): requests per second and p99, before and after. Name the machine and the toolchain. If a control costs more than 10%, find out which part of it does.

## Definition of done

- [ ] A threat model of one page for each project, with accepted risks, names and dates
- [ ] All attacks written as tests, with a prediction *before* the first run
- [ ] At least one attack succeeded that you'd considered impossible, and it's described
- [ ] Every control has a test that's red without it
- [ ] Your parser and a second one agree on every message, or yours refuses it
- [ ] A key change under load with 0 errors
- [ ] The thief was reconstructed from the logs, without mistakes
- [ ] `SECURITY.md` for each project, understandable for somebody who doesn't know you
- [ ] One page of requirements for a gateway

## Reflection

1. Which attack succeeded although you were sure? What did you assume there without noticing it?
2. Which control turned out to be theater, once you had to name the person that it stops?
3. What did security cost: in speed, in lines, in convenience? Which of the three would annoy a user first?
4. Somebody gives you a similar service of theirs, for one hour. What do you look at first now?

## Further reading

- [OWASP Web Security Testing Guide](https://owasp.org/www-project-web-security-testing-guide/) (type: guide). A collection of attacks, if you run out of ideas.
- [Go Security Best Practices](https://go.dev/doc/security/best-practices) (type: documentation). Half a page: scanner, fuzzing, race detector, updates.
