---
title: "Checkpoint: seven orders, one storm and a thousand good events"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 14: judge eight observations, trace duplicate and missing payments through producer, broker and consumer, stop a rebalancing storm, repair what a dead letter queue has done to the order, and decide for a parcel company."
---

# Checkpoint: seven orders, one storm and a thousand good events

Set aside 130 minutes. Part A is about single observations, Part B is an incident with payments, Part C a consumer group that no longer gets anything done, Part D a dead letter queue, and Part E a set of short decisions. Write down your answers before you open a solution.

:::warning[Attempt first]
Two sentences are forbidden in your answers: "Kafka guarantees exactly once" and "then it goes to the dead letter queue". Say who recognizes the repetition, and who looks into the queue.
:::

All logs and numbers are constructed. The calculations in parts C and D were checked with a program.

## Part A: eight observations (25 minutes)

For each: is it **normal**, an **error in the configuration**, or an **error in the program**? How does it come about, and what would you look at next?

1. A topic without compaction. A consumer prints the offsets 100, 101, 103, 104. Number 102 doesn't appear, not even on the second attempt.
2. A compacted topic, read from the beginning. The key `c17` appears twice, with different values.
3. A compacted topic with customers. A service was switched off for three days and continues at its old position. It knows a customer that is no longer in the topic at all.
4. Three copies, `min.insync.replicas=2`, `acks=all`. Two brokers fail. Producers get `NOT_ENOUGH_REPLICAS`, consumers can read everything that was written before.
5. A producer has logged: "event e-17 confirmed, partition 3, offset 5,000". In the topic, partition 3 has event e-940 at offset 5,000. Event e-17 is nowhere.
6. A group with 8 partitions. Seven have a lag of 0. The lag of the eighth grows by 40 per second. Its position hasn't moved for 20 minutes.
7. All groups that read a certain partition have a lag that grows equally. No consumer has errors or load. A console consumer with default settings shows the newest events at once.
8. The lag of a group is 0. The source has written 1,000,000 events, the target has received 999,692. No error in any log.

<details>
<summary>Solution to Part A</summary>

1. **Normal.** The offset belongs to something that a consumer doesn't get to see: the marker at the end of a transaction, or a record of an aborted one if it reads with `read_committed`. Offsets rise, but they don't have to be without gaps. Whoever counts events by subtracting offsets counts wrongly ([Chapter 5](./05-producers-and-transactions.md)).
2. **Normal.** Compaction guarantees *at least* the last value. The active segment isn't touched, and the cleaning runs only from time to time ([Chapter 3](./03-the-log.md#by-key-compaction)). A program that relies on "exactly one" has an error.
3. **Error in the operation.** The tombstone was deleted after `delete.retention.ms` (24 hours), and the reader was away for longer. It must start from the beginning with an empty state, or the time must be longer than any absence.
4. **Normal, and wanted.** One copy isn't enough for the promise, so the partition refuses writes and still answers reads. Look at why two brokers fail at once: the same rack, the same deployment? ([Chapter 4](./04-broker-replication.md))
5. **Error in the configuration.** The confirmation came from the leader alone (`acks=1`), or an unclean election was allowed. The old leader died before a follower had the event, and the new one gave out offset 5,000 again. Look for a change of the leader epoch at this offset. All events confirmed shortly before are in danger.
6. **Error in the program**, most likely. If the position stands still, the consumer hangs at *one* event: it's retried forever, or a call has no deadline. (With a hot key, the position would move, only too slowly.) Look at the event at the committed position ([Chapter 8](./08-retries-and-dead-letters.md)).
7. **Error in a third program.** A transaction is open, and readers with `read_committed` can't get past it. The console consumer reads uncommitted records, so it sees everything. Look for the producer with the open transaction, and at its time limit ([Chapter 5](./05-producers-and-transactions.md#one-stalled-program-stops-all-readers)).
8. **Can't be decided yet.** Lag 0 only says that the position is at the end. Two typical causes: the consumer was away for longer than the retention and `auto.offset.reset` skipped the gap ([Chapter 9](./09-lag-and-backpressure.md#lag-beyond-the-retention)), or the position was committed before the work was done ([Chapter 6](./06-consumers.md#the-position)). To tell them apart, look at *which* events are missing: one continuous block per partition, or a few around each restart?

