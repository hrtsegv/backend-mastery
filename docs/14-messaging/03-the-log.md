---
title: "Finding offset 123,456 with eleven comparisons"
sidebar_label: The log
description: "What is in the files of a partition: segments, a sparse index, batches. Why sending single messages costs a factor of a hundred, how old data disappears, and why a compacted topic remembers the last value of each key, but not forever that a key was deleted."
---

# Finding offset 123,456 with eleven comparisons

*This story is constructed.*

A team stores the current settings of all customers in a Kafka topic with compaction. Each service reads the topic when it starts and then knows everything. One day, a customer is deleted: the team sends a record with an empty value, as the documentation says.

A service that has been switched off for three days starts again. It continues at its old position and reads all changes. The customer that was deleted is still there, and gets mails.

The record with the deletion was in the topic. For one day.

:::tip[Predict first]
A partition has 200,000 events in 39 MB. A reader wants offset 123,456. How does the broker find it without an entry for each event? Second question: you send 10,000 small events, each on its own and waiting for the confirmation. Then you send the same events in batches of 100. How much faster is it?
:::

## A log is a directory

A partition is a directory with files, and nothing more. `loglab` writes 200,000 events and then looks into the directory on the broker:

```text
segment                             log  index entries  one entry per
00000000000000000000.log        16.8 MB           2158         7.8 KB
00000000000000086340.log        16.8 MB           2158         7.8 KB
00000000000000172680.log         5.3 MB            682         7.8 KB
```

- **Segments.** The log is cut into pieces. Only the last one is written to. A new one is started after 1 GB or 7 days (defaults, here 16 MB). The file's name is the **offset** of its first event.
- **The offset** is the number of an event within its partition. It's given out by the leader, it rises, and it never changes.
- **An index** per segment. It contains only *some* offsets, with their position in the file: at most one entry per 4 KB written. This is called a **sparse** index.
- A second index by time, for the question "where does yesterday 2 p.m. begin?".

### The search

The reader wants 123,456:

1. The file with the largest number that isn't above it: `…086340.log`. The names are sorted.
2. Binary search in its index: **11 comparisons** in 2,158 entries. It leads to byte 7,199,898.
3. From there, read on until the batch with this offset appears. In the experiment, **7,769 bytes** are skipped.

A complete index would have needed 200,000 entries. The sparse one has 5,000, always fits into memory, and costs a few kilobytes of reading. This is a good trade, because reading on is what a reader wants to do anyway. You know the idea from SSTables ([Module 7](../07-storage-engines/06-lsm-trees.md)).

Compare it with a B-tree: no page is ever changed, there's no lock between readers and writers, and writing always happens at the end. The price: you can only search for offset and time. "All events for customer 7" means reading everything.

## Batches are everything

Events aren't stored one by one but in **batches**. The producer creates a batch, compresses it, and the broker writes it to the file *as it is*. The consumer gets the same bytes. So the work of packing and unpacking is done by the clients.

100,000 events with 182 bytes each, one producer, always waiting for the confirmation:

| Events per batch | Events per second | Bytes per event on disk |
|---:|---:|---:|
| 1 | 1,147 | 252 |
| 10 | 33,725 | 197 |
| 100 | 117,731 | 192 |
| 1,000 | 315,318 | 192 |
| 1, compressed (zstd) | 1,552 | 251 |
| 100, compressed | 97,991 | **25** |
| 1,000, compressed | 221,214 | **24** |

**Factor 100 between the first and the third line.** A single event pays for a complete round trip and 70 bytes of overhead. With a hundred, they share it.

**Compressing works only in a batch.** One event compressed alone doesn't get smaller (251 bytes): there's nothing in it that repeats. In a batch of 100 similar events, the field names repeat 100 times. That's a factor of eight, and it applies to the disk, the network, every replica and every consumer.

In practice, you don't build the batches yourself. The producer waits a moment to see whether more events come: `linger.ms`. **[Implementation detail]** Since Kafka 4.0, the default is 5 ms instead of 0. The [documentation](https://kafka.apache.org/44/configuration/producer-configs/) gives the reason: larger batches usually make the *latency* better or equal too, although every event waits longer at first. The broker has less to do.

