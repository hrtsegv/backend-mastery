---
title: "Fast enough every day, and gone for five minutes after a crash"
sidebar_label: "P4.1: Taking in"
description: "Milestones 2 and 5 of the metrics database. What one sample costs on its way in, measured step by step: finding its series costs ten times as much as storing it. Why the format of the log hardly matters on a normal day and decides everything after a crash, how one sync serves many batches, and a limit that hits the new series and not the old ones."
---

# Fast enough every day, and gone for five minutes after a crash

*This story is constructed. The numbers are measured below.*

The first version of the store takes text, looks up each line in a map, and appends the text to its log. It's done in two evenings. The load test says 500,000 samples per second, and 67,000 are needed. "Fast enough", says the report, and nobody could object to that.

Three weeks later, the machine loses its power. When it's back, the store reads its log. It reads for five minutes. During this time, 20 million new samples arrive, and nobody can take them.

Nothing about the store was slow. But a store has two speeds, and the load test had only asked for one of them.

:::tip[Predict first]
A sample arrives as a line of text with six labels and a value, 141 bytes in all. (a) What costs more: finding its series, or compressing it and writing it to the log? By what factor? (b) A million series, one sample each every 15 seconds. How large is the log after three hours if it contains the text? And if it contains numbers instead of labels? (c) 16 senders deliver at the same time, and each batch has to be safe before the answer. How many times per second does the disk have to sync?
:::

## The way of one sample

`headlab` takes the samples of 500 instances with 2,000 series each and measures every step, on one processor:

| Finding the series | Per sample |
|---|---:|
| Text: take the line apart, put a key together | 801 ns |
| Text: everything before the value *is* the key | 279 ns |
| Labels are already apart: hash, look up, compare | 303 ns |
| A number that both sides have agreed on | **1 ns** |

| Afterwards | Per sample |
|---|---:|
| Append to the compressed piece in memory | 27 ns |
| Write to the log, with the text | 111 ns |
| Write to the log, with the number | 12 ns |

*(Ryzen 7 5800U on battery, Go 1.26.6, warm processor, the best of three. Your numbers will differ, the ratios hardly.)*

So the actual work, compressing and writing, is 39 ns. **Everything else is the question "who are you?"**, asked 67,000 times per second, always with the same million answers.

