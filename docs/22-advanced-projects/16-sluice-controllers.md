---
title: "The last partition got its new leader 18 seconds after the first"
sidebar_label: "P4.3: Controllers"
description: "Phase 3 of the capstone: a small Raft group that decides who leads. Why one entry should say what has happened and not what follows from it, how a broker loses its power without noticing it, why a restart needs a new epoch, and what a controller must not believe in its first seconds."
---

# The last partition got its new leader 18 seconds after the first

*This story is constructed. Its numbers are calculated from the measurement below.*

A broker dies. The controllers notice it after two seconds, as they should. Then they begin to repair: for each partition that the broker led, they choose a new leader, write that into their log, wait until a majority has it on the disk, and take the next one.

An entry takes 1.8 milliseconds. That's good for three disks. The dead broker led 10,000 partitions.

The first partition has a new leader after 2.0 seconds. The last one waits for 20. In between, there's no error, no alarm, and no overloaded machine. There's only a loop in which somebody waits for each step before beginning the next.

Before you build it better, look at what the 10,000 entries say. "Partition 1 goes from broker 3 to broker 4. Partition 2 goes from 3 to 5. Partition 3 …" They all say the same thing: **broker 3 is dead.** Everything else can be worked out.

:::tip[Predict first]
(a) The controllers propose all 10,000 entries at once instead of one after the other. How long does it take then? (b) A leader is cut off from the others and doesn't know that it's been replaced. A producer still reaches it, and sends a record. What prevents this record from being confirmed? Is it a clock? (c) A broker is restarted within 300 ms, faster than the timeout. Nobody has noticed anything. Does anything have to happen?
:::

## What do the controllers know?

Little, and that's their strength. Per partition four things, and per broker two:

```go
type partition struct {
    copies []int // never changes
    leader int
    epoch  int   // rises with every new leader
    inSync []int // the list
    rev    int   // rises with every change at all
}
type brokerState struct {
    alive bool
    life  uint64 // a random number, new at each start
}
```

