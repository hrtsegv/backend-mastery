---
title: "The hotel was full, and every night a room was empty"
sidebar_label: "Case study: booking"
description: "79,000 real bookings of a hotel, sold again under three rules. Whoever gives a guest a room number when they book refuses 5,481 people although a room was free on every night. What overbooking brings and costs, how long to hold a room while somebody pays, and why PostgreSQL deadlocks if the nights come in the wrong order."
---

# The hotel was full, and every night a room was empty

*This story is constructed. The numbers are measured below, with real bookings.*

Somebody wants to stay from Thursday to Sunday. The website of the hotel says: "We're fully booked." The manager looks at the plan and is surprised. Room 1 is free on Thursday, room 2 on Friday, and room 3 on Saturday:

```text
           Thu     Fri     Sat
room 1     free    Ann     Ann
room 2     Bo      free    Cem
room 3     Dia     Dia     free
```

There's a free room on every night, and still no room for this guest. No code is wrong. The program gave each guest a room when they booked, and it kept every one of these promises.

Now put Bo in front of Ann, and Dia in front of Cem. Suddenly, room 3 is free for all three nights. Nobody has to move, since none of them has arrived yet.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). A booking system for 5,000 hotels with 400,000 rooms. Four other websites sell the same rooms. 41% of all bookings are canceled, and some guests simply don't come. There are about two bookings per second, and a thousand times as many searches. Now and then, a band announces a concert, and a city is full after ten minutes.

Predict as well: (a) A hotel with 200 rooms gives out the room number when somebody books. How many of the people who are refused would have had a free room on every one of their nights: 5%, 30% or 85%? (b) 1,000 people want the last 100 rooms. A room is held for ten minutes while somebody pays. How many rooms are sold after two hours?
:::

## The hard part

*What exactly do we sell: this room, or a room?*

Most drafts for this problem talk about locks. The lock is one line. What it protects is the design.

## A room, not this room

