---
title: "It was so reliable that it had to be switched off on purpose"
sidebar_label: "Case study: lock service"
description: "Everybody depends on a lock service and nobody thinks about it. 93% of its load says only 'I'm still here'. How long a lease should be, calculated over 200 years of outages; why one number isn't enough for two kinds of failure; and how fencing buys availability, not only safety."
---

# It was so reliable that it had to be switched off on purpose

Google has a lock service called Chubby. Programs use it to agree on which of them is in charge. There was one global installation, and it was so reliable that people forgot it could fail. They built services that couldn't do anything without it. When it did fail, which was rare, all of these stopped at once, and users noticed.

One could have made it even more reliable. The operators [did the opposite](https://sre.google/sre-book/service-level-objectives/). They promised a certain availability. If a quarter went by without a real outage using up the allowance, they switched the service off for a while, on purpose. Whoever had built in a dependency that shouldn't be there found out soon, on a normal working day.

That's an unusual idea for a design. It says that a component can be *too* good, because its users stop thinking about the day when it's gone.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). [P3.3](../13-consensus-and-coordination/14-project-lock-service.md) is a lock service with sessions, leases and fencing tokens for one team. Now the whole company wants it: 90,000 processes in one region, 1,000 locks that protect important work, and teams that you don't know.

Predict as well: (a) Each session has a lease of 12 seconds. How many messages per second does the service get if *nobody* wants a lock? (b) The service is away for less than 30 seconds, 27 times a year. Is a short lease better in this case, or a long one? And if a holder dies? (c) 5,000 jobs per second each need a lock for a few milliseconds. What does that cost, compared with one lock per worker?
:::

## The hard part

*Everybody depends on it, nobody thinks about it, and it must be able to fail without taking the others with it.*

[Module 13](../13-consensus-and-coordination/10-locks-and-leases.md) has solved the correctness: a lock has an expiry, every owner gets a larger token, and the storage refuses the old ones. This chapter asks what happens if 2,000 developers use that every day.

## What do they do with it?

The paper about Chubby describes one normal installation for ten minutes. It's from 2006, and it's still the best description of what such a service *really* does:

| One cell of Chubby | |
|---|---:|
| Clients, direct and through proxies | 54,000 |
| Locks that are held | 1,000 |
| Requests per second | 1,000 to 2,000 |
| … that only say "I'm still here" | **93%** |
| … that acquire a lock | **0.003%** |