Then the groups and bookmarks from [phase 2](./15-sluice-consumers.md#where-do-bookmarks-live). All of this is a state machine behind your Raft from [P3.2](../13-consensus-and-coordination/13-project-raft.md): commands go in as entries, and every controller applies them in the same order.

**Every broker reads this log**, and not only the controllers. So there's no message "you're the leader now" that could get lost, arrive twice, or be overtaken by a newer one. A broker that was away reads what it has missed. That's the idea of [KIP-500](https://cwiki.apache.org/confluence/display/KAFKA/KIP-500%3A+Replace+ZooKeeper+with+a+Self-Managed+Metadata+Quorum), where Kafka replaced exactly those messages. The position in this log is the **version** of the metadata, and `Describe` returns it. Two brokers with the same version know the same thing. That's G6, and the bench compares every answer.

## Milestone 3a: facts instead of consequences

`takeoverlab` has three controllers with etcd's Raft library and real files. A broker that led a tenth of all partitions dies:

| | To move | Time | `Sync` calls per controller | Bytes in the log |
|---|---:|---:|---:|---:|
| one entry per partition, one after the other | 1,000 | **1,760–2,310 ms** | 1,000 | 46,875 |
| one entry per partition, all at once | 1,000 | 6–7 ms | 1 | 46,875 |
| one entry: "broker 0 is dead" | 1,000 | 2 ms | 1 | **11** |
| one entry per partition, all at once | 10,000 | **25–32 ms** | 1 | 469,875 |
| one entry: "broker 0 is dead" | 10,000 | **2 ms** | 1 | 11 |

*(Measured: Ryzen 7 5800U, NVMe with ext4, Linux 6.8, Go 1.26.6, etcd-raft 3.7.0, on mains power, the range of five runs. All three controllers in one process, without a network, and their disks one after the other.)*

The big step is from line 1 to line 2: at least 250 times, just because nobody waits in between. It's group commit once more. From line 2 to line 3 you gain at most 30 milliseconds, after a timeout of two seconds. Nobody will notice that.

So speed isn't the reason for facts. These are:

- **A fact is complete or not there at all.** With 10,000 entries, the controllers' leader may die after 6,000. The next one has to find out where the work stopped. With one entry, there's no "in between".
- **There's one place for the rule.** "Who's next?" is a function of the state, called while the entry is applied. You can test it without Raft, without time, and with random input.
- **The log can be read by people.** "03:12:07 broker 3 is dead." That's a history of your cluster.

It has one price, and it's a real one: **every controller has to calculate the same.** No clock, no chance, no map in Go's order. And no *new version of the rule* on only one of them. If you improve `elect` and update the controllers one after the other, they have different states for an hour, with the same log. Kafka's controllers write the consequences into the log, one record per partition ([KIP-631](https://cwiki.apache.org/confluence/display/KAFKA/KIP-631%3A+The+Quorum-based+Kafka+Controller)), and don't have this problem.

Decide yourself, and write it down. If you take facts, put a number into each entry that says which rules it's meant for. You'll need it in phase 8.

## Milestone 3b: who's dead?

Each broker sends a sign of life to all controllers every 100 ms. **Only the leader of the controllers judges**, and its judgement is only valid once it's in the log.

Before that rule, imagine the other one: everybody decides for themselves whom they haven't heard for two seconds. With a network that's cut in one direction, A thinks that B is dead, and B thinks that everything's fine. Two brokers, two opinions, two leaders. The bench has it as the planted error "each broker has its own opinion".

Three details:

**A new judge knows nothing.** When a controller becomes the leader, it may not have heard any signs of life for a while, because it was cut off itself. If it judges at once, it declares half of the cluster dead. So its clock for everybody starts at the moment in which it became the leader. That costs one more timeout in the worst case. Write this into the calculation for G7.

**"Dead" belongs to a life.** The entry isn't "broker 3 is dead" but "broker 3, life `9f2c…`, is dead". If broker 3 has started again in the meantime, the entry comes too late, and nothing happens.

**An election mustn't be easy.** A broker that hears nobody, but can be heard, would start one election after the other and disturb the healthy ones. Raft's answer is the preliminary vote ([Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md)): whoever hears the leader doesn't vote for anybody else. The level `controller` cuts connections in one direction, so you'll find out whether your Raft can do it.

## Milestone 3c: the epoch

The leader of partition 7 is cut off from the other brokers, but not from the clients. The controllers have a new leader for its partition. It doesn't know that. A producer sends a record. Who stops it?

**Nobody has to.** Look at what a confirmation needs: everybody on the list has it on the disk. The old leader learns that from the questions of its followers, "give me everything from 512 on, in epoch 4". But the followers have read in the log of the controllers that this is epoch 5 now, with another leader. They ask *there*. In epoch 4, nobody asks any more. So the high watermark in the old leader stands still for ever, and the producer gets `ErrMaybe`.

There's no clock in this argument, and no assumption about how fast anything is. A [lease](../13-consensus-and-coordination/10-locks-and-leases.md) needs both. That's the beauty of numbers: a token that's compared at the right place does the work of a promise about time.

But only if everybody follows three rules:

1. **Every message between brokers carries the epoch**, and whoever receives one with another epoch ignores it. *Another*, not only an older one: if a message comes from epoch 6 and I'm in 5, I don't know yet who leads. The other one will ask again.
2. **Every new leader has a new epoch.** Also if it's the same broker as before.
3. **Every restart of the leader is a new leader.**

The third rule answers question (c). A leader dies and is back after 300 ms. Nobody has missed it, and it still leads according to the log. Yet it isn't the same any more: **it has forgotten what it has promised.** Its high watermark was in its memory. Now it's back at 0, and the question "does this copy have everything that's final, so that it may be on the list?" gets a wrong "yes" from the leader itself.

(If your leader sends records to the followers *before* its own `Sync`, it's even worse. Then its log may be shorter than theirs after a power failure, and it gives out the same offsets a second time, for other records, in the same epoch.)

That's why each sign of life contains the random number of this life. If the controllers see a new one, this broker's partitions get a new epoch, or better: another leader. It's three lines, and it's [one of the two errors](./17-sluice-replication.md#what-4000-runs-didnt-find) that the bench doesn't find in 4,000 runs.

**And reading?** The old leader still has everything that was final, and a client that can reach it may read that. It's true, but old. We allow it: G2 promises that what you see is final, and not that it's the newest. If you need the newest, the leader has to ask a majority first, or trust a clock ([Module 13](../13-consensus-and-coordination/06-raft-clients-and-reads.md)). Put that sentence into `DESIGN.md`, because somebody will ask.

## Milestone 3d: who's next?

```go
// The first in the order of the copies that's alive and on the list.
// One that has just been restarted only if there's nobody else.
func elect(p *partition, alive map[int]bool, restarted int) int
```

If there's nobody: leader 0, and the partition stands still. That's a decision, not a failure. [Chapter 17](./17-sluice-replication.md) explains why somebody who isn't on the list may *never* be taken, and what that costs.

If the copies are spread well, the partitions of a dead broker go to *different* others. The simplest distribution, copies on brokers `p`, `p+1` and `p+2`, sends all of them to the same neighbour, and that one has twice the work from this minute on. That's fine for the bench. For your measurements, mix them.

## Finished when

- `controller` passes with 5,000 seeds. There are no records in this level, only decisions
- the bookmarks from phase 2 go through the controllers' log, and `consumers` still passes
- with three processes, 1,000 partitions, and `kill -9` for one of them, everything has a leader one second after the timeout
- the log of the controllers doesn't grow for ever. With 10,000 bookmarks per second of 50 bytes, it would be 43 GB per day. That's what [snapshots](../13-consensus-and-coordination/05-raft-snapshots-and-membership.md) are for

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/takeoverlab -dir ~   # 3 s
```

1. Let the *leader* of the controllers propose in portions of 100 instead of all at once. Predict the time for 10,000 partitions.
2. The three disks work one after the other in this lab. What would be the time per entry if two followers wrote at the same time as the leader? Which part of Raft allows that? ([Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md))
3. With your three real processes: `kill -STOP` for the leader of the controllers *and* of partition 7, for five seconds, then `kill -CONT`. Write down every message that it sends in the first 100 ms after waking up. Which of them would be dangerous without an epoch?

## Exercises

1. **Reasoning.** "The controllers' leader applies its own entry at once, before a majority has it. It saves 2 ms, and it's the leader anyway." Construct the story in which partition 7 has two leaders in epoch 5.
2. **Design.** After a broker returns, it leads nothing any more, and the others do its work. When, and how, should it get its partitions back? What mustn't happen at 9 o'clock on Monday?
3. **Debugging.** All five brokers show version 80,412 in `Describe`. On four of them, partition 3 is led by 2, and on one by 5. How's that possible, and what do you do first?
4. **Decision.** Should every broker be a controller, or only three of twenty?

<details>
<summary>Solutions</summary>

1. Controller 1 leads and applies "broker 3 is dead": partition 7 is
   led by 4 in epoch 5. Broker 4 runs in the same process, hears it
   at once, and leads. The entry hasn't reached anybody. 1 is cut
   off. 2 is elected, knows nothing of it, and decides later: broker
   3 is dead, and 4 is silent as well, so 5 leads. That's epoch 5
   again. Two leaders with the same number, and no comparison can
   tell them apart. Only what's committed has happened.
2. When it's on all lists again and has been stable for a few
   minutes. Then in small portions, for example ten partitions per
   second: each change means a new epoch, `Moved` for all clients of
   this partition, and a pause of some milliseconds. All at once
   would be a small outage, made by yourself. On Monday at 9, not at
   all. It's not a repair, only tidying up.
3. The same log, different results. So somebody calculates
   differently: another version of the program, a map in Go's order,
   a clock. First stop the odd one, because it might lead something.
   Then compare the versions of the programs. And then add a check:
   each controller writes a hash of its state into its answer every
   1,000 entries, so that it's noticed next time in seconds.
4. Three (or five). Each additional controller makes entries slower
   and elections harder, and makes nothing safer from five on. The
   other 17 read the log, but they don't vote. For three to five
   brokers, as in this project, everybody may do both. But then a
   heavy load on a broker also delays its signs of life as a
   controller. That's why large clusters separate them.

</details>

## Common misconceptions

- **"The old leader has to be told to stop."** It doesn't matter whether it knows. It can't do any harm if nobody listens.
- **"Epochs are for elections."** They're for *messages*. Every message that was sent under old conditions has to be recognizable.
- **"A quick restart is harmless."** It's the most dangerous one, because nobody notices it.
- **"Consensus is slow, so we use it rarely."** One entry is slow. Ten thousand at once cost about 30 ms.

## What breaks this design?

- **The controllers lose their majority.** Everything that's running goes on. But the next dead broker isn't replaced, no list gets shorter, no bookmark can be confirmed. Bookmarks in the controllers have made this case worse. That belongs in your record of the decision.
- **A broker that dies every 30 seconds.** Each time, thousands of partitions get new epochs, twice. A rule against it: whoever has died three times in ten minutes isn't given anything to lead for an hour.
- **A timeout that's too short.** A `Sync` that takes two seconds looks like death. If the load rises because of the takeover, the next disk gets slow, and the next broker "dies". You know this [chain](../17-reliability/index.md).

## Interview perspective

"What happens if the old leader doesn't notice that it's been replaced?" is the question that separates people who've read about it from people who've built it. The usual answer is a lease. Give the better one: nothing happens, because a confirmation needs the others, and they ask with a new number. Then add the case that nobody thinks of: the leader that's back after 300 ms, before anybody has missed it, with an empty memory. If you can say why this one needs a new epoch, the interviewer will stop reading from the list.

## Solution to the prediction

(a) **About 30 ms.** With a single entry that states the fact, 2 ms. (b) **The epoch.** Its followers ask the new leader, so the high watermark of the old one never moves again. No clock is needed. (c) **Yes, a new epoch.** It has forgotten what it has already confirmed, and nobody else can know that.

## Summary

- The controllers know who's alive, who leads, and who's on the list. Everything goes through one log, and all brokers read it.
- Write facts, or consequences all at once. Never one after the other.
- One judge, and a judgement counts when it's in the log. A new judge begins with an empty clock.
- The epoch stops an old leader without a clock, if every message carries it.
- A restart is a new leader.

## Further reading

- [KIP-631: The Quorum-based Kafka Controller](https://cwiki.apache.org/confluence/display/KAFKA/KIP-631%3A+The+Quorum-based+Kafka+Controller) (type: design document). Look for "fenced": a broker that's registered and still may not do anything. You need this state, too, for a broker that's reading its files.
- [Why Replace ZooKeeper with Kafka Raft](https://www.confluent.io/blog/why-replace-zookeeper-with-kafka-raft-the-log-of-all-logs/) — Confluent (type: engineering blog). What a takeover cost when the new controller had to load everything first.
- [Module 13: Locks and leases](../13-consensus-and-coordination/10-locks-and-leases.md) (type: chapter in this book). The same number with another name, for storage that has to check it.
