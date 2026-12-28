---
title: "Of 1,260 orders, 15 are right"
sidebar_label: "P4.1: On the disk"
description: "Milestone 3 of the metrics database. Two hours of samples move from the memory and the log into a block, in seven steps. A program tries all orders with a power failure after each step, and finds that nobody can avoid that samples exist twice for a moment. Then the block itself: its parts, how large a compressed piece should be, merging, and deleting."
---

# Of 1,260 orders, 15 are right

*This story is constructed. The orders are counted below.*

Every two hours, the store writes a block. The code is clean: write the file, delete the log, forget the memory. It has run for five weeks, 420 blocks, without a single error.

In the sixth week, somebody trips over a cable. The new block has the right name, the right length, and contains zeros. The log for these two hours was deleted a moment ago.

The order was wrong from the beginning. For five weeks, nobody was there in the one second in which it matters.

:::tip[Predict first]
Seven steps lead from the memory to a block: *write* the file under a temporary name, *sync* its content, *rename* it, *sync the directory*, *let readers see it*, *forget the memory*, *delete the log*. (a) Write down your order. (b) After which of your steps would a power failure be bad? What does somebody see who asks between two steps? (c) Is there an order in which each sample exists **exactly once** at every moment?
:::

## All orders

`cutlab` doesn't discuss. It tries. Of all orders of the seven steps, 1,260 make sense (you can't rename a file that you haven't written). After each step the power fails, and whatever wasn't synced may have survived or not. And between all steps, there's a reader:

| | Orders, of 1,260 |
|---|---:|
| Samples can be lost | 1,120 |
| There can be a block with the right name and the wrong content | 630 |
| A reader can find a gap | 756 |
| A reader can see samples twice | 504 |
| After a restart, samples can be in the log *and* in the block | 994 |
| **None of these five** | **0** |

The last line is the answer to (c). **There's no order in which each sample exists exactly once at every moment.** The new place comes before the old one goes, or the other way round. In between, there are two, or none.

So you have to choose what you can live with. "None" is loss. "Two" is only a nuisance, and with metrics it isn't even that: a sample has a series and a time, and whoever finds it twice takes it once. As soon as you accept that:

| | Orders |
|---|---:|
| No loss, no wrong block, no gap, and twice is harmless | **15** |

All fifteen have four rules in common, and these are all the rules there are:

```mermaid
flowchart LR
  A["sync the<br/>content"] --> B["rename"] --> C["sync the<br/>directory"] --> D["delete<br/>the log"]
  E["let readers<br/>see it"] --> F["forget the<br/>memory"]
```

The upper line is about the power, the lower one about readers. They have nothing to do with each other. That's worth noticing: you can hold a lock for the lower line, for a few microseconds, and do the upper one without any lock.

And what if two neighbours in the usual order change places?

| Exchanged | Result |
|---|---|
| rename before the sync of the content | a wrong block |
| sync of the directory before the rename | **loss** |
| readers see it before the sync of the directory | nothing |
| forget the memory before readers see the block | a gap |
| delete the log before the memory is forgotten | nothing |

You've met this pattern before: in the [LSM store](../07-storage-engines/06-lsm-trees.md) with the memtable and the first table, in [moving a column](../21-production-engineering/04-online-migrations.md), and you'll meet it in the capstone. **First the new one, complete and safe. Then everybody looks there. Then the old one goes. And the reader can cope with both.**

## Twice is harmless. Is it?

Only if *all* readers know it. There are three places where a sample can turn up twice, and each needs its line of code:

1. **After a restart**, the log contains samples that are in a block already. When reading the log, skip everything that a block covers.
2. **During the move**, for readers. Merge by time, and take equal times once.
3. **After merging blocks**, if the power fails before the small ones are deleted. A block whose time lies completely inside a longer one is superfluous. Delete it at the start.

If you forget one of them, `sum` and `count_over_time` are wrong, now and then, by a few percent. That's worse than a crash. The level `blocks` compares every single sample for this reason.

## When is a block final?

Never write a block for which something may still arrive. With "at most one hour late", the block from 12 to 14 o'clock can be written at 15:00, and not before.

This one rule saves you a whole class of problems: a block never changes. No second version, no file with corrections, no blocks that overlap. Everything that's never changed can be read without a lock, copied without agreement, and kept in memory without asking whether it's still valid.

What does the store need until 15:00? The samples since 12 o'clock, three hours. The price of late samples is in the [table in Chapter 6](./06-metrics-in-operation.md#late-samples-have-a-price).

