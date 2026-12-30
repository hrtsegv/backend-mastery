---
title: "Three copies, a confirmation, and 1,178 lost records"
sidebar_label: Replication in the broker
description: "What a confirmation from a broker really means. In-sync replicas, the high watermark and the leader epoch, five ways to kill the leader of a real Kafka partition, what fsync would cost, and why the same setting is safe in one failure and useless in another."
---

# Three copies, a confirmation, and 1,178 lost records

*This story is constructed. The effect is measured below.*

A cluster has three brokers, every topic has three copies, and `min.insync.replicas` is 2. In the architecture document it says: "Tolerates the failure of one broker without data loss."

One broker fails. Afterwards the support finds orders that the shop has recorded as "confirmed by Kafka" and that aren't in any topic.

The reason is a line in the configuration of *one* producer. Somebody copied it from an article about performance years ago: `acks=1`.

:::tip[Predict first]
All followers are two seconds behind, and the leader is killed. How many confirmed records are missing with `acks=1`, and how many with `acks=all`? Second question: with `acks=all`, three brokers have confirmed a record. A second later, the power fails in the whole data centre. Is the record safe?
:::

## Leader, followers, and who counts

Every partition has its own leader. Producers write to it, and the other copies, the **followers**, fetch from it, with the same request that a consumer uses. A broker with 1,000 partitions is the leader for some and a follower for others.

The leader keeps a list of those who keep up, the **in-sync replicas** (ISR). It contains the leader itself and every follower that was at the end of the log at some time in the last 30 seconds (`replica.lag.time.max.ms`). Who falls behind is removed from the list, and who catches up is added again.

This list is the difference between Kafka and Raft ([Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md)):

| | Raft | Kafka |
|---|---|---|
| Final when | a majority has it | **all** in the ISR have it |
| Copies needed to survive *f* failures | 2*f* + 1 | *f* + 1 |
| A slow follower | is ignored | slows everybody down, until it's removed |
| Who may become leader | whose log is as new as those of a majority | anyone from the ISR |
| Who decides | the members themselves | the **controller**, a small Raft group of its own |

So Kafka doesn't avoid consensus. It uses it for *one small thing*: the question of who is in the ISR and who leads. The large amounts of data go past it. That's the pattern "consensus for the configuration, something cheaper for the data", which you know from [Module 13](../13-consensus-and-coordination/07-consensus-in-production.md).

### The high watermark

The leader knows how far each member of the ISR has got. The smallest of these positions is the **high watermark**. Everything before it is on all in-sync replicas.

```text
offset            100  101  102  103  104  105
leader             x    x    x    x    x    x
follower, ISR      x    x    x    x
follower, ISR      x    x    x    x    x
                                   ▲
                      high watermark = 104: up to 103, all have it
```

**[Guaranteed]** Consumers only get records before the high watermark. Otherwise a consumer could handle a record that disappears with the leader a moment later. So a slow follower also delays the *consumers*, not only the producers with `acks=all`.

## What does "confirmed" mean?

The producer chooses:

- **`acks=0`**: the record has been handed to the network. There's no answer.
- **`acks=1`**: the leader has written it.
- **`acks=all`**: every member of the ISR has written it. That's been the default since Kafka 3.0.

`ackslab` measures the price on three brokers. All of them are on the same computer, so there's almost no network:

| | p50 | p99 | Records/s, as fast as possible |
|---|---:|---:|---:|
| `acks=0` | 0.04 ms | 0.12 ms | 249,211 |
| `acks=1` | 0.58 ms | 0.83 ms | 226,361 |
| `acks=all` | 1.99 ms | 4.54 ms | 141,196 |
| `acks=all`, with `fsync` for every batch | 5.26 ms | 10.21 ms | 61,477 |

(1 KB per record, no compression, median of three rounds. The left columns send one record at a time.)

`acks=all` costs an additional way to the followers. Between data centres of one region, that's one or two milliseconds more. For almost every business event, this is nothing. For it you get the difference that comes next.

## Killing the leader

The second part writes about 1,000 records per second, brings the followers into a certain state, and then kills the leader with `SIGKILL`. Afterwards it compares: which *confirmed* records are missing from the topic?

