---
title: "We repaired the view, and 41,000 customers got a mail about an old order"
sidebar_label: "P4.3: The application"
description: "Phase 9 of the capstone: orders in PostgreSQL, an outbox, a relay, your log, views and mails. A relay that may die and may even run twice, a position that lives next to the result, what to do with an event that nobody can process, and how to calculate a view again while everybody is using it."
---

# We repaired the view, and 41,000 customers got a mail about an old order

*This story is constructed.*

A shop has a page "open orders per branch". The numbers come from a view that a consumer keeps up to date from the topic `orders`. One day, somebody finds a mistake in it: orders that were cancelled within the first minute are counted as open. The mistake is five weeks old.

The repair is simple, and that's the beauty of a log. Correct the code, empty the view, set the bookmark back by five weeks, and let the consumer calculate everything again. On Thursday afternoon, somebody does exactly that.

For 25 minutes, the page shows wrong numbers, much worse than before, because the view begins at zero. Then they get better, and then they're right.

The program that kept the view had a second task. For each new order, it sent a mail.

:::tip[Predict first]
(a) A relay reads row 500 from the outbox, sends it, and dies before it can mark it as sent. The next relay finds it unmarked. How does the event get into the log only once? (b) The old relay wasn't dead. Its machine only stood still for 40 seconds. Now two are running, and both send. How many times is each event in the log? (c) The log keeps seven days. The mistake in the view is five weeks old. Where do the other four weeks come from?
:::

## What you're building

```mermaid
flowchart LR
  A["order service"] -->|"one<br/>transaction"| P["PostgreSQL:<br/>orders, outbox"]
  P --> R["relay"]
  R --> S["sluice:<br/>topic orders"]
  S --> V["view, mails,<br/>…"]
```