</details>

## Part B: seven orders (40 minutes)

A shop. `checkout` writes an event `payment.requested` for each order into the topic `payments`. `payer` reads it and charges the customer's card at a bank. On one afternoon, several customers are charged twice, and some not at all.

The team says:

> We have three copies and `min.insync.replicas=2`. So nothing can get lost. The duplicates come from Kafka, because we haven't switched on exactly-once.

**Configuration**

```text
topic payments          3 partitions, 3 copies, min.insync.replicas=2

checkout (Java)         acks=1
                        delivery.timeout.ms=3000
                        request.timeout.ms=1000
  try { producer.send(event).get(); }
  catch (ExecutionException e) { producer.send(event).get(); }   // once more

payer (Java)            enable.auto.commit=true        (every 5 s, in poll)
                        session.timeout.ms=45000
  poll() → each event into a channel → 8 threads: call the bank
  Each attempt sends a new random Idempotency-Key. Timeout 5 s, then again
```

**The topic**, all events for the orders in question:

```text
partition  offset  epoch   created        event    order
        2   70411      8   14:02:11.250   e-901    5001
        2   70412      8   14:02:11.251   e-902    5077
        2   70413      8   14:02:11.250   e-901    5001
        2   70414      8   14:02:11.251   e-902    5077
        0   88120      8   14:05:40.100   e-955    5002
        0   88164      8   14:05:43.120   e-955    5002
        1   61007      8   14:07:02.004   e-990    5003
        1   61010      8   14:07:02.911   e-991    5003
        0   88391      8   14:11:19.702   e-1033   5004
        1   61655      8   14:20:30.871   e-1102   5005
        1   62388      9   14:31:17.020   e-1201   5121
        2   70980      8   14:40:01.830   e-1310   5007
```

**Logs**

```text
payer-2   14:11:20.1  start order=5004 (partition 0, offset 88391)
payer-2   14:11:20.9  bank: 201 charged, order=5004
          14:11:21.0  payer-2 killed: out of memory
payer-4   14:12:05.3  assigned partition 0, position 88390
payer-4   14:12:05.9  start order=5004 (partition 0, offset 88391)
payer-4   14:12:06.6  bank: 201 charged, order=5004

payer-3   14:20:31.0  polled partition 1, offsets 61500 to 61699
payer-3   14:20:35.9  poll: auto-commit partition 1 → 61700
payer-3   14:20:36.4  start (partition 1, offset 61612)
payer-3   14:20:36.5  SIGTERM, leaving the group, exit
payer-1   14:20:37.2  assigned partition 1, position 61700

checkout  14:31:07.712  confirmed e-1190 order=5006, partition 1, offset 62388
control   14:31:16.9    broker 2 fenced. Partition 1: leader 3, epoch 9
broker 2  14:33:40.2    partition 1: truncating to offset 62380 for epoch 8

payer-1   14:40:02.0  start order=5007 (partition 2, offset 70980)
payer-1   14:40:07.0  bank: timeout, trying again
payer-1   14:40:07.8  bank: 201 charged, order=5007
bank      14:40:06.4  order=5007  201  key 5b0e…
bank      14:40:07.7  order=5007  201  key c41d…
```

**Questions**