(Prometheus can also accept samples for blocks that are already written, if you allow it. It then writes a second, overlapping block, and merges them later. It works, and it costs a good deal of code.)

## What's in a block

```text
block-1790000400000-1790007600000

  head      magic number, format version, number of series
  pieces    for each series: compressed pieces of 120 samples,
            each with its own checksum
  series    labels, and for each piece: from, until, position
  lists     for each label (service="orders"): the numbers of its series
  texts     each word once
  foot      where the sections begin, and a checksum over this
```

You've built all of it before: pieces with checksums like the blocks of an SSTable (P2.3), lists like the [GIN index](../08-databases/03-indexes-in-practice.md). Three hints:

- **The foot comes last, and is read first.** So you can write the file from front to back without knowing its size beforehand.
- **A checksum for each piece, and not one for the file.** The question for one series mustn't read 2 GB in order to check them.
- **The format version** costs one byte today, and [two releases](../21-production-engineering/03-compatibility.md) later if it's missing.

### How large is a piece?

A piece can only be read from its beginning. Large pieces compress better, small ones are faster to enter. `cutlab` measures it with a day of 1,000 series:

| Samples per piece | Bytes per sample | … with its entry in the index | One value | A day |
|---:|---:|---:|---:|---:|
| 15 | 4.16 | 5.23 | 1.2 µs | 183 µs |
| 60 | 3.09 | 3.36 | 1.5 µs | 148 µs |
| **120** | **2.92** | **3.06** | **2.1 µs** | **141 µs** |
| 240 | 2.85 | 2.92 | 3.4 µs | 137 µs |
| 960 | 2.84 | 2.86 | 10 µs | 133 µs |

*(Per series. Half of them stand still, a third are counters, the rest measurements with one digit after the point. All with times that are off by up to 2 ms. The same machine as in Chapter 3, the best of five.)*

Beyond 120, there's hardly anything left to gain, neither in size nor in time: the first sample with its 16 bytes is only 0.13 bytes per sample by then. Prometheus chose 120 as well.

And the target "30 days for 100 series in 5 seconds"? 100 × 172,800 samples at about 25 ns are 0.4 seconds on *one* processor, without the disk. No sums in advance are needed for this, and that's a table and a background job which you don't have to build. For all series of a large service, it's different. Calculate it, before somebody asks.

### There and back