It's small on purpose: one service, one relay, two consumers. Everything that's in it you've seen in [Module 14](../14-messaging/index.md). What's new is that **you know the promises of every part**, because the part in the middle is yours. So you can close the chain from the [last chapter about the broker](./18-sluice-delivery.md#the-consumers-half) from the first to the last link, and say in one sentence why nothing gets lost and nothing is counted twice.

## Milestone 9a: a relay that may die, and may run twice

You know the outbox and its [trap with the numbers](../14-messaging/10-outbox-and-cdc.md#the-gap): a sequence gives out numbers in the order of the *inserts*, and rows appear in the order of the *commits*. And you know the usual repair, "at least once, and the receiver compares".

With your own broker, you can do better. It recognizes a repetition if two things are the same: the [number of the producer, and the number of the record](./18-sluice-delivery.md#milestone-5a-recognizing-a-repetition). So don't let the relay invent them. **Let the table give them out.**

`relaylab` brings three rows into a log, in every possible order of commits, crashes and repetitions. After how many steps can something go wrong?

| One relay that can die | Missing | Twice | Wrong order |
|---|---:|---:|---:|
| remembers the highest number that was sent | 5 | 6 | never |
| marks a row, then sends it | 3 | never | never |
| sends a row, then marks it | never | 6 | never |
| … with `FOR UPDATE SKIP LOCKED` | never | 6 | never |
| numbers the rows, is a new producer after each start | never | 7 | never |
| **numbers the rows, is always the same producer** | **never** | **never** | **never** |

| Two at once: the old one was only asleep | Missing | Twice | Wrong order |
|---|---:|---:|---:|
| remembers the highest number that was sent | 5 | 5 | never |
| marks a row, then sends it | 3 | never | 6 |
| sends a row, then marks it | never | 5 | never |
| … with `FOR UPDATE SKIP LOCKED` | never | 6 | 6 |
| numbers the rows, is a new producer after each start | never | 6 | never |
| **numbers the rows, is always the same producer** | **never** | **never** | **never** |

*(Counted: all orders. Always the same result.)*

Look at the last line of the second table. In [Chapter 18](./18-sluice-delivery.md#what-g4-doesnt-promise), a second relay with the same number was a danger, and Kafka uses an epoch against it. This form of relay doesn't need one. If the number belongs to the *row*, then it doesn't matter who sends it. Two relays are two postmen with copies of the same letter, and the broker looks at the number on the envelope.

That's a pattern, and you've seen it before: in the group, the [generation](./15-sluice-consumers.md) protects the bookmark from an old member. Here, there's nothing to protect, because **the old one can't say anything wrong**. Where you can arrange that, it's always better than a lock.

It has two conditions, and both are easy to miss.

**The same cut.** The broker compares the *first* number of a batch. If relay X sends the rows 100 to 119 and relay Y sends 110 to 129, then 110 is neither new nor the beginning of a batch that the broker knows, and Y gets `ErrMaybe` for ever. So the borders of the batches have to come from the table, too. The simplest rule: a batch begins at a multiple of 100, or contains one row.

**The numbers have no gaps.** That's the harder one.

### Giving out the numbers

The numbers can't come from the sequence, so they're given out later, to rows that are already visible: a column `n`, empty at first, and a table `relay` with one row that contains the next number.

```sql
WITH fresh AS (
  SELECT id, row_number() OVER (ORDER BY id) - 1 AS k
  FROM outbox WHERE n IS NULL ORDER BY id LIMIT 500
), taken AS (
  UPDATE relay SET next = next + (SELECT count(*) FROM fresh)
  RETURNING next - (SELECT count(*) FROM fresh) AS first
)
UPDATE outbox o SET n = taken.first + fresh.k
FROM fresh, taken WHERE o.id = fresh.id;
```

One statement, so it's atomic. And two relays can't get the same numbers, because the row in `relay` is locked by the `UPDATE`. I was sure of that. Then I let two relays run it at the same time, on a real PostgreSQL with eight writers (`relaylab -pg`):

| Two relays at the same time, for 5 seconds | Rows | Got a second number | Numbers without a row |
|---|---:|---:|---:|
| the statement above | 134,000–235,000 | **75,000–142,000** | as many |
| first `SELECT … FOR UPDATE`, then the statement | 217,000–240,000 | 0 | 0 |

*(PostgreSQL 18.7 in Docker, without waiting for the disk, two runs.)*

More than half of all rows got a second number.

What happened? The second relay waits for the lock on `relay`. But it has looked at the outbox *before* that. **[Guaranteed]** In Read Committed, [a statement sees what was committed when it began](https://www.postgresql.org/docs/18/transaction-iso.html#XACT-READ-COMMITTED), and waiting doesn't change that. When it gets the lock, it gives numbers to rows that have had one for a millisecond. The first number was perhaps sent already. Now the same event goes out under a second one, and the broker can't know.

The repair is one line *before* it, in the same transaction: `SELECT FROM relay FOR UPDATE`. Then the big statement begins after the wait, and sees everything. You know the rule from [Module 8](../08-databases/07-locking.md): first the lock, then look.

### Two borders

- **How long does the broker remember?** An hour, if you've built it as in phase 5. If the relay is away for longer, the broker has forgotten producer 7. It expects number 0 and gets 48,113, so it says `ErrGap`, for ever. Think about that now, and not on that night: [exercise 2](#exercises).
- **What's the row good for after that?** Delete everything below the last confirmed number, a few hundred rows at a time. But never the row in `relay`.

## Milestone 9b: the position lives next to the result

The consumer reads, changes the view, and moves its bookmark. Between the last two, it can die, and then it does something [twice](./18-sluice-delivery.md#the-consumers-half). Unless both are in the *same* database:

```sql
BEGIN;
UPDATE position SET next = $1 + $2
WHERE view = 'branches' AND partition = $3 AND next = $1;
-- 0 rows? Somebody else was here. ROLLBACK.
UPDATE branches SET open = open + 1 WHERE branch = 17;
-- … for all $2 records
COMMIT;
```

`$1` is the offset of the first record, `$2` how many there are. Three things are in it:

- **The bookmark of the group is only a hint now.** After a start, the consumer asks its own table where it is, and reads from there. If the bookmark in the log says something else, the table is right.
- **`AND next = $1` is the generation.** An old member that has slept and still wants to write its 20 records finds a position that has moved on. Its transaction changes nothing. You don't have to compare any generations.
- **It's fast.** One transaction for 500 records costs hardly more than for one.

For the mails, none of this works. A mail server doesn't take part in your transaction. There, the key `(partition, offset)` goes along with the request, as in [Chapter 18, exercise 3](./18-sluice-delivery.md#exercises).

**So these are two consumers.** Not because it's tidier. A view may be calculated as often as you like, and a mail may not. As soon as both are in one program, one bookmark means both, and you're in the story from the beginning. Write it into the design as a property of each consumer: *may I be repeated?*

## Milestone 9c: the event that nobody can process

An order has an amount of `-0.00`, or a branch that doesn't exist. The consumer fails, tries again, and fails. Behind it, 400,000 events are waiting.

You know [the four answers](../14-messaging/08-retries-and-dead-letters.md). Here's what changes with a log in which the *order* counts. If you put event 17 of order A aside and go on, then event 18 of order A comes next, and it builds upon 17. So:

> Don't put an event aside. Put aside **the order**.

A table `parked (key, partition, offset, reason)`. If the key of an event is in there, the event is only noted, and the consumer goes on. All other orders aren't affected. After the repair, a small program reads the noted offsets of this key again from the log, one after the other, and takes the key out of the table, in the same transaction as the last one.

The event itself doesn't have to be copied anywhere. It's in the log, and it has an address. But only for seven days. So `parked` has an alarm, "the oldest entry is three days old", and that's not a warning about disk space.

## Milestone 9d: calculating the view again

With what you have now, the repair from the story looks like this:

1. A **new** consumer with the corrected code and a new name writes into a **new** table, `branches_v2`. Nobody reads it yet.
2. It begins at the start and reads as fast as it can. The old view keeps on working, with its old mistake.
3. When it has caught up, compare. Each difference has to be a cancelled order. If there's another one, you've just found the next mistake, and nobody has seen it.
4. One transaction switches the name that the page reads. The way back is the same transaction.
5. After a week, the old one is deleted.

How long does step 2 take? Calculate it before you promise it: 200 events per second for five weeks are 605 million. If the consumer handles 20,000 per second, that's 8.4 hours, and in this time, another 6 million arrive. It must also leave something for the others: [the reader of old data](./19-sluice-performance.md#the-reader-from-last-week) is the one who disturbs everybody.

### Where do five weeks come from?

(c): the log has only the last seven days. The rest is in the *database*, but not as events. There, you find how each order looks **now**.

So a new view begins with a copy, and then follows the log. The difficult question is where the copy ends and the log begins, and there's a comfortable answer: **you don't need to know it exactly.** Remember the end of the log first. Then copy all orders in one transaction. Then follow the log from the place that you've remembered. Some events are now already contained in the copy, and the consumer sees them again.

That doesn't matter, *if* each event carries the version of its order and the whole new state, and the view stores the version:

```sql
INSERT INTO order_view AS v (id, version, branch, status) VALUES (…)
ON CONFLICT (id) DO UPDATE SET version = excluded.version, …
WHERE v.version < excluded.version;
```

An old event changes nothing. That's the difference between "the order is now cancelled, version 7" and "cancel". And it's a decision about the *content* of your events that you make on the first day, when nobody thinks of a repair yet. An event like "minus one" can only be used by somebody who has seen everything before it, exactly once, for ever.

## Milestone 9e: one line through everything

"Where's my order?" If somebody asks that, you need one search and not five. The order service puts its [trace](../15-observability/index.md) into the outbox row, the relay takes it along into the record, and the consumer continues it. The consumer handles 500 records in one transaction, and they belong to 500 traces. So its span has *links* to them, and isn't the child of one.

And one number for the whole way: **the age of an event at the moment in which the view shows it.** Not the lag in records. "The lag is 80,000" says nothing. "The page is four minutes behind" can be said to a customer. An event every minute that belongs to no order, from the database to the view, measures it even at night when nobody buys anything.

## Finished when

- 10,000 orders per minute, `kill -9` for the relay and the consumers in turns, for ten minutes, and `sluicereal.Chaos` for the brokers. Afterwards, one SQL query over the orders gives the same as the view, for every branch
- two relays run on purpose the whole time, and each event is in the log once
- one broken event parks one order. All others go on. After the repair, the parked one is right as well
- a second view is built next to the first one, starting from a copy, while new orders come in. The switch isn't noticed by a client that asks ten times per second
- in the whole project, there's no mail that was sent because of a repetition of the *view*
- for one order, you find the whole way with one trace, and `DESIGN.md` has the arrow diagram of Chapter 18 with *your* tokens

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/relaylab       # 1 s
go run ./22-advanced-projects/relaylab -pg   # 15 s, needs Docker
```

1. In `relaylab`, let the relay with `SKIP LOCKED` also leave a row alone if an earlier one with the same *key* is locked. Three lines in `moves`. Which entry of the tables changes, and which one stays?
2. In `numbers.go`, repair the statement in another way: add `AND o.n IS NULL` to the last `WHERE`, without the lock before it. No row gets a second number any more. Look at the last column.
3. Send one event with your relay under number 48,113 to a broker that has just been started for the first time.

## Exercises

1. **Debugging.** The view is right in all branches but one, there it's one too low. All consumers have run without an error. The position has never moved backwards. In the outbox and in the log, there's one row for each event. Name two possible causes, and the query with which you'd tell them apart.
2. **Design.** The relay was away for three hours, and the broker has forgotten it. Write down the steps with which it begins again, without losing or doubling anything. Which additional column does `relay` need?
3. **Reasoning.** "We read the database's log with Debezium. Then we don't need an outbox, no numbers and no relay." What's right about that, and which of the problems of this chapter are still there?
4. **Decision.** The product owner wants the page to be "live": an order has to be visible in less than a second. What do you measure, what do you promise, and what does the page show when it's worse?

<details>
<summary>Solutions</summary>

1. (a) An order was parked, and nobody has noticed the alarm. Compare
   parked with the branch. (b) The change of the order and its event
   weren't in one transaction, so the event was never written: there's
   an order whose version is higher than the highest version of its
   events in the log. The query joins orders with the view and shows
   where the versions differ. If the version is the same and the
   number is wrong, it's the code of the view.
2. The relay reads the end of the partition from the broker: the last
   record that producer 7 has written carries its number n (put it
   into the record for that reason). Everything up to n is in the
   log. Now it needs a new number as a producer, because the broker
   expects an unknown one to begin at 0. So: relay has the columns
   producer and base. In one transaction, producer becomes a new
   number and base becomes n+1. From now on, a row is sent as
   (producer, n − base). Two relays that do this at the same time
   are stopped by the lock on this row, as always.
   With several partitions, that's one row for each.
3. Right: the order of the commits comes for free, and nothing has to
   be polled. The outbox is often still useful, because the events
   are then a contract and not your table structure. What stays:
   Debezium also repeats after a crash, so "twice" is still there. The
   consumer's half, parking, copying and repairing are the same.
   And you have one more system to operate.
4. Measure the age at the view, with the event that runs every minute
   and with real ones. In a good moment, it's a few milliseconds for
   the broker, plus the relay's interval, plus the consumer's batch.
   Promise "99% within one second, over 28 days". After a new leader,
   it's one to two seconds more, and that has to fit into the 1%.
   Above ten seconds, the page says "as of 14:03". A wrong number
   that looks like a right one is the worst of all answers.

</details>

## Common misconceptions

- **"The outbox makes it exactly once."** It makes it *at least* once, reliably. The rest comes from numbers that somebody compares.
- **"A second relay is dangerous."** A second one that *decides* something is. If all decisions are in the table, it's only superfluous.
- **"The dead letter queue is for later."** It's for a person, today. An event that nobody looks at is a lost event with better documentation.
- **"We can always replay from the log."** Only as far as it goes back, and only what may be repeated.

## What breaks this design?

- **The numbers are a queue for all writers.** All events of all services pass one row. In the lab, two relays with 500 rows per step were far from the limit. At some point, it's the limit: then one row in `relay` *for each partition*, and the numbering is divided.
- **A view over two topics.** Orders and payments are in two logs without a common order. The position is then two numbers, and the view must be able to bear that the payment comes first.
- **A customer wants to be deleted.** Their data are in the log for seven days, in every view, in every parked entry, and in `branches_v1` that nobody has deleted. Know this list before the letter comes.

## Interview perspective

"Exactly once from the database to the page" is the question for which you've built all of this. Go along the chain and name the token at each border: the row's number for the broker, `(partition, offset)` for the view, and the version for the copy. Then say where it ends: at the mail. If you want to surprise somebody, tell them that you let two relays run at the same time on purpose, because no harm can come from it, and that a statement that looked atomic gave out numbers twice. Both sound wrong at first. An interviewer who asks further is the one that you want to talk to.

## Solution to the prediction

(a) It's **sent again with the same number**, and the broker recognizes it. For that, both numbers have to be in the table: the producer's and the row's. (b) **Once.** The two send the same, and whoever comes second gets the same answer as the first. (c) From the **orders themselves**. Copy the current state, and then follow the log from a place that's a little too early, with versions.

## Summary

- Numbers from the table, a fixed producer, and fixed borders of the batches: then the relay may die, and even run twice.
- First the lock, then look. A statement sees the world as it was when it began.
- The position belongs into the same transaction as the result. Then the comparison also stops an old member.
- Whatever may be repeated and whatever may not are two consumers.
- Put aside the order, and not the event.
- A new view is calculated next to the old one, compared, and then switched.

## Further reading

- [Transaction Isolation, Read Committed](https://www.postgresql.org/docs/18/transaction-iso.html#XACT-READ-COMMITTED) — PostgreSQL (type: documentation). The paragraph about `UPDATE` explains the table with the second numbers.
- [Outbox Event Router](https://debezium.io/documentation/reference/stable/transformations/outbox-event-router.html) — Debezium (type: documentation). The same pattern with a finished tool. Look at which columns it wants, and why.
- [Module 14: Outbox and CDC](../14-messaging/10-outbox-and-cdc.md), [Retries and dead letters](../14-messaging/08-retries-and-dead-letters.md) (type: chapters in this book).