([Source](https://research.google.com/archive/chubby-osdi06.pdf), section 4.1.) A lock service hardly ever locks. It listens to people who say that they're alive. And 60% of the open files had to do with *names*: who's the primary at the moment, and at which address?

So the locks don't decide how large this service has to be. The number of sessions does:

| Lease | 90,000 sessions, messages/s | With one session per 1,000 processes |
|---|---:|---:|
| 5 s | 54,000 | 54 |
| 12 s | 22,500 | 22 |
| 30 s | 9,000 | 9 |
| 60 s | 4,500 | 4 |

<small>Three signs of life per lease, so that one or two may get lost.</small>

The right column is a proxy that keeps *one* session for many. The agent from the [last chapter](./07-service-discovery.md) is already on every machine. It notices the end of a process on its own machine at once, much faster than any lease. Chubby has a second trick: if the service is busy, it makes the leases longer, up to 60 seconds. It asks for fewer signs of life when it has the least time to listen.

## How long should a lease be?

There are two different failures, and they want opposite things:

- **The holder dies.** Nobody can continue its work until the lease has ended. So it should be **short**.
- **The service is away.** The holder can't renew. When the lease ends, it has to stop, although it's healthy. So it should be **long**.

`leaselab` plays 200 years of that. There are 1,000 locks, and 20 holders a day die without giving their lock back. The service itself fails as often as Chubby did: the paper counted 61 outages in 700 days of operation, added up over many cells, and 52 of them were shorter than 30 seconds. After a loss, the next holder needs a minute until it really works.

| Lease + grace period | Blocked after a crash | New starts per lock and year | Hours lost: crashes | Outages up to 30 s | Longer outages |
|---|---:|---:|---:|---:|---:|
| 5 s | 4 s | 31.1 | 8 | **512** | 541 |
| 12 s | 10 s | 21.3 | 20 | 314 | 534 |
| 30 s | 25 s | 7.3 | 51 | 47 | 515 |
| 60 s | 50 s | 4.0 | 101 | 0 | 475 |
| 300 s | 250 s | 2.1 | **507** | 0 | 289 |
| 12 s + 45 s, waits | 10 s | 3.8 | 20 | 35 | 521 |
| 12 s + 45 s, works on | **10 s** | 3.8 | **20** | **0** | 466 |

<small>Hours without work per year, all 1,000 locks together. Calculated.</small>

Look at the first five rows. A short lease seems careful, and it's by far the worst: 1,000 services begin again 31 times a year, each time because *the lock service* had a hiccup. 30 or 60 seconds are the best that you can get with one number.

### Two failures, two numbers

Now the idea that makes Chubby's design special. The lease answers the question "when may the service give this lock to somebody else?". There's a second question: "how long does the holder keep trying before it gives up?" Most libraries use the same number for both. But nobody can get the lock while the service is away, so the holder doesn't have to give up at the same moment. Chubby has a **grace period** for that, 45 seconds.

For the holder, that makes three states instead of two:

```go
// a sketch of the client's side
select {
case <-session.Unsure(): // the lease is over, and nobody answers
case <-session.Safe():   // the service is back, I still have it
case <-session.Lost():   // stop, now
}
```

In the row "waits", the holder pauses while it's unsure. A crash blocks the lock for only 10 seconds, as with the short lease. And there are as few new starts as with the long one.

### Fencing buys time

Why does it have to pause? Because it can't tell whether the *service* is away or only its own network. In the second case, somebody else may have got the lock already.

With fencing tokens, that's no problem. If there's a new owner, the storage refuses everything that the old one writes. So the unsure holder may simply **go on working**. If it was the service, nothing was lost. If it was its own network, its work is refused, and only the time was wasted. That's the last row: a crash blocks for 10 seconds, and short outages cost nothing at all.

Fencing tokens are normally explained as a protection against two owners. Here they do something else. Because a mistake is harmless, the holder is allowed to be optimistic. **Safety in the storage buys availability in the holder.**

The last column stays high in every row. Nine of the 61 outages were long, and no lease of a reasonable length survives them. If your work must go on for an hour without the lock service, then a holder must be allowed to continue until somebody else *really* has the lock.

## Small locks or large ones?

5,000 jobs per second come in, and two for the same customer must never run at the same time. The obvious way is a lock for each job:

| | Messages/s to the service | Standing still per year, short outages |
|---|---:|---:|
| A lock for each job | **10,000** | 6 min |
| One for each of 64 workers, 12 s | 16 | 19 min |
| One for each of 64 workers, 12 s + 45 s, works on | **16** | **0** |

With a lock per job, the service becomes a part of every single job. Each one waits for a [majority](../13-consensus-and-coordination/07-consensus-in-production.md#what-it-costs), twice, and nothing works without it. So ask for less, and more rarely: a worker gets the lock for one of 64 groups of customers, for hours. Within its group, a mutex in its memory is enough.

That's the pattern behind most large systems. The lock service doesn't decide about work. It decides *who decides* ([single writer](../13-consensus-and-coordination/11-coordinators-and-single-writers.md)).

And notice the middle row. The large lock *alone* is worse than the small ones. If it's lost, a whole group begins again.

## Protect it from its friends

The paper is unusually honest about what went wrong. Nearly all of it came from users who meant well:

- **A single file of 1.5 MB** was written again with every action of a user. After that, there was a limit of 256 KB. Moving these users to another storage took about a year.
- A job with 3,000 processes started. Each one looked up the address of all the others. That's **9 million requests** at once, for one normal start.
- Programs asked in endless loops whether a file was there yet, or opened and closed the same file again and again.

There's a pattern in this. A service that's always there, always right and easy to use gets used for everything. So the limits belong into the first version, when nobody is hurt by them:

- **Small files only**, 64 KB for example, and a number of them per team.
- **A limit of sessions and requests per team**, with a [name on it](./05-rate-limiter.md).
- **A conversation before the first use.** One question is enough: "What do you do when it's away for five minutes?"
- **And the planned outage.** The answer to that question gets tested, every quarter.

## The architecture

```mermaid
flowchart LR
  P["Processes"] --> A["Agent per machine<br/>one session"]
  A --> X["Proxies<br/>many sessions in one"]
  X --> L["Leader"]
  L --- F1["4 followers<br/>in 3 zones"]
  P -->|"every write<br/>carries the token"| S[(Storage<br/>checks it)]
```

One installation per region, with five machines, so two may fail. The interface is small: open a session, get a lock and a token, read and write small files, be told about changes. There's no queue, no counter, and no publish and subscribe. Each of these has been asked for, and each would be the next file with 1.5 MB.

| Rejected | Because | What would change our mind |
|---|---|---|
| One installation for the whole world | every acquire crosses an ocean, and one failure is everywhere | something that exists only once on earth, and then only for that |
| A row with an expiry in each team's database | right for most teams! But here 200 teams would build it 200 times | **fewer than about 100 holders** |
| Redis with `SET NX` | no protection when it fails ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md#redlock)) | the lock only saves work, and two owners do no harm |
| Writing it ourselves | **etcd and the leases of Kubernetes exist**, and a mistake here is expensive. We only write the client's side: three states, tokens, limits | nothing |

**Promises.** Tokens only ever get larger, whatever happens. This one is never broken. The service is there 99.95% of the time, and it's *not* better than that: the rest is used up on purpose.

**Five failures.**

1. *The leader dies.* A new one needs some seconds, 14 in the example of the paper. It doesn't know what the old one promised last, so it waits until all old leases must be over before it gives a lock to somebody else.
2. *A holder stands still for 40 seconds*, because its virtual machine was moved. It believes that it still has the lock. The storage knows better.
3. *A power failure, and then 90,000 sessions at once.* A random delay, one request for many names, and the proxies first.
4. *The data is lost.* According to the paper, it happened six times in a few dozen years of operation of all cells together: four times through errors in software, twice through operators, never through hardware. So there's a backup in *another* system. And one trap: after a restore, the counter for the tokens is old. New owners get small numbers, and the storage refuses them. So after every restore, move the counter forward by a lot.
5. *A circle.* The lock service needs a name from the DNS, the DNS needs a deployment, and the deployment needs a lock ([Module 17](../17-reliability/03-failure-domains.md)). It has to be able to start with nothing but its own disks.

**Attackers.** Whoever may take any lock can stop any service, simply by holding it. So names are divided among the teams (`orders/…`), and only their own identities may lock there.

**What we watch.** Sessions and requests per team, the seconds in which holders are unsure, the time that a change of leader takes, and how much of this quarter's allowance is left.

## Ten times, a hundred times

**At ten times**, 900,000 processes, nothing happens to the leader: with proxies, it's 900 sessions. If one group isn't enough any more, divide the names among several. `orders/` and `search/` never need a common decision.

**At a hundred times**, there isn't one large lock service. There are many small ones, one for each region and each platform. A lock service that's too large isn't slow. It's too *important*. If you can lose one of twenty, the other nineteen don't notice.

## What breaks this design?

- **The storage doesn't check.** Then "works on" is dangerous, and you're back in the row above. Many storages can't compare tokens: a mail server, a printer, somebody else's API.
- **`Unsure` is ignored.** It's the state that nobody tests, since it hardly ever happens. The planned outage is the test.
- **The proxy is a common fate.** If it dies, 1,000 sessions end at once. It needs a second one, and the sessions have to survive the move.
- **Locks that nobody gives back.** A lease is renewed by a goroutine that runs happily, while the work beside it has been stuck for an hour. Renew only if the *work* makes progress.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/leaselab     # 1 s
```

1. A new holder needs ten minutes instead of one until it works (`reload = 600`). Which row is the best one now? How long would the lease have to be with only one number?
2. You use cheap machines that are taken away often: 500 crashes per day. What changes?
3. Add a row for "works on until somebody else has the lock": `{12, 1e6, true}`. What does it say about the longer outages? What's the catch, which the lab doesn't show?

## Exercises

1. **Calculation.** 250,000 sessions, a lease of 10 seconds, three signs of life per lease. One leader manages 20,000 messages per second. How many sessions must one proxy combine? What happens in the ten seconds after a proxy has died?
2. **Debugging.** Each time the leader of etcd changes, 400 consumers of a team restart, and it takes ten minutes until all of them work again. The change itself takes two seconds. What's configured wrongly, and what's missing in the client?
3. **Decision.** For which of these would you use the lock service: (a) only one instance sends the nightly report, (b) two people mustn't edit an article at the same time, (c) a customer's payment mustn't run twice, (d) which of three databases is the primary, (e) a counter for free seats?
4. **Design.** Write the runbook for restoring the lock service from a backup that's 40 minutes old. What do you do with the tokens? And with holders who are still running?

## Common misconceptions

- **"A short lease is safer."** Safety comes from the token. A short lease only means that you're restarted more often.
- **"A lock service must be as reliable as possible."** As reliable as promised. Everything above that is a loan that your users take out.
- **"The lock protects the data."** The check in the storage protects it. The lock only prevents most of the conflicts.
- **"Locks are the main load."** 0.003% in the only published numbers. It's the signs of life.

## Interview perspective

Many candidates can explain why a lock needs an expiry and a token. If you also say that there are two failures with opposite wishes, and give each its own number, you've left the usual path. The question "what happens to 1,000 lock holders if the service is away for 14 seconds?" shows whether somebody has operated such a system. The good answer has three parts: nothing for the lease, "unsure" for the grace period, and with fencing they keep working.

And have the courage to say "for this, I'd take a row in the database". For fewer than a hundred holders, that's the stronger design.

## Solution to the prediction

(a) **22,500 per second**, only to say that everybody's still there. With proxies, it's 22. (b) If the service is away, a **long** lease is better: with 5 seconds, everything begins again 31 times a year, with 60 seconds only 4 times. If a holder dies, a **short** one is: 4 seconds against 50. That's why you need two numbers. (c) A lock per job costs **10,000 messages per second**, and every outage stops everything. One per worker costs 16.

## Summary

- The load of a lock service comes from sessions, not from locks. Combine them.
- The lease says when somebody else may have the lock. The grace period says when the holder gives up. Don't use one number for both.
- With fencing, a holder may go on working while it's unsure. Safety buys availability.
- Lock *who decides*, for hours. Not each decision, for milliseconds.
- Set limits on the first day, and test what everybody does without you.

## Further reading

- Mike Burrows, [*The Chubby lock service for loosely-coupled distributed systems*](https://research.google.com/archive/chubby-osdi06.pdf) (type: paper, OSDI 2006). Chapter 4 is one of the best texts about how people really use what you've built.
- *Site Reliability Engineering*, chapter 4, [*Service Level Objectives*](https://sre.google/sre-book/service-level-objectives/) (type: book chapter). The box about the planned outage is half a page long.
- [Module 13, *Two clients hold the lock, and both are right*](../13-consensus-and-coordination/10-locks-and-leases.md) (type: earlier chapter). If you're not sure why the storage has to check, read this one again first.