The encoder is in [Module 15](../15-observability/10-observability-at-scale.md#why-a-sample-takes-13-bytes). Now you need the way back as well. The most useful test is one line of idea: *encode, decode, compare the bits*, with random series that contain everything a `float64` can be. Two errors that nearly everybody makes:

- 64 significant bits don't fit into a field with 6 bits. (64 is written as 0.)
- After a pause of several hours, the difference of the differences doesn't fit into 32 bits of milliseconds. (That happens at 25 days. An instance that comes back after its holidays breaks your block.)

And let the decoder run over random bytes. It may return an error. It must not end in an endless loop or a panic.

## Merging and deleting

Thirty days are 360 blocks. A question over a month would look into 360 lists. So merge: twelve blocks of two hours become a day, and the lists are looked up 30 times. The samples are written twice in their life, and that's all. Unlike in an LSM tree, there's nothing to sort out, because nobody overwrites anything. **[Common practice]** Don't let blocks become longer than a tenth of the time you keep them. The reason is in the next sentence.

**A block is deleted as a whole**, when its *end* is older than the retention. So the oldest sample is up to one block length older than promised. With days, you keep 31 instead of 30. With one block for the whole month, you'd keep up to 60.

Deleting is the smallest part of the code and the most dangerous one. `if block.from < limit` instead of `block.until` deletes a day too early. Somebody may still be reading the file. And a clock that jumps ahead by a year deletes everything, correctly and completely. What would stop that? For example: never delete more than a few blocks per hour without being told to.

## Milestone 3: `blocks` and `damage`

1. **The block as a file**, without a store: write, read, compare. Then with wrong bits: flip each single bit of a small block once. Each time there must be an error, or the right answer.
2. **`Maintain` writes a block.** First everything under one lock. Level `blocks` with 200 seeds.
3. **Merge and delete.** The bench allows blocks of 20 minutes, merged up to 80, and keeps three hours. So a run of seven hours contains all of it several times.
4. **`damage`.** One bit is wrong, anywhere. The store has to say so, at the start or with the question. The most interesting case is the *length* of a record in the middle of the log. A wrong length looks like the torn end of the log, and "cut it off" would throw away an hour that was confirmed. How can you tell them apart? (A torn end has nothing good behind it. Only for the very last record is there no way to tell, and the bench accepts that.)
5. **Shorten the lock.** Now `Together` with `-race`, four writers, two readers, and a block that's being written.

**If a level fails,** first write down the order of events in five lines, as with your [Raft](../13-consensus-and-coordination/13-project-raft.md#when-a-run-fails). In this milestone, it's nearly always one of the seven steps.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/cutlab   # 15 s
```

1. Take the step `syncDir` out of the usual order (put it at the very end). What does the program say? Which file systems would forgive you, and would you rely on it?
2. Add an eighth step in `orders`: "write the living series into the new log". Which two steps must it stand between?
3. In `pieces`, let the times be exactly punctual, and then off by up to 200 ms. Which columns change?

## Exercises

1. **Calculation.** One million series, 15 seconds, 2.92 bytes per sample. How large is a block of two hours? How much are 30 days? How much does the disk write per day: log with 9 bytes, block, and merging once?
2. **Debugging.** Every day at 02:00, `count_over_time(up[24h])` jumps up by 8% for a few seconds. Which two of the seven steps are in the wrong order, or which reader has forgotten something?
3. **Design.** A backup of the store is to be made every night, while it's running. What do you copy, in which order, and why is it so much easier than with [PostgreSQL](../08-databases/13-operations.md)?
4. **Code review.** `if err := f.Sync(); err != nil { log.Print(err) }`, and then the rename. What happens?

<details>
<summary>Solutions</summary>

1. A block: 1 million × 480 × 2.92 = **1.4 GB**. 30 days: 360 × 1.4 = **505 GB**. That's a lot for a laptop, and the reason why most of your tests run with fewer series. Per day: 5.76 billion samples × (9 + 2.92 + 2.92) = **85 GB**.
2. For a few seconds, two hours are counted twice: 2 of 24 hours are 8%. Readers already see the new block, and the memory hasn't been forgotten yet. That's allowed. But the reader has to merge by time, and here it only adds up both.
3. Blocks never change, so they can be copied in any order while the store is running (as hard links, it takes a second). Then the log, up to a sync. The blocks have to come first: if one is written between the two copies, its samples are missing in the log *and* in the copy. Better still: hold back the deletion of the log during the copying. With PostgreSQL, the pages change while they're being copied, and only the log can repair that.
4. The rename makes a file official that perhaps isn't on the disk. And the next step deletes the log. The message in the log is all that's left of two hours. After an error, `Maintain` has to end, and the old state has to stay valid.

</details>

## What breaks this design?

- **A block with the wrong time.** An instance with a clock that's a year ahead creates a block for next year, and the oldest-first deletion never reaches it. That's why samples from the future are refused at the door.
- **A full disk.** Merging needs space for the new block while the old ones are still there. Stop merging first, then refuse samples. Never the other way round.
- **An error in the format.** Blocks live for 30 days, and the program changes every week. Keep three small old blocks as files in `testdata`, and read them in every test run.
- **The lock.** If writing the block takes a second and holds the lock, no sample gets in for a second, every two hours at the full hour. Your p99 won't show it. The maximum will.

## Summary

- Between memory and disk, a sample exists twice for a moment, or not at all. Choose twice, and make it harmless.
- Four rules are enough: content safe, name safe, then the log may go; readers see the new one before the old one is forgotten.
- A block is written when nothing can arrive for it any more, and then it never changes.
- 120 samples per piece, three bytes per sample. Unpacking a month of 100 series takes half a second.
- Whole blocks are deleted, by their end, and slowly.

## Further reading

- [Prometheus TSDB (Part 4): Persistent Block and its Index](https://ganeshvernekar.com/blog/prometheus-tsdb-persistent-block-and-its-index/) — Ganesh Vernekar (type: article). Byte by byte. Read it after your own format, and look for what you've forgotten.
- [Gorilla: A Fast, Scalable, In-Memory Time Series Database](https://www.vldb.org/pvldb/vol8/p1816-teller.pdf) — Pelkonen et al., 2015 (type: paper). Section 4.1 for the encoder, and the figures for how often each case occurs.
- [All File Systems Are Not Created Equal](https://www.usenix.org/conference/osdi14/technical-sessions/presentation/pillai) — Pillai et al., 2014 (type: paper). What happens to `rename` without `fsync` on real file systems.