1. Make a table for the orders 5001 to 5007: how often is the event in the topic, how often was the customer charged, and which component caused it?
2. 5001, 5002 and 5003 are all in the topic twice. How do you tell from the table that they have three different causes?
3. How many events of partition 1 were lost with 5005? Give a lower and an upper bound.
4. What do you know about other orders around 14:31? How do you find them?
5. For each of these proposals: which of the seven would it have prevented, alone?
   - (a) `enable.idempotence=true`, and `acks=all`, which it needs
   - (b) only delete the line `acks=1`
   - (c) transactions in Kafka, and `read_committed`
   - (d) `payer` stores (partition, offset) in its database after charging and skips what it already knows
   - (e) the same with the ID of the event
   - (f) the order number as the `Idempotency-Key` for the bank
   - (g) commit the position only after the work
6. What is the smallest set that repairs all seven? What's wrong with (f) if an order can be paid in two parts, and what do you use instead?
7. How do you find *all* affected orders of the last 30 days?

<details>
<summary>Solution to Part B</summary>

**1.**

| Order | In the topic | Charged | Cause |
|---|---:|---:|---|
| 5001 | 2 | 2 | the Kafka client in `checkout` sent the batch again |
| 5002 | 2 | 2 | the *code* of `checkout` sent the event again |
| 5003 | 2 | 2 | two requests: probably the customer clicked twice |
| 5004 | 1 | 2 | crash of `payer-2` between charging and committing |
| 5005 | 1 | **0** | the position was committed before the work |
| 5006 | **0** | **0** | the leader had confirmed alone and then died |
| 5007 | 1 | 2 | `payer` repeated the call with a new key |

(5077 has the same fate as 5001.)

**2.** By the time of creation and the event ID.

- **5001**: the same ID, the *same* time, directly one after the other, and a whole batch (with 5077). The client sends the identical bytes again when an answer is missing. The records are the same down to the millisecond.
- **5002**: the same ID, but 3.02 s later. That's `delivery.timeout.ms`: the client gave up, the `catch` called `send` again, and that creates a new record with a new time. The first attempt had arrived after all.
- **5003**: *different* IDs. For `checkout`, these were two separate wishes.

**3.** The poll had returned the offsets up to 61699, and the commit said 61700. The last one started was 61612. So **61613 to 61699, 87 events, were never begun**. In addition, up to 8 threads were in the middle of the work when the process ended (among them 61612). Their charges may have happened or not. So between 87 and 95. Order 5005 has offset 61655: never begun.

**4.** Broker 2 had to cut off everything from 62380 on. So at least the offsets 62380 to 62388 had existed there, **at least nine events**, and all of them had been confirmed or were about to be. Offsets after 62388 are possible. You find them in the log of `checkout`: all confirmations for partition 1 with an offset from 62380 on, before 14:31:16.9. Compare them by event ID with the topic. If `checkout` didn't log confirmations, only the comparison from question 7 helps.

`min.insync.replicas=2` was useless: it only applies to producers with `acks=all`.

**5.**

| | 5001 | 5002 | 5003 | 5004 | 5005 | 5006 | 5007 |
|---|---|---|---|---|---|---|---|
| (a) idempotence + `acks=all` | **yes** | no | no | no | no | **yes** | no |
| (b) delete `acks=1` | **yes** | no | no | no | no | **yes** | no |
| (c) transactions | yes | no | no | no | no | yes | no |
| (d) remember the offset | no | no | no | not reliably | no | no | no |
| (e) remember the event ID | yes | yes | no | not reliably | no | no | no |
| (f) order number to the bank | **yes** | **yes** | **yes** | **yes** | no | no | **yes** |
| (g) commit after the work | no | no | no | no | **yes** | no | no |

- (a) and (b) have the same effect, because without the line, both defaults apply again. Write it down explicitly anyway: then nobody switches it off by accident.
- (c) brings nothing beyond (a) here. The bank isn't in the transaction.
- (d) and (e) for 5004: the charge and the note in the database are again two steps. `payer-2` died 0.1 s after the bank's answer. Was the note stored by then? If you store it *before* the charge, a crash loses the payment instead.
- (f) repairs every duplicate, no matter where it was created, because it's checked **where the effect happens**.
- (g) repairs the loss and creates *more* repetitions. That's fine with (f), and dangerous without.