| | Confirmed | Missing | Longest pause |
|---|---:|---:|---:|
| 1. `acks=1`, followers 2 s behind | 7,566 | **1,178** | 10.1 s |
| 2. `acks=all`, `min.insync=2`, followers 2 s behind | 6,817 | **0** | 13.6 s |
| 3. `acks=all`, `min.insync=1`, followers gone | 9,586 | **0** | 37.4 s, only with the old leader |
| 4. the same, with unclean election | 15,999 | **7,930** | 21.0 s |
| 5. `acks=all`, `min.insync=2`, followers gone | 12,647 | **0** | 33.3 s, writes refused |

Line by line:

**1.** The followers were stopped for two seconds, so they were behind, but still in the ISR: 30 seconds are allowed. The leader confirmed alone. Then it died, and one of the followers became the leader, *legitimately*. Whatever it didn't have was gone: 1,178 records. Later the old leader comes back, sees that somebody else leads, and **cuts off its own additional records**. For a moment, they still existed on its disk.

**2.** The same failure, a different setting. While the followers stood still, nothing was confirmed. The producer noticed that and waited. Nothing is missing. This is the line that the architecture document described.

**3.** Both followers were stopped properly, for maintenance. The ISR contains *only the leader*. `acks=all` now means "all one". When it dies too, there's nobody who may take over. The partition stands still until exactly this broker comes back. Nothing is missing, because it brought its log with it.

**4.** The same, but `unclean.leader.election.enable=true` allows a broker that *isn't* in the ISR to become the leader. The partition is available again sooner. **7,930 confirmed records are gone**, half of them all. (How many depends on how far behind the new leader was: in a later run, it was a quarter.)

**5.** With `min.insync.replicas=2`, the leader refuses writes as soon as it's alone. The producer gets an error and knows it.

How much is lost in line 1 depends on how far behind the followers are. Here it was two seconds on purpose. In a healthy cluster, it's a few milliseconds, that is a handful of records per partition. That's why this setting goes unnoticed for years.

