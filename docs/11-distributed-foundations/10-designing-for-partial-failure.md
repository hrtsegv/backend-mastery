---
title: "Every hop said it was correct"
sidebar_label: Designing for partial failure
description: "Three perfect links and 70 broken messages: the end-to-end argument with numbers. Then the availability of a page with ten dependencies, degraded modes that have been tested, one order followed through every possible failure, and a list of questions for design reviews."
---

# Every hop said it was correct

A company moves files through three relays. Each connection has a checksum. Each relay checks it on arrival, writes "OK" into its log, and calculates a new one before it sends the file on. No log contains an error. And some of the files are broken.

The mistake was *between* the checks: a relay had damaged the data in its own memory, and then calculated a perfectly correct checksum for the wrong data. This isn't a constructed example. It happened at MIT around 1980, with source code of an operating system, and it became the most important argument about where a guarantee belongs.

:::tip[Predict first]
A million messages travel through three relays. Each relay very rarely damages a message in its memory (one in 100,000), and very rarely dies after it has confirmed and before it has sent (also one in 100,000). All links are perfect, and every hop checks a checksum. How many messages arrive damaged or not at all? How many of these does a hop notice? Then something else: a page calls ten services, each of them available 99.9% of the time. How available is the page?
:::

## The end-to-end argument

`e2elab` sends the million messages:

| | Lost | Damaged | Noticed |
|---|---:|---:|---:|
| Checks between neighbors | 33 | 37 | **0** |
| Hash and confirmation between the two *ends* | **0** | **0** | all: 89 sent again, 9 duplicates recognized |

In the first line, every component did its job. All of them together did not.

In the second line, the sender adds a hash of the content, the receiver checks it, remembers the number of the message ([Chapter 5](./05-delivery-semantics.md)), and confirms *to the sender*. The relays haven't become any better. They just aren't trusted any more.

