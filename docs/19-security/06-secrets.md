---
title: "The new key was correct, and 450,000 customers were logged out"
sidebar_label: Secrets
description: "Changing a key is a question of the right order: four plans on 40 instances, with 0 to 450,000 refused requests. Envelope encryption makes a new master key 200 times cheaper. And a look into a process that has forgotten a password: three copies are still there."
---

# The new key was correct, and 450,000 customers were logged out

*This story is constructed. The numbers are measured below.*

An engineer leaves the company. She knew the key that signs the login tokens, so it has to be changed. A colleague makes a new one, writes it into the configuration in place of the old one, and saves. The key is fine. The configuration is fine.

Within a minute, the login service signs with the new key and refuses everything that was signed with the old one: every token of every logged-in customer. In the next quarter of an hour, 450,000 requests are refused. Then somebody puts the old key back. It's still in use today.

**That's the real damage. Since that day, nobody wants to change a key.**

:::tip[Predict first]
(a) 40 instances look at the configuration once per minute, tokens live for 15 minutes, there are 1,000 requests per second. How many separate steps does a key change need so that not one request is refused? (b) A program reads a password from a JSON file, uses it once and forgets it. How many copies are in its memory after three garbage collections?
:::

## What's a secret, and what isn't?

A secret is something that gives a right to whoever knows it. Database passwords, API keys, private keys. The most important property of a secret isn't its length, but this: **you can never be sure who knows it.** So there are three good questions to ask about each, in this order:

1. **Do we need it at all?** The best secret is one that doesn't exist. If the platform can prove who's calling ([Chapter 4](./04-service-identity.md#whose-certificate-is-this-and-who-gave-it-to-them)), then no password is needed for the cloud, for CI, and often not for the database either.
2. **How long does it work?** A database password that's made for one instance, for one hour, is worth little to a thief. Vault and the cloud providers can do this.
3. **Can we change it on a Tuesday afternoon?** If not, you'll have to do it on a Saturday night.

[Module 6](../06-go-production/05-configuration-and-secrets.md) showed how a secret gets into a process, and by which outputs it leaves again: logs, errors, `%+v`. This chapter is about what happens before and afterwards.

## Changing a key is a question of order

Three things have to happen: everybody must *accept* the new key, somebody has to *sign* with it, and the old one has to go. `secretlab` simulates four plans. 40 instances see a change at different moments within a minute:

| Plan | Refused | For |
|---|---:|---:|
| Old out, new in, at once | 450,513 | 15.8 min |
| Accept both, and sign with the new one *at once* | 159 | 0.8 min |
| Accept both, **wait**, sign new, drop the old one | 392,468 | 14.8 min |
| Accept both, **wait**, sign new, **wait**, drop the old one | **0** | – |

The second plan is the nasty one. It looks right, and 159 of a million requests fail. The reason: an instance that has seen the change signs with the new key, and one that hasn't looked yet refuses it. Nobody will find this in the graphs, but there'll be three support tickets.

The complete order has two waits, and each has its reason:

1. **Everybody accepts old and new.** Then wait until *every instance* has seen it (here: a minute).
2. **Sign with the new one.** Then wait until the *last old token* has expired (here: a minute and 15 minutes).
3. **Drop the old one.**

It's the pattern *expand and contract* from [Module 8](../08-databases/13-operations.md), and it applies to every shared secret: webhooks, API keys of partners, database passwords (two users, alternating; [Module 21](../21-production-engineering/08-secrets-and-certificates.md) tries it under load), encryption keys.

If you build an API that gives out keys, **give every customer two slots**. Whoever has only one can't change it without an outage, and so won't.

### And if the key has been stolen?

Then the second wait is too long: the thief signs for as long as you accept the old key. Now you do want the 450,000 refused requests, because everyone has to log in again. **That's a decision between two kinds of damage**, and it should be written down before the night on which you need it.

Practice helps with both. If the key changes automatically every month, then the emergency is only a normal change with one of the waits left out.

## Envelopes

You encrypt customer data in the database, and the key is in a *key management service* (KMS). It never gives the key away. It only offers: encrypt this, decrypt that.

If you send every row through it, then you need it for every row. Instead, take two levels:

- A **data key** encrypts the rows, inside your program, at gigabytes per second.
- The **master key** in the KMS only encrypts the data keys. These are stored, encrypted ("wrapped"), next to the data.

```mermaid
flowchart LR
    K["KMS: master key<br/>(never leaves it)"] -->|unwraps| D["data key<br/>(in memory, for minutes)"]
    D -->|AES-GCM| R["rows of one customer"]
    W["wrapped data key<br/>(in the database)"] --> K
```

What does a new master key cost, for 200,000 rows of 300 bytes?

| | KMS calls | Written | At 5 ms, 20 at a time |
|---|---:|---:|---:|
| Every row by the KMS | 400,000 | 65.6 MB | 100 s |
| A data key per row | 400,000 | 12 MB | 100 s |
| **A data key per customer** (200 rows) | **2,000** | **0.1 MB** | **0.5 s** |

With 200 million rows, the 100 seconds become 28 hours, and the half second becomes 8 minutes. With real KMS prices, the calls are also an item on the bill.

A key per customer has a second use: **deleting**. If a customer leaves and their data is also in 90 days of backups, you delete their data key. What's left is noise. That's called *crypto-shredding*. It only works if the wrapped key isn't in the same backups for just as long.

What does all this protect against? Somebody who gets a copy of the database, a disk, a backup. **Not** against somebody who controls your program: it's allowed to ask the KMS. Then two things help: small rights ("this service may only decrypt keys of the type *invoice*"), and the KMS's log, which shows that somebody has unwrapped 40,000 keys in one hour.

And a detail that costs nothing: bind the wrapped key to its customer with additional data ([Chapter 7](./07-cryptography.md#encrypted-isnt-protected)). Otherwise, whoever can write to the database can swap customer 7's key and data for those of customer 8.

## What does a program still know?

A program reads a password, uses it once, and forgets it. Then `secretlab` looks through its memory, as somebody would who has a core dump:

| How the secret came in | Copies right after | After 3 collections |
|---|---:|---:|
| Environment variable, then `os.Unsetenv` | 3 | 3 |
| JSON file, into a struct | 3 | 3 |
| `Authorization` header of a request | 3 | 1 to 2 |
| File, converted to a `string` | 3 | 3 |
| File as `[]byte`, `clear()` after use | 0 | 0 |
| The same in `secret.Do` | 1 | 0 |

**The garbage collector frees memory, it doesn't wipe it [Implementation detail: Go 1.26].** What was there stays there until something else is written over it. And a `string` can't be overwritten: every conversion makes another copy.

`Unsetenv` removes the variable from the list, but not from the memory with which the process was started. `/proc/<pid>/environ` still shows it, to everybody who runs as the same user. Child processes inherit the environment as well: the PDF converter that you start gets your database password.

Go 1.26 has an experiment for this: with `GOEXPERIMENT=runtimesecret`, the function [`runtime/secret.Do`](https://pkg.go.dev/runtime/secret) wipes registers, stack and heap memory that was used within it. (The one copy "right after" in the table is memory that's wiped when the garbage collector gets to it.) It's made for libraries like `crypto/tls`, and not yet covered by the compatibility promise.

How much of this is worth your time? Think in ways, as in [Chapter 1](./01-threat-models.md). Whoever can read your process's memory can usually also use its database connection. What really happens is less dramatic: **a core dump is uploaded to a ticket, or a heap profile is.** So:

- Switch off core dumps in production, or keep them where the secrets are.
- Give secrets as files (`tmpfs`, only readable for the service), not as environment variables, and give child processes an environment of their own: `cmd.Env = []string{"PATH=/usr/bin"}`.
- Let what's in memory live only for an hour. A copy of an expired password is harmless.

The last line does more than all the others together.

## Secrets in Git

It'll happen. Then the order of steps is important, because the wrong first step feels right:

1. **Change the secret.** Now. Not the commit. Scripts read public repositories within minutes, and forks and caches keep what you delete.
2. Look in the logs for whether somebody has used it.
3. Only then clean the history, if at all.

To prevent it: a scanner before the commit and in CI (gitleaks, or your platform's *push protection*). It finds keys well if they have a form that can be recognized. If you give out keys yourself, give them a prefix: `shop_live_…` can be found with a search, and 32 random characters can't.

## What breaks this design?

- **The secret store is down, and nobody can start.** Instances that are running have their secrets in memory, but a deployment during the outage kills them. That's a circle if the secret store itself needs a secret to start ([Module 17](../17-reliability/03-failure-domains.md)).
- **Secret number zero.** The program needs a password in order to fetch passwords. The answer is identity from the platform. If there's a file with a token at the end of the chain after all, then that's the one to protect.
- **The rotation runs, and nobody uses the new one.** A program reads the password at the start and has been running for 80 days. The change on day 90 brings it down. Read again when the login is refused, and test it.
- **Everybody has the same password.** If five services share a database user, then nobody knows who the thief was, and you can't change it for just one.
- **The unencrypted copy.** The table is encrypted, and the search index, the event in the queue and the log line contain the plain text.

## Experiment

```bash
cd projects/labs
go run ./19-security/secretlab     # about 5 seconds, Linux
```

1. The tokens live for 24 hours instead of 15 minutes. Which plans become worse, and by how much? What do you do if a key has been *stolen* and the tokens live for 24 hours?
2. Add a way to the third section: `fmt.Errorf("login with %s failed", secret)`. How many copies? Then one with `bytes.Clone` before `clear`.
3. Run `strings /proc/self/environ` in a shell in which you've done `unset` on a variable. Explain it.

## Exercises

1. **Plan.** You have to change the database password of a service with 40 instances, without an outage. PostgreSQL allows one password per user. Write the steps, with the reason for each wait.
2. **Calculation.** 50 million documents, one data key per document or per customer (20,000 customers). The KMS allows 5,000 calls per second. How long does a new master key take in both cases? What's the disadvantage of the faster way if *one* data key is stolen?
3. **Incident.** A bot tells you that a cloud key was in a public repository for 11 minutes. Write the first five actions in order, and who does them. What do you have to find out before you can say "nothing happened"?
4. **Decision.** "Put the secrets, encrypted, into the Git repository" (SOPS, sealed secrets) or "a secret store". Compare them for: history, change, who sees what, what happens if it's down.

## Common misconceptions

- **"It's Base64, so it's not readable."** Kubernetes secrets are Base64. That's a way of writing, not a protection.
- **"Environment variables are secure, because they aren't in the code."** They're in `/proc`, in crash reports, in child processes, and in the output of `docker inspect`.
- **"We'll change the keys when something happens."** Whoever has never done it does it for the first time on the worst day.
- **"The data is encrypted in the database, so an SQL injection is harmless."** The program decrypts it for whoever asks.

## Interview perspective

"How do you store secrets?" The name of a product isn't an answer. Better: "First, as few as possible; services identify themselves through the platform. The rest is in a store, short-lived where possible, and we change them regularly, so that it's routine." Then the steps of a change *with the two waits*. If you're asked about encryption: a data key per customer, the master key in the KMS, and what this does *not* protect against.

## Solution to the prediction

(a) **Three** steps with **two** waits: accept both, sign with the new one, drop the old one. (b) **Three** copies, and the garbage collector removes none of them.

## Summary

The best secret is one you don't need, the second best is one that lives for an hour. Changing a key takes three steps and two waits, in the right order, and should be so ordinary that nobody is afraid of it. Envelope encryption makes changing the master key cheap, and deleting possible. A program doesn't forget what it has read, so shorten the life of the secret rather than hunting for copies. And if one gets into Git: change it first.

## Further reading

- [`runtime/secret`](https://pkg.go.dev/runtime/secret) (type: documentation). What it wipes, and what it doesn't promise.
- [Envelope encryption](https://docs.cloud.google.com/kms/docs/envelope-encryption) — Google Cloud (type: documentation). Short, with the recommendations for data keys.
- [OWASP Secrets Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html) (type: guide).
