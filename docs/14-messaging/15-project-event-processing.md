---
title: "Project P3.5 · Event processing system"
sidebar_label: "Project: Event processing"
description: "Consumers that share partitions, count per minute by the time of the event, and lose or double nothing, although they are killed in the middle of a batch. With reprocessing from an old position while the live system keeps running."
---

# Project P3.5 · Event processing system

**Module:** 14 · Messaging & Event-Driven Systems · **Level:** 3 · **Builds on:** P2.7 · **Code:** `projects/streamproc/`

## Why are we building this?

"Count the sales per shop and minute." It's a five-line query until the events arrive late, a consumer dies in the middle of a batch, a second one takes over its partitions, and somebody discovers a bug and wants the last week calculated again.

You build a small engine that can do all of this, and a test that kills it for an hour and then compares every single number with the truth. After that, Flink and Kafka Streams are no longer magic, but a list of decisions that you've already made once yourself.

## What concepts does it teach?

- **Position, state and result in one step** ([Chapter 13](./13-stream-processing.md#state-that-survives-a-crash)).
- **Partitions with an owner**: assign, hand over, fence ([Chapter 7](./07-rebalancing.md)).
- **Event time, watermarks, corrections** ([Chapter 13](./13-stream-processing.md#the-watermark)).
- **Reprocessing** next to the live system.
- **Chaos with an exact criterion**: the correct result is known.

## What are we deliberately NOT implementing?

- **A broker.** The log comes from Kafka (or NATS JetStream). Your own one is the [capstone](../00-orientation/05-capstone.md).
- **Kafka's consumer group.** You use the broker only as a log with partitions, and you distribute them yourself. Otherwise the most interesting part would be hidden in the client.
- **Joins, SQL, sessions.** One operator: aggregate per key and window.
- **State larger than memory.** Think about it in `DESIGN.md`, don't build it.

## What assumptions are we making?

- The log keeps events for longer than the longest outage, and gives them out in the same order every time.
- Every event has an ID, a time and a key. Duplicates in the log are possible, because the producer repeats.
- PostgreSQL holds positions, state and results. It is the only thing that has to be consistent.
- Workers crash, stand still for a minute, and don't know that they've lost their partitions.
- Producers' clocks are wrong by seconds, and a single one by hours.

## What would break at larger scale?

- **PostgreSQL for each checkpoint.** 100 partitions × 1 checkpoint per second × 10,000 changed windows, and the database is the bottleneck.
- **State in memory.** With 10 million keys and corrections for one day, it no longer fits.
- **One hot key** is limited to one worker. Adding up in two stages would be necessary.
- **Reprocessing** a year of events needs more than one night.

## How could we evolve it?

- Module 15 ([instrumentation pass](../15-observability/11-project-instrumentation-pass.md)): lag in seconds, delay of the watermark and duration of a checkpoint as metrics.
- [Module 18](../18-testing/09-a-world-from-one-seed.md): the same chaos test in a deterministic simulation.
- The [capstone](../00-orientation/05-capstone.md) replaces Kafka with your own log.

---

## Specification

### Interface

```go
// Package streamproc aggregates events per key and window of event time.
package streamproc

type Event struct {
	Partition int32
	Offset    int64
	ID        string // recognizes a repetition by the producer
	Key       string
	Time      time.Time // when it happened
	Value     []byte
}

// A Log is the source. It knows no groups and stores no positions.
type Log interface {
	Partitions(ctx context.Context) ([]int32, error)
	Read(ctx context.Context, p int32, from int64, max int) ([]Event, error)
}

// An Aggregate has to be deterministic: no clock, no random numbers,
// no calls to others.
type Aggregate[S any] interface {
	Add(state S, e Event) (S, error)
	Encode(S) ([]byte, error)
	Decode([]byte) (S, error)
}

type Pipeline struct {
	Name       string        // "sales". Positions, state and results belong to it
	Version    int           // a new version is a new run with its own results
	Window     time.Duration // fixed windows
	Tolerance  time.Duration // watermark = newest time − Tolerance
	Lateness   time.Duration // how long corrections are possible
	IdleAfter  time.Duration // a partition silent for so long holds up nobody
	Checkpoint time.Duration
}
```

### Tables

| Table | Key | Content |
|---|---|---|
| `partitions` | pipeline, version, partition | owner, **epoch**, lease until, **next offset**, watermark |
| `windows` | pipeline, version, partition, window, key | state, closed yes/no |
| `results` | pipeline, version, window, key | value, revision |
| `seen` | pipeline, version, partition, event ID | for as long as repetitions are possible |

### The checkpoint

Everything in *one* transaction:

```sql
BEGIN;
UPDATE partitions SET next_offset = $new, watermark = $w
 WHERE pipeline = $p AND version = $v AND partition = $n
   AND epoch = $mine AND next_offset = $old;
-- 0 rows: somebody else has the partition. Stop, and throw everything away
INSERT INTO windows … ON CONFLICT … DO UPDATE SET state = excluded.state;
INSERT INTO results … ON CONFLICT …
  DO UPDATE SET value = excluded.value, revision = results.revision + 1;
COMMIT;
```

The first statement is the most important one. It is a fencing token and a check of the position at the same time.

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| After the end, every result equals the truth from the test | all events within `Lateness` | `TestChaos_ExactResults` |
| A worker without the partition changes nothing | always | `TestPausedWorker_IsFenced` |
| An event that is twice in the log counts once | second one within the time for which `seen` remembers | `TestProducerRepeats` |
| Events that are too late are counted, not lost silently | always | `TestTooLate_IsReported` |
| A change of owner stops only the partitions that move | always | `TestCooperative_OthersContinue` |
| A new version doesn't change the results of the old one | always | `TestReprocess_SideBySide` |
| The same input gives the same results, regardless of checkpoints, crashes and number of workers | the aggregate is deterministic | `TestDeterministic` |

## Design

**Who assigns partitions?** The simplest way: every worker takes a free one with a lease, as in P2.7. Nobody needs a leader. When a new worker comes, how does it get partitions if all of them have an owner? Those who have more than their share give some back. How do they know their share? Write the rule down so that ten workers starting at the same time come to rest after a few seconds, and prove it with a test.

**Handover.** Worker A gives back partition 3: stop reading, checkpoint, release the lease. B takes it, reads the position and state. Measure the standstill. Compare it with a crash.

**State and results by partition.** The same key is always in the same partition, so `windows` can contain the partition, and two workers never write the same row. What happens if the topic gets more partitions? ([Chapter 6](./06-consumers.md#more-partitions-later))

**The watermark per partition, and for the result?** If results per *shop* are published and a shop lies in one partition, the watermark of this partition is enough. For "sales of all shops", you need the smallest of all partitions, and suddenly the workers depend on each other. Begin with the first. The second is an extension.

**Reprocessing.** Version 2 of the pipeline starts at an old position and writes into its own rows. When it has caught up, a view is switched from version 1 to 2. What has to be compared before that? How do you limit its speed so that the live version doesn't suffer?

```mermaid
flowchart LR
    L[("Log<br/>8 partitions")] --> W1["worker 1<br/>P0, P1, P2"]
    L --> W2["worker 2<br/>P3, P4, P5"]
    L --> W3["worker 3<br/>P6, P7"]
    W1 -- "one transaction:<br/>position + state + results" --> D[("PostgreSQL")]
    W2 --> D
    W3 --> D
    D --> V["view: version 1"]
    R["reprocessing<br/>version 2, from offset 0"] --> D
    L --> R
```

## Build guide

1. **A log in memory** and a generator for events: late ones, duplicates, wrong clocks. The generator calculates the *right* results too. It's the most important part of the project.
2. **One worker, one partition**: aggregate, windows, watermark. No database yet.
3. **The checkpoint**, and crashes between any two steps.
4. **Corrections**, `Lateness`, deleting old windows.
5. **Several workers**: leases, epochs, handover.
6. **Kafka** as the log, with `franz-go` and manually assigned partitions.
7. **The chaos test.**
8. **Reprocessing** and switching over.

## Testing

**The criterion is exact**: at the end, *every* number in `results` must be equal to the generator's. Not "approximately", not "no errors in the log".

The chaos test runs for an hour, or a minute in CI. Every few seconds, chance does one of these: kill a worker (`SIGKILL`), stop one for longer than its lease (`SIGSTOP`), start one more, cut off the database for a few seconds, restart a broker, let the producer send a batch twice.

`TestDeterministic` is worth just as much, and is cheap: the same events with 1, 3 and 8 workers, with checkpoints every 10 and every 10,000 events. The results must be identical, byte for byte. (Which data structure in Go makes this fail the first time?)

Mutations, at least one test must fail each time: results outside the transaction. `WHERE epoch` is missing. The watermark of all partitions together instead of one each. `seen` isn't in the transaction. The state isn't thrown away after a lost lease. A result is written with `value = value + …`.

## Measurement

1. **Throughput** per worker and in total with 1, 2, 4 and 8 workers. Where does it stop, and what is the bottleneck?
2. **Checkpoint interval** of 0.1, 1 and 10 seconds: throughput, delay of the results, and events repeated after a crash. Draw the curve and choose a value.
3. **Standstill of a partition** during a handover, a deployment of all workers and a crash. Compare with [Chapter 7](./07-rebalancing.md).
4. **Late events**: for tolerances of 1, 10 and 60 seconds, the number of corrections and the delay until a window is closed.
5. **Reprocessing**: how fast compared with real time, and how much does the live version slow down?

## Definition of done

- [ ] The chaos test runs for an hour, and every result is exactly right
- [ ] `TestDeterministic` passes with different numbers of workers and checkpoint intervals
- [ ] Every mutation is found
- [ ] A worker that stood still for a minute writes nothing after waking up, and the test proves it
- [ ] A deployment of all workers stops no partition for longer than 2 seconds
- [ ] Too late events, duplicates and fenced workers appear in metrics
- [ ] A bug in the aggregate was fixed by reprocessing, while the live version kept running
- [ ] `DESIGN.md` answers: what happens, in order, when a worker dies in the middle of a batch? What does your system guarantee that Kafka's transactions wouldn't, and the other way round?
- [ ] `REPORT.md` contains the five measurements with machine and versions

## Extensions

- **A total over all partitions**, with a common watermark and a second stage.
- **State on the disk** with `minikv` (P2.3), and checkpoints that only contain changes.
- **Results to Kafka** instead of PostgreSQL, with transactions. Compare the code.
- **Sessions** instead of fixed windows. What happens if a late event connects two of them?

## Interview perspective

With this project, you can answer "design a system that counts ad clicks" from experience: why event time, why a watermark per partition, why position and result belong in one transaction, and how to correct a week with a bug. The strongest sentence is about the test: "I killed it for an hour and compared every number with the truth." Hardly anybody can say this about their own system. [Module 20](../20-system-design/13-event-processing.md) takes the same clicks further: what do you do when the numbers are correct today, and something new is known tomorrow?

## Further reading

- [MillWheel: Fault-Tolerant Stream Processing at Internet Scale](https://research.google/pubs/millwheel-fault-tolerant-stream-processing-at-internet-scale/) — Akidau et al., VLDB 2013 (type: paper). State, position and fencing in one atomic write to Bigtable. It's your design, in large.
- [Stateful stream processing](https://nightlies.apache.org/flink/flink-docs-stable/docs/concepts/stateful-stream-processing/) — Apache Flink (type: documentation). The other way: pictures of the state with barriers instead of a transaction per partition.
- [Kafka Streams: core concepts](https://kafka.apache.org/44/streams/core-concepts/) — Apache Kafka (type: documentation). Time, state and processing guarantees in the third way, with topics.