**6.** **(f) + (g) + (a).** The bank recognizes repetitions, nothing is skipped, and nothing confirmed gets lost.

With partial payments, the second part would have the same key as the first, and the bank would answer "already done". So the key must identify the *intention*: `checkout` creates a payment with its own ID in its database, in the same transaction as the order (and with a rule for how many open payments an order may have, which also stops the double click). This ID travels in the event and goes to the bank as the key.

What remains: `checkout` writes to its database and then to Kafka. If it crashes in between, the event is never sent. That's the [outbox](./10-outbox-and-cdc.md), and no log in this incident would have shown it.

**7.** Not with the logs, but by comparing the two ends: orders in the database of `checkout` with the list of charges from the bank. For each order, there must be exactly one charge with the right amount. More than one: pay back. None: look into it. This comparison is independent of all seven causes, and also finds the eighth. Run it every night from now on.

</details>

## Part C: the storm (25 minutes)

The group `invoices` creates PDFs. For each event, it calls a PDF service, one after the other, and at the end of a poll, it commits. Then it sends the invoice by mail.

```text
topic invoices    12 partitions, 10 events per second in total
group invoices    4 consumers, cooperative assignment
                  max.poll.records=500, max.poll.interval.ms=300000,
                  session.timeout.ms=45000
```

A PDF normally takes 40 ms. Since 09:00, it's been taking 700 ms, because of a problem at the supplier. It'll last until the evening.

```text
09:04:10  inv-1   poll: 500 events, partitions 0, 1, 2
09:04:12  inv-3   poll: 500 events, partitions 6, 7, 8
09:09:10  inv-1   poll interval of 300000 ms exceeded, leaving the group
09:09:11  coord   generation 42, 3 members: inv-2, inv-3, inv-4
09:09:12  inv-3   poll interval of 300000 ms exceeded, leaving the group
09:09:13  coord   generation 43, 2 members: inv-2, inv-4
09:10:00  inv-1   commit of 500 events failed: not a member of this group
09:10:01  coord   generation 44, 3 members: inv-1, inv-2, inv-4
09:10:01  inv-1   poll: 500 events, partitions 0, 1, 2
09:10:02  inv-3   commit of 500 events failed: not a member of this group
…
09:20:00  on-call: 4 more consumers started, now 8
…
09:58:00  coord   generation 131, 7 members
10:00:00  position of all partitions: as at 09:04. Lag 33500, rising
          support: customers get the same invoice again and again
```

**Questions**

1. Why were the consumers thrown out, although they sent heartbeats all the time? Prove it with a calculation. From what duration per PDF on does this begin?
2. Why does the position not move at all, although all of them work all the time? About how many PDFs have four consumers created in an hour, and what for?
3. Why did the four additional consumers not help?
4. It's 10:00. You can change the configuration and restart within a minute. What is the smallest change that makes the group progress again?
5. Is that enough? Calculate the throughput for 4 and for 8 consumers after your change, and the time until the lag is gone.
6. What else do you change today, and what about the mails?
7. A colleague says: "With `franz-go` this wouldn't have happened." Is that right?

<details>
<summary>Solution to Part C</summary>

**1.** 500 events × 0.7 s = **350 s**, and only 300 s are allowed between two polls. The heartbeats come from another thread and say that the *process* is alive. The second clock asks whether it *progresses*. It begins at 300 s ÷ 500 = **0.6 s per PDF**, if a poll returns the full 500, which is only the case with a backlog. That's why it started some minutes after the PDFs had become slow.

**2.** The position is only committed at the end of a batch. At 350 s, the consumer has long lost its membership, and the commit is refused. The 500 events are done again, by itself or by another one. Every batch ends this way, so there's **no progress at all**. Four consumers create 4 ÷ 0.7 = 5.7 PDFs per second, that is about **20,600 per hour**, all for the same events at the beginning of the backlog.