The second line is a nice trick, and Prometheus uses it too (**[Implementation detail]**, the cache of its scraper): the same instance sends the same text every time, so the text itself is the key, and nobody has to understand it. (Go doesn't even copy it: `m[string(b)]` with a `[]byte` needs no allocation.) It only fails when somebody writes the labels in another order. Then it's an unknown key, and only *then* do you take the line apart.

On a normal day, though, none of this matters. Even with 801 ns, 67,000 samples per second need 5% of one processor. If that were the whole story, you should take the first version and go on.

## The second speed

After a crash, the store reads the log and builds its memory again. In the log are all samples that aren't in a block yet. That's up to three hours: a block of two, and one hour for [late ones](./06-metrics-in-operation.md#late-samples-have-a-price).

| The log contains | Bytes per sample | Three hours | Reading and compressing |
|---|---:|---:|---:|
| the text | 139 | **100 GB** | **295 s** |
| a number for the series | 9 | 6 GB | 24 s |

*(Calculated from the measured time per sample, on one processor. What the disk needs for reading comes on top: at 1 GB/s, another 100 s for the text.)*

That's the reason for the numbers. Not the normal day, but these five minutes. And the log on the disk: 100 GB, written again every three hours, are 800 GB per day. Manufacturers commonly guarantee about 600 TB for a consumer SSD of 1 TB (**[Approximation]**). That's two years, only for the log.

So the log gets two kinds of records:

```text
series   4711 = {__name__="requests_total", instance="10.0.1.7:8080", ...}
samples  12:00:15   4711: 1204118   4712: 17   4713: 0   ...
```

The labels are written once, when the series is born. After that, there's only its number. (One time for the whole batch is a further trick: all samples of a scrape have the same one.)

:::warning[A trap that waits for two hours]
When a block is written, the old part of the log is deleted. In it are the lines that say who 4711 is. The samples in the *new* part still use this number. After the next crash, the store finds millions of samples for series that nobody knows.

Before you delete, the series that are still alive have to be written again into the new part. You won't notice it in the first two hours of any test. The level `blocks` finds it.
:::

## One sync for many

Each batch must be safe on the disk before the store says "ok". A sync took about one millisecond here. That's fine for one sender, and it's a wall for sixteen, unless they share it ([Module 07](../07-storage-engines/03-write-ahead-log.md)):

| The whole way in | Senders | Samples/s | Syncs/s | p99 |
|---|---:|---:|---:|---:|
| The obvious one: text, one lock, a sync per batch | 1 | 505,000 | 253 | 7 ms |
| | 16 | 362,000 | 181 | 108 ms |
| Numbers, and one goroutine that writes | 1 | 1,630,000 | 816 | 2 ms |
| | 16 | **10,300,000** | 630 | 8 ms |
| | 128 | 15,900,000 | 125 | 32 ms |

In the second version, the senders put their record into a channel and wait. *One* goroutine takes everything that has accumulated, writes it, syncs once, and answers all of them. While it's syncing, the next group accumulates by itself. No timer is needed, and no waiting "in case somebody else comes".

The obvious version gets *slower* with more senders. Its lock is held during the sync, so everybody waits for everybody's disk.

(These are 2,000 samples per batch, and no network. From run to run, the first two rows move by up to a fifth, the others by a tenth. A real store has HTTP in front of it, and will be far below ten million. Your target is five times the normal load, 330,000.)

## Who tells whom the number?

In the log, numbers are easy. On the way from the agent to the store, they're a decision, because then *two* programs have to agree on what 4711 is:

| The agent sends | Bytes | What happens after a restart of the store? |
|---|---|---|
| labels with each sample | many, but they compress well | nothing. Each batch explains itself |
| each text once per batch, then positions in this list | few | nothing |
| the number that the store has given it | fewest | the store has to say "I don't know 4711", and the agent has to send the labels again |

The third one is the fastest, and it's a [session](../19-security/02-sessions-and-tokens.md) with everything that belongs to it: how does the store notice that the number comes from an earlier life of the store? (A number for the life itself, sent along with each batch.) What if two agents ask for the same series at the same time?

Remote-Write 2.0 from Prometheus uses the second way: a list of texts at the beginning of each message, and then [only positions in this list](https://prometheus.io/docs/specs/prw/remote_write_spec_2_0/#symbols). No memory between two messages, so nothing can get out of step. **Our recommendation: the second one for the wire, the numbers for the log.** Write it down as decision 3, with your own reason.

## What a million series need

| | Bytes per series |
|---|---:|
| Labels, each series with its own texts, found by a text | 728 |
| Labels, each text only once, found by a hash | 374 |
| Lists for searching: for each label its series | 28 |
| One hour of samples, compressed | 392 |

The word `instance` occurs a million times in the first line, and once in the second. "Each text once" is a map from text to text, ten lines of code, and it saves 350 MB.

Now add up the memory just before a block is written: labels and lists 0.4 GB, three hours of samples 1.2 GB. That's 1.6 GB. Go's garbage collector lets the heap grow to twice what's alive ([Module 04](../04-go-runtime/04-garbage-collector.md)), so expect 3 to 4 GB for the process. That's exactly the target. It gets tight if a series costs more than you think. So measure it early, with a million series and nothing else.

## A limit that hits the right one

A team puts the path of the request into a label. 5,000 new series per minute, and each needs the same memory as an honest one. After three hours, it's nearly a million, and the store dies for everybody ([Module 20](../20-system-design/11-metrics-ingestion.md#a-busy-day)).

"At most 1 million series" is quickly written. The question is what's refused then:

- **The whole batch?** Then the honest samples of this instance are gone as well.
- **Everything, as soon as it's full?** Then a store protects itself by being useless.
- **New series.** Whoever is already known continues to be stored. That's the rule in the specification, and the level `limits` checks both directions: a known series must never be refused because of the limit, and no new one may slip through.

It's not perfect: after a deployment, the *new* pods of an honest team are refused too, because the broken one has taken all places. So a real store gives each team its own limit. For P4.1, one for all is enough. But the refusals have to be *visible*: a counter `refused_total{reason="over_limit"}`, and in the log of the store, once per minute, the name of the metric with the most births.

And after a restart, the limit has to know again who was there before. If you count births in a variable, it's 0 then.

## Milestone 2: `append` and `crashes`

Begin with the head: the part of the store that's in memory. A map from labels to series, a list of points per series, no compression yet. Then the log.

**Late samples.** Agents deliver again what they couldn't deliver before, in any order. A compressed piece can only be appended to. Three ways:

1. Insert into a sorted slice, and compress only when the block is written. Easy, and 16 bytes per sample in memory instead of 1.6. That's 12 GB for the million, but it doesn't matter for the test bench.
2. Compressed pieces for what arrives in order, and a small sorted slice next to it for the rest. Both are merged when somebody reads. It's more work, and the right one.
3. Refuse them. Then every outage leaves a hole.

Start with the first. When all levels pass, change to the second. You have a test bench that notices every mistake in it, and that's exactly what it's for.

**What usually goes wrong** (all of these are errors that the bench finds):

- **The key.** `a=1,b=2` can be two labels, or one with the value `1,b=2`. Put the lengths or quotes into the key.
- **`==` for values.** `NaN` isn't equal to itself, so a repeated `NaN` becomes a contradiction. And `-0 == 0`, although the bits differ. Compare `math.Float64bits`.
- **The memory is ahead of the log.** If you put the samples into the head first, and then the write fails, readers see something that was never confirmed. And the repeated batch is answered with "already there", although it's nowhere on the disk.
- **After a failed sync, going on as if nothing had happened.** The kernel may have thrown the pages away, and the next sync reports success ([Module 07](../07-storage-engines/02-durability-protocols.md)). The simplest correct answer: accept nothing more, and start again.
- **The new file without a sync of the directory.** The content is safe, but the name isn't.
- **A torn record at the end.** It has to be *cut off*, not only skipped. Otherwise the next record stands behind rubbish, and the start after that ends there.

:::note[A rule for the order]
Write the log, sync it, change the memory, answer. Exchange two neighbours, for each of the three pairs: who sees something wrong, and when?
:::

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/headlab   # 45 s, Linux, 4 GB of memory
```

1. Set `each` to 200 and `instances` to 5,000: the same number of series, but small batches. Predict which rows of the last table change most, and why.
2. In `run`, take the sync away from the second version (only here, never in your store). Which part of the time was the disk?
3. Give all series a label with a random number as its value (in `labelsOf`). What happens to "each text only once"?

## Exercises

1. **Calculation.** Your store reads its log at 60 ns per sample on one processor. 1 million series, 15 seconds, up to three hours in the log. How long is it away? What if four processors read, each for a quarter of the series? What do they have to agree on?
2. **Design.** The log is read faster if there's less in it. Would it help to write a picture of the memory to the disk every 15 minutes? What does it cost, and what must be true about the picture *and* the log so that nothing gets lost?
3. **Debugging.** After a restart, 0.3% of the series are missing. All of them were born in the last hour before the last block was written. What has the store forgotten?
4. **Decision.** Somebody suggests answering "ok" before the sync, "because Prometheus does it like that too". What do you lose? When would it be right?

<details>
<summary>Solutions</summary>

1. 1 million × 240 per hour × 3 = 720 million samples × 60 ns = **43 s**. With four processors, about 11 s. They have to agree on who reads the file (checking the records is quick, and one can do it) and that all records of one series go to the same processor, in their order. The series records have to be known before the samples that use them.
2. It helps after a crash: load the picture, then only the log since then, 15 minutes instead of three hours. It costs 1.6 GB of writing every 15 minutes, which is 150 GB per day. What must be true: the picture says up to which position in the log it's complete; it only counts when it was synced and renamed; and the log behind that position is still there. Prometheus can write such a picture [when it's stopped](https://ganeshvernekar.com/blog/prometheus-tsdb-snapshot-on-shutdown/), but not after a crash.
3. The series records. The part of the log with their birth was deleted together with the block, and they weren't written again into the new part. Their samples are there, but nobody knows whose they are.
4. You lose the last moments before a power failure, although the agent believes that they're safe, and so it never sends them again. It would be right if a few missing seconds are allowed (for charts, they are) and if you say so. With shared syncs, though, there's hardly anything to gain: the disk is waiting for the processor, and not the other way round. Look at the last line of the table.

</details>

## Common misconceptions

- **"Compression is the expensive part."** It's 27 ns. Finding the series is ten times that.
- **"We have to be faster than the normal load."** You have to be faster *after a failure*: reading the log, and taking what the agents have kept.
- **"A sync per request doesn't scale."** One sync per *group* does. 630 per second carried ten million samples.

## Summary

- A sample costs 39 ns, and the question whose it is up to 800. In the log, a number answers it.
- The format of the log decides how long the store is away after a crash: 24 seconds or five minutes.
- One goroutine writes and syncs for everybody who's waiting.
- On the wire, each batch explains itself. An agreement between two programs has to survive the restart of each of them.
- A limit refuses what's new, never what's known, and it says so.

## Further reading

- [Prometheus TSDB (Part 2): WAL and Checkpoint](https://ganeshvernekar.com/blog/prometheus-tsdb-wal-and-checkpoint/) — Ganesh Vernekar (type: article). The two kinds of records, and what happens to them when the log is cut.
- [How Cloudflare runs Prometheus at scale](https://blog.cloudflare.com/how-cloudflare-runs-prometheus-at-scale/) (type: article). What a new series costs, and why they've changed Prometheus so that a limit refuses only the surplus.
