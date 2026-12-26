---
title: "Two thousand confirmed orders, and the new primary knows none of them"
sidebar_label: Topologies and failover
description: "Who may accept writes, when a write counts as confirmed, and what is missing after the failover. 2,000 simulated failovers with four ways to confirm: the setting called semi-synchronous loses nearly as much as none, and even waiting for a follower isn't enough if you promote the wrong one."
---

# Two thousand confirmed orders, and the new primary knows none of them

The replication is "semi-synchronous": a commit is only confirmed when a follower has it. So nothing can get lost, and it says so in the design document. One day, the network between the primary and its followers becomes unreliable. Five seconds later, the primary dies. A follower takes over, everything works as rehearsed, and 2,000 confirmed orders are missing.

Nobody has made a mistake with the configuration. It did exactly what its manual says.

:::tip[Predict first]
A primary with two followers handles 500 writes per second. The network to the followers fails, and five seconds later the primary crashes for good. How many confirmed writes are missing on the new primary, (a) with asynchronous replication, (b) with semi-synchronous replication that stops waiting after one second, (c) if each write really waits for one of the two followers? And for (c): can confirmed writes get lost anyway, in a different situation?
:::

## Who may accept writes?

There are only three answers, and everything else is a mixture of them:

| | Who accepts writes | Conflicts | If one server fails | Examples |
|---|---|---|---|---|
| **One leader** | one server, which puts all changes in order | none | somebody has to take over | PostgreSQL, MySQL, each partition in Kafka |
| **Several leaders** | one per region or device, which exchange changes later | yes, somebody has to merge | the others continue | DynamoDB global tables by default, calendars on your phone |
| **No leader** | every copy; the client asks several of them | yes | nobody notices | Cassandra, Dynamo |

The most important property of a leader isn't speed, it is **order**. All changes go through one place and get a number there. The followers apply the same changes in the same order, and therefore reach the same state. This is such a strong simplification that nearly every system that can afford it has a leader. The other two get their own chapters: no leader in [Chapter 7](./07-quorums.md), several in [Chapter 8](./08-conflict-resolution.md).

With one leader, two questions remain. When do you say "confirmed"? And who takes over?

## When is a write confirmed?

`failoverlab` simulates a primary with two followers in the same region. Messages take about half a millisecond. Now and then, a follower stands still for a moment, for 0.1 to 2 seconds. Four ways to confirm a write:

| The primary confirms | p50 | p99 | p99.9 |
|---|---:|---:|---:|
| when *it* has the write (**asynchronous**) | 0.5 ms | 0.5 ms | 0.5 ms |
| when one follower has it, but after 1 s in any case (**semi-synchronous**) | 1.3 ms | 2.1 ms | 432 ms |
| when **one of two** followers has it | 1.3 ms | 2.1 ms | 432 ms |
| when **both** followers have it | 1.6 ms | **1,407 ms** | 1,789 ms |

Waiting for *all* followers means waiting for the slowest one, always. One follower that pauses stops every customer. Waiting for *one of two* hides a pause, unless both pause together. That is why "any one of several" is the usual choice. (You measured the real costs in [Module 08](../08-databases/09-replication-and-failover.md).)

Now the primary fails, 2,000 times. The follower with the most data takes over:

| The primary crashes suddenly | Failovers with a loss | Lost on average | Worst case |
|---|---:|---:|---:|
| asynchronous | 0.4% | 0.8 | 449 |
| semi-synchronous, 1 s | 0% | 0 | 0 |
| one of two | 0% | 0 | 0 |
| both | 0% | 0 | 0 |

Even the asynchronous one looks harmless: in 99.6% of the cases, nothing is missing. This is the situation that people test, with `kill -9` on a quiet afternoon. In production, servers rarely die healthy:

| The network fails 5 s before the primary | Failovers with a loss | Lost on average | Writes that got no answer |
|---|---:|---:|---:|
| asynchronous | **100%** | **2,498** | 0 |
| semi-synchronous, 1 s | **100%** | **1,999** | 500 |
| one of two | 0% | 0 | 2,499 |
| both | 0% | 0 | 2,499 |