Saltzer, Reed and Clark wrote this down in [1984](https://web.mit.edu/Saltzer/www/publications/endtoend/endtoend.pdf). In my words:

> A guarantee that the application needs can only be given **completely** by the two ends. What lies in between can help. It can make the case rarer or faster. It can never replace the check at the ends.

It is not an argument against checks in between. If a link loses 10% of its packets, it is a good idea to repeat there, and not across the whole world. But that is an *optimization*. Ask of each mechanism in the middle: **if I take it out, does the system become slower, or wrong?** If the answer is "wrong", then a check at the end is missing.

You find it everywhere:

| Mechanism in the middle | What it doesn't cover | The check at the end |
|---|---|---|
| TCP repeats and checks | the application crashes after the `read` | an answer from the application |
| The broker has stored the message | nobody has processed it | the consumer confirms *after* the effect |
| TLS between all services | the gateway in the middle sees and changes everything | a signature on the content, where it matters |
| `200 OK` from the gateway | the order isn't in the database | the order number in the answer |
| The database replicates | a wrong `DELETE` is replicated, too | a backup that has been restored |
| The disk says "written" | a bit flips later | a checksum in the page that is checked when reading |

And the most common one: **"The job ran without an error."** Does somebody compare the number of orders with the number of invoices? This reconciliation, every night, is the end-to-end check of your business. It finds all the errors that nobody has thought of.

## Availability is a product

A page needs several services. If it can't do without any of them, their availabilities are multiplied:

| Services it can't do without, 99.9% each | Page is available | Broken per month |
|---:|---:|---:|
| 10 | 99.00% | 430 min |
| 5 | 99.50% | 216 min |
| 2 | 99.80% | 86 min |
| 1 | 99.90% | 43 min |

(If they fail independently of each other. If they share a database or a network, it is less clear, and usually worse.)

So a page can never be better than the product of what it *needs*. You can improve ten services with a lot of effort, or you can need fewer. Go through the ten and ask: **what does the page do without it?**

| Service | Without it | Kind |
|---|---|---|
| Product, price | no page | hard |
| Stock | "Availability will be checked at checkout" | soft |
| Reviews, recommendations | the area is missing | soft |
| Login | shown as a guest | soft here, hard at checkout |
| Tracking | nobody notices | not in the request at all |

Two hard dependencies out of ten bring the page from 430 to 86 minutes, without improving any service.

But a soft dependency is only soft if the code treats it like that. Four things are needed, and each has a chapter in this book:

1. **A deadline of its own**, shorter than that of the page. Reviews get 150 ms, and then the page goes out without them ([Chapter 6](./06-retries-as-a-protocol.md)).
2. **A limit of its own** for simultaneous calls, so that waiting for reviews doesn't use up all goroutines and connections ([Module 10](../10-scalability/08-backpressure-and-flow-control.md)).
3. **A defined replacement value**: empty, old or standard. And it is *visible* in the metrics: "3% of the pages without reviews".
4. **A test that switches the service off.** In production, if you dare. A soft dependency that was never missing is a hard one that you don't know about yet. Typical example: the service is optional, but its client library waits for a connection *when the program starts*.

## The plan B that nobody has tried

"If the cache fails, we ask the database directly." This sentence describes a **fallback**: another way that is used only in an emergency. Amazon [warns against it](https://aws.amazon.com/builders-library/avoiding-fallback-in-distributed-systems/), from experience: around 2001, exactly this path made a large outage out of a small one, because the database behind it couldn't carry the load.

The problem is structural. The path runs once a year, at the worst moment, under the highest load, with code that nobody has looked at since. So:

- **Better no second way**, but the first one with less: old data instead of data from elsewhere, an area less instead of a different service.
- **Or use both ways all the time.** If 5% of the traffic always takes way B, you know that it works, and how much it can carry. That is no longer a fallback, but two active ways.
- **Or practice it**, with a date in the calendar.

The same is true for the failover of the database, for the second region, and for the backup. *A mechanism that only runs in an emergency is a hope.*

## One order, all failures

Now everything together. A customer orders something. Take the path and write down the three questions from Chapter 1 for *each* arrow: what if the request gets lost, what if the answer gets lost, and what if it is slow?

```mermaid
sequenceDiagram
    participant App
    participant O as Orders
    participant P as Payment provider
    participant DB as Database
    participant W as Worker
    App->>O: 1. order (key K, 4 s left)
    O->>DB: 2. order "started", key K
    O->>P: 3. charge (key K/pay, 3 s left)
    P-->>O: 4. charged
    O->>DB: 5. order "paid" + event in one transaction
    O-->>App: 6. order 17 is paid
    DB-->>W: 7. event
    W->>W: 8. mail, warehouse (key K/mail, K/ship)
```

| Breaks at | State afterwards | What repairs it |
|---|---|---|
| 1 | nothing has happened | the app repeats with K |
| 2, answer lost | "started", but nobody continues | the app repeats with K, or the job from the last line |
| 3 or 4 | the money may be gone, the order is "started" | the job asks the provider with K/pay |
| 5 | charged, still "started" | the same job. The provider recognizes K/pay |
| 6 | everything is done, the app doesn't know it | the app repeats with K and gets the same answer |
| 7 | paid, no mail yet | the event is in the database and is delivered again |
| 8 | perhaps two mails | K/mail at the mail provider, if it supports it. Otherwise accept it |
| Everything else | unknown | **a job that looks for orders that have been "started" for more than a minute** |

Look at what isn't in the table: a transaction across all systems, a lock, a clock. Three things carry this design: **a state that is stored before each step to the outside, a key that travels along, and somebody who looks for what has got stuck.** With these three, *every* line leads to the same end, only at different speeds.

The last line is the most important one. The job doesn't know *why* an order got stuck, and it doesn't need to. It is the end-to-end check in this design, and it is what makes the system whole again after failures that nobody has imagined. If you only build one thing from this module, build this job.

## Questions for a design review

Copy this list. Ten minutes per arrow in the diagram, and you find most of the problems of this module:

1. **Unknown.** What does the caller do after a timeout? Into which state does it go?
2. **Twice.** What happens if this runs two times? At the same time? After an hour?
3. **Never.** What if this step never runs? Who notices it, after how long?
4. **Order.** What if B arrives before A? Is there a version that prevents it?
5. **Whose clock?** Is there a comparison of times from two machines?
6. **Who decides?** Can two servers believe that they are responsible? What does the storage do then?
7. **Without it.** Is this dependency hard or soft? When was it last switched off?
8. **Smaller side.** What do users see who are on the wrong side of a partition?
9. **The end.** What proves to the two *ends* that it worked?
10. **Return.** What happens in the first minute after everything works again ([Module 10](../10-scalability/11-metastable-failures.md))?

## Do you need the second machine at all?

The most honest question comes last. Each arrow in the picture has cost a line in the table. If the orders, the payments and the mails are modules in *one* program with *one* database, then steps 2, 5 and 7 are a single transaction. Only the provider remains outside.

Distribution buys you independent scaling, independent deployment, and survival of the failure of a machine. You pay with everything in this module. It is worth it more rarely than one thinks, and [Module 20](../20-system-design/index.md) returns to this decision. If you do distribute, then draw the borders where few arrows cross them.

## What breaks this design?

- **The job for stuck orders becomes the main path.** If 10% of the orders are finished by it, something in front of it is broken, and nobody notices because everything ends well. Count its work, and set an alarm.
- **Two of these jobs run at the same time.** They may, because of the keys. Test it.
- **Soft dependencies add up.** Eight areas are missing at the same time, and the page is formally available and practically worthless. Define a minimum.
- **An end that is too far away.** If the check only comes at the end of the month, 30 days of errors have accumulated. The faster the loop, the smaller the repair.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/e2elab      # 2 seconds, no server needed
```

First calculate how many lost and damaged messages you expect with three relays and a rate of one in 100,000, and compare. Then replace the hash at the ends with the CRC that the relays use. Does it still find all of the damaged messages? Why does a sender's CRC help, although the relays' CRCs were useless?

## Exercises

1. **Design.** Draw the path of your most important business process with all arrows. Fill in the table "breaks at, state afterwards, what repairs it". Which line is empty?
2. **Estimation.** A checkout needs five services with 99.95% each, and the payment provider with 99.9%. How many minutes per month is it broken? What does it gain if two of the five become soft?
3. **Production.** Which fallback in your system has never run? Is there a date on which you will try it?
4. **Implementation.** Write the query for the job that finds stuck orders, with `FOR UPDATE SKIP LOCKED` ([Module 08](../08-databases/07-locking.md)). How does it avoid taking an order away from a request that is still running?

## Common misconceptions

- **"Every component is reliable, so the system is."** Reliability between neighbors doesn't add up to reliability between the ends.
- **"We need a distributed transaction."** Usually a state, a key and a job are enough.
- **"Degraded mode is a feature for later."** Without it, every service is a hard dependency, including the one for the snowflakes in December.
- **"The event was published, so it is done."** That is what the middle says.

## Interview perspective

In the last ten minutes of a design interview, you are asked: "What can go wrong here?" Don't list technologies. Take one arrow and go through it: lost request, lost answer, slow. Name the state, the key and the job. Then distinguish hard from soft dependencies, with the multiplication. And if you mention the end-to-end argument with an example from the drawing ("the 202 of the broker doesn't prove that the mail was sent"), you have shown more than with any pattern name.

## Solution to the prediction

**33 are lost and 37 damaged**, and a hop notices **none** of them. The expectation is 3 relays × 1,000,000 / 100,000 = 30 of each.

The page is available **99.0%** of the time, which means more than seven hours of failure per month.

## Summary

A guarantee must be checked where it is needed: at the two ends. Everything in between makes errors rarer and never impossible. A page is as available as the product of what it can't do without, so make dependencies soft, with a deadline, a limit, a replacement and a test. Distrust plans that only run in an emergency. A process across several systems needs a stored state before each step, a key that travels along, and a job that looks for what has got stuck. And the best arrow is the one that isn't in the picture.

## Further reading

- [End-to-End Arguments in System Design](https://web.mit.edu/Saltzer/www/publications/endtoend/endtoend.pdf) — Saltzer, Reed, Clark, 1984 (type: paper). Ten pages. The damaged source files are in section 2.
- [Avoiding fallback in distributed systems](https://aws.amazon.com/builders-library/avoiding-fallback-in-distributed-systems/) — Jacob Gabrielson, Amazon Builders' Library (type: article). The outage of 2001, and what they do instead.
- [Life beyond Distributed Transactions](https://queue.acm.org/detail.cfm?id=3025012) — Pat Helland, 2016 (type: article). State, messages and keys as a way of thinking.
