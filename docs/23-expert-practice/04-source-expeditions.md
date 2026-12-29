---
title: "At most 250 requests, and more were running"
sidebar_label: "Source expeditions"
description: "The index of all source-code expeditions in this book, sorted by the question they ask, and eight new ones with answers: Go's GC pacer, the HTTP/2 server, grpc-go, PostgreSQL's planner, Redis, Kafka, JetStream and etcd."
---

# At most 250 requests, and more were running

This story is true. In October 2023, the Go team published [a security notice](https://pkg.go.dev/vuln/GO-2023-2102) about HTTP/2. Go's server has a limit for each connection: 250 requests at the same time. It was in the documentation, it was in the code, and it was checked for every request.

An attacker opened a request and took it back immediately. For the counter, the request was over, so the next one was allowed. But the *handler*, the goroutine that does the work, was still running. The server counted open **streams**. What costs memory and CPU is running **handlers**. For well-behaved clients, the two numbers are nearly the same.

Anyone could have found the gap with one question: *which number is compared with the limit, and when exactly does it go down?* You can't answer that from the documentation. It takes about four functions of source code.

This chapter collects such questions. First the index of those that the book has already asked, then eight new ones with answers.

:::tip[Predict first]
(a) PostgreSQL has an index on both columns of a table. The same number of rows matches in both. Can it use the index for one and read the whole table for the other? (b) JetStream has confirmed your message. With the default settings, and one server: is it safe if the power fails a second later? (c) Redis writes every command to disk before it answers (`appendfsync always`). It has one main thread. Where in the program is the answer held back?
:::

## A question that can be answered

An expedition is as good as its question. Compare:

| Too big | Good |
|---|---|
| How does the scheduler work? | Who wakes a goroutine that waits for a lock? |
| Is Kafka safe? | What does a follower do with messages that its new leader doesn't have? |
| How does gRPC balance? | What happens to a call while no server is ready? |

Good questions have a form. These five fit nearly every system, and they are also the order of the index:

1. **Who waits, and who wakes them?**
2. **What's counted, and when does the number go down again?**
3. **When is it safe on disk, and who's told before that?**
4. **Who decides, and what doesn't it know at that moment?**
5. **What happens to what's half finished?**

The method itself is in [Module 1](../01-engineering-foundations/08-reading-large-codebases.md). Two rules from there matter most here: **pin a version**, and write half a page at the end.

## The index

Do one per month, not all in a week. Each link leads to the module with its exact questions.

**Who waits, and who wakes them?**

| Source | Module |
|---|---|
| `sync.Once`, `singleflight` | [1](../01-engineering-foundations/08-reading-large-codebases.md) |
| Go's network poller | [2](../02-operating-systems/index.md#source-expedition) |
| `net/http`: waiting for a connection | [3](../03-networking/index.md#source-expedition) |
| Go's scheduler, channels, mutex | [4](../04-go-runtime/index.md#source-expedition) |
| `errgroup`, `semaphore`, `Shutdown` | [5](../05-go-concurrency/index.md#source-expedition) |
| `database/sql`'s pool, timeouts of `net/http` | [6](../06-go-production/index.md#source-expedition) |
| Two callers, one missing key: otter, Redis | [9](../09-caching/index.md#source-expedition) |

**What's counted, and when does it go down?**

| Source | Module |
|---|---|
| gRPC's least request, Netflix's limits | [10](../10-scalability/index.md#source-expedition) |
| Go's CPU profiler, the JSON encoder | [16](../16-performance/index.md#source-expedition) |
| `gobreaker`, gRPC's retry throttling | [17](../17-reliability/index.md#source-expedition) |
| Go's fuzzer, Porcupine | [18](../18-testing/index.md#source-expedition) |

**When is it safe?**

| Source | Module |
|---|---|
| bbolt's commit, LevelDB's skip list | [7](../07-storage-engines/index.md#source-expedition) |
| PostgreSQL's visibility of rows | [8](../08-databases/index.md#source-expedition) |
| etcd's reads through the leader | [12](../12-replication-and-consistency/index.md#source-expedition) |
| Raft: counting only its own term | [13](../13-consensus-and-coordination/index.md#source-expedition) |

**Who decides, and what doesn't it know?**

| Source | Module |
|---|---|
| memberlist: is this server dead? | [11](../11-distributed-foundations/index.md#source-expedition) |
| TLS, JWT, two lengths in one request | [19](../19-security/index.md#source-expedition) |
| Kubernetes, etcd sessions, Prometheus and more | [20](../20-system-design/index.md#source-expedition) |
| kubelet, autoscaler, Squawk | [21](../21-production-engineering/index.md#source-expedition) |

**What happens to what's half finished?**

| Source | Module |
|---|---|
| franz-go, Kafka's log, JetStream | [14](../14-messaging/index.md#source-expedition) |
| OpenTelemetry, tail sampling | [15](../15-observability/index.md#source-expedition) |

## Eight new ones

For each: read the question, open the file, and give yourself 45 minutes. Write your answer down *before* you open mine. All answers are **[Implementation detail]** of the version named.

### 1. Go's HTTP/2 server: what is counted?

**Question:** how does the server stop the attack from the beginning of this chapter, and what happens to request number 251?

**Start:** `scheduleHandler` and `handlerDone` in [`net/http/h2_bundle.go`](https://github.com/golang/go/blob/go1.26.6/src/net/http/h2_bundle.go), Go 1.26.6.

<details>
<summary>Answer</summary>

There are two counters now. `curClientStreams` counts open
streams. `curHandlers` counts running handlers, and only
`handlerDone` lowers it, so taking a request back doesn't help.

If 250 handlers are running, a new request goes into the list
`unstartedHandlers`. A well-behaved client never gets there: its
251st open stream is already refused, in `processHeaders`. So the
list only fills up if somebody takes requests back.

When a handler ends, the next one starts, and requests that have
been taken back in the meantime are skipped. If the list holds
more than four times the limit, the server closes the connection
with `ENHANCE_YOUR_CALM`.

**Worry:** the limit is per *connection*. 100 connections may
still have 25,000 handlers.

</details>

### 2. Go's GC pacer: when does it begin?

**Question:** the heap may grow to 200 MB. At how many MB does the garbage collector start, and who pays if it started too late?

**Start:** `trigger` and `commit` in [`runtime/mgcpacer.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/mgcpacer.go), then `gcAssistAlloc` in `mgcmark.go`, Go 1.26.6.

<details>
<summary>Answer</summary>

It has to start before the goal, because the program goes on
allocating while the GC works. The distance is called the
*runway*: the expected work, times how much the program allocates
per unit of scanning (`consMark`), times 3. The 3 comes from the
goal that the GC uses 25% of the CPU and the program 75%.

`consMark` is measured, and the pacer takes the *highest* of the
last five values. So it would rather start too early.

The result is limited. For small heaps, the start is between
about 70% and 95% of the way from the live heap to the goal
(45/64 and 61/64). With 100 MB live and a goal of 200 MB, that's
never before about 170 MB.

If the program allocates faster than expected, the goroutines
that allocate have to help: `gcAssistAlloc`. **They pay with
latency.** Only if the GC already uses too much CPU does the
limiter switch that off, and then the heap may exceed the goal.

**Worry:** a service that's calm for minutes and then gets a wave
has estimates from the calm time.

</details>

### 3. grpc-go: a call without a server

**Question:** what happens to a call while no server is ready? Does it fail at once, or does it wait? How long?

**Start:** `pick` in [`picker_wrapper.go`](https://github.com/grpc/grpc-go/blob/v1.84.0/picker_wrapper.go), then `pickfirst.go`, v1.84.0.

<details>
<summary>Answer</summary>

It depends on what the balancer says at that moment.

- **Still connecting:** the picker returns
  `ErrNoSubConnAvailable`. The call waits for a new picker, until
  its own deadline. *Without a deadline, it waits without end.*
- **All servers failed:** the call ends immediately with
  `Unavailable`. With `WaitForReady(true)`, it waits here too.

So the same outage gives two pictures: some calls fail in
microseconds, others hang until their deadline.

A second discovery: `round_robin` has no logic for connections of
its own any more. It creates one `pick_first` for each server and
goes round between those that are ready.

**Worry:** the message "context deadline exceeded" may mean "the
server is slow" or "there never was a connection". The text after
it says which: look for "while waiting for connections to become
ready".

</details>

### 4. PostgreSQL's planner: the same rows, another plan

**Question:** both columns have an index, and 100,000 of a million rows match. Why does one query use its index and the other one not?

**Start:** `cost_index` in [`costsize.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/optimizer/path/costsize.c), and look for `csquared`. PostgreSQL 18.

<details>
<summary>Answer</summary>

The planner calculates two prices for fetching the rows: one if
they lie in the table in the same order as in the index, and one
if they're spread at random. Then it chooses a point between the
two, with the *square* of the correlation from `pg_stats`.

I tried it with PostgreSQL 18.7: one million rows, 17,280 pages,
bitmap scans and parallel plans switched off.

| Column | Correlation | Plan | Cost |
|---|---:|---|---:|
| `sorted` | 1 | index | 4,848 |
| `mixed` | 0.0007 | whole table | 32,280 |
| `mixed`, forced | 0.0007 | index | 72,422 |

The same index type and nearly the same number of rows: the price
differs by a factor of 15. With bitmap scans allowed, PostgreSQL
takes a third way for `mixed`: collect the places first, then
read the pages in order (21,141).

**Worry:** after a `CLUSTER` or a restore, the order of the rows
is different, and so are the plans. Nobody has touched the query.

</details>

### 5. Redis: the answer that waits for the disk

**Question:** with `appendfsync always`, how does Redis make sure that no client sees "OK" before the command is on disk?

**Start:** `aeProcessEvents` in [`ae.c`](https://github.com/redis/redis/blob/8.12.2/src/ae.c), then `beforeSleep` in `server.c`, 8.12.2.

<details>
<summary>Answer</summary>

By the *order* of two calls. A command doesn't write its answer to
the network, it puts it into a buffer. Before the event loop goes
to sleep again, it calls `beforeSleep`. There, first
`flushAppendOnlyFile` writes and syncs, and then
`handleClientsWithPendingWrites` sends the answers. The comment
says so: "must be done before".

A useful effect: all commands of one round share one sync.

What if the sync fails? Then Redis *exits*. The answer is already
in the buffer and the change is in memory, so it can't be taken
back. The comment in `aof.c` speaks of a contract with the user.

**Worry:** this safety hangs on two lines in the right order. If
you change `beforeSleep`, no compiler will help you.

</details>

### 6. Kafka: messages that the new leader doesn't have

**Question:** a leader dies, and a follower takes over. The old leader comes back with messages that nobody else has. What does it do with them, and how does it find out?

**Start:** [`AbstractFetcherThread.scala`](https://github.com/apache/kafka/blob/4.4.0/core/src/main/scala/kafka/server/AbstractFetcherThread.scala), look for `isDivergingEpoch` and `getOffsetTruncationState`, 4.4.0.

<details>
<summary>Answer</summary>

It deletes them. The old leader is a follower now, and it fetches.
The new leader sees that the histories don't match, and it answers
with a *diverging epoch*: "in this term, my log ended here".

The follower then cuts its log at the smaller of two positions:
where the leader's term ended, and where its own did. If it
doesn't know the term, it cuts further back and asks again.

The data in this answer aren't processed: first cut, then fetch
again.

**Worry:** that's correct, and it's also data loss, if a producer
had a confirmation for these messages. With `acks=1`, it had. With
`acks=all` and enough replicas in sync, the new leader has them.

</details>

### 7. JetStream: what does the confirmation mean?

**Question:** a message has been confirmed. When is it safe on disk?

**Start:** `flushPendingMsgsLocked` and `syncBlocks` in [`server/filestore.go`](https://github.com/nats-io/nats-server/blob/v2.15.4/server/filestore.go), v2.15.4. The file has 15,293 lines, so search and don't scroll.

<details>
<summary>Answer</summary>

`flushPendingMsgsLocked` writes to the file, which means into the
memory of the operating system. Then there's an `if`: with
`sync_interval: always`, it syncs now. Otherwise it only notes
`needSync = true`, and a timer does it later. The default is **two
minutes**.

So if the *process* dies, the message survives, because the
operating system still has it. If the *power* fails, up to two
minutes of confirmed messages can be missing.

**Worry:** with three replicas, that's a sensible choice as long
as they don't lose power together. With one server, it's a
surprise. Ask where the three replicas stand.

</details>

### 8. etcd: what's in memory?

**Question:** where does etcd look for a key, and what does it cost to delete old revisions?

**Start:** `rangeKeys` in [`kvstore_txn.go`](https://github.com/etcd-io/etcd/blob/v3.7.5/server/storage/mvcc/kvstore_txn.go), then `scheduleCompaction` in `kvstore_compaction.go`, v3.7.5.

<details>
<summary>Answer</summary>

There are two steps. An index *in memory* knows for each key all
its revisions. The file (bbolt) is sorted by **revision**, not by
key. So a range of 1,000 keys is one walk through the index and
then 1,000 single lookups in the file.

Counting (`CountOnly`) needs only the index, so it's cheap.

Deleting goes in batches of 1,000 with 10 ms of rest between them,
so that other writers get their turn. After that, the *file isn't
smaller*. The pages are only free for reuse. The log shows both
numbers: the size, and the size in use.

**Worry:** every key and every revision costs memory, also those
that nobody reads. And whoever watches only the file size doesn't
see whether compaction works.

</details>

## Experiment

Prove one of the answers. Number 4 is the quickest:

```sql
CREATE TABLE t AS
  SELECT g AS sorted,
         (g * 7919::bigint % 1000003)::int AS mixed,
         repeat('x', 100) AS pad
  FROM generate_series(1, 1000000) g;
CREATE INDEX ON t (sorted);
CREATE INDEX ON t (mixed);
VACUUM ANALYZE t;
SET max_parallel_workers_per_gather = 0;
SET enable_bitmapscan = off;
EXPLAIN SELECT * FROM t WHERE sorted BETWEEN 1 AND 100000;
EXPLAIN SELECT * FROM t WHERE mixed  BETWEEN 1 AND 100000;
```

1. Before you run it: at how many rows does `mixed` change from the index to the whole table? Write a number down, then find it.
2. Set `random_page_cost` to 1.1, as many do for SSDs. In which direction does your number move, and how far?

<details>
<summary>What I got (PostgreSQL 18.7, otherwise default settings)</summary>

With `random_page_cost = 4`, the index ends at about 9,900 rows,
**1%** of the table. With 1.1, it ends at about 559,000 rows, or
**56%**. One setting, and the border moves by a factor of 56. So
don't copy such a value: test it with your own queries.

</details>

## Exercises

1. Choose a component of *your* system and write one question for each of the five forms.
2. Expedition 1 ends with a worry: the limit applies per connection. Where would you put a limit for the whole server?
3. Take one of your old half pages, or one of the answers above, and check it against the newest version. What has changed?

<details>
<summary>Solutions</summary>

1. For a pool of database connections, for example: Who wakes a
   caller that waits? When does "in use" go down if the caller
   panics? When is a commit safe? Who decides that a connection is
   broken, and what if it's only slow? What happens to a
   transaction if the caller goes away?
2. In front of the handlers, with a semaphore for the whole
   process that refuses instead of waiting (Module 10). And in
   front of the server: a limit of connections per client. The
   limit in the library can't do this, because each connection
   only knows itself.
3. There's no fixed answer. Look at whether the *function* still
   exists, whether the *default* is the same, and whether the
   *order* still holds. Defaults change most quietly. Write the
   version next to every answer, or it will be wrong one day
   without anybody noticing.

</details>

## Common misconceptions

- **"The documentation says 250, so it's 250."** It says what is meant. The code says what is counted.
- **"I have to understand the file."** `filestore.go` has 15,293 lines. The answer was in one `if`.
- **"The answer stays true."** Every answer here belongs to one version.

## What breaks this approach?

- **Reading replaces running.** For "how often" and "how long", you need a measurement.
- **The question was the wrong one.** If the answer changes nothing you'd do, it was a hobby. That's allowed, but know it.
- **The code you read isn't the code that runs.** Check the version in production, and its flags.

## Interview perspective

"How does X work?" is often a question about depth. Weak: a list of properties from the documentation. Strong: one mechanism, down to the place where it's decided, with its version and its limit: "With the default settings, JetStream syncs every two minutes, so the confirmation covers a crash of the process and not of the machine." Say where your knowledge ends. A typical follow-up is "how would you find out?", and then you name the file you'd open first.

## Solution to the prediction

(a) Yes. What counts is also how the rows lie in the table. (b) No. The default is a sync every two minutes. (c) In `beforeSleep`: first the sync, then the answers.

## Summary

- A good expedition has one question that can be answered with a place in the code.
- Five forms fit nearly everywhere: who waits, what's counted, when is it safe, who decides, what's half finished.
- A limit is only as good as the number that's compared with it.
- Note the version with every answer, and prove the important ones.

## Further reading

- [GO-2023-2102](https://pkg.go.dev/vuln/GO-2023-2102) — the Go team, 2023 (type: security notice). The attack and the repair in three paragraphs.
- [A Guide to the Go Garbage Collector](https://go.dev/doc/gc-guide) — the Go team (type: guide). Read it before expedition 2.
- [Row Estimation Examples](https://www.postgresql.org/docs/18/row-estimation-examples.html) — PostgreSQL (type: documentation). How the numbers of rows arise that `cost_index` calculates with.
- [KIP-101](https://cwiki.apache.org/confluence/display/KAFKA/KIP-101+-+Alter+Replication+Protocol+to+use+Leader+Epoch+rather+than+High+Watermark+for+Truncation) — Kafka (type: design document). Why followers cut by term, with the cases in which the older rule lost data.
