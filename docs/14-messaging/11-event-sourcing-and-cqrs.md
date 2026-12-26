---
title: "The balance was right, but nobody could explain it"
sidebar_label: Event sourcing and CQRS
description: "Storing what has happened instead of what is true now. What it buys, how two withdrawals don't overlook each other, what loading and rebuilding cost, why the customer sees the old balance, and why most systems should do only a small part of it."
---

# The balance was right, but nobody could explain it

*This story is constructed.*

A customer calls: "On Tuesday I had 340 euros, and today it's 215. I haven't done anything." The support opens the database and finds `balance = 215`. That's all there is. What happened in between has been overwritten.

The team decides on **event sourcing**: from now on, not the balance is stored, but every deposit and withdrawal. The balance is the sum. Every question can be answered, even those about last Tuesday.

A year later. The list of all accounts takes minutes, because it has to add up everything. So there's an additional table with the balances. It's sometimes a little behind, and customers complain that their deposit is missing. A field in an event from the first month has a name that nobody understands any more. And a customer wants their data deleted.

:::tip[Predict first]
An account has 100 euros. 50 programs withdraw 30 euros at the same moment. Each one adds up the events first, checks whether there's enough, and appends an event. Nothing is ever overwritten. How many withdrawals succeed? Second question: how long does it take to calculate a balance from 100,000 events?
:::

## State and history

The usual way stores the **state** and throws away the way there. Event sourcing stores the way, and the state is calculated from it:

```text
state = events.fold(empty, apply)
```