`roomlab` takes the [real bookings](https://doi.org/10.1016/j.dib.2018.11.126) of a hotel in Lisbon, 78,999 in 26 months, with all their cancellations. It sells 200 rooms in the order in which people asked:

| When does a guest get a room number? | Refused | … with a free room on every night | Nights sold | Euros per month |
|---|---:|---:|---:|---:|
| When booking: the first free one | 6,358 | **5,481** | 121,582 | 476,306 |
| When booking: the one with the smallest gap | 5,534 | 3,923 | 124,315 | 489,122 |
| **On arrival. Until then, we only count** | 5,119 | **0** | 126,962 | **500,564** |

86% of the refusals in the first line were unnecessary. A cleverer choice of the room helps a little. *Not choosing* helps more, and it's simpler: €24,000 more per month, for one hotel.

But can it go wrong? If on no night more rooms are sold than exist, does everybody get *one* room for their whole stay? Yes, always. Give out the rooms in the order of arrival. When somebody arrives, at most 199 others are in the house, so at least one room is free, and they keep it until they leave. **[Guaranteed]** The lab checks it for all 26 months: nobody is without a room.

So the whole availability of a hotel is one number for each night and kind of room. Every promise about *this* room costs flexibility. If somebody wants room 12 because of the view, that's possible. It's a kind of its own, with a price of its own.

### The transaction, and the order of the nights

```sql
SELECT FROM night
WHERE hotel = 7 AND kind = 'double' AND day = ANY($1)
ORDER BY day FOR UPDATE;

UPDATE night SET sold = sold + 1
WHERE hotel = 7 AND kind = 'double' AND day = ANY($1)
  AND sold < allowed;
-- As many rows as nights? Insert the booking and commit.
-- Fewer? Roll everything back.
```

What's the first statement for? 16 connections book in the same hotel, 1,000 times each (PostgreSQL 18.7):

| | Seconds for 16,000 requests | Deadlocks |
|---|---:|---:|
| Lock by day, then one `UPDATE` | 1.3 | 0 |
| One `UPDATE` for all nights | 0.6 | 0 |
| An `UPDATE` for each night, in the order in which the caller sent them | **stopped after 15: 57 requests** | **20** |

Two guests with the same nights in the opposite order wait for each other. PostgreSQL looks for such circles only after [a second](https://www.postgresql.org/docs/18/runtime-config-locks.html#GUC-DEADLOCK-TIMEOUT), and all others for these nights wait as well. The second line works too, but only because the plan happens to use the index in the order of the days **[Implementation detail, PostgreSQL 18]**. The first one says what it needs.

## Sell 204 of 200

Some guests cancel on the last day, and some never come. On nights that are "full", 4.6 of the 200 rooms are empty. So hotels and airlines sell more than they have:

| Sold | Empty on full nights | Sent away per month | Euros per month |
|---:|---:|---:|---:|
| 200 | 4.6 | 0 | 500,564 |
| 202 | 3.0 | 1.1 | 504,111 |
| **204** | 1.9 | 5.7 | **506,324** |
| 208 | 1.4 | 30.2 | 505,150 |
| 216 | 1.1 | 92.5 | 495,254 |

*(Each guest who's sent away costs €250: another hotel, a taxi, an apology. That's our assumption.)*

For us, that's a column with the name `allowed`, and it isn't a constant. It belongs to a person. By money alone, 204 is best. But then five or six people per month stand at the reception at eleven at night with their suitcase. And look at the size: the famous trick brings €5,800 per month. Counting instead of choosing brought €24,000.

## The last 100 rooms

While somebody types in the number of their card, nobody else may get the room. So it's held. For how long? 1,000 people ask within minutes, and 35% of those who get a room pay for it:

| A room is held for | Sold after 2 h | Told "it's full" | Money given back |
|---|---:|---:|---:|
| 2 minutes | 100 | 526 | **65** |
| 5 minutes | 99 | 676 | 14 |
| 10 minutes | **87** | 746 | 1 |
| 30 minutes | **51** | 851 | 0 |
| **1 minute, renewed while the page is open** | 98 | 718 | 0.5 |
| **The same, and others may wait** | **100** | 712 | 1 |

A long hold is friendly to one person and unfriendly to all others. With ten minutes, 13 rooms stay empty, and 746 people have been told that there are none.

You know the way out from [Chapter 8](./08-lock-service.md): a hold is a **lease**. It's short, and the open page renews it, for 15 minutes at most. Whoever closes the page sets the room free within a minute. And there's a third answer besides "yes" and "full": "All rooms are being paid for at the moment. Wait here, you're number 34." That's the truth, too.

"Money given back" can disappear completely. A card payment has [two steps](https://docs.stripe.com/payments/place-a-hold-on-a-payment-method): the amount is reserved, and later it's taken. So reserve, book, and take the money only when the booking is certain.

## Five websites, one hotel

| The last 30 rooms of a night, 45 people ask | Sold too many | Left empty |
|---|---:|---:|
| Each website gets six rooms of its own | 0 | **7.8** |
| All share 30, copies are a minute old | 0.6 | 0 |
| All share 30, copies are 15 minutes old | **9.2** | 0 |
| The same, and a website stops at 5 | 4.4 | 0 |
| **Each sale asks the hotel first** | **0** | **0** |

The first line is safe, and it's "this room or a room" again: six rooms wait for a website on which nobody's looking. The third one shows what happens in the ten minutes after the band has announced its concert.

The rule is the one from [Chapter 1](./01-the-design-method.md): **show from a copy, sell from the original.** Where a partner can't ask, send them every change at once, and let them stop early. How early depends on how much *all* of them sell while a message is on its way. On a normal Tuesday, one room is enough. On concert day, not even five are.

## The architecture

```mermaid
flowchart LR
  G["Guests"] --> S["Search:<br/>copy, up to a<br/>minute old"]
  G --> B["Booking:<br/>count, hold,<br/>confirm"]
  W["Other<br/>websites"] --> B
  B --> D[("One row per hotel,<br/>kind and night")]
  D -->|"changes"| S
```

**The nights:** 5,000 hotels, five kinds of rooms, 500 days: 12.5 million rows, about 1 GB. **The bookings:** two per second. One PostgreSQL with a standby does [that](./02-building-blocks.md#the-column-to-take-with-you) while it's asleep. **The searches:** 2,000 per second, each over many hotels. They get a copy of the nights in memory. If a search is a minute old, somebody sees "just gone" when they click. That's fine.

**Holds are rows with an end**, and they aren't in `sold`. The check is "`sold` + holds that haven't ended < `allowed`", inside the transaction that has locked the nights. So nobody has to clean up in time. A hold that has ended doesn't count, even if the cleaner is broken.

| Rejected | Because | What would change our mind |
|---|---|---|
| Choose the room when booking | 5,481 people refused without a reason | every room is different, as with holiday flats. Then use [an exclusion constraint](../08-databases/11-schema-design.md) |
| A lock in Redis while somebody pays | the truth would be in two places | – |
| `CHECK (sold <= allowed)` | see the fifth failure | a theater whose seats can't break |
| A queue for each hotel | the lock on the row does the same | 100,000 people for one hotel. Then a waiting room *in front* |

**Promises.** Whoever has a confirmation has a room for all nights, unless the hotel has decided to sell more than it has. A hold ends after 15 minutes at the latest. The search is at most a minute old.

**Five failures.**

1. *The payment provider doesn't answer.* The hold stays while the state is "unknown", and the [next chapter](./20-payments.md) finds out what happened.
2. *Somebody presses the button twice,* or a website repeats its request. Each attempt has an ID, and the table of bookings has a unique index for it.
3. *A website was offline for an hour* and sold from its old copy. The bookings are real, and people have a confirmation. So they're accepted, `sold` goes above `allowed`, and a person gets the list today and not on the evening of the arrival.
4. *The counter and the bookings differ,* because of a mistake in a program. Every night, count the bookings for each day again and compare.
5. *A pipe breaks, and ten rooms can't be used.* `allowed` goes from 200 to 190, and 197 are sold. The database has to accept that, because it's true. A `CHECK` would forbid reality. The rule belongs into the *sale*, not into the table.

**Attackers.** A program can hold all rooms of a competitor without ever paying. So there are at most two holds for each card and phone number, and an alarm for hotels where many rooms are held and few are paid. Most of your "searches" are programs that compare prices, too. They get the copy, and never the original.

**What we watch.** Every refusal, with the nights and the reason. In the story, nobody knew about 5,481 refused guests, because a refusal isn't an error. Nights on which more is sold than allowed. How many holds become bookings. And for each website, how old its copy is.

## Ten times, a hundred times

At **10×**, 50,000 hotels, there are 20 bookings and 20,000 searches per second. The search grows by adding copies. The original doesn't notice.

At **100×**, 200 bookings per second still fit into one database. We'd divide by hotel anyway, but for another reason: so that a bad day in one part doesn't stop all hotels of the world.

At **a hundredth**, 50 hotels, there's no separate search and no copy. But count instead of choosing. It's less code, and it's worth just as much.

## What breaks this design?

- **Too many kinds.** "Double, high floor, quiet, with a view of the sea" is one kind with three rooms, and each kind is a quota. In the real data, 15% of the guests who came got another kind of room than they'd booked. An upgrade is how a hotel repairs this.
- **The guest who changes their stay** from three nights to five. If you cancel first and then book, somebody else may be faster. It's one transaction: take the new nights, and give the old ones back.
- **A day isn't a night.** One guest leaves at 11:00, and the next one arrives at 15:00 on the same date. Count nights, with the first day included and the last one not. And the date is the one *at the hotel*.
- **The best hour is the worst one.** All holds, all copies and all payments are under pressure at the moment of the concert. Test that one ([Module 16](../16-performance/02-load-testing.md)), not the average.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/roomlab        # 1 s
go run ./20-system-design/roomlab -pg    # 20 s, Docker
```

1. Make the hotel much too small for its guests: `rooms = 60`. Predict whether counting still brings 5% more.
2. A guest who's sent away costs €1,500 instead of €250 (`sentAway`). How many rooms would you sell now?
3. In part 3, 80% pay instead of 35% (`pays`). Which hold is the best one now, and what does that say about the ten minutes that everybody uses?

## Exercises

1. **Calculation.** Five websites, and the last 30 rooms of a night. Normally, all together sell two per hour, and after the announcement of a concert, one per minute. The copies are five minutes old. How many rooms before zero should a website stop, on each of the two days?
2. **Decision.** *This* one or *one of them*: (a) seats in a cinema, (b) a rental car, (c) a seat in a plane, (d) an appointment at a hairdresser's with four employees, (e) a holiday flat? What would you lose with the other answer?
3. **Debugging.** For May 14, `sold` says 200, and there are 197 bookings. Name three explanations. Which one is dangerous, and which one only costs money?
4. **Design.** A group of 40 people wants 20 rooms for the same three nights, or none. What does that change in the transaction, in the holds, and in the search?

## Common misconceptions

- **"Booking is a problem of locks."** One row per night, locked in a fixed order. That's five minutes of this chapter.
- **"Full is full."** 86% of the refusals were wrong, and no monitoring showed it.
- **"A longer hold is kinder."** To one person. 746 others were told that there's nothing left.
- **"Overbooking is a bug."** It's a number that somebody has to choose, and 0 is a choice too.

## Interview perspective

"Design a hotel booking system" is a favorite, and most candidates begin with double booking and a distributed lock. Ask instead: "Does the guest book this room, or a room?" Then show the small table with three rooms. After that, everything's small: one row per night, a transaction, and 12.5 million rows. Spend the time that you've won on holds, on partners with old copies, and on what happens if ten rooms can't be used. If the interviewer insists on scale, point at the numbers: two bookings per second, and 2,000 searches that may be a minute old.

## Solution to the prediction

(a) **86%.** 5,481 of 6,358 refused people would have had a free room on each of their nights. (b) **87.** 13 rooms stay empty, although 746 people were told that the hotel is full.

## Summary

- Sell *a* room and count the nights. Give out the number on the day of arrival.
- Lock the nights in a fixed order. Otherwise, two guests with the same nights wait for each other.
- `allowed` is a decision that a person makes. The table has to accept that reality is worse.
- A hold is a short lease that the open page renews. "Wait" is an answer, too.
- Show from a copy, sell from the original.

## Further reading

- Antonio, de Almeida, Nunes, [*Hotel booking demand datasets*](https://doi.org/10.1016/j.dib.2018.11.126), Data in Brief, 2019 (type: data paper). Where our bookings come from, and what else is in them.
- Rothstein, [*OR and the Airline Overbooking Problem*](https://doi.org/10.1287/opre.33.2.237), Operations Research, 1985 (type: paper). How airlines went from denying that they do it to publishing it, and the models behind it.
- PostgreSQL, [*Explicit Locking*](https://www.postgresql.org/docs/18/explicit-locking.html#LOCKING-DEADLOCKS) (type: documentation). Why a fixed order is the best protection against deadlocks.
