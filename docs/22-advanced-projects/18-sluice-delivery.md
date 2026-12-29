---
title: "4.2 million producers per hour, and the brokers remembered every one of them"
sidebar_label: "P4.3: Delivery"
description: "Phase 5 of the capstone: a producer may send everything twice, and it's in the log once. Where the memory for that lives, why it must be cut and copied together with the records, when it may be forgotten, what it weighs, and the half of the promise that only the consumer can keep."
---

# 4.2 million producers per hour, and the brokers remembered every one of them

On August 28, 2025, at 03:53 UTC, the Kafka brokers of PagerDuty began to run out of memory. PagerDuty is the company that wakes up other companies when something is broken.

First, one broker failed. It looked like bad hardware, so it was taken out. Then more of them failed. The team doubled the heap and restarted all brokers, one after the other, and by 10:10, everything was fine again. At 16:38, it wasn't. The larger heap was full as well, after two hours.

[The report](https://www.pagerduty.com/eng/august-28-kafka-outages-what-happened-and-how-were-improving/) names the cause. A new feature reported how customers use the API. By a mistake in its logic, it made a *new Kafka producer for each request* instead of using one for all. At the peak, that was nearly 4.2 million additional producers per hour, 84 times as many as usual. In the first incident, 18.87% of the requests that create something got an error.

The messages weren't the problem. They were small, and there weren't too many. The problem was a promise: Kafka remembers each producer, so that it can recognize repetitions. For each one, it's a few hundred bytes, and nobody watched how many there were.

You're about to build the same memory. Build its limit on the same day.

:::tip[Predict first]
(a) The leader remembers the last five batches of each producer, but only in its memory. How large a part of the repetitions gets into the log anyway, if the leader changes now and then? And if the next leader rebuilds this memory from the log? (b) A producer takes 182 bytes. How many gigabytes are 4.2 million more per hour, kept for a day? (c) A producer repeats a batch. The leader finds it in its log. May it answer "it's at offset 512" at once?
:::

## Milestone 5a: recognizing a repetition

A producer chooses a random number for itself and counts its records, from 0, for each partition. A batch is then "producer `8f3a…`, from number 300 on, 20 records". The broker expects 320 next, and compares:

| The batch begins at | It means | What the broker does |
|---|---|---|
| 320 | the next one | append |
| 300, or one of the last five | a repetition | don't append, but answer *as if* |
| 340 | one is missing | `ErrGap`. The client sends 320 first |
| older than the last five | very late | `ErrMaybe`. It can't know |

Why five? Because a producer may have five batches on their way. If the connection breaks, it repeats all five of them, and the oldest is five back.

`rememberlab` plays a partition with 50 producers. One answer in 50 gets lost, the leader changes every 2,000 batches, and old files are deleted. A few producers were offline and repeat very late:

| The broker remembers | In the log twice | Of 100,000 |
|---|---:|---:|
| nothing | 7,600 | 1,979 |
| the last batch of each producer, in its memory | 5,948 | 1,549 |
| the last five, in its memory | 648 | 169 |
| **… and the next leader rebuilds it from the log** | 194 | 51 |
| **… and each file begins with what was known before** | **0** | **0** |
| … but forgets a producer after 500 batches of others | 336 | 88 |

*(Simulated, 400,000 batches, always the same result.)*

Each line is a rule:

**The memory comes from the log.** The producer and its number are in the header of each batch, so whoever has the log has the memory: the leader, the followers, and a broker that's starting. There's no second file and no message about it. That's the row in the [table of six numbers](./12-project-sluice.md#six-numbers): this number moves *together with the batch, never alone*.

**What's cut off is forgotten.** If a follower cuts its log back to 512, then the memory of everything after it has to go, too. Otherwise it thinks later, as a leader, that it has a batch that's gone, and confirms it. The records are then missing, although nobody has made an error in the log. The simplest way: after a cut, build the memory again from the files.

**A repetition isn't confirmed at once.** That's (c). The batch is in the leader's log, but perhaps on no other disk yet. "I've got that already" is no reason to answer. The answer comes when the high watermark has passed it, as for everybody else. In code: put the client on the same list as the first time.

## Forgetting

Two things make the broker forget, and both have to be decided by you.

**Old files are deleted.** A producer sent its last batch two days ago, and that file is gone. A broker that starts now and reads its files has never heard of it. If the producer then repeats something, or goes on with number 321, it gets `ErrGap`, or worse, is taken for a new one. That's line 4 of the table.

So **each file begins with a snapshot of the memory**: all producers that were known at the moment in which the file was started. A start reads this first entry of the *oldest* file, and then everything after it. Or faster: the one of the *newest* file, and only this one file. And if a follower has to begin again at the start of the leader's log, the leader sends it this entry, too. Without it, the follower has all records and doesn't know their senders.

**Time.** A producer that has been silent for a day is probably dead. Kafka's default is [one day](https://kafka.apache.org/44/configuration/broker-configs/) as well (`producer.id.expiration.ms`). There's only one rule for this number: it has to be longer than the longest time after which a client still repeats. In the last line of the table it's shorter, and 336 batches are in the log twice.

If the network is away for longer than that, your promise is over. That belongs in the documentation, with the number.

## What does it weigh?

182 bytes for each producer in the lab, measured in Go's heap, with a map and room for five batches **[our lab]**:

| | Memory |
|---|---:|
| 50,000 new producers per hour, for a day (PagerDuty's usual number) | 0.22 GB |
| 4.2 million more per hour, after one hour | 0.77 GB |
| 4.2 million more per hour, after a day | **18.5 GB** |

The numbers for Kafka's own heap are different ones, but the form is the same: *new ones per hour × time × bytes*. The first factor belongs to your clients, and you can't see it from the messages per second.

The team at PagerDuty writes that a shorter time wouldn't have helped them, because the producers came too fast. What helps is what they've added to their list: watching how many producers there are. So:

1. **The number of known producers is a metric.** From today on, with a line for "ten times as many as last week".
2. **A limit for new ones**, per client and minute. Whoever is above it gets an error with a sentence that explains it: "you've created 1,000 producers in a minute. Use one for the whole program."
3. **Make the right thing easy.** The producer in your client library is an object that lives as long as the program. If it's needed in a handler, somebody will create it in the handler. Write that into the first line of the comment.

A limit that refuses a client is unpleasant. But it hits the *one* who makes the mistake. A full heap hits everybody.

## What G4 doesn't promise

"Each record once" holds from `Send` to the log. Outside of this section, three doors are open:

- **The program starts again.** It has a new random number. What it sends again is new to the broker.
- **The program itself repeats.** `Send` returned an error, and the code calls it a second time. That's a new number for the same content.
- **Two programs do the same work.** For the broker, these are two producers.

The first door can be closed if the producer has something durable: **its number isn't random, and its count is stored.** That's exactly what an [outbox](../14-messaging/10-outbox-and-cdc.md) has. The relay is "producer 7", and the count is the position in the table, without gaps. After a crash, it begins at the last position that it's sure of, sends a few batches for the second time, and the broker recognizes them. For this case, you've closed the way from the database into the log completely.

If the old relay is still alive while the new one starts, both send as producer 7. As long as each of them *decides* something, like where a batch ends, that goes wrong. It's a problem that you've solved twice in this project, with the epoch and with the generation, and Kafka solves it in the same way, with an epoch for producers. There's also a way without one, and [phase 9](./23-sluice-application.md#milestone-9a-a-relay-that-may-die-and-may-run-twice) goes it: let the table decide everything.

## The consumer's half

From the log to the outside, the broker can't do anything any more. A consumer reads, does its work, and moves the bookmark. Between the last two, it may die:

| Order | After a crash | |
|---|---|---|
| first the bookmark, then the work | something was never done | at most once |
| first the work, then the bookmark | something is done twice | at least once |
| both in one transaction | neither | only if the work is in *one* database |

You know that from [Module 14](../14-messaging/06-consumers.md#the-position). What's new is what *your* log adds to it, and it's more than most people use:

> **`(partition, offset)` is a perfect key.** G1 says that a confirmed record never changes its place. So the same record has the same key, for every consumer, after every crash, for ever.

The consumer writes this key along with its result, and if it's there already, the work has been done. No library and no hash of the content, 12 bytes. But only for records that came into the log once. If the *producer* sent it twice through one of the three doors, it has two offsets. Then you need a key from the business, like the number of the order ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md#line-5-the-key)).

So "exactly once" is a chain, and each link has its own token:

```mermaid
flowchart LR
  D["database<br/>outbox"] -->|"number of<br/>the producer"| L["log"]
  L -->|"generation +<br/>bookmark"| C["consumer"]
  C -->|"partition,<br/>offset"| E["result"]
```

Draw this for `DESIGN.md`, and write under each arrow who *checks* the token. If nobody does, the arrow says "at least once".

### Why no transactions?

"Read from A, write to B and C, and move the bookmark, all or nothing." Kafka can do that, and you've [measured it](../14-messaging/05-producers-and-transactions.md). What would it take here?

- a coordinator that writes down "open", "decided", "done" for each transaction, in its own copied log
- a mark in each partition at the end: "what producer 7 wrote before this is valid"
- readers who wait for this mark. So there's a *second* high watermark, and one hanging program stops everybody who reads
- an epoch for each producer, so that an old one can't write into a new transaction

That's another phase as large as replication. And it ends at the border of the log: a mail that was sent isn't taken back. For almost all programs, the key from above is enough. If you want to build it one day, everything that you need is there. That's the best that you can say about a feature that you've left out.

## Finished when

- `producers` and `everything` pass with 5,000 seeds each, and with `-race`
- the client repeats by itself, for 30 seconds, with waiting times that grow and [chance](../11-distributed-foundations/06-retries-as-a-protocol.md). `ErrMaybe` only reaches the caller when the time is over
- three real processes, ten producers, `kill -9` in a loop for an hour. `sluice check` finds each number exactly once, in its order
- the number of known producers is in `sluice describe`, and there's a limit
- `DESIGN.md` has a page "what we don't promise", with the three doors and a number of days

**And then a break.** That's the first half of the capstone, and the system is complete: it takes, keeps, copies, survives and delivers. Before you go on with [Part 4](./19-sluice-performance.md), read your design from phase 0 again. Mark each sentence that has turned out to be wrong. There will be five or six. They're the beginning of the story that you'll tell in the defense.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/rememberlab   # 1 s
```

1. Let old files be deleted only after 5,000 batches (`keep`). Suddenly line 4 is 0 too. Why isn't that a solution?
2. Let the last three lines remember three batches instead of five. Predict: is that twice as bad as five, or ten times?
3. In your own broker, make a producer for each record, as in the story, for ten minutes. How long until the heap has doubled? Does anything in your metrics show the reason?

## Exercises

1. **Reasoning.** The follower's memory comes from the batches that it copies. The leader's memory comes from the batches that it appends. Name one moment in which the two are different, and show that it does no harm.
2. **Debugging.** After an update of the client library, `ErrGap` appears a hundred times per minute, always right after a change of leaders, and the producers never recover. Before the update, a producer had one batch on its way, now it's five. What's missing in the client?
3. **Design.** A consumer sends mails. How do you get as close to "once" as possible, and which promise do you give to the product owner?
4. **Decision.** Somebody wants to recognize repetitions by the *content*: a hash of each record, kept for an hour. "Then we don't need producer numbers, and all three doors are closed." What do you say?

<details>
<summary>Solutions</summary>

1. The leader has appended a batch, and the follower hasn't fetched it
   yet. If the leader dies now, the follower doesn't know the batch,
   and it doesn't have it either. The producer repeats, the follower
   (now the leader) appends it. It's there once. The memory may be
   *behind* as long as the log is behind by the same amount. That's
   why the two must never move separately.
2. The order of the repetitions. Batches 1 to 5 are on their way, and
   the new leader has only 1 and 2. If the client repeats 4 first, or
   sends the new batch 6, it's a gap. After an error, it has to stop,
   collect everything that isn't confirmed, and send it again from
   the oldest one on. And after ErrGap in the same way. "Never
   recover" means that it always repeats only the refused one.
3. Write the key (partition, offset) with "I'm sending it now" into
   the database, then send, then "sent". After a crash between the
   two, you don't know. Many mail services take a key of yours and
   recognize the repetition: then use (partition, offset) for that.
   Without it, you choose per kind of mail: a password mail rather
   twice, an advertisement rather not at all. The promise is: "once,
   and in a crash, for a few mails, twice".
4. Two equal records aren't always a repetition. "+1" twice within an
   hour is two times +1. If the content has a unique number, you
   don't need the hash, but the number. It also costs far more: one
   entry per *record* and not per producer. With 10,000 records per
   second, that's 36 million per hour. It's a good idea in the
   consumer, for a topic where you know the content. In the broker,
   it's a guess about the meaning of other people's data.

</details>

## Common misconceptions

- **"The producer number is a kind of login."** It's a sender for repetitions. Whoever may write is a different question, in phase 8.
- **"More memory solves it."** PagerDuty doubled it twice. It bought them hours, and that was right, and it wasn't the solution.
- **"Exactly once is a property of the broker."** It's a property of the whole chain. The broker has the two links in the middle.
- **"The follower doesn't need the memory."** It needs it in the very second in which it becomes the leader. Then it's too late to begin.

## What breaks this design?

- **The snapshot gets large.** With a million producers, each new file begins with 40 MB or more. Files are started often in small partitions. Then the snapshot belongs into a file of its own, as in Kafka.
- **All clients are new at once.** After a deployment, 5,000 programs start, and each one is a new producer in 100 partitions. That's half a million entries within a minute. Your limit mustn't hit that.
- **The clock for forgetting runs in each broker.** The leader still remembers a producer, and the follower has forgotten it a minute earlier. With a day, that doesn't matter. With a minute, it's an error.

## Interview perspective

"Do you support exactly once?" is a trap, and both short answers are wrong. Draw the chain with its three arrows and say who checks what: the broker recognizes what one producer repeats, the generation protects the bookmark, and the last arrow belongs to the consumer. Then give away the best part: my log gives each record a key that never changes, so the consumer's half costs 12 bytes. If you have a minute left, tell the story of PagerDuty, and that you've limited the number of producers. It shows that you think about what a promise *costs*, and not only about whether it's kept.

## Solution to the prediction

(a) In the lab, **648** of 7,600, a twelfth, because each change of leaders empties the memory. With the log, it's 194, and those come from deleted files. (b) **18.5 GB.** (c) **No.** Only when the high watermark has passed it. Until then, the leader may be the only one who has it.

## Summary

- A producer has a number and counts. The broker remembers the last five batches of each.
- This memory is a part of the log: it's written, copied, cut and rebuilt together with it. Each file begins with what was known before.
- A repetition is confirmed when it's final, not when it's found.
- New ones per hour × time × bytes. Watch the first factor, and limit it.
- `(partition, offset)` never changes. That's the consumer's key.

## Further reading

- [August 28 Kafka Outages: What Happened and How We're Improving](https://www.pagerduty.com/eng/august-28-kafka-outages-what-happened-and-how-were-improving/) — PagerDuty (type: incident report). Also read how long the first theory survived, and what the outbox saved.
- [KIP-98: Exactly Once Delivery and Transactional Messaging](https://cwiki.apache.org/confluence/display/KAFKA/KIP-98+-+Exactly+Once+Delivery+and+Transactional+Messaging) (type: design document). The first half is this chapter. The second half is the section "Why no transactions?", in 30 pages.
- [Module 13: Exactly-once effects](../13-consensus-and-coordination/12-exactly-once-effects.md) (type: chapter in this book). The same memory inside a state machine.