You know this idea: a write-ahead log ([Module 7](../07-storage-engines/03-write-ahead-log.md)), a replicated state machine ([Module 13](../13-consensus-and-coordination/01-the-consensus-problem.md#from-one-decision-to-a-log)), accounting for 500 years. The difference: here, the events are not a technical detail but the *truth* of the application. "Address changed because of a move" and "address corrected because of a typing error" are two events, although the row afterwards looks the same.

Two things that are often mixed up with it:

- **Publishing events** ([Chapter 10](./10-outbox-and-cdc.md)) isn't event sourcing. There, the table is the truth and the event is a message about it.
- **A history table** next to the state isn't either. If the two contradict each other, the state wins. For the call at the beginning, though, it would have been enough.

## Who prevents the overdraft?

Events are only ever appended. It sounds as if there could be no conflicts. `eslab` lets 50 programs withdraw 30 euros at the same time from an account with 100 euros:

| | Withdrawals | Balance | Conflicts |
|---|---:|---:|---:|
| Read, check, append | **11** | **−230 €** | 0 |
| The same, with a unique `(stream, version)` | 3 | 10 € | 92 |

It's the lost update from [Module 8](../08-databases/06-isolation-levels.md) in new clothes. Eleven programs saw 100 euros, all of them decided correctly, and nobody noticed the others.

The solution is a **version per stream**. A *stream* contains all events of one account, numbered without gaps. Whoever has decided on the basis of version 1 can only write version 2. If it's already there, somebody was faster: read again, and **decide again**.

```sql
CREATE TABLE events (
    stream   text NOT NULL,           -- 'account-4711'
    version  int  NOT NULL,           -- 1, 2, 3, … per stream
    type     text NOT NULL,
    data     jsonb NOT NULL,
    PRIMARY KEY (stream, version)
);
```

This one unique key is the heart of the whole thing. It also decides what a stream is: **everything that must be checked together has to be in one stream.** The balance of an account belongs in one. "The email address is unique among all customers" can't be checked in this way, because it concerns many streams. You need an additional table with a unique key for it.

**Kafka isn't suitable as such a store.** It has no "append only if the last version was 7", and you can't read *one* account without reading the whole partition. As a way of distributing the events, it's fine. The truth belongs in a database.

## What does loading cost?

Before every decision, all events of the stream are read:

| Events in the stream | All events | Snapshot plus 100 events |
|---:|---:|---:|
| 10 | 0.3 ms | 1.0 ms |
| 1,000 | 0.5 ms | 0.4 ms |
| 10,000 | 3.3 ms | 0.3 ms |
| 100,000 | **46 ms** | 0.5 ms |

With a few hundred events, nobody notices the difference. A **snapshot** stores the calculated state of a version, and only the events after it are read. It isn't the truth, just a cache: you can delete it at any time, and you have to if the calculation changes.

So first ask whether you need it. If a stream grows without limit, its boundary is often wrong. An account that lives for 20 years can be closed every year: the last event of 2026 says "balance carried forward", and 2027 begins with it. That's what accountants do.

## Reading: a second form of the data

Calculating *one* account from its events is fast. "All accounts with less than 0 euros" isn't, because it has to calculate all of them. So a program reads the events and keeps a table that suits the question. It's called a **projection** or a read model.

**CQRS** (command query responsibility segregation) is the name for the separation itself: one model for changing, another for reading. It also works without events. A materialized view or a search index next to the database is already that.

What you gain: each question gets its own table, in the form that suits it, even in a different kind of database. And you can build a new one at any time, out of the complete history.

What it costs is shown by the third part of the experiment. 20,000 accounts, a million events:

- **Building it from the beginning takes 9.7 seconds.** That's 100,000 events per second. With a billion events, it would be almost three hours. For each correction of a mistake in the calculation.
- **799 of 800 customers who look right after their deposit see the old balance.** The new one is there after 7 ms (half of them) or 28 ms (99%).

The second number isn't an error but the design. The projection is a replica that's behind, with everything that [Module 12](../12-replication-and-consistency/03-lag-and-session-guarantees.md) says about it. The solutions are the same: show the user the result of the *command* instead of the projection, let the reader wait until the projection has reached a certain position, or update the most important table in the same transaction as the events. The last one is the simplest, and often forgotten: if both are in the same PostgreSQL, *nothing* has to be behind.

The position of a projection belongs in the same transaction as its table ([Chapter 13](./13-stream-processing.md#state-that-survives-a-crash)). And when reading all streams in order, you have the problem with the gaps from [Chapter 10](./10-outbox-and-cdc.md#the-gap) once more.

## Doing it again without doing it again

"We can replay all events at any time" is the great promise. It applies to calculations, and not to effects. If the program that sends the invoices reads the events of last year again, it sends a year of invoices. Martin Fowler already described [this problem with external systems](https://martinfowler.com/eaaDev/EventSourcing.html) in 2005.

So keep two kinds of consumers strictly apart:

- **Projections** calculate. They may be deleted and repeated at any time.
- **Reactions** do something outside. Each remembers what it has already done, and is never set back.

And answers from the outside belong *in* the event. If the exchange rate was asked for during the calculation, a different balance comes out tomorrow. "Converted at 1.0834" is a fact and stays the same.

## Events last forever

A row in a table is migrated, and then the old form is gone. An event from 2026 has to be readable in 2036. All rules from [Chapter 12](./12-schema-evolution.md) apply, but without the end after 90 days:

- The program translates old forms into the newest one when reading (**upcasting**).
- **Wrong events aren't corrected.** They're offset by a new one: "booking 17 cancelled". Like in accounting.
- **The names are for eternity.** `StatusChanged {from: 3, to: 5}` says nothing. `OrderReturnedByCustomer {reason}` still does in ten years. If your events are called "created", "updated", "deleted", you don't have the history but only the diffs of a table, with all the costs and none of the benefits.

### Deleting somebody

A customer has the right to have their personal data deleted. The log is unchangeable. There are three ways:

1. **Keep personal data out of it.** The event only contains a customer ID. Name and address are in a normal table, where you can delete them. This is the best way, and it has to be decided *before* the first event.
2. **Crypto-shredding.** The personal fields are encrypted with one key per customer. To delete, you throw away the key. You need a safe place for the keys, and backups of it from which a key really disappears. Whether that legally counts as deletion is a question for a lawyer, not for a programmer.
3. **Rewriting the stream after all.** It's possible, and all projections, copies and backups have to follow.

## When it's worth it, and when not

| Worth it | Not worth it |
|---|---|
| The history *is* the subject: accounting, bookings, insurance claims | Master data: products, users, settings |
| "Why is it like this?" is asked every day | Only the present state is of interest |
| Rules change, and old cases must be calculated anew | Create, read, update, delete |
| Few objects with complicated decisions | Reports over everything, many joins |
| A team with experience in it | "We need an audit log" |

The last line on the right is the most frequent reason, and the weakest. For an audit log, a table with "who, when, what, before, after" is enough, written in the same transaction. That takes a day.

Microsoft's own guide to the pattern begins with a [warning](https://learn.microsoft.com/en-us/azure/architecture/patterns/event-sourcing): it's a complex pattern that is costly to migrate to or from, and that constrains later decisions. Martin Fowler says of CQRS that [for most systems it adds risky complexity](https://martinfowler.com/bliki/CQRS.html). Take that seriously when two of its best-known explainers say it.

If you use it, then **for a part of the system**: the bookings, and not the whole shop.

## What breaks this design?

- **The stream is cut wrongly.** "One stream per customer" with all orders: two orders of the same customer block each other. "One stream per item in the order": the total can't be checked.
- **The projection has an error that nobody notices.** The rebuild runs for three hours, and in the meantime? Build the new one next to it, then switch over.
- **A rebuild that gets longer and longer.** Measure it once per quarter. If it takes longer than you can wait, the promise is gone.
- **Every other service reads the event store directly.** Now it's an interface, and no name can ever be changed again. Publish separate events to the outside.
- **A hot stream.** One account with 500 bookings per second: they all want the next version, and most of them fail and start again. In the experiment, 50 programs had 92 conflicts for 3 withdrawals.
- **The support needs a tool.** "Just quickly correct the value in the database" no longer exists.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait postgres && cd ..
go run ./14-messaging/eslab      # 20 seconds
```

Change the first part: the withdrawal doesn't read all events, but only the table with the balances (the projection), and then appends with the version. What do you have to store in the table for this to be safe? Then update the table in the same transaction as the event, and run the third part again. How many customers now see the old balance? What has become slower?

## Exercises

1. **By hand.** Stream: `opened`, `deposited 100`, `withdrawn 30`, `withdrawn 30`. Two programs load it at the same time. One wants to withdraw 40, the other 20. Go through both orders with the unique version. What do the customers see?
2. **Design.** Hotel booking: rooms, reservations, cancellations. What is a stream if no room may be booked twice for the same night? What happens to a booking over three nights?
3. **Code review.** `func (a *Account) Apply(e Withdrawn) { a.Balance -= e.Amount; if a.Balance < 0 { mail.SendWarning(a.Owner) } }`. What happens the next time the account is loaded?
4. **Production.** Find a table in which somebody regularly asks "who changed this, and why?". What's the smallest change that answers it?

## Common misconceptions

- **"Only appending means no conflicts."** It means no *overwriting*. The decision was still made on old data.
- **"Event sourcing needs Kafka."** It needs a table with a unique key.
- **"CQRS and event sourcing belong together."** Each works without the other. CQRS without events is much more frequent.
- **"We can always replay everything."** Calculations, yes. As long as the time is sufficient, and the old events can be read.
- **"The read model is wrong."** It's old. If it's *wrong*, you can throw it away, and that's one of the real advantages.

## Interview perspective

"Would you use event sourcing here?" is often a trap, and "no, because ..." is often the right answer. Explain it in one sentence, name the unique version as the core, and then the costs: old events forever, projections that are behind, deleting. A good sign is a boundary: for the bookings yes, for the product catalogue no. If you're asked about an audit log, offer the simple table first.

## Solution to the prediction

In the experiment, eleven withdrawals succeeded, and the balance was −230 euros. "Only appending" prevents overwriting, but not a decision on the basis of an old state. With a unique version per account, there were exactly three.

46 ms for 100,000 events in PostgreSQL on this machine, and 0.5 ms with a snapshot. For most streams, which have a few dozen events, it doesn't matter.

## Summary

Event sourcing stores what has happened and calculates the state from it. Two decisions at the same time are kept apart by a unique version per stream, and everything that is checked together has to be in one stream. Snapshots are a cache for long streams. Queries over many objects need projections: tables that can be rebuilt at any time and that are a little behind, unless you update them in the same transaction. Repeat calculations, never effects. Events must be readable forever, and personal data don't belong in them. It's worth it where the history is the actual subject, for a part of the system. For an audit log, a table is enough.

## Further reading

- [Event Sourcing](https://martinfowler.com/eaaDev/EventSourcing.html) — Martin Fowler, 2005 (type: article). The original description, with the difficult questions about external systems and corrections.
- [Event sourcing pattern](https://learn.microsoft.com/en-us/azure/architecture/patterns/event-sourcing) — Microsoft Azure (type: documentation). Advantages, problems, and an honest list of when not to use it.
- [CQRS](https://martinfowler.com/bliki/CQRS.html) — Martin Fowler (type: article). Two pages, half of them warnings.