**3.** A consumer with one or two partitions also gets 500 events per poll if there are enough of them waiting, and also needs 350 s. So the additional ones are thrown out too. They bring more rebalances, twice the load on the PDF service (which may make it slower still), and twice as many repeated mails.

**4.** `max.poll.records` down to 50. Then a batch takes 35 s, and every commit succeeds. (Raising `max.poll.interval.ms` to 10 minutes works too: 350 s are less than 600. But then, a consumer that really hangs also keeps its partitions for ten minutes, and each crash repeats up to 500 events.)

**5.** No. The storm is over, but the *capacity* isn't enough:

| | Events/s | Compared with 10/s | Lag of 33,500 gone after |
|---|---:|---:|---:|
| 4 consumers | 5.7 | −4.3 | never, it grows |
| 8 consumers | 11.4 | +1.4 | 23,450 s, 6.5 hours |
| 8 consumers, 4 threads each, by customer | 45.7 | +35.7 | 938 s, **16 minutes** |

These are two different problems with the same symptom. At 40 ms per PDF, 4 consumers managed 100 per second, and nobody noticed how the reserve was tied to this one number.

**6.** More parallel work per consumer, divided by customer ([Chapter 6](./06-consumers.md#how-do-you-get-faster)), if the PDF service can take it: 32 calls at the same time instead of 8. Ask, or increase step by step. A deadline for every call. An alarm on "the position hasn't moved for 5 minutes although there is lag", which would have rung at 09:10.

The mails first: they're the only damage that customers notice. Each mail needs an ID made of the invoice number, and a table of what has been sent. Until that works, stop sending. And generate a PDF only if it doesn't exist yet: store it under the invoice number. Then even a repeated batch is fast.

**7.** Half. `franz-go` 1.22 has no limit for the time between two polls. The consumers would have stayed members, the commits would have succeeded, and there would have been no storm. But the throughput would have been the same 5.7 per second, and the lag would have grown. And a handler that hangs forever would keep its partitions forever. A missing alarm isn't a solution.

</details>

## Part D: a thousand good events (25 minutes)

The topic `accounts` contains events for customers' accounts, with the customer as the key, about 25 per second. Eight workers share its partitions. On Tuesday, the database isn't reachable from 10:00:00 to 10:00:40. The consumer does what it was built for:

```go
func (w *Worker) Run(ctx context.Context) error {
	for {
		fs := w.cl.PollFetches(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fs.EachRecord(func(r *kgo.Record) {
			var err error
			for attempt := 0; attempt < 3; attempt++ {
				if err = w.handle(ctx, r); err == nil {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			log.Printf("sending to the DLQ: %v", err)
			dead := &kgo.Record{Topic: "accounts.dlq", Value: r.Value}
			w.cl.Produce(ctx, dead, nil)
		})
		if err := w.cl.CommitUncommittedOffsets(ctx); err != nil {
			log.Printf("commit: %v", err)
		}
	}
}

// Redrive brings everything back after the cause has been repaired.
func (w *Worker) Redrive(ctx context.Context) {
	fs := w.dlq.PollFetches(ctx)
	fs.EachRecord(func(r *kgo.Record) {
		again := &kgo.Record{Topic: "accounts", Value: r.Value}
		w.cl.Produce(ctx, again, nil)
	})
	w.dlq.CommitUncommittedOffsets(ctx)
}
```

`handle` returns an error if the database isn't reachable, but also if an operation isn't allowed: a withdrawal without enough money, or any movement on a closed account.

Around 1,000 events end up in the dead letter queue. The alarm is set to 5,000. On Thursday, somebody finds them and calls `Redrive` until the queue is empty. Three customers:

```text
Tue 09:50:00  ana  address = "A Street"
Tue 09:55:00  cy   deposit 20
Tue 10:00:12  ana  address = "B Street"
Tue 10:00:20  bo   deposit 100             (balance before: 0)
Tue 10:00:30  cy   close the account
Tue 10:01:00  bo   withdraw 80
Tue 10:02:00  cy   deposit 50
Tue 10:05:00  ana  address = "C Street"
```

**Questions**

1. For each customer: what should the state be at the end? What is it on Wednesday, and what is it after the redrive (assume that the events come back in their order)?
2. For which customer has the redrive made it *worse*? For which one does the result depend on chance?
3. Review the code. Find at least six errors, and name the consequence of each.
4. Write the policy again, as a table: kind of error, what happens, who has to act.
5. You're called on Tuesday at 10:01, and see 1,000 events in the queue. What do you do in the next ten minutes? And what would you have done on Thursday instead of the redrive?

<details>
<summary>Solution to Part D</summary>

**1.**

| | Right | Wednesday | After the redrive |
|---|---|---|---|
| ana | C Street | C Street ✓ | **B Street** ✗ |
| bo | 20 | **0** ✗, and his withdrawal was refused | 20 ✓ |
| cy | closed, balance 20, the deposit of 50 refused | **open, 70** ✗ | **closed, balance 70** ✗ |

For Bo, *two* events went into the queue: his deposit because of the outage, and the withdrawal because the deposit was missing. The second is one of the "too early" ones from [Chapter 8](./08-retries-and-dead-letters.md).

**2.** Worse: **Ana**. Her data was right, and an event from Tuesday 10:00:12 has overwritten the newer one. For Cy, it's still wrong, but in a different way: now there's a closed account with money in it, and nobody can withdraw it.

By chance: **Bo**. The events in the queue have no key, so his two may be in different partitions. If the withdrawal comes first, it's refused again, and he has 100 instead of 20.

**3.**

1. **The kinds of errors aren't distinguished.** An outage of 40 seconds puts every event aside, 1,000 good ones. The consumer should have stopped and tried again.
2. **A refusal is treated as an error.** "Not enough money" is a *result*. It should be stored and reported to the customer, not tried three times and forgotten.
3. **Nobody checks whether the event has arrived in the dead letter queue.** `Produce` is asynchronous, and the callback is `nil`. Then the position is committed. If Kafka doesn't accept the event, it's gone.
4. **No key**, in both directions. Events of one customer are distributed at random in the queue. After the redrive, they're in a random partition of `accounts`, and two consumers can work on one customer at the same time.
5. **No context.** No original partition and offset, no error, no time. On Thursday, nobody can tell which are older than what has already been handled.
6. **The redrive goes into the main topic.** All *other* groups get the events a second time. The statistics now count these deposits twice.
7. **No deadline for `handle`.** A hanging query holds up the partition, and no attempt is counted.
8. **Errors of the poll are ignored** (`fs.Errors()`), for example the information that the position no longer exists.
9. **`Redrive` commits** without knowing whether the events were written.

**4.** One possibility:

| | What happens | Who acts |
|---|---|---|
| Database or network isn't reachable | stop, try the *same* event again, with growing pauses. Commit nothing | alarm after 1 minute. Nobody has to repair data |
| Not allowed (no money, account closed) | store as "refused" with a reason, continue | the customer gets a message |
| The event can't be read or breaks a rule that can't be broken | park the key: this event and all later ones of the customer, with context | alarm on the first one, the team with the accounts, the same day |
| Many different events fail with the "broken" error in a row | stop. It's probably our last deployment | alarm at once |

**5.** **On Tuesday at 10:01**: stop the consumer first. Every further second handles events that build on missing ones. So far, one minute is affected. Then find out which customers are in the queue, bring *their* events into the right order (the topic still has everything) and only then continue. If most events can be repeated without harm, there's an easier way: put the position back to 10:00:00 and process everything again, after the queue has been emptied. For deposits, this is only possible if `handle` remembers event IDs in the same transaction.

**On Thursday**: no redrive. For each customer in the queue, calculate the state again from *all* of their events in the original order, starting before the outage. The topic is the truth, as long as its retention hasn't run out: with seven days, that's until the following Tuesday. Compare with the present state, repair, and let a person decide about cases like Cy. For the future, a version per customer in the event would help: then the consumer would have noticed on Tuesday that one is missing, and on Thursday that this one is old.

</details>

## Part E: decisions for a parcel company (15 minutes)

3,000 drivers with scanners, 400 scans per second at peak time, 200 developers, PostgreSQL everywhere, and a small Kafka cluster that two teams use. For each: **a call, a job in the database, a queue, a stream, or something else?** Give the reason in one sentence, and name *one* thing that has to be decided in addition.

1. A customer logs in and needs a code by SMS.
2. Every scan goes to parcel tracking, billing and statistics. A fourth team wants to look for lost parcels next year.
3. The website shows the price for a parcel from its size and destination.
4. When a parcel is registered, a label is created as a PDF, which takes 3 seconds.
5. "Let's store the customers' address book with event sourcing. Then we have a history."
6. Every delivered parcel goes to the accounting system of a partner. It's switched off for two hours every night, and it needs "registered" before "delivered".

<details>
<summary>Solution to Part E</summary>

1. **A job or a queue**, with a short life. The SMS provider may take seconds, and the login page shouldn't wait for it. To decide: after how many minutes is a code thrown away instead of sent? Late codes are worse than none.
2. **A stream**, with the parcel number as the key. Several readers, independent of each other, and one that doesn't exist yet and wants old events. To decide: the retention. "Next year" isn't covered by seven days, so either long retention in cheaper storage, or an archive.
3. **A call.** The customer is waiting for the answer, and without it there's nothing to show. To decide: what happens if the calculation isn't reachable? A price list as a fallback, for example.
4. **A job in the database**, in the same transaction as the parcel. PostgreSQL is there, the number is small, and there's no gap between two systems. To decide: what does the customer see during the 3 seconds, and after the last attempt?
5. **Something else**: a normal table and a second one for the history, written in the same transaction. For an address book, nobody has to ask *why* the state is as it is, and personal data has to be deletable ([Chapter 11](./11-event-sourcing-and-cqrs.md#when-its-worth-it-and-when-not)). To decide: how long is the history kept?
6. **Outbox and a queue or a stream with order per parcel**, trying again in place. A dead letter queue would be wrong during the two hours: they are planned, and *every* event would fail. To decide: how long does the partner need in the morning to catch up on two hours? That's the calculation from [Chapter 1](./01-why-asynchronous.md#the-backlog-has-to-be-paid-back). And the partner needs an ID for each entry.

If you chose Kafka for all six: which team would operate it for the login codes?

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with the mechanism | Tells 6 from a hot key, and says for 8 which data would decide |
| B | All seven causes, and (f) as the most effective change | Sees that (g) without (f) does harm, finds the bounds in question 3, and names the outbox |
| C | Calculates 350 s and the limit of 0.6 s | Separates the storm from the missing capacity, and stops the mails first |
| D | Ana's address, and five errors in the code | Stops the consumer on Tuesday, and refuses the redrive on Thursday |
| E | At least two answers without a broker | Names an additional decision for each that isn't about technology |

**Ready to go on:** solid in all parts, and strong in B plus one other. If Part B was hard, run `txlab` and `grouplab` again and explain each line of their tables aloud. If it was Part D, write the sixth policy from [Chapter 8](./08-retries-and-dead-letters.md#experiment).

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then build [P2.7](./14-project-job-queue.md) and [P3.5](./15-project-event-processing.md). The first shows how much you can do without a broker, and the second why streams are worth their effort.

This was the last module of Stage 4. You can now build systems whose parts fail independently and still arrive at a correct result. In Part B, though, it took five logs, a dump of a topic and a comparison by hand to understand seven orders. Seeing such things *while* they happen is the subject of [Module 15](../15-observability/index.md).