The second line is the story from the beginning. Semi-synchronous replication waits, and after a time limit it *stops waiting*. For one second, customers wait. Then the primary goes back to confirming alone, and four seconds of orders exist only there. **[Implementation detail — MySQL 8.4]** [The source reverts to asynchronous replication](https://dev.mysql.com/doc/refman/8.4/en/replication-semisync.html) if no replica answers within `rpl_semi_sync_source_timeout`, which is 10 seconds by default. Patroni's `synchronous_mode` for PostgreSQL makes a similar choice, but it remembers it: [if no suitable standby is available](https://patroni.readthedocs.io/en/latest/replication_modes.html), the primary continues alone, and then *no* standby is promoted automatically. Only `synchronous_mode_strict` refuses the writes.

Look at the last column. The strict versions didn't lose anything, but nobody could order for five seconds. **There is no third way.** If the primary can't reach anybody, it either refuses or confirms something that may get lost. This is [CAP](../11-distributed-foundations/09-cap-and-pacelc.md), in the form in which you will meet it in a configuration file.

## The follower that takes over

Up to now, the best follower always took over. Now change that:

| | Asynchronous | One of two | Both |
|---|---:|---:|---:|
| Always the same follower is promoted | 4.6% with a loss | **4.3%** | 0% |
| The best follower can't be reached at the moment | 10.8% | **10.7%** | 0% |

"One of two" loses confirmed writes in every ninth failover, and up to 925 of them at once. How is this possible, if every write was on two servers? One of the two has crashed. And the other is the one that can't be asked at the moment, or isn't asked.

So the guarantee isn't in the write. It is in the *pair* of write and failover:

> A confirmed write is on **W** servers. The failover asks **F** servers. If **W + F > N**, at least one of those asked has the write.

| N = 3 | W (with the primary) | The failover must hear from |
|---|---:|---:|
| asynchronous | 1 | all three, so also the dead one: impossible |
| one of two followers | 2 | **two** of the three servers: both followers, since the primary is dead |
| both followers | 3 | one |

With "one of two", a failover needs *both* remaining servers, or it has to wait. A script that promotes "the replica that is there" breaks the guarantee without touching the replication. This formula will accompany you to Raft, where both numbers are a majority. And it isn't complete yet: [Chapter 9](./09-leader-election-without-consensus.md) shows that "take the one with the most data" also has a hole.

## Writes that nobody confirmed

There is a column that is usually missing in such discussions. In the simulation, the new primary had not only fewer writes than were confirmed, but sometimes also **more**. With "both followers", there were 36 writes on average that were present although the client had never received an answer.

This isn't an error. It is the [unknown outcome](../11-distributed-foundations/01-partial-failure.md): the answer was on its way when the primary died. Your application must handle it with an idempotency key, or the customers whose requests "failed" will order again.

## The old primary comes back

It was dead, or only cut off. Now it is there again, with a log whose last entries nobody else has:

```mermaid
flowchart LR
    A["1 … 5,000<br/>common history"] --> B["5,001 … 7,000<br/>only on the old primary,<br/>confirmed to customers"]
    A --> C["5,001 … 9,300<br/>on the new primary"]
```

Both branches have an entry 5,001, with different contents. The branches can't be merged automatically, because the database doesn't know what they mean. So the rule is: **the old primary discards its branch and becomes a follower.** In PostgreSQL, `pg_rewind` does this.

Before that, save the branch. It is the only evidence of what the 2,000 customers have ordered. An experienced team has a script that extracts these rows *before* the rewind, and a person who decides what happens to them. That is the difference between "we lost 2,000 orders" and "2,000 orders were one day late".

And until it knows that it has been replaced, the old primary must not accept writes. That part is in [Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md): votes, terms and fencing.

## What to write into the design document

"We use synchronous replication" isn't enough. Five sentences are:

1. A write is confirmed when ... (the primary and one of two followers have it on disk).
2. If no follower answers, ... (writes wait, and after 10 seconds, an alarm is raised. They are *not* confirmed).
3. The failover is decided by ..., and it needs answers from ... (both remaining servers).
4. If it doesn't get them, ... (it waits for a human).
5. The old primary ... (is cut off first, its additional entries are saved, and then it is rewound).

## What breaks this design?

- **The fallback nobody knows about.** Is there a metric for "is confirming alone"? In MySQL, it is `Rpl_semi_sync_source_status`. An alarm on this value is worth more than the whole setting.
- **The follower confirms too early.** "Received" isn't "on disk". If both servers are in one rack and the power fails, received data is gone.
- **Cascades.** A follower of a follower is even further behind. Is it a candidate for the failover?
- **The failover during a deployment.** Both followers restart at the same time, and the primary has nobody to wait for.
- **It is triggered too early.** Every failover has costs, from cold caches to unknown outcomes. [The cost of the reaction decides the timeout](../11-distributed-foundations/02-failure-models.md).

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/failoverlab      # 5 seconds, no server needed
```

Add a third follower and wait for two of the three. Predict the p99, and how many servers a failover has to ask. Then let the network fail only 0.8 seconds before the primary, and explain the difference between semi-synchronous and asynchronous.

## Exercises

1. **Calculation.** Five servers. A write is confirmed by the primary and two followers. How many of the remaining four does a failover have to hear from? What if you wait for only one follower?
2. **Incident.** After a failover, the numbers of two invoices exist twice. Describe the sequence of events, and name the place in this chapter that would have prevented it.
3. **Code review.** A failover script contains: `for r in $REPLICAS; do if pg_isready -h $r; then promote $r; break; fi; done`. Find three problems.
4. **Production.** Find out for your database: what happens to a commit if no replica answers? Look it up in the configuration, not in the wiki.

## Common misconceptions

- **"Semi-synchronous means that a replica has it."** It means: *if* one answered in time.
- **"We tested the failover, and nothing was lost."** You killed a healthy primary. Test it with a network that fails first.
- **"Synchronous replication guarantees that nothing is lost."** Only together with a failover that asks enough servers.
- **"What wasn't confirmed doesn't exist."** It may, and it may appear later.

## Interview perspective

"Asynchronous or synchronous?" is the easy part. Then comes "and if the replica is down?". Say that the system then has to choose between waiting and risk, and name the setting that decides. Strong candidates connect both halves: *W + F > N*, so what the failover has to do depends on how writes were confirmed. If you also mention what happens to the additional entries of the old primary, you have done it before.

## Solution to the prediction

(a) About **2,500**, everything since the network failed. (b) About **2,000**, everything after the first second. (c) **None**, but for five seconds nobody gets a confirmation.

And yes: in (c), confirmed writes get lost if the failover promotes a follower without hearing from the other one. In the simulation, that was the case in about 11% of the failovers in which the better follower couldn't be reached.

## Summary

With one leader there is one order, and that is why most systems have one. When a write counts as confirmed decides what a failover may lose. Asynchronous replication loses what was on its way, and in a real incident that is a lot. Semi-synchronous replication with a time limit turns into asynchronous replication exactly when it matters. Waiting strictly loses nothing, but it stops if nobody answers. And no way of waiting helps if the failover asks too few servers: W + F must be greater than N.

## Further reading

- [Semisynchronous Replication](https://dev.mysql.com/doc/refman/8.4/en/replication-semisync.html) — MySQL 8.4 (type: docs). Search for "reverts".
- [Replication modes](https://patroni.readthedocs.io/en/latest/replication_modes.html) — Patroni (type: docs). Very precise about which mode can lose what.
- [October 21 post-incident analysis](https://github.blog/news-insights/company-news/oct21-post-incident-analysis/) — GitHub, 2018 (type: postmortem). Two branches of the history, and more than 24 hours to deal with them.