A mistake that costs all of this: calling `flush()` or waiting for the confirmation after each event.

## Why it's so fast on normal disks

**Writing at the end.** No searching, no changing in the middle.

**The page cache does the rest.** The broker writes into the file, and the operating system decides when it goes to the disk ([Module 7](../07-storage-engines/01-storage-hierarchy.md)). A consumer that keeps up reads what was written a few milliseconds ago. It comes from memory. In a healthy cluster the disks have no read load at all.

**Zero-copy.** The bytes go from the page cache directly to the network card without passing through the broker's memory (`sendfile`). That's only possible because the broker doesn't change anything in the batches. With TLS, it doesn't work, because the data must be encrypted.

There are two consequences you should know. A consumer that is **far behind** reads from the disk, and pushes the fresh pages out of the cache, to the disadvantage of all others. And "the broker has confirmed" doesn't mean "it is on the disk". That's the subject of the [next chapter](./04-broker-replication.md).

## How does old data disappear?

### By time or size

`retention.ms` is 7 days by default, `retention.bytes` is unlimited. Whole **segments** are deleted, never single events. A segment can go when its *newest* event is too old. So something can remain for longer than you expect, but not for a shorter time. (What counts is the time *in the event*. A producer that writes old events with their old time sees them disappear at once.)

"Shorter" happens in another way: whoever sets a limit by *size* has no guarantee in time. 50 GB may be a week, or three hours on the day of a large import. What happens to a consumer that was away for four hours is shown in [Chapter 9](./09-lag-and-backpressure.md#lag-beyond-the-retention).

### By key: compaction

With `cleanup.policy=compact`, Kafka keeps the **last value of each key**. A program in the background copies old segments and leaves out what is outdated. In the experiment, five customers change their address 2,000 times each, and then customer 3 is deleted:

```text
 0.1 s  written: 10001 records
        … 9999:c5=v2000  10000:c3=deleted
 4.6 s  a new segment has begun: 6 records
        9995:c1=v2000  9996:c2=v2000  9998:c4=v2000
        9999:c5=v2000  10000:c3=deleted  10001:c1=v2001
14.7 s  after delete.retention.ms: 5 records
        9996:c2=v2000  9998:c4=v2000  9999:c5=v2000
        10001:c1=v2001  10002:c1=v2002
```

You can see four rules in it:

1. **The offsets stay.** There are gaps, and the order remains. A reader who asks for 9,997 gets 9,998.
2. **The newest part isn't touched.** Customer 1 is there twice, because the last segment is still being written to. **"One record per key" is never guaranteed**, only "at least the last one".
3. **A record without a value** (a *tombstone*) deletes the key.
4. **The tombstone itself disappears** later too. The default for `delete.retention.ms` is **24 hours**.

The fourth rule is the story from the beginning. Whoever reads everything from the start, or is never away for longer than a day, sees the deletion. Whoever continues after three days doesn't: the old value has disappeared from the log, the tombstone too, and *in the reader's memory* the customer is still there. Two solutions: after a longer absence, start from the beginning with an empty state, or set the time to longer than any possible absence. You already know this from [Cassandra's tombstones](../08-databases/14-nosql-access-patterns.md).

A compacted topic is a table with a list of changes. It's suitable for settings, for the state of a stream processor, and for filling caches. It isn't suitable for events that must all be seen: "changed 2,000 times" is no longer in it.

## How many partitions?

This number decides three things: how many consumers can work at the same time, which events keep their order, and how much a broker has to manage. Changing it later is difficult ([Chapter 6](./06-consumers.md#more-partitions-later)).

**[Approximation]** A calculation to start with: the target throughput divided by the throughput of *one consumer*. Not of the broker, which is almost never the limit. If a consumer can do 200 events per second and 3,000 arrive at peak time, that's 15. Then add reserves for growth and for catching up ([Chapter 1](./01-why-asynchronous.md#the-backlog-has-to-be-paid-back)), for example 30.

A number with many divisors (12, 24, 60) distributes evenly over different numbers of consumers. Hundreds of partitions "to be on the safe side" have a price: more files, smaller batches, because the events are distributed, and longer failovers.

## What breaks this design?

- **An event of 20 MB.** The log is built for small records. Put the file into an object store, and its address into the event.
- **A key that nobody thought about.** Compaction without a key isn't possible, and with the wrong key it deletes events that don't belong together.
- **The disk is full.** The retention was calculated for the average. Calculate with peak load × retention × copies, plus the time until somebody reacts.
- **Very quiet topics.** The compaction waits for a new segment. If nothing is written for a week, an old value stays in it for a week. That matters for data that must be deleted.
- **A consumer reads the whole of last year** and pushes the page cache out for everybody. There are quotas for this.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
go run ./14-messaging/loglab      # 40 seconds
```

Then look at the files yourself:

```bash
docker exec bem-messaging-k1-1 /opt/kafka/bin/kafka-dump-log.sh \
  --files /var/lib/kafka/data/log-index-0/00000000000000000000.log | head
```

(The topic has only one copy. If there's no such directory on `k1`, try `k2` and `k3`.) What do `baseSequence`, `producerId` and `partitionLeaderEpoch` stand for? You'll find the answer in the next two chapters. Then create the topic with `index.interval.bytes=65536`. How many index entries, and how many bytes are skipped? Predict both.

## Exercises

1. **Calculation.** 5,000 events per second, 400 bytes each, compressed to a quarter, 3 copies, 14 days of retention, 50% reserve on the disk. How much storage does the cluster need? What changes if the producers don't compress?
2. **By hand.** A log with offsets 100 to 109 and the keys `a b a c b a c c b a`. Offsets 108 and 109 are in the active segment. What is left after compaction? What does a reader see that was at offset 103?
3. **Design.** A service loads all prices from a compacted topic when it starts: 3 million keys, 200 bytes each, and the topic is 40% outdated values. How long does the start take at 50 MB/s? What do you do if five instances start at the same time?
4. **Production.** Choose a topic, and find out its retention, the size of its batches and its compression. Would the retention survive a long weekend with a broken consumer?

## Common misconceptions

- **"Kafka keeps everything in memory, that's why it's fast."** It writes everything to files. The operating system keeps the newest pages in memory.
- **"Deleted after 7 days."** *At the earliest* after 7 days. Segments are deleted as a whole.
- **"Compacted means there's one value per key."** At least the last one. Several are normal.
- **"Waiting makes it slower."** 5 ms of waiting can lower the average time, because the broker gets fewer and larger requests.

## Interview perspective

"Why is Kafka fast?" The good answer has four parts: append only, page cache, batches from end to end, and no state per message in the broker. Then a number: factor 100 between single events and batches. If the conversation turns to finding an offset, explain the sparse index and why it's enough. If it turns to the platform for a whole company, [Module 20](../20-system-design/10-message-log.md) calculates what a machine weighs. A frequent trap is compaction: mention unasked that tombstones expire, and what that means for a reader that was away for a long time.

## Solution to the prediction

By the names of the files, it finds the segment. In its index, it finds the closest entry before the offset with 11 comparisons, and from there it reads on, 7,769 bytes here. The index has only one entry for every 7.8 KB.

From 1,147 to 117,731 events per second, a factor of about 100. Most of the time of a single event is the way there and back.

## Summary

A partition is a directory with segments that are only written at the end. A sparse index leads close to an offset, and the rest is read on. Events travel and are stored in batches that nobody unpacks on the way: this makes the difference between 1,000 and 100,000 events per second and makes compression worthwhile. The page cache serves all consumers that keep up. Old segments disappear by time or size, as a whole. Compaction keeps at least the last value of each key and forgets deletions after a day, so a reader who was away for longer has to start from the beginning. The number of partitions follows from the speed of your consumers.

## Further reading

- [Design](https://kafka.apache.org/44/design/design/) — Apache Kafka (type: documentation). The sections on persistence, efficiency and compaction are among the best texts by the authors of a system about their reasons.
- [Message format](https://kafka.apache.org/44/implementation/message-format/) — Apache Kafka (type: documentation). Every byte of a batch. Read it next to the output of `kafka-dump-log.sh`.
- [`LogSegment.java`](https://github.com/apache/kafka/blob/4.4.0/storage/src/main/java/org/apache/kafka/storage/internals/log/LogSegment.java) — Apache Kafka 4.4.0 (type: source code). The search from above in `translateOffset` and `read`.
