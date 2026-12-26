---
title: "Two of three is not enough"
sidebar_label: Quorums
description: "The formula W + R > N promises that a read meets the last write. It keeps this promise, and the result still isn't linearizable: three small histories that show why, two repairs, sloppy quorums that return old data in half of the reads, and hash trees that find ten differences among a million records."
---

# Two of three is not enough

The documentation of the team says: "N = 3, W = 2, R = 2. Since W + R > N, our reads are strongly consistent." On a Tuesday, a write fails with a timeout. The next read returns the new value, and the one after it returns the old value. For an hour, the value flickers, and then it is stable again, for reasons that nobody can explain.

The formula is correct. It just doesn't say what people read into it.

:::tip[Predict first]
Three copies, no leader, W = 2 and R = 2. The newer timestamp wins. Name a sequence of events in which a client first reads the new value and *then* the old one. (There is one with a client that dies in the middle of a write, and one in which nothing fails at all.) And what happens if the clocks of the writers differ by 5 ms?
:::

## Without a leader

You know the basic idea from [Module 08](../08-databases/14-nosql-access-patterns.md). Every copy accepts writes. The client, or a coordinator on its behalf, sends each request to all N copies and waits for W or R answers. If W + R > N, the two groups share at least one copy.

What does this buy? `quorumlab` measures how often a read misses a *confirmed* write, depending on the time that has passed. Messages take about half a millisecond, and 2% of them up to 20 ms:

| | at once | after 1 ms | after 5 ms | after 20 ms | Write p99 | Read p99 |
|---|---:|---:|---:|---:|---:|---:|
| W = 1, R = 1 | 8.1% | 2.1% | 1.5% | 0.001% | 1.3 ms | 1.3 ms |
| W = 2, R = 1 | 3.8% | 1.8% | 1.3% | 0.001% | 2.1 ms | 1.3 ms |
| W = 1, R = 2 | 0.4% | 0.04% | 0.02% | 0% | 1.3 ms | 2.1 ms |
| **W = 2, R = 2** | **0** | **0** | **0** | **0** | 2.1 ms | 2.1 ms |
| W = 3, R = 1 | 0 | 0 | 0 | 0 | **19.4 ms** | 1.3 ms |

The formula holds: with W + R > N, no confirmed write is missed. You also see why W = 3 is unpopular. It waits for the slowest copy, and one that is down stops everything.

The first line deserves some respect as well. Even with the weakest setting, 98% of the reads are current after one millisecond. "Eventually" is often very soon. The rest depends on the slowest messages, not on the average ones.

## Three ways to go back in time

The formula speaks about *confirmed* writes. It says nothing about those that are running, have failed, or were given a wrong timestamp. The lab lets three clients work on one key and checks 20,000 histories per variant as in the [last but one chapter](./05-linearizability.md):

| W = 2, R = 2, and ... | Histories that one copy can't explain |
|---|---:|
| nothing else | 0.03% |
| 10% of the writers die half-way | **2.7%** |
| the clocks of the clients are wrong by up to 5 ms | **27.9%** |

For each variant, it prints the smallest example. These three are worth more than the percentages.

**One: the write is still running.**

```text
A            [w x=4                                                     ]
B  [w x=3             ]          [r x=4   ]          [r x=3   ]
```

A's write has reached one copy. B's first read asks this one and sees 4. B's second read asks the other two, which still have 3. Nothing has failed. This is the rare case, 0.03%.

**Two: the writer has died.**

```text
C'  [w x=1                     ?
A            [r x=1   ]          [r x=0   ]
```

This is the Tuesday. The write reached *one* copy, and then the client gave up. The value isn't confirmed, and it isn't gone. Each read asks two of three copies at random, and sees it, or not. It flickers until the copies are synchronized for some other reason.

**Three: the clocks disagree.**

```text
C  [w x=2   ]
B                      [w x=3   ]          [r x=2   ]
```

B writes 3, gets a confirmation from two copies, and then reads 2. C's clock is a few milliseconds ahead, so 2 has the newer timestamp, and 3 has *lost* at the moment it was written. The store has confirmed a write that will never be visible. This isn't rare at all.

## Two repairs

