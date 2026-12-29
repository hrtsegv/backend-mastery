---
title: "A replica is the past, and failover makes it the present"
sidebar_label: Replication and failover
description: "PostgreSQL streaming and logical replication: stale reads measured, what synchronous replication costs, replay conflicts, slots that fill the disk, and a failover that loses acknowledged orders."
---

# A replica is the past, and failover makes it the present

A user changes their display name, and the page reloads with the old one. They change it again. Support closes the ticket as "cannot reproduce". Three months later the primary loses its network for a minute. A script promotes the replica, the service recovers, and everyone is relieved. The next morning, two orders that customers have receipts for are missing, and one order number exists twice with different contents.

These are the same fact seen on a good day and on a bad one. **A replica shows the past.** Usually it is a millisecond old. If you promote it, that past becomes the truth.

:::tip[Predict first]
You write a row to the primary, and right after the commit returns, you read it from a replica on the same machine. How often is the answer outdated: 1%, 10%, or nearly always? And when both servers are on the same machine, what does it cost to wait until the replica has the data on disk?
:::

## Streaming the log

The write-ahead log describes every change to every page. If you send it to a second server that started from a copy of the first, and replay it there, you get an identical copy. That is **streaming replication**. The second server, the *replica* or *standby*, accepts read-only queries while it replays.

```mermaid
flowchart LR
    C[Commit on the primary] --> W[(WAL on disk)]
    W -->|sent| R[Replica: received]
    R -->|written and flushed| F[(Replica's WAL on disk)]
    F -->|replayed| V[Visible to queries on the replica]
```

A change passes through four stages, and it can be delayed at each of them. `pg_stat_replication` on the primary shows how far each replica has come: `sent_lsn`, `write_lsn`, `flush_lsn` and `replay_lsn`. An **LSN** (log sequence number) is a position in the log.

By default all of this is **asynchronous**. The primary confirms a commit without waiting for any replica.

## Reading your own writes

The lab `replicalab` updates a row on the primary and immediately reads it from the replica. "Visible" is the time from the start of the write until the replica shows it:

| Situation | Tries | Outdated answers | Visible, median | Visible, worst |
|---|---:|---:|---:|---:|
| Quiet system | 2,000 | **99.7%** | 1.8 ms | 31 ms |
| While 4 clients bulk-insert | 96 | 99.0% | 74 ms | **918 ms** |

It is not a rare race. The commit is confirmed before the replica has replayed it, so an immediate read is *almost always* too early. In practice people see it less often only because browsers are slow.

Three ways to deal with it:

1. **Send reads that must be current to the primary.** The simplest rule: after a user has written something, their reads go to the primary for a few seconds. The weakness is the fixed time. Under load, "a few seconds" may not be enough.
2. **Wait for a position.** After the write, remember `pg_current_wal_insert_lsn()`. Before reading from a replica, check that `pg_last_wal_replay_lsn()` has reached it. In the lab this gave **no** outdated answers under the same load. It is exact, and the wait is as long as the lag: here 237 ms at the median.
3. **Accept it, and say so.** A product list may be a second old. Decide for each query, and write it down.

There is a second and nastier effect. With several replicas, two requests of one user can go to two of them. The second may be *further behind* than the first, and time appears to run backward: a comment appears and disappears again. Sending each user to a fixed replica avoids that. [Module 12](../12-replication-and-consistency/03-lag-and-session-guarantees.md) gives these guarantees their names.

## Synchronous replication

If losing confirmed commits is not acceptable, the primary has to wait. `synchronous_standby_names` selects the replicas to wait for, and `synchronous_commit` selects how long. `commit.sh` measures all levels, with one client and with 16:

| Commit returns when | Setting | 1 client | 16 clients |
|---|---|---:|---:|
| Nothing is on disk yet | `off` | 7,031/s | 42,009/s |
| The primary has it on disk | `on`, without a synchronous replica | 1,235/s | 12,695/s |
| The replica's operating system has it | `remote_write` | 750/s | 8,463/s |
| The replica has it **on disk** | `on` | 544/s | 6,027/s |
| Queries on the replica **see it** | `remote_apply` | 518/s | 6,251/s |

Waiting for the replica's disk costs a bit more than half of the throughput. This is the best case: both servers share one machine and one SSD, with no network in between. **Add the round trip to every commit.** To another data center in the region, that is about 1 ms. To another continent, it is 80 ms or more, and one client then manages 12 commits per second.

`remote_apply` costs hardly more than `on`, and it solves reading your own writes for that replica.

The danger lies in availability. With one synchronous replica, the primary cannot commit when the replica is down. You wanted more safety and got two servers that must *both* work. So run at least two, and wait for any one of them:

```text
synchronous_standby_names = 'ANY 1 (replica_a, replica_b)'
```

## Failover

When the primary dies, somebody has to promote a replica. The `failover.sh` drill does it by hand, in the way that goes wrong most often. The primary is not dead. It has only lost its connection to the replica:

```text
1. the network between the servers fails; the primary keeps accepting orders
   primary: 3 orders, replica: 1
2. somebody decides that the primary is dead and promotes the replica
3. both servers now accept writes
   old primary:                                          new primary:
     1  before failover                                    1  before failover
     2  acknowledged by the old primary, A                34  written to the new primary
     3  acknowledged by the old primary, B
     4  written to the old primary after the failover
```

Two separate things have gone wrong:

**Lost writes.** Orders 2 and 3 were confirmed to customers and never reached the replica. This is the price of asynchronous replication. How much you lose equals the lag at the moment of failure, and lag is usually highest when the system is in trouble.

**Split brain.** Order 4 was written to a server that is no longer the primary. Two servers accept writes, and their histories have separated. PostgreSQL gives the new primary a new *timeline* number, so that the histories cannot be mixed up, but it cannot merge them. Someone will have to compare rows by hand.

So a safe failover needs three things, and a script that checks "does the primary answer?" has none of them:

1. **Agreement** on who is the primary, from more than two parties. A replica that cannot reach the primary does not know which of the two has the problem.
2. **Fencing.** The old primary must be *unable* to accept writes before the new one starts: powered off, cut off from clients, or stopped by itself.
3. **A way back.** `pg_rewind` turns the old primary into a replica of the new one, and discards what only it had.

**[Common practice]** Use a tool that is built for this. Patroni keeps a leader key with an expiry time in etcd, Consul, ZooKeeper or Kubernetes. A primary that cannot renew the key steps down by itself, which provides both agreement and fencing. Managed services do something similar. Whatever you use, know its answer to two questions: how much lag does it accept in the replica that it promotes, and how do clients find the new primary?

:::note[An odd number]
Why does the new primary continue with order 34 and not with 2? For speed, sequences write their position to the log in steps of 32 values. After a failover or a crash, the new number starts after the last logged step. Gaps in sequence numbers are normal. Never derive a count from them.
:::

## Conflicts on the replica

A long report runs on the replica. On the primary, `VACUUM` removes old row versions, and the log tells the replica to do the same. But the report still needs them. The replica can delay the replay, or cancel the report. It does the first for a while and then the second:

```text
ERROR:  canceling statement due to conflict with recovery
DETAIL:  User query might have needed to see row versions that must be removed.
```

`max_standby_streaming_delay` sets how long it waits, with a default of 30 seconds. There are three choices, and each has a cost:

| Choice | Cost |
|---|---|
| Keep the delay short | Long reports are cancelled |
| Make it long | *All* replayed data is late for that time, for everyone who reads there |
| `hot_standby_feedback = on` | The replica reports its oldest snapshot, and the primary keeps the old versions. The [bloat](./05-mvcc.md) is back on the primary |

There is no fourth choice. The old versions have to stay somewhere, or the report has to end. A common solution is one replica for reports, with a long delay, and others for the application, with a short one.

## Slots and full disks

How does the primary know which part of the log a replica still needs? A **replication slot** remembers it. The primary keeps all WAL from that position on, for as long as it takes.

And that is the risk. The lab stops the replica and writes 500 MB:

```text
slot replica1: active=false, keeps 536 MB of WAL, status reserved, limit -1
the replica is back and has caught up after 7 s
```

A limit of -1 means none. If the replica never comes back, because someone deleted the server and forgot the slot, `pg_wal` grows until the disk of the *primary* is full, and then the primary stops. Set `max_slot_wal_keep_size` to something your disk can hold. PostgreSQL then gives up the slot, and the replica has to be rebuilt, which is the better of the two outcomes. Since version 18, `idle_replication_slot_timeout` can remove slots that nobody has used for some time. Alert on inactive slots in any case.

## Logical replication

Streaming copies *pages*. So the whole cluster is copied, and both sides need the same major version. **Logical replication** decodes the log into *row changes* and sends those. You can copy single tables, between different versions, into a database that has its own additional tables and indexes. It is the usual way to upgrade a major version with little downtime, and tools for change data capture such as Debezium build on it.

It copies rows and little else. The lab replicates a table into a second database:

```text
rows in the copy: 100; next id: source 100, copy 1
after adding a column on the source, rows in the copy: 100
log: logical replication target relation "public.items" is missing replicated column: "price"
after adding it to the copy too: 101
```

