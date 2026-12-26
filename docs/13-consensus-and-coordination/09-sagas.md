---
title: "Undo is a new transaction, not a rollback"
sidebar_label: Sagas
description: "A chain of steps in three services, with something that undoes each of them. Six protections and what happens without each one, why an undo request may arrive before the request it undoes, which promises a saga can't keep, and why the order of the steps is worth 100,000 euros."
---

# Undo is a new transaction, not a rollback

An order reserves goods, charges a card and books a courier. Three services, three databases. A distributed transaction isn't possible, because the card belongs to a payment provider. So the team writes a chain: if a step fails, the ones before it are undone.

In the first month, everything goes well. In the second, the warehouse finds 40 parcels that are reserved, for orders that nobody knows. A customer was charged twice. And one received the mail "your parcel is on its way", followed three seconds later by "your order was canceled".

:::tip[Predict first]
The orchestrator asks the warehouse to reserve something, and gets no answer. It decides to give up, and sends "cancel the reservation". The warehouse answers "there is nothing to cancel". Is everything fine now? Second question: the steps are *stock*, *card*, *courier*, *e-mail*. The card is refused in 5% of the cases, the stock in 2%. In which order do you do them?
:::

## The idea

A **saga** is a sequence of ordinary transactions, T1, T2, T3. For each there is a **compensation** C1, C2, that undoes it *in terms of the business*. The promise is: in the end, either all of T1 to Tn have happened, or T1 to Tk followed by Ck to C1.

The word comes from a paper from 1987, and it was about long transactions in *one* database. The compensations, it says, undo a step from a semantic point of view, but don't necessarily return the database to its previous state. A refund isn't a charge that never happened. Both are on the statement.

The difference to a [distributed transaction](./08-distributed-transactions.md) in one line: a saga gives up **isolation**. Everybody can see the intermediate steps. In exchange, nobody holds locks while waiting for others.

## Two ways to organize it

| | Orchestration | Choreography |
|---|---|---|
| Who knows the sequence | **one** component | nobody. Each service reacts to events of the others |
| How it works | "reserve!", "charge!", and so on | "order created" → warehouse → "reserved" → payment → ... |
| Good for | sequences with conditions, deadlines, undoing | two or three steps that rarely change |
| "Where is order 4711?" | one query | an investigation through three logs |
| Danger | the orchestrator slowly takes over all the business logic | circles, and nobody knows the whole |

Choreography looks more loosely coupled. The coupling is still there, only it isn't written down anywhere. If the process has to undo something, prefer orchestration. An orchestrator is a **state machine with a memory**: in which state is this order, and what comes next?

```mermaid
stateDiagram-v2
    [*] --> Reserving
    Reserving --> Charging: yes
    Charging --> Booking: yes
    Booking --> Done: yes
    Booking --> Refunding: no, or no answer
    Charging --> Refunding: no answer
    Charging --> Releasing: no
    Refunding --> Releasing: done
    Reserving --> Releasing: no answer
    Reserving --> Undone: no
    Releasing --> Undone: done
```

Look at the arrows with "no answer". They lead to the compensation of the step *itself*, not only to those before it.

## Six protections

`sagalab` lets this sequence run in all orders of events: answers get lost, requests arrive late, one service refuses, and the orchestrator crashes once. Then it removes one protection at a time:

| Missing protection | Ways to end | Of these, wrong |
|---|---:|---:|
| none | 29 | **0** |
| progress is stored in a database, not only in memory | 44 | 22 |
| a repeated request isn't executed again | 53 | 18 |
| a step without an answer is undone as well | 20 | 9 |
| a request to undo is repeated until it's confirmed | 78 | 49 |
| services remember what was **canceled** | 44 | 21 |
| services remember what they have **refused** | 45 | 3 |

The first four are well known, and forgotten all the same.

1. **Store the progress** *before* the next request goes out. After a crash, somebody else continues.
2. **Every step is idempotent.** After a restart, the orchestrator doesn't know whether the last request went out. It sends it again, with the same ID ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)).
3. **No answer isn't a no.** The step may have happened. So undo it too.
4. **Compensations can't be given up.** T2 may fail, C1 may not. It is repeated until it succeeds, for hours if necessary, and then a person gets a message.

### The undo that comes too early

The fifth one is the question from the beginning. In five steps:

```text
1. the orchestrator sends a request to: stock
2. no answer in time from: stock. The orchestrator starts to undo
3. stock undoes its step, if there is one            ← there is none
4. stock does its step                               ← the first request arrives
5. the orchestrator reports: everything is undone
   → the end, with: stock 1
```

The request was only slow: in a queue, in a retry of a proxy. The cancellation overtook it. If the warehouse answers "nothing to cancel" and forgets about it, the reservation comes afterwards, and nobody will ever cancel it. These are the 40 parcels.

The remedy: whoever cancels something unknown writes it down. "Reservation 4711: canceled." If the request arrives later, it is refused. The cancellation is a decision about an *ID*, not about a row that must exist.

The sixth one is its sibling. A refusal must be remembered too. Otherwise, a repeated request gets "no", the first one is still on its way, and is accepted a second later because there are goods again.

**In both cases, the service remembers the final result for each ID**, whatever it was. In SQL, this is one table with a unique key, written in the same transaction as the effect.

## What a saga can't promise

Others see the intermediate states. `sagalab` tries all twelve orders in which one order (reserve, later cancel) and two buyers can interleave:

| | The stock is wrong at the end | Somebody is sent away for nothing |
|---|---:|---:|
| 3 items, undo writes the *old number* back | **6 of 12** | 0 |
| 3 items, undo *adds one* | 0 | 0 |
| 2 items, undo adds one | 0 | **6 of 12** |

The first line is a programming error: `UPDATE stock SET n = 3`, because it was 3 before. In the meantime, somebody has bought one. **A compensation is an operation ("one more"), not an old state.**

The third line isn't an error. It is a property. The last item was reserved for an order that later failed, and the buyer in between got "sold out". Nobody has done anything wrong, and there is nothing to repair. A saga can't promise:

- **"Nobody sees something that is canceled later."** They do.
- **"The sum over all accounts is always right."** Between the debit and the credit, money is on its way.
- **"What I have checked still holds in the next step."** Somebody else can change it in between.

What you can do about it:

| Measure | Example |
|---|---|
| make the intermediate state visible | status `reserved` instead of `sold`, "transfer in progress" |
| an account for things in transit | debit → *transit account* → credit. The sum is right again |
| operations that commute | `n = n - 1`, not `n = 2` |
| a limit in the database that no step may violate | `CHECK (n >= 0)` |
| check again before the point of no return | "is the price still valid?" |
| a mark "a saga is working on this" | others wait, or are told so. This is a lock with a name |

If one of the three sentences above *must* hold, then a saga is the wrong tool. Put the data into one database.

## The order of the steps

Some steps are easy to undo. A reservation costs a cent. A charge costs a fee, 30 cents, and a line on the statement. A courier costs 4 euros. An e-mail can't be undone at all.

So there are three kinds of steps:

1. **Those that can be undone** come first.
2. **The pivot**: the point of no return. After it, there is no way back.
3. **Those that can only succeed** come last. They are repeated until they do.

`sagalab` calculates all 24 orders, for 100,000 orders with the refusal rates from the question:

| Order | Cost of undoing |
|---|---:|
| stock, card, courier, e-mail | **338 €** |
| card, stock, courier, e-mail | 859 € |
| card, courier, stock, e-mail | 8,373 € |
| e-mail, courier, card, stock | **106,198 €** |

The rule: first what is refused often and costs little to undo. Last what is expensive to undo and rarely fails. The best and the worst order contain the same code.

Better still: *avoid* undoing. Most payment providers separate "authorize" from "capture". An authorization reserves the amount and costs nothing to release. The charge then happens after the courier has confirmed. That turns an expensive step into a cheap one plus one that nearly always succeeds.

## How to store the progress

```sql
CREATE TABLE sagas (
  id         uuid PRIMARY KEY,
  state      text NOT NULL,          -- 'charging', 'refunding', ...
  data       jsonb NOT NULL,
  version    int  NOT NULL,          -- so that only one worker continues
  next_try   timestamptz NOT NULL,   -- a retry, or a deadline
  updated_at timestamptz NOT NULL
);
```

One worker takes what is due (`FOR UPDATE SKIP LOCKED`, [Module 08](../08-databases/07-locking.md)), does *one* step, and writes the new state with `WHERE version = $n`. If two workers are working on the same saga because one was only slow, this isn't bad. The steps are idempotent, and only one of the two can write the new state.

