---
title: "The serial numbers knew more than the spies"
sidebar_label: "Case study: unique IDs"
description: "An ID has to be unique without asking anybody, today and after every restart. Eight ways to make one, tested against six accidents such as a clock that goes back, a copied machine and a database failover, and what an ID tells people who only see a few of them."
---

# The serial numbers knew more than the spies

In 1942, the Allies wanted to know how many tanks Germany was building. The intelligence services counted what spies and prisoners reported. A few statisticians took another way: they looked at the serial numbers in captured tanks and calculated how many there must be. After the war, both could be compared with the German records. For August 1942:

| | Tanks in that month |
|---|---:|
| Intelligence services | 1,550 |
| Statisticians, from serial numbers | 327 |
| **German records** | **342** |

([Source](https://en.wikipedia.org/wiki/German_tank_problem).) The factories hadn't told anybody anything. They'd only counted 1, 2, 3.

Your orders, users and invoices have serial numbers as well. And that's only the smallest of the problems with them.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). A company with 300 services wants one kind of ID for everything: orders, messages, photos. Together, they need up to 200,000 per second, on 200 machines. The IDs should be roughly in the order of time.

Predict as well: (a) 40 machines each calculate their 10-bit number from a hash of their host name. How likely is it that two have the same? (b) An ID consists of the time in milliseconds and 22 random bits. 40 machines make one per millisecond each. How many IDs exist twice after a day? (c) A virtual machine is copied while it runs. Which kinds of IDs are now made twice?
:::

## The hard part

*Nobody has the time to ask anybody, and still nobody may ever say something twice. Not after a restart either, and not after somebody has copied the machine.*

An ID may have four more properties, and each has a price:

| Property | What it's good for | What it costs |
|---|---|---|
| In the order of time | new rows lie together in the index: a third of the WAL, and [faster inserts](../08-databases/11-schema-design.md#choosing-a-key) | it says when something was made |
| Short, 64 bits | half the size in every index and foreign key | somebody has to organize who uses which numbers |
| Without gaps | sometimes the law wants it | only one at a time |
| Says nothing | nobody can guess or count | no order |

You can't have all of them. "In the order of time" and "says nothing" exclude each other.

## Eight ways and six accidents

`idlab` simulates 40 machines that make 1.2 million IDs in 30 seconds. In the middle, one thing goes wrong. How many IDs exist twice?

| | Clock −2 s | Same number | Restart, clock −2 s | 10,000 at once | VM copied | Database fails over |
|---|---:|---:|---:|---:|---:|---:|
| Counter in the database | 0 | 0 | 0 | 0 | 0 | **3,854** |
| Blocks of 1,000 from there | 0 | 0 | 0 | 0 | 71 | **14,000** |
| Time, machine, counter | 989 | 7,220 | 995 | 5,904 | 8,291 | 0 |
| … looks at its clock | 0 | 7,220 | 995 | 0 | 8,291 | 0 |
| … and leases its number | 0 | 0 | 0 | 0 | **8,291** | 0 |
| Time and 22 random bits | 4 | 5 | 6 | 24 | 12 | 6 |
| **UUID v7** | 0 | 0 | 0 | 0 | 0 | 0 |
| UUID v4, own generator | 0 | 0 | 0 | 0 | **15,004** | 0 |

Without any accident, only one line isn't zero: "time and 22 random bits" has seven duplicates. More about that below.

### A counter that forgets

A sequence in PostgreSQL is perfect as long as there's one database that never forgets. In the last column, the standby takes over, and it's 100 ms behind. So it hands out the numbers of the last 100 ms again. With blocks, that's 14 whole blocks. This isn't the fault of the sequence. It's [asynchronous replication](../12-replication-and-consistency/02-topologies-and-failover.md), and here it doesn't lose data, it *creates two of something*.

Either the commit waits for the standby, or somebody who does a failover moves the counter forward by a million. Write that into the runbook now. Nobody thinks of it at night.

### Time, machine, counter

Twitter published this format in 2010 under the name [Snowflake](https://github.com/twitter-archive/snowflake/tree/snowflake-2010). It puts three things into 63 bits:

```text
 0 | 41 bits: milliseconds | 10 bits: machine | 12 bits: counter
```

No machine asks another one, and the IDs are in the order of time. That's why it's copied so often. In the simple version, *four different accidents* create duplicates, because the format depends on three promises that nobody gives:

- **The clock never goes back.** It does, for example when NTP corrects it ([Module 11](../11-distributed-foundations/03-time.md)). The better version remembers the last time and waits until the clock has caught up. In our case that took 1,998 ms, during which this machine could make no IDs. If you have numbers to spare, there's a nicer way: take a *new machine number* and go on at once.
- **There are never more than 4,096 per millisecond.** The better version then waits for the next millisecond.
- **No two machines have the same number.** This one goes wrong most often. The number is in a configuration file that somebody copies, or it's calculated from the host name:

| Machines | 5 | 10 | 20 | 38 | 60 | 100 |
|---|---:|---:|---:|---:|---:|---:|
| Two of them share a number | 1% | 4% | 17% | **50%** | 83% | 99% |

<small>A hash with 10 bits, so 1,024 possible numbers.</small>

It's the birthday paradox, and with 100 machines it's practically certain. You won't notice it on that day. It only becomes visible when both make an ID in the same millisecond with the same counter.

So the number has to be *given out*, by somebody who knows who has which. A row in a table is enough, with an expiry date that the machine renews: [a lease](../13-consensus-and-coordination/10-locks-and-leases.md). After a restart, there's a new number. That repairs the "restart" column as well, since the new process doesn't know what the old one did in the last two seconds.

### Random bits

"Time and 22 random bits" sounds safe. 22 bits are four million possibilities. But within one millisecond, 40 machines each choose one. Seven duplicates appeared in 30 seconds without any accident, and on a whole day it would be about 16,000. For random bits, the question is never "how many possibilities are there?". It's "how many *pairs* are there?".

UUID v7 has the same structure with 74 random bits. That's enough for every size that you'll ever see. It's described in [RFC 9562](https://www.rfc-editor.org/rfc/rfc9562.html#section-5.7), which recommends it over the older kinds that contain a time. PostgreSQL 18 has it built in as `uuidv7()`. **[Implementation detail]**

### The copied machine

In the last line, *every* ID of the copy exists twice, although it has 122 random bits. The random generator was a part of the program. Its state was copied together with the memory, so both machines calculate the same "random" numbers from now on.

That isn't far-fetched. It happens whenever a running machine is stored and started several times, and some platforms do that to start faster. AWS [warns about it](https://docs.aws.amazon.com/lambda/latest/dg/snapstart-uniqueness.html) for Lambda SnapStart. The remedy is simple: take random numbers from the kernel, and not from a generator that you started yourself. In Go, that's `crypto/rand`, and never `math/rand`.

## The design

```mermaid
flowchart LR
  S[300 services] --> L["Library in the process<br/>UUID v7, random bits<br/>from the kernel"]
  S -.->|"only if 64 bits<br/>are really needed"| K["Library<br/>time, machine, counter"]
  K -->|"at the start,<br/>then once a minute"| D[("Table of numbers<br/>with expiry dates")]
```

For 200,000 IDs per second there's no server, no cluster, and nobody who's woken up. **The answer to "design an ID service" is a library.** Everybody makes UUID v7, 128 bits, without asking.

64 bits are worth it where one table has billions of rows and many others point to it. If *one* database is behind it, then use its sequence. If many machines write, use time, machine and counter, with a number from the table of leases. A machine that can't renew its lease stops making IDs before it ends.

| Rejected | Because | What would change our mind |
|---|---|---|
| A service that everybody asks | one round trip per ID, and if it's away, nobody can create anything | nothing |
| 64 bits for all | a system of leases, only to save 8 bytes | a table with 10 billion rows |
| UUID v4 | the index becomes three times as expensive | the ID is public, and its time is a secret |
| Numbers without gaps | only one transaction at a time can take the next one | the law. Then it's a second number *next to* the ID, given out in the same transaction |

**Promises.** Never twice, not even after an accident from the table. Roughly in order: an ID may be up to a few milliseconds older or newer than its neighbor.

This last sentence is often forgotten. In the simulation, "time, machine, counter" was up to 7 ms out of order, since clocks differ. Blocks from a sequence were 1,088 ms out of order. So never write a job that asks for "everything with an ID larger than the last one I saw". An ID that's smaller may still appear, and you'll never read it ([Module 14](../14-messaging/10-outbox-and-cdc.md)).

**Attackers.** An ID isn't a permission. If somebody can read other people's orders by changing a number, a random ID makes that harder, but the missing check is still missing ([Module 19](../19-security/05-authorization.md)).

## What strangers can calculate

The statisticians of 1942 used a simple formula. If you've seen *k* numbers, and the largest is *m*, then there are about *m* × (1 + 1/*k*) − 1. A shop has had 48,213 orders this month:

| Numbers seen | 2 | 5 | 10 | 30 |
|---|---:|---:|---:|---:|
| Half of the estimates are off by less than | 28% | 12% | 6% | 2% |

A competitor doesn't need luck for that. They order something on the first and on the last day of the month, and subtract.

An ID with a time in it says something else. `2004703774628663299` was made on December 27, 2025, at 00:00:00.123, on machine 517, as the fourth in its millisecond. That's harmless for an order. For the account of a person who claims to have been a customer for years, it isn't.

So what do you show to the outside? **[Common practice]** Two columns: a number for yourself, and a random public ID for everybody else. It's a second index, and it settles the matter.

And give the public ID a prefix, such as `ord_` or `usr_`. It costs four characters. In return, nobody ever sends a user's ID to a function for orders without noticing it.

## 63 bits are a budget

If you need the short format, divide it for *your* company, and not for the Twitter of 2010:

| Bits | Years | Machines | IDs per second and machine |
|---|---:|---:|---:|
| 41 time (1 ms), 10 machine, 12 counter | 70 | 1,024 | 4,096,000 |
| 41 time (1 ms), 13 machine, 9 counter | 70 | 8,192 | 512,000 |
| 39 time (10 ms), 16 machine, 8 counter | 174 | 65,536 | 25,600 |
| 32 time (1 s), 11 machine, 20 counter | 136 | 2,048 | 1,048,576 |

The third line is [Sonyflake](https://github.com/sony/sonyflake). Nobody needs four million IDs per second on one machine. But containers that start fifty times a day use up machine numbers quickly. The years begin at a date that you choose, so take the year of your first ID and not 1970.

Two more traps. JavaScript has only one kind of number, and it's exact up to 2⁵³. `2004703774628663299` becomes `2004703774628663300` there. So send IDs as *text* in JSON, always ([Module 19](../19-security/10-two-parsers.md)). And if you use all 64 bits, the largest ones are negative in Java, Go's `int64` and PostgreSQL.

## Ten times, a hundred times

With UUID v7, nothing changes: not at ten times, nor at a hundred times, nor with a second region. That's the reward for not asking anybody. A design without coordination doesn't have a scaling limit at all.

With 63 bits, the machine numbers run out first. At 2,000 machines you need another division, and old and new IDs must never collide. So reserve one bit at the beginning, and leave it at zero. It's the version.

## What breaks this design?

- **Fifty languages.** The library exists for Go and Java. The data team uses Python and makes its own IDs, with `random`. A common test with example values helps, and so does a check at the entrance.
- **The clock is wrong by a year.** UUID v7 stays unique, but all IDs of this machine lie at the end of every index. An alert for clocks that differ by more than a second is worth more than any special case in the code.
- **IDs from outside.** If clients may choose the ID, so that a repeated request is recognized, then somebody will choose one that exists. The key must be "customer *and* ID".
- **The table of leases is away.** Machines that run keep going until their lease ends. New ones can't start. Choose the expiry so that an outage of an hour doesn't matter.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/idlab     # 6 s
```

1. The standby is 5 seconds behind instead of 100 ms. How many duplicates do you predict for the counter and for the blocks?
2. Repair the restart in "looks at its clock" *without* leases: the machine writes the time of its last ID to disk. How often does it have to write, and what does it have to do at the start?
3. Give "time and random bits" 32 random bits instead of 22. How many duplicates are left per day? Calculate it before you change the code.

## Exercises

1. **Calculation.** The machine number is a hash with 16 bits. With how many machines is the probability of a collision 50%? (A good approximation: 1.2 × the square root of the possibilities.)
2. **Debugging.** Every night at about 3:10, there are a few hundred errors `duplicate key value violates unique constraint`. The IDs come from "time, machine, counter". At 3:00, the virtual machines are backed up. What do you suspect? How do you prove it?
3. **Decision.** Which ID do you take for: (a) invoices, (b) log lines, (c) a link to reset a password, (d) rows in a table of 20 columns that nobody outside ever sees?
4. **Design.** A mobile app creates notes while it's offline, and they must appear on other devices later. Who makes the ID, and how do you prevent an app from overwriting somebody else's note?

## Common misconceptions

- **"UUIDs can collide."** With 74 random bits per millisecond, the computer's memory fails first. What collides are bad random numbers and copied states.
- **"IDs in the order of time tell me what came first."** Only roughly. For a real order you need one place that gives it, and that's a log or a database.
- **"A sequence has no gaps."** Every transaction that's rolled back leaves one, and so does a crash.
- **"Random IDs protect my data."** They protect against guessing. They don't protect against a colleague with a copied link.

## Interview perspective

If the question is "design a unique ID generator", ask first what the IDs are for. 128 bits, roughly sorted? Then the answer takes one minute, and you should give it: UUID v7 in a library, no service. Many interviewers then say, "but we want 64 bits", and that's where the conversation begins. Now explain the three promises that the format needs, and what you do if each one is broken. Where the machine number comes from is the point at which good answers separate from learned ones.

A strong last sentence: "The interesting property isn't that it's fast. It's that it goes on working when everything else is down."

## Solution to the prediction

(a) **50%.** 38 machines are enough for that, so with 40 it's slightly more. (b) **About 16,000.** 40 machines make 780 pairs per millisecond, there are 4.2 million possibilities, and a day has 86.4 million milliseconds. (c) Those whose state is in the memory of the program: time, machine and counter, the rest of a block, and random numbers from an own generator. UUIDs with random numbers from the kernel aren't affected.

## Summary

- The best ID is one that nobody has to ask for: UUID v7 from a library, with random bits from the kernel.
- "Time, machine, counter" needs a clock that never goes back, a number that nobody else has, and a memory of the last ID. Check all three.
- A failover to a standby that's behind gives out numbers twice.
- Count pairs, not possibilities.
- An ID tells people how many there are, or when it was made. Show strangers a random one.

## Further reading

- [RFC 9562](https://www.rfc-editor.org/rfc/rfc9562.html), sections 5.7 and 6 (type: standard). Section 6 is the best short text about counters, clocks going back, and random numbers.
- Twitter, [*Snowflake*](https://github.com/twitter-archive/snowflake/tree/snowflake-2010) (type: documentation of the original from 2010). One page. The section about the system clock says honestly what the format depends on.
- [*Handling uniqueness with Lambda SnapStart*](https://docs.aws.amazon.com/lambda/latest/dg/snapstart-uniqueness.html) (type: documentation). What to do if your process is copied while it runs.