Two traps, both [documented](https://www.postgresql.org/docs/18/logical-replication-restrictions.html):

- **Schema changes are not copied.** Replication stops with an error, and meanwhile the slot holds back the log on the source. Add columns to the *target* first.
- **Sequences are not copied.** After switching over to the copy, the next insert gets ID 1, and fails. Set the sequences as part of the switch.

A table also needs a primary key (or `REPLICA IDENTITY`), so that updates and deletes can find their row on the other side.

## What breaks this design?

- **Replicas do not scale writes.** Each replica replays all writes. At 10× the writes, every replica is busier too, and the replay is mostly done by one process. When it cannot keep up, lag grows without limit.
- **Reads that depend on replicas.** If two replicas each handle 60% of their capacity and one fails, the other needs 120%. Plan for the loss of one.
- **Lag in bytes or in seconds?** On a quiet primary, the time since the last replayed transaction grows, although nothing is missing. Under load, bytes say little about how long it will take. Monitor both, or write a heartbeat row every second and measure its age on the replica.
- **Failure detection.** During this lab, the primary went on believing for more than a minute that a vanished replica was connected, because its process was blocked while sending to it. Setting `tcp_user_timeout` limits that.

## Experiment

```bash
cd projects/labs && go run ./08-databases/replicalab    # 35 seconds
cd 08-databases
./replication.sh     # conflict, slot, logical replication: 40 seconds
./failover.sh        # promotes the replica, then rebuilds it: 10 seconds
```

PostgreSQL 18.7, both servers in Docker on one Ryzen 7 5800U with one WDC SN530 SSD. So the network between them costs next to nothing, and they compete for the disk. The *order* of the results is meaningful. The absolute lag of your production replicas is not.

## Exercises

1. **Debugging.** Lag on a replica rises to 30 seconds every hour, stays there, and drops to zero. The load on the primary is constant. What do you suspect, and how do you confirm it?
2. **Design.** An online shop has one primary and two replicas. Decide for each of these where it reads: product page, cart, order confirmation, order history, admin report. State the acceptable age of the data.
3. **Implementation.** Write a Go function `readAfter(ctx, lsn, query)` that waits up to 50 ms for the replica to reach the LSN and then falls back to the primary. How does the client keep the LSN between two HTTP requests?
4. **Production.** Write the runbook for "the primary is unreachable" for a system *without* automatic failover. Which question has to be answered before anybody types `pg_promote()`?

## Common misconceptions

- **"Replication lag is a rare problem."** An immediate read was outdated in 99.7% of the tries, on an idle machine.
- **"Synchronous replication means that replicas are never behind."** With `on`, the data is on the replica's *disk*. Queries may not see it yet. That takes `remote_apply`.
- **"Automatic failover is always better."** A wrong failover costs data, and a delayed one costs minutes. Automate it only with fencing.
- **"Logical replication is streaming replication for single tables."** It leaves out the schema, the sequences, and much more.

## Interview perspective

"What happens when your primary dies?" The weak answer is "we fail over to the replica". A strong answer gives the lag at that moment as the amount of lost data, explains how the old primary is prevented from accepting writes, and says how clients find the new one. "How do you handle read-after-write with replicas?" is the everyday version. Have more than "read from the primary" ready.

## Solution to the prediction

**Nearly always**: 99.7% of immediate reads were outdated, although both servers are on one machine. The replica needed about 2 ms.

**Waiting for the replica's disk** reduced the throughput of a single client from 1,235 to 544 commits per second, without any network in between.

## Summary

Asynchronous replicas are slightly behind, and an immediate read shows it. Route current reads to the primary, or wait for the LSN. Synchronous replication trades commit latency and availability for confirmed commits that survive. Failover needs agreement and fencing, or you get lost writes and two primaries. Limit how much log a slot may hold, and remember that logical replication copies neither schema nor sequences.

## Further reading

- [High Availability, Load Balancing, and Replication](https://www.postgresql.org/docs/18/high-availability.html) — PostgreSQL 18 (type: documentation). Sections 26.2 and 26.4 cover this chapter.
- [Patroni documentation](https://patroni.readthedocs.io/en/latest/) — Patroni (type: documentation). Read "DCS Failsafe Mode" and "Replication modes" with the split-brain drill in mind.
- [October 21 post-incident analysis](https://github.blog/news-insights/company-news/oct21-post-incident-analysis/) — GitHub, 2018 (type: postmortem). A 43-second network partition, a failover across the continent, and 24 hours of repairing two histories.
- [Designing Data-Intensive Applications](https://dataintensive.net/), first edition, Chapter 5 — Martin Kleppmann (type: book). The guarantees behind "read your own writes" and "time does not run backward".