Finished systems such as Temporal do the same more generally. They record each step and its result, and repeat the program from this log after a crash. The rules remain: the steps must be idempotent. Temporal's documentation recommends exactly this for its activities.

Add three things that are missing in every first version: **a deadline** for the whole saga, **a list of all sagas that have been stuck for more than an hour**, and **a button** with which a person can continue or undo one of them.

## What breaks this design?

- **"We'll undo it" for something that can't be undone.** The e-mail, the parcel in the truck, the message to a partner.
- **The compensation can fail for business reasons.** The refund is refused because the card has expired. Then you need a different way (a voucher, an employee), not an infinite loop.
- **The compensation of a compensation.** Don't. Sagas have a direction, and once they turn around, they go back to the beginning.
- **The orchestrator writes its state and sends the request in the wrong order.** First the state "charging", then the request. Otherwise, after a crash, nobody knows that there is something to undo.
- **A new version of the sequence** while thousands of old sagas are running. Store the version in the saga.
- **Parallel steps** save time, and all of them have to be undone when one fails. Only do it with steps that are cheap to undo.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/sagalab      # 1 second, no server needed
```

Read the shortest way into trouble for each protection, and give it a name that your team would use. Then change the rates: the card is refused in 0.5% of the cases, the courier in 8%. Which order is the best one now? Predict it before you run it.

## Exercises

1. **By hand.** A trip: flight, hotel, rental car. The hotel can be canceled for free until midnight, the flight never. Design the steps, the pivot, and the states that the user sees.
2. **Code review.** `if err := courier.Book(ctx, order); err != nil { payment.Refund(ctx, order); stock.Release(ctx, order); return err }`. Name four errors, in the order of how often they will happen.
3. **Design.** A transfer between two banks with separate databases. Which invariant must hold for the auditors at every moment, and how do you represent money in transit so that it does?
4. **Production.** Find a sequence over several services in your system. Which of the six protections does it have? How would you find all orders that are stuck halfway today?

## Common misconceptions

- **"A saga is a distributed transaction."** Without isolation, and with undoing that everybody can see.
- **"A compensation restores the old state."** It is a new operation. The old state may belong to somebody else by now.
- **"If it says 'nothing to cancel', it's fine."** Not if the request is still on its way.
- **"Choreography is always better, because it's decoupled."** The sequence exists anyway. The question is whether it can be found.

## Interview perspective

"An order touches three services. How do you keep them consistent?" Name the saga, and immediately its price: no isolation. Then the state machine with a stored state and idempotent steps. You stand out with two details: a missing answer must be undone as well, and the cancellation may overtake the request, so the service has to remember canceled IDs. Then order the steps by the cost of undoing, and name the pivot. If the interviewer asks "what if the refund fails?", say: repeat, then a person. There must be a list.

## Solution to the prediction

No. The first request may still be on its way, and the warehouse will execute it *after* the cancellation. It has to remember that this ID was canceled.

*Stock, card, courier, e-mail.* The stock is refused less often than the card, but undoing it costs only a cent. The card first would cost 859 € instead of 338 € per 100,000 orders. The e-mail last, because it can't be undone.

## Summary

A saga replaces one transaction over several services by a chain, with an operation for each step that undoes it in terms of the business. It needs a stored state, idempotent steps, compensation even without an answer, repetition until it is confirmed, and services that remember canceled and refused IDs. It has no isolation: others see intermediate states and act on them. Compensations are operations, not old values. The order of the steps decides about the costs: first what is refused often and is cheap to undo, then the point of no return, then what can only succeed. If an intermediate state must never be visible, the data belongs in one database.

## Further reading

- [Sagas](https://www.cs.cornell.edu/andru/cs711/2002fa/reading/sagas.pdf) — Garcia-Molina, Salem, 1987 (type: paper). 11 pages, and still the clearest definition.
- [Saga design pattern](https://learn.microsoft.com/en-us/azure/architecture/patterns/saga) — Microsoft (type: documentation). Pivot, countermeasures against missing isolation, both ways to organize it.
- [Activities](https://docs.temporal.io/activities) — Temporal documentation (type: documentation). What a finished system takes over, and what it doesn't.