**Reads write back.** Before a read returns a value that not all of its answers contained, it stores this value on W copies. Only then does it answer. So whoever comes afterwards will see it. This is called **read repair**, more precisely the *blocking* kind. In its background form, it only cleans up and guarantees nothing.

**Writes ask first.** Instead of looking at the clock, a write first asks a majority for the highest version, adds one, and then writes. The order no longer depends on clocks.

| W = 2, R = 2, 10% of the writers die, and ... | Impossible histories |
|---|---:|
| reads write back | **0** |
| reads write back, clocks wrong by up to 5 ms | 22.1% |
| reads write back, clocks wrong, writes ask first | **0** |

With both, the register is linearizable, even if clients die and clocks lie. The method has been known since 1995 by the names of its authors: ABD, after Attiya, Bar-Noy and Dolev. The price is a second round trip for each write, and sometimes for a read. That is where the 180 ms in [Module 11](../11-distributed-foundations/09-cap-and-pacelc.md) came from.

What do products do? **[Implementation detail — Cassandra 5.0]** `read_repair` is set to `BLOCKING` by default, and the documentation promises [*monotonic quorum reads*](https://cassandra.apache.org/doc/5.0/cassandra/managing/operating/read_repair.html): a second quorum read never returns something older than the first. That repairs examples one and two. The timestamps still come from clocks, so example three remains. For a condition ("only if it is still free"), there are separate operations that run a real agreement protocol.

And even the perfect register has a limit. It can read and write. It can't "read, decide and write" in one step. For this, you need consensus, which is [Module 13](../13-consensus-and-coordination/01-the-consensus-problem.md).

## The sloppy version

What if two of the three owners of a key can't be reached? A strict quorum refuses. Dynamo wanted to accept everything, since Amazon's shopping cart should never refuse an item. So it uses a **sloppy quorum**: it takes the next servers on the ring as a replacement. These store the value with a note, "this belongs to server 1", and deliver it later. The note is called a **hint**, and the delivery **hinted handoff**.

The lab cuts five servers into two and three for one minute. The clients are on both sides:

| | Refused during the cut | Old reads | Old in the 10 s after the repair |
|---|---:|---:|---:|
| strict: only the three owners | **50.2%** | 0% | 0% |
| sloppy: others help out | 0% | **49.5%** | 2.1% |

Half refused, or half old. It is the same choice as always. But the sloppy version still calls itself W = 2, R = 2, and **the formula no longer applies**: the two that were written and the two that are read may have nothing in common. In Riak, for example, this was the default. So with a product of this kind, ask whether its quorum is strict. In Cassandra, it is: a hint doesn't count towards `QUORUM`, only towards the special level `ANY`.

Hints also don't replace a repair. **[Implementation detail — Cassandra 5.0]** They are collected for [three hours](https://cassandra.apache.org/doc/5.0/cassandra/managing/operating/hints.html) by default. If a server is away for longer, the rest is missing until somebody compares the data.

## Finding the differences

Two copies have a million records each and differ in a few. How do you find these few without sending everything? A list of all keys with a hash each would be 32 MB.

A **hash tree** (Merkle tree) divides the keys into ranges. Each leaf is a hash over one range, and each node above is a hash of its two children. If the roots are equal, everything is equal. If not, you go down only where something is different:

| Different records | Ranges | Hashes compared | Sent for the tree | Sent for records | Really needed |
|---:|---:|---:|---:|---:|---:|
| 0 | any number | **1** | 16 bytes | 0 | 0 |
| 10 | 1,024 | 129 | 2 kB | 2.1 MB | 2 kB |
| 10 | 32,768 | 229 | 4 kB | 67 kB | 2 kB |
| 10 | 1,048,576 | 329 | 5 kB | 4 kB | 2 kB |
| 1,000 | 32,768 | 10,361 | 166 kB | 6.7 MB | 0.2 MB |
| 50,000 | 32,768 | 63,947 | 1 MB | **171 MB** | 11 MB |

The comparison itself is nearly free. The expensive part is that a leaf only says "something in this range is different", and then *all records of the range* are sent. With 50,000 differences spread over 32,768 ranges, nearly the whole data set moves, 171 of 216 MB. More ranges help, and cost memory.

There is a second price that isn't in the table: to build the tree, each server has to read all of its data. That is why repairs are planned for the night, and why they are forgotten. You know the result from Module 08: if a tombstone is removed before a repair has run, [deleted data comes back](../08-databases/14-nosql-access-patterns.md).

This background comparison is called **anti-entropy**. Together with read repair and hints, there are three mechanisms that bring copies together, and only the last one also finds data that nobody reads.

## When is this the right choice?

| It fits | It doesn't fit |
|---|---|
| writes of independent values: measurements, events, sessions | counters, balances, stock |
| each key is written by one writer, or the last one may win | "only if" conditions |
| a pause of a few seconds during a failover isn't acceptable | several keys must fit together |
| you have people who know repairs and tombstones | "it should just work" |

The strongest argument for a system without a leader isn't speed. It is that **there is no failover**. If a server dies, nobody has to notice it, decide anything or wait.

## What breaks this design?

- **A quorum per data center.** `LOCAL_QUORUM` in two regions isn't a quorum over both. Between the regions, it is asynchronous.
- **The level is chosen per request.** One forgotten job writes with `ONE`, and the formula is wrong for all readers.
- **Membership changes.** When a new server takes over a range and doesn't have the data yet, the "two of three" may be two that don't know anything.
- **A restored copy.** A server that gets its disk back from a backup has forgotten confirmed writes. From two copies, one is left.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/quorumlab      # 5 seconds, no server needed
go run ./12-replication-and-consistency/merklelab      # 2 seconds
```

Reduce the error of the clocks to 0.5 ms, which is good for NTP, and predict the third variant. Then let the reads write back *without waiting*. Which of the examples returns? In `merklelab`, put the 1,000 different records next to each other instead of spreading them (change the function that assigns the ranges). Why does it make such a difference, and when does this happen in reality?

## Exercises

1. **By hand.** Draw the three copies for example two, with their contents at each read. Then add the read repair, and show at which moment the flickering ends.
2. **Calculation.** N = 5. Which combinations of W and R fulfill the formula and tolerate two failed servers for both reads and writes?
3. **Design.** An application stores the position of 100,000 vehicles every five seconds. One writer per vehicle. Which W and R do you choose? Do the three problems matter here?
4. **Production.** If you run Cassandra or something similar: when did the last complete repair run, and how long does `gc_grace_seconds` last?

## Common misconceptions

- **"W + R > N means strongly consistent."** It means that no *confirmed* write is missed.
- **"A failed write hasn't happened."** It may be on one copy, and it will flicker.
- **"Read repair is a detail of maintenance."** Blocking or not decides which model you have.
- **"Hinted handoff makes it consistent again."** After a while, if the hint still exists.

## Interview perspective

If you write W + R > N on the board, expect: "So it's linearizable?" Say no, and draw example two: a write that reached one copy, and two reads that ask different pairs. Then the repair: the read writes back. If you are asked about the timestamps, continue with example three. And be ready to say why somebody would use such a system anyway: no failover, and availability for writes.

## Solution to the prediction

A client dies after its write has reached one of three copies. The first read happens to ask this copy and sees the new value. The second asks the other two and sees the old one. Without any failure, the same happens *while* a write is on its way.

With clocks that are wrong by 5 ms, **28%** of the histories were impossible for a single copy. A confirmed write with a timestamp that is too old is never visible.

## Summary

With W + R > N, a read meets every confirmed write. Running and failed writes can appear and disappear again, and with timestamps from clocks, a confirmed write can lose against an older one. Two repairs make a linearizable register out of it: reads write back before they answer, and writes ask for the version first. Sloppy quorums keep the name and give up the overlap. Copies are brought together by read repair, hints and a comparison with hash trees, and only the last one is complete. The real advantage is that there is no failover.

## Further reading

- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., 2007 (type: paper). Section 4 has all the mechanisms of this chapter.
- [Probabilistically Bounded Staleness for Practical Partial Quorums](https://www.vldb.org/pvldb/vol5/p776_peterbailis_vldb2012.pdf) — Bailis et al., 2012 (type: paper). How eventual is eventual? The model behind the first table.
- [Read repair](https://cassandra.apache.org/doc/5.0/cassandra/managing/operating/read_repair.html) — Cassandra 5.0 (type: docs). Look at the difference between `BLOCKING` and `NONE`.