(In this lab, each broker is a controller too. In lines 3 to 5, stopping two of three also took away the controllers' majority, which makes the pauses longer than in a cluster with controllers of its own. 9 seconds of each pause are `broker.session.timeout.ms`: for so long, the controller waits before it considers a broker dead.)

## Three settings, one promise

**[Common practice]** The usual combination is **3 copies, `min.insync.replicas=2`, `acks=all`**. If one broker fails, everything goes on. If two fail, writes are refused, and what was confirmed is on at least two brokers, so it's safe as long as one of them comes back.

- `min.insync.replicas` without `acks=all` has **no effect**. It's checked only when a producer asks for all. That's the mistake in the story.
- `acks=all` without `min.insync.replicas` (the default is **1**) means "all who are there", and in the worst case that's one.
- `min.insync.replicas=3` with three copies: every restart of a broker stops all writes.

So the promise needs the topic *and* the producer. If the topic belongs to one team and the producer to another, nobody checks both. Ask the cluster: a producer that writes with `acks=1` can't be recognized from the topic, only from its own configuration.

### Unclean election: when?

The default is `false`, and for orders and payments it stays that way. There are topics for which old data are worthless and being able to write is everything: metrics, positions of vehicles. There, `true` can be right. Decide per topic, and in writing. In an outage at night, "just switch it on, then it'll run again" is a tempting sentence, and it means: "we give up confirmed data."

### The last one standing

There's a hole in line 3 that was only closed recently. Suppose the ISR shrinks to one broker, and this one loses *power*. When it comes back, the last records are missing from its disk (more on this below), but it's the only one in the list, so it becomes the leader. The others, which might still have these records, follow it and cut them off.

**[Implementation detail]** Since Kafka 4.1, new clusters have **eligible leader replicas** switched on ([KIP-966](https://cwiki.apache.org/confluence/display/KAFKA/KIP-966%3A+Eligible+Leader+Replicas)). If the ISR falls below `min.insync.replicas`, the high watermark no longer advances, and the controller remembers those who have just left: they have everything that was confirmed. They may become leader later. You can see it with the lab cluster, for a topic with `min.insync.replicas=3` and one stopped broker:

```text
Leader: 1   Replicas: 1,2,3   Isr: 1,2   Elr: 3
```

Clusters that have been upgraded from older versions have to switch it on themselves.

## Confirmed doesn't mean "on the disk"

Now to the second question from the beginning. With `acks=all`, three brokers have written the record. Where? **Into the page cache**, the memory of the operating system. Kafka doesn't call `fsync` before confirming ([Module 7](../07-storage-engines/02-durability-protocols.md)).

This is on purpose, and the [documentation](https://kafka.apache.org/44/design/design/) gives reasons: `fsync` for every write would be slower by "two to three orders of magnitude", and a disk can fail anyway. The protection is supposed to come from the *copies*. A broker that comes back after a crash isn't believed: it has to get everything from the leader again before it counts.

This is a good argument for failures that are **independent**. If a process crashes (as in the experiment), nothing is lost anyway, since the page cache belongs to the operating system. If a machine loses power, two others have the record.

It isn't an argument for a failure that hits **all at once**: the power in the data centre, a faulty kernel update that is rolled out everywhere, three virtual machines on the same host. Then the last seconds of all partitions are gone, although everything was confirmed by all.

What does `fsync` cost? The last line of the first table shows it: 5.26 ms instead of 1.99, and less than half of the throughput. That's not "two to three orders of magnitude", because many records share one `fsync` here, on an NVMe disk, with *one* partition. With 1,000 partitions, each needs its own.

Better than `fsync`: put the copies into different **failure domains**. With `broker.rack`, Kafka distributes the copies over racks or availability zones. Without this setting, all three may be in the same rack.

### The others do it differently

| | What a confirmation means by default |
|---|---|
| Kafka 4.4 | in the memory of all in-sync replicas |
| RabbitMQ 4.4, quorum queue | on the *disks* of a majority |
| NATS 2.15, JetStream, 3 copies | in the memory of a majority. `fsync` every **two minutes** |
| PostgreSQL 18 | on the disk of one server. With a synchronous standby, on two |
| Amazon SQS | on several servers in several zones, according to Amazon |

**[Implementation detail]** For NATS, [Jepsen measured in version 2.12.1](https://jepsen.io/analyses/nats-2.12.1) what this means: after simulated power failures, 131,418 of 930,005 confirmed messages were missing. With `sync_interval: always`, NATS writes before it confirms, and it's slower. None of these is "wrong". But "durable" is the same word in all five documentations and means five different things.

## The leader epoch

When a leader dies and a new one takes over, the logs of the old one and of the others may differ. Who is right, and from which point on?

Every change of the leader raises a number, the **leader epoch**. It's Raft's term under another name. It's in every batch in the log. A broker that comes back asks the leader: "My last epoch is 8. Where did it end for you?" The answer is "at 62,380", and it cuts off everything after that.

Before 2017, a broker used its own high watermark for this. But a follower learns the high watermark *later* than the leader, one request later. With two crashes in the right order, this lost confirmed records or left two logs that were *different* at the same offset. [KIP-101](https://cwiki.apache.org/confluence/display/KAFKA/KIP-101+-+Alter+Replication+Protocol+to+use+Leader+Epoch+rather+than+High+Watermark+for+Truncation) draws both sequences. It's a good example of the kind of error from [Module 13](../13-consensus-and-coordination/04-raft-safety.md): a protocol that had worked for years, and a counterexample with four steps. In the [capstone](../22-advanced-projects/17-sluice-replication.md), a small program finds it, and eight more, by trying all orders.

The epoch also protects against an old leader that doesn't know yet that it has been replaced. Requests contain the epoch, and whoever has an old one is refused.

For you, the epoch is a tool in an investigation: if the event at an offset isn't the one that the producer had confirmed, the epoch at this point tells you that there was a change of leader.

## What breaks this design?

- **A slow disk in one broker.** It stays in the ISR (30 seconds are allowed!) and slows down every `acks=all` for all partitions of which it holds a copy. Watch the p99 of the producers, not only whether all copies are in sync.
- **Maintenance without waiting.** One broker is restarted, then the next one, before the first has caught up. Between them, `min.insync.replicas` isn't reached. Wait for "no partitions with missing copies" after each.
- **All leaders on one broker.** After a restart, the others have taken over, and it doesn't lead anything any more. The load is uneven until the leaders are distributed again.
- **A full disk.** The broker stops, and its partitions go to the others. They now have less space than before, too.
- **Compaction and retention work per copy.** If a broker was gone for longer than the retention, it starts again from an empty log and copies everything. That costs the network of the others.
- **A second data centre by replication between clusters.** It's asynchronous. What was confirmed here isn't there yet, and offsets are different there ([Module 12](../12-replication-and-consistency/10-geo-replication.md)).

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
go run ./14-messaging/ackslab      # 4 minutes
```

The lab stops and kills its own containers. While it's running, watch the ISR in a second terminal:

```bash
watch -n 1 'docker exec bem-messaging-k2-1 /opt/kafka/bin/kafka-topics.sh \
  --bootstrap-server localhost:19092 --describe --topic acks'
```

Then change the pause of the followers from 2 seconds to 200 ms. Predict the number of missing records in line 1. After that, a case that isn't in the table: `acks=all`, `min.insync=2`, and `replica.lag.time.max.ms` at 1 second instead of 30. Which line changes, and in which direction?

## Exercises

1. **By hand.** Leader L and followers F1 and F2, all in the ISR. L has offsets up to 110, F1 up to 108, F2 up to 105. Where is the high watermark? Which records has a producer with `acks=all` been confirmed? L dies, and F2 becomes the leader. What happens to 106 to 110, on F1 and on L? Whose confirmations are affected?
2. **Calculation.** 200 partitions with 50 records per second each on one broker, followers 20 ms behind on average. How many records are lost when the broker dies, if all producers use `acks=1`? How would you explain this number to somebody who has to decide?
3. **Design.** Two data centres, 100 km apart, and a third small one. How do you distribute 3 or 4 copies, and which `min.insync.replicas` do you set, so that the failure of one data centre loses nothing and writes remain possible? What does that cost per write?
4. **Production.** List the values of `acks` of all producers that write to your most important topic, and `min.insync.replicas` of the topic. How long did it take to find out?

## Common misconceptions

- **"Three copies mean that nothing gets lost."** Copies protect what they've already received. The confirmation decides whether that has been waited for.
- **"`acks=all` waits for all copies."** For all in the ISR. That can be one.
- **"`min.insync.replicas=2` protects my topic."** Only from producers that use `acks=all`.
- **"Confirmed means that it's on a disk."** With Kafka and NATS, by default, it doesn't.

## Interview perspective

"How do you configure Kafka so that no messages are lost?" Three settings are expected: 3 copies, `min.insync.replicas=2`, `acks=all`. Good candidates explain how each one is useless without the others. Very good ones name the remaining risk without being asked: all brokers lose power at the same time, and the confirmation was only in memory. The follow-up question is often "why doesn't Kafka use a majority like Raft?" Answer with the table: fewer copies for the same number of failures, paid for with a slow follower that holds up everybody, and with a controller that needs consensus itself.

## Solution to the prediction

With `acks=1`, 1,178 of 7,566 in the experiment: all that was written during the two seconds and that no follower had. With `acks=all`, none: during this time, nothing was confirmed.

Not necessarily. Kafka confirms before the data has been forced to the disk. If all three machines lose power at the same moment, the last records are gone. Different racks or availability zones protect against that, or `fsync` before every confirmation, which more than halved the throughput here.

## Summary

Each partition has a leader and a list of replicas that keep up. A record is final when all on this list have it, and consumers only see it from then on. What a producer gets confirmed is its own decision: with `acks=1`, records disappear that only the leader had, although the topic has three copies. `min.insync.replicas` keeps the list from shrinking to one, but it only applies to `acks=all`. An unclean election exchanges confirmed data for availability. The leader epoch determines what a returning broker has to cut off. And "confirmed" means "in the memory of several machines" in Kafka, so the copies must be in places that don't fail together.

## Further reading

- [Design: replication](https://kafka.apache.org/44/design/design/) — Apache Kafka (type: documentation). With the comparison between the ISR and majorities, and a section with the title "What if they all die?".
- [KIP-966: Eligible leader replicas](https://cwiki.apache.org/confluence/display/KAFKA/KIP-966%3A+Eligible+Leader+Replicas) — Apache Kafka (type: design document). The last one standing, with the sequence of events.
- [Jepsen: NATS 2.12.1](https://jepsen.io/analyses/nats-2.12.1) — Kyle Kingsbury, 2025 (type: analysis). What delayed `fsync` means in practice, with numbers.
