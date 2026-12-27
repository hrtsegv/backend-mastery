---
title: "A date had passed, and 32 million phones were offline"
sidebar_label: Secrets and certificates
description: "A certificate inside the software expires everywhere on the same day. A new database password under load, in five ways: the outage begins with five errors per second and is complete an hour after the change. Where a secret from the build stays, why settings belong to a version and secrets don't, and a renewal job that will stop working in 2028."
---

# A date had passed, and 32 million phones were offline

On December 6, 2018, from about 5:30 in the morning, the data network of the British provider O2 [didn't work](https://www.bbc.com/news/business-46464730). Phones had no internet, bus stops showed no times. 25 million customers were affected, and seven million more with other companies that use the same network. On the same day, the network of Softbank in Japan failed.

Nobody had attacked anything, nobody had deployed anything, and no machine was broken. The manufacturer of the equipment, Ericsson, found the reason: ["an expired certificate in the software versions installed with these customers"](https://www.theregister.com/2018/12/06/ericsson_o2_telefonica_uk_outage/).

*In the software versions.* The certificate wasn't on one server. It was part of the program. So every copy had the same date in it, on two continents.

:::tip[Predict first]
(a) At 14:00, you change a database password. The service was started with the old one and keeps its connections for an hour. When does the outage begin, and when is it complete? (b) A Dockerfile copies a token into the image, uses it, and deletes it in the next line. Can somebody who has the image find it? (c) You have 60 certificates. Today, each is valid for 398 days, and in 2029, for 47. How many renewals is that per year, before and after?
:::

How keys and certificates work is in [Module 19](../19-security/04-service-identity.md), and also in which [order you change a key](../19-security/06-secrets.md#changing-a-key-is-a-question-of-order). This chapter is about what happens to them in production: they expire, they're changed under running programs, and they travel with every deployment.

## Redundancy doesn't help against a date

All protection against failures that you know is based on one idea: things fail *independently* of each other. Three zones, ten instances. A date doesn't care. If all of them have the same certificate, all of them stop in the same second.

That gives you two rules:

- **Nothing with a date belongs into the image.** No certificate, no token, no license. An image is copied and lives longer than you think.
- **Not the same date for everybody.** If each instance gets its own certificate when it starts, the dates are spread by themselves. And if something goes wrong, only one is affected at first.

There's also a simple test. Start your complete test environment once in a virtual machine whose clock is a year ahead. What stops working is your list. (It has to be the machine's clock. Tools that fake the time for one program, like `libfaketime`, don't reach a statically linked Go program.)

## 47 days

For public certificates, the longest permitted lifetime falls [from 398 to 47 days](https://cabforum.org/2025/04/11/ballot-sc081v3-introduce-schedule-of-reducing-validity-and-data-reuse-periods/) by March 2029. `rotatelab calendar` plays that with 60 certificates. The assumptions: a person forgets 3% of the renewals or makes a mistake, and a job breaks for good with a chance of 5% per certificate and year **[Approximation]**.

| 60 certificates | Renewals per year | Outages per year | Work |
|---|---:|---:|---:|
| 398 days, by hand | 60 | 1.8 | 23 h |
| 47 days, by hand | 600 | **18** | 234 h |
| 47 days, a job, nobody watches it | 708 | 3 | 6 h |
| 47 days, a job, and an alarm at 10 days left | 708 | **0.1** | 3 h |

By hand is over. But look at the third line. A job that nobody watches is *worse* than a person with a calendar. It works for two years, everybody forgets that it exists, and then the permission that it needs is taken away.

So the alarm is the important part, and it needs the right question. "Expires in less than 10 days" isn't about the certificate. **It means that the job has been broken for six days.** Measure it from outside, with a real connection to the real address, not in the file on the disk. The file may have been renewed long ago, and the program still has the old one in memory.

And one trap is already on its way. Let's Encrypt shortens its certificates [step by step](https://letsencrypt.org/2025/12/02/from-90-to-45): by default to 64 days in February 2027, and to 45 in February 2028. Many jobs say "every 60 days", because that was right for 90:

| Lifetime | A job that runs every 60 days |
|---|---|
| 90 days | 30 days in reserve |
| 64 days | 4 days in reserve |
| 45 days | **fails every time** |

Nobody will have changed anything on that day either. Calculate the moment from the lifetime: after two thirds of it. Or let the CA tell you. There's [a standard](https://www.rfc-editor.org/rfc/rfc9773) for that, and most current tools know it.

## A new password for the database

This is the change that everybody needs and few have practiced. `rotatelab password` does it with a real PostgreSQL, ten instances and 500 requests per second. A connection lives for 8 to 10 seconds in the lab. In pgx, it's [an hour by default](https://pkg.go.dev/github.com/jackc/pgx/v5@v5.13.0/pgxpool#Config). A new file reaches the instances within two seconds. Four runs, each with 7,000 requests after the change:

| Way | Failed | At the end |
|---|---:|---|
| New password. The program has read the old one at its start | **3,600–4,100** | **nothing works** |
| New password, then a new file, read for each connection | 1–26 | works |
| New file, then the new password | 2–20 | works |
| A second user, the first one is locked at once | 0–41 | works |
| A second user, the first one is locked *when all have the file* | **0** | works |

**The first line is worth a closer look.** These are the failures per second after the change:

```text
5  29  45  85  116  176  205  372  500  500  500 …
```

There's no moment at which it breaks. PostgreSQL asks for the password when a connection is *opened*. Those that are open don't notice anything. They work until they reach the end of their life, and only then does the program try to open a new one. With a real lifetime of an hour, the outage begins with a few single errors and is complete an hour later. **When the graph finally looks bad, the change was an hour ago, and the person who did it is at lunch.** The pattern is worth remembering: errors that rise slowly and evenly over the length of a connection's life.

**The next three lines** have a gap. For a short time, the file and the database disagree. A few requests fail, and it depends on chance how many.

**The last line** is the way that always works. It needs two users that take turns:

```sql
CREATE ROLE shop NOLOGIN;                    -- has all the rights
CREATE ROLE shop_a LOGIN PASSWORD '…' IN ROLE shop;
CREATE ROLE shop_b NOLOGIN IN ROLE shop;     -- is resting

-- the change
ALTER ROLE shop_b LOGIN PASSWORD 'new';
-- bring out the new file with shop_b, then wait until this
-- shows nobody with shop_a any more:
SELECT usename, count(*) FROM pg_stat_activity GROUP BY 1;
ALTER ROLE shop_a NOLOGIN;
```

It's the order from Module 19: accept both, wait, switch, wait, drop. The difference is that here, you don't have to guess how long to wait. The database shows it to you.

### And if the password was stolen?

Then you change it at once and accept the errors. But look at the last three lines of the lab's output:

| | The thief's open connection |
|---|---|
| after `ALTER ROLE … PASSWORD` | still works |
| after `ALTER ROLE … NOLOGIN` | **still works** |
| after `pg_terminate_backend` | is closed |

What protects you from an outage protects the thief as well. Without the third step, they stay for as long as they like.

## From the safe into the process

### While the image is being built

The build needs a token for your private packages. Where is it afterwards? `rotatelab image` builds five images and searches them:

| In the Dockerfile | `docker history` | `docker inspect` | In a layer |
|---|:-:|:-:|:-:|
| `ENV TOKEN=…` | there | there | |
| `ARG TOKEN` | there | | |
| `COPY token`, then `RUN rm token` | | | there |
| `ARG` in a first stage, only the result is copied | | | |
| `RUN --mount=type=secret,id=token …` | | | |

An image consists of layers, and deleting only writes "is gone" into a new one. The old one is still delivered. Whoever can pull the image can read the token.

The fourth way is clean here. But the values of build arguments are written into the detailed build record, as soon as somebody [switches it on](https://docs.docker.com/build/metadata/attestations/slsa-provenance/) (`mode=max`), and this record is published with the image. The fifth way [was made for it](https://docs.docker.com/build/building/secrets/). Take that one.

### When the program starts, and afterwards

| How it gets in | A new value arrives |
|---|---|
| Environment variable | at the next start. Perhaps in three weeks |
| Mounted file | after [a minute and a half](./05-flags-and-configuration.md#through-which-door-does-it-come), if the program reads it again |
| Asked for at a secret store | when the program asks, for example each hour |
| Not at all: the platform says who the program is | there's nothing to change |

The last line is the goal, and [Module 19](../19-security/04-service-identity.md#whose-certificate-is-this-and-who-gave-it-to-them) shows how it works. For the others, build in one rule: **if a login is refused, read the secret again and try once more.** This is ten lines in the function that opens connections, and it repairs most rotations that somebody else has done without telling you. In the lab, the first line of the table falls from 4,000 failed requests to 26.

## Settings belong to the version, secrets don't

[Chapter 5](./05-flags-and-configuration.md) said: give each version its own copy of the settings, under a new name. Then `rollout undo` also brings the old settings back.

For a secret, exactly this is wrong. You change the password on Monday. On Tuesday, a release goes wrong, and you go back to last week's version. If it brings last week's password with it, it can't log in, and you have two problems.

| | Setting | Secret |
|---|---|---|
| Belongs to | the version | the environment |
| After a way back | the *old* value | the **current** value |
| In the deployment, there's | the value, or its hash | only a name: "the current password of `shop`" |

And a test that shows whether you have this right: change a secret, and then roll back a healthy release. If that works, you've checked two chapters at once.

## Who may deploy?

The identity with the most power in your company isn't a person. It's the pipeline: it can bring any code into production. So it gets the same treatment as a master key:

- **No stored keys.** The platform on which the pipeline runs signs a token: "this is the repository `shop`, branch `main`, job `deploy`". The cloud trusts this token and gives out access that ends by itself after a short time.
- **Two identities.** The job that builds and tests runs other people's code. It mustn't be able to deploy ([Module 19](../19-security/12-supply-chain.md)).
- **Nobody deploys from their laptop**, except through an emergency door that's loud: it works, and everybody sees it.

## What breaks this design?

- **The certificate is new, and nobody has loaded it.** The job reports success, and the program shows the old one until its next start. That's why you measure from outside.
- **The other side.** A partner changes their CA, and your program has the old one on a fixed list. That's a date in somebody else's calendar. Ask them for it.
- **The reminder goes to somebody who has left.** Dates belong to a team and into a system that creates tickets, not into a person's calendar.
- **A clock is wrong.** On a machine that's three minutes slow, a certificate that was issued just now isn't valid *yet*.
- **All of them at the same time.** The secret store restarts, and 400 instances ask for their secrets in the same second. Spread it, and keep the last value.

## Experiment

```bash
cd projects/labs
# 25 seconds, needs Docker
go run ./21-production-engineering/rotatelab password
# 10 to 30 seconds, needs Docker
go run ./21-production-engineering/rotatelab image
# at once
go run ./21-production-engineering/rotatelab calendar
```

1. Set `life` to 4 seconds. Draw the failures per second of the first way. What do you gain with connections that live for a short time, and what do they cost?
2. Build the rule "if a login is refused, read the file again and try once more" into `BeforeConnect` and the request. Some requests still fail. Which ones? What changes if you wait 300 ms before the second attempt?
3. In `calendar`, people forget only 1% instead of 3%. Is "by hand" acceptable for 47 days now? Consider the work, too.

## Exercises

1. **Inventory.** Write down everything in one of your systems that has a date: certificates, tokens, licenses, domains, passwords that expire. For each: who notices, how, and how many days before? How many did you find that weren't on any list?
2. **Debugging.** Since 9:10, the error rate has been rising by about 1.5% every minute. Nobody has deployed since yesterday. The errors say `password authentication failed`. What happened, at what time roughly, and when will all requests fail? What do you do first?
3. **Plan.** A partner sends you webhooks and signs them with a shared key. You want to change it every quarter, without calling each other. Describe the steps on both sides and the two waits.
4. **Decision.** Environment variable, file, or a request to the secret store? For (a) a small job that runs for two minutes each night, (b) a service with 200 instances that runs for weeks, (c) a program at a customer's site without internet.

## Common misconceptions

- **"We've changed the password, and everything still works."** Wait for one connection life.
- **"The certificate is renewed automatically."** Who notices when that stops?
- **"I deleted the token from the image again."** From the last layer.
- **"We have three zones, so that can't happen to us."** All three have the same calendar.

## Interview perspective

"How do you rotate a database password without downtime?" is a good question, because many know only half of the answer. Say that open connections survive the change, and that the outage therefore comes slowly and late. Then describe two users that take turns, and how you *see* that the old one isn't used any more. If you want to go further, add that a rollback needs the current secret and not the old one, and that a thief's connection has to be closed explicitly.

## Solution to the prediction

(a) It begins **at once, but only with single errors**, whenever a connection reaches the end of its life. It's complete **about an hour later**. (b) **Yes**, in the layer before. (c) **60, and then about 700.** Two per day, at weekends as well.

## Summary

What has a date fails everywhere at the same time, so redundancy doesn't help, and dates don't belong into an image. Certificates are renewed by a job, at two thirds of their life, and the alarm asks whether the job is still alive. A new password doesn't disturb open connections, so its outage is slow and late. Two users that take turns avoid it, and the database shows when the old one isn't needed any more. Settings go back with a version, secrets don't. And the most powerful identity that you have to protect is the pipeline.

## Further reading

- [Decreasing Certificate Lifetimes to 45 Days](https://letsencrypt.org/2025/12/02/from-90-to-45) — Let's Encrypt (type: announcement). With all dates, and a list of what you should check now.
- [Build secrets](https://docs.docker.com/build/building/secrets/) — Docker (type: documentation). Ten minutes that make most private tokens disappear from your images.
- [RFC 9773: ACME Renewal Information](https://www.rfc-editor.org/rfc/rfc9773) (type: standard). How a CA says "please come earlier", for example after a mistake that affects millions of certificates.
- [ALTER ROLE](https://www.postgresql.org/docs/18/sql-alterrole.html) — PostgreSQL 18 (type: documentation). Also read the note on how the password can end up in the log.
