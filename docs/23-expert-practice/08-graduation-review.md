---
title: "The test you can fail"
sidebar_label: "Graduation review"
description: "The seven graduation assessments, ready to use: a calendar, a system with numbers and its calculated solution, one design at three scales, a pull request of 364 lines, a design document with hidden faults, the portfolio check, and an honest look at the knowledge map."
---

# The test you can fail

You've read 23 modules. What does that prove? That you can read.

This book has marked from the beginning what counts instead: a prediction that could have been wrong, a test that could have failed, a program that somebody could have attacked. So the end is not a certificate. It's **seven tasks that you can fail**, and a method for finding out what's missing.

They're described on the [graduation page](../00-orientation/06-graduation.md), with what's needed to pass. This chapter makes them usable: material where some is needed, a calendar, and solutions.

:::warning[Attempt first]
Everything on this page works only once. The solutions are closed, and the proofs of the seventh assessment are in files that you should only open afterwards. If you look first, you lose the only honest measurement you can get here.
:::

:::tip[Predict first]
Before you begin, write a number from 0 to 10 next to each of the seven: how well will it go? (1) cold read, (2) load and failure, (3) design at three scales, (4) measured improvement, (5) incident, (6) defense, (7) review. Put the sheet away. At the end, the *differences* are more interesting than the results.
:::

## A calendar

Not all in one week. This is demanding, and tired results don't tell you anything.

| Week | Assessment | Time | You need |
|---|---|---|---|
| 1 | 7: review | 3 h | this page |
| 1 | 2: load and failure | 2 h | this page |
| 2 | 1: cold read | 1 day | a system that's new to you |
| 3 | 3: design at three scales | 3 × 45 min | this page, somebody who listens |
| 4 | 4: measured improvement | 2 days | a project of your own |
| 5 | 5: incident | 2 h | an incident that you haven't seen, a second person |
| 6 | 6: defense | 75 min | the capstone, a skeptical person |

For three of them, you need **a second person**. That's intended. If nobody in your team has time, ask in a community, or swap: you do the review of their work, too.

## Assessment 1: the cold read

The method and an example are in [Chapter 5](./05-unfamiliar-codebase.md). River is out, because you've seen it there. So is everything that this book has dissected, for the parts in question. Suggestions, each with a question:

| System | Question |
|---|---|
| Temporal | A worker dies in the middle of a workflow. What's repeated, and what isn't? |
| Vitess | One of several shards doesn't answer. What does the caller of a query over all shards get? |
| Prometheus TSDB | The process dies while a block is being written. What does the next start do with it? |
| CockroachDB's KV layer | Two transactions want the same key. Who waits, who's aborted, and who decides? |

Hand in one or two pages, with version, files and functions, one proof that you *ran*, and the sentence about what you didn't look at.

## Assessment 2: load and failure

Two hours, with paper and a calculator. Numbers are required.

```text
THE SHOP                                    peak: 1,600 requests/s

gateway     timeout 3 s, repeats twice on a timeout
service     8 instances, 10 database connections each
            replaced one after the other during a deploy
each request: ONE transaction with
            3 queries, each 2 ms of database CPU
            8 ms in total, without the payment
            10% of the requests are orders: they also call the
            payment provider INSIDE the transaction, 120 ms
            (timeout: 30 s)
database    16 cores, 80 connections, one asynchronous replica,
            usually 200 ms behind, failover after 30 s
```

1. How busy is the database at the peak? At which load is it full?
2. How long does a query wait for a core at 50%, 80% and 95%? A rough answer with a reason is enough.
3. How many connections are in use at the peak? What ends *first*?
4. The provider takes 0.5 s, then 2 s, then doesn't answer at all. What does somebody notice who only looks at products?
5. What do the gateway's repeats do in case 4?
6. The primary dies. What's lost, and what happens in the 30 seconds?
7. What happens during a deploy, at the peak?
8. Which *one* change would you make?

<details>
<summary>Solution</summary>

`go run ./23-expert-practice/answerlab` in `projects/labs`
calculates the tables.

**1.** 1,600 × 3 × 2 ms = 9.6 cores of 16, so **60%**. It's full
at 16 / 6 ms = 2,667 requests/s.

**2.** With the usual model (random arrivals, M/M/16):

| Busy | A query waits | On average | 99% wait at most |
|---:|---:|---:|---:|
| 50% | 0.9% | 0.00 ms | 0.0 ms |
| 80% | 30.5% | 0.19 ms | 2.1 ms |
| 95% | 78.0% | 1.95 ms | 10.9 ms |

With 16 cores, waiting is short for a long time and then comes
suddenly. That's the difference to a single server (Module 10).
Real load comes in bursts, so reality is worse than this table.

**3.** On average, a transaction holds its connection for
8 + 10% × 120 = 20 ms. 1,600 × 20 ms = **32 of 80**. At this
rate, the connections would be enough for 4,000/s. So under
*normal* conditions, the database's CPU ends first, at 2,667/s.

**4.** Here, the picture turns around:

| Payment | Held | Needed of 80 | Most requests/s |
|---:|---:|---:|---:|
| 0.12 s | 20 ms | 32 | 4,000 |
| 0.5 s | 58 ms | 93 | 1,379 |
| 2 s | 208 ms | 333 | **385** |
| 30 s (timeout) | 3,008 ms | 4,813 | **27** |

At half a second, there are too few connections already. At 2 s,
the shop can do 385 of 1,600 requests/s. **People who only look at
products are affected exactly like the others**, because they wait
for the same connections. Meanwhile the database is almost idle.
If you only look at its CPU, you'll search in the wrong place.

**5.** Whoever waits for more than 3 s is repeated, up to twice.
In the worst case, 4,800/s arrive, at a service that can do 385.
The first attempt may go on in the service although the gateway
has given up. For orders, there's a second danger: *the payment is
made twice*, unless the provider gets a key.

**6.** Lost: what was confirmed in the last ~200 ms before the
crash and wasn't on the replica yet. 1,600 × 0.2 = 320 requests,
of which about **32 are orders**, some of them with a payment that
was made. They need a comparison with the provider afterwards.
In the 30 s, about 48,000 requests arrive, and with repeats up to
three times as many. After the switch, everybody comes at once, on
a database with a cold cache. Without a limit at the entrance, the
second fault follows the first.

*Partial failures* are part of a complete answer: a slow replica
(the lag grows, so more would be lost), one instance that can't
reach the database but still answers its health check.

**7.** 7 instances with 70 connections are left. At the normal
120 ms, 32 are needed: fine. If the provider is slow on this day,
the deploy makes it worse by another eighth. Instances that end
must finish their transactions first, and that takes up to 30 s
with this timeout.

**8.** Take the call to the provider **out of the transaction**:
save the order as "payment open", call with a key, save the result.
Then 13 of 80 connections are in use, however slow the provider
is. Directly after that: a timeout of 2 or 3 s instead of 30, and
a limit for simultaneous payments.

</details>

**Passed**, if you found the change from "CPU ends first" to "connections end first", and if your numbers are off by no more than a factor of 1.5.

## Assessment 3: one design, three scales

Forty-five minutes for each, with a break in between. The problem isn't in Module 20:

> **A leaderboard for a game.** After each match, a player gets points. Everybody can see the best 100, *their own rank*, and the ten players around them.

| Scale | Players | Matches | Special rule |
|---|---:|---:|---|
| A | 20,000 | 1 per second | two developers, two weeks |
| B | 5 million | 2,000 per second | at the end of the month, the best 100 win real money |
| C | 200 million, 4 continents | 60,000 per second | the bill may be at most 3 times that of B |

After each: attack your own design for ten minutes. At the end: the ways from A to B and from B to C, without an interruption.

<details>
<summary>What a good solution contains</summary>

**A.** One PostgreSQL table with an index on the points. The rank
is a `count(*)` of those who have more: with 20,000 players, that's
a few milliseconds at most. *No* Redis. If you've drawn more than
two boxes, you've failed A, and that's the most common way.

**B.** The rank becomes expensive: counting millions of index
entries for every view. A sorted set in memory gives the rank in
O(log n). The **consistency trade-off** is hidden in the money: the
*view* may be seconds old, but the *payout* must be computed from
the matches themselves, once, after a fixed closing time. What
about a match that ended before midnight and arrives after it?
That needs a rule, and it's not a technical question. Every match
needs an ID, so that it counts once.

**C.** 60,000 per second and four continents. The question that
saves the budget: *does player no. 83,412,907 need the exact rank?*
No: "top 42%" is enough. So exact for the best few thousand, and
counted in buckets of points for everybody else. A few thousand
counters replace 200 million sorted entries. Each continent counts
on its own, and the buckets are added up. That's the **cost
trade-off**, and it's one about the product: say aloud that you'd
have to ask for it.

**The attack:** a player with impossible points (who checks the
match?), everybody looks at the end of the month, the memory store
is lost (can you rebuild it from the matches, and how long does it
take?), a correction after the payout.

**The ways:** write into both, compare, then switch reading. The
matches are the truth in all three, so every view can be built
again. If A already stores only the *total* and not the matches,
the way to B is blocked, and that's the most important thing you
could have noticed in A.

</details>

## Assessment 4: a measured improvement

The task and the form of the report are in [Module 16](../16-performance/12-project-performance-pass.md). Check these six before you hand it in:

- [ ] The hypothesis was written down *before* the change, with a number.
- [ ] Before and after ran alternately, on the same machine.
- [ ] Open load, percentiles, and at least five runs of each.
- [ ] The spread is given, and the difference is larger than it.
- [ ] You can say *why* it's faster, and a second measurement confirms it.
- [ ] It says what *didn't* get better, or got worse.

A hypothesis that turned out to be wrong passes too, if the measurement is clean. A success without an explanation doesn't.

## Assessment 5: the incident

You need an incident that you haven't seen, and a person who holds the evidence and only gives you what you ask for. If you haven't done the grand checkpoint of [Stage 1](../03-networking/19-grand-checkpoint-stage-1.md) or [Stage 2](../06-go-production/17-grand-checkpoint-stage-2.md) yet, use that. Otherwise, the other person picks a report from [this collection](https://github.com/danluu/post-mortems), reads it, and plays it.

Rules for the other person: answer only the question that's asked. Say the time every five minutes. Ask twice in between: "Can I tell the customers something?"

[Chapter 6](./06-incidents-across-systems.md) has the method. Afterwards, compare your notes with these four: Did you name an explanation before you asked for evidence? Did you reduce the damage before you knew the cause? Did you find the loop? Would your measures also help against *another* trigger?

## Assessment 6: the defense

Everything for it is in [Module 22](../22-advanced-projects/24-sluice-defense.md): statements, an incident, twelve questions and a change of requirements. If you've done it already, do it again with *another* person, and let them choose the change.

## Assessment 7: the review

Three hours: two for the code, one for the document. Then the solutions.

### The pull request

It's `projects/labs/23-expert-practice/gradlab/webhook/webhook.go`, 364 lines, with tests next to it in `webhook_test.go`. **Don't open `proof_test.go`.** The description says:

```text
Send events to our customers' servers (webhooks)

- Customers register a URL. We send events there, signed.
- 5 attempts with growing pauses. After 20 failures in a row,
  the endpoint is disabled.
- The queue is in memory for now. Events can be lost in a
  restart. The page for customers says so, and the durable
  queue comes in the next pull request.
- The HTTP client comes from internal/egress, which refuses
  private addresses. That one is already reviewed.

go vet is clean, and the tests pass with -race.
```

It contains **three bugs, one subtle concurrency problem and one design problem.** Write your comments as you would send them, with a first word that says how important each is ([Chapter 2](./02-code-review.md)). You may run and change the code.

<details>
<summary>Solution, part 1: the five problems</summary>

**1. The second attempt is empty.** *Blocking.* `send` builds one
request and uses it for all attempts. After the first one, its body
has been read. Over HTTP/2, the second attempt arrives with **0
bytes**. A customer who doesn't look at the length answers with 200,
and we believe that it was delivered.

This one is mean: if you try it quickly, with HTTP/1.1 on your
own computer, it works. Go's transport notices the problem on a
connection that's used again, and repairs it with `GetBody`. With
HTTP/2, or on a new connection, it doesn't (Go 1.26.6). The
author's test doesn't see it either, because its fake never reads
the body. *Repair:* build the request inside the loop.

**2. A redirect counts as delivered.** *Blocking.* If the customer's
server answers with 301 or 302, Go's client follows it and turns the
`POST` into a `GET` without a body. The page there says 200. The
comment on `once` promises "every status outside of 2xx is a
failure", and that isn't true here. *Repair:* `CheckRedirect` with
`http.ErrUseLastResponse`.

**3. "In a row" isn't true.** *Blocking.* `Failures` only goes up.
After a success, `deliver` returns without setting it to 0. So
every endpoint that lives long enough gets disabled, after 20
failures in perhaps a year. The test `TestRetriesUntilSuccess`
checks for 0 failures, but it begins with 0.

**4. Changes by the customer get lost.** *Blocking, subtle.*
`deliver` reads the endpoint, sends for up to a minute, and then
writes back the *whole* endpoint with one more failure. If the
customer changes the URL or the secret in this time, the old one
comes back. Two workers also overwrite each other's counters. **The
race detector finds nothing**, because every single access is
protected. *Repair:* a method in the store that changes only the
counter, `RecordResult(id, ok)`, and in SQL one `UPDATE`.

**5. One customer stops all of them.** *Design.* A worker stays with
its event during all attempts *and pauses*. If a server hangs, that's
5 × 10 s plus 15 s of pauses: 65 seconds. Sixteen events for one dead
server, and nobody else receives anything. In the proof with small
times, a healthy customer waited 2 s instead of milliseconds.
*Repair:* put failed events back with a time instead of sleeping,
and limit the number of workers per customer. This one is worth a
conversation instead of a comment.

</details>

<details>
<summary>Solution, part 2: false alarms</summary>

These look suspicious and are fine, or are answered in the
description. Each of them that you marked as *blocking* costs you
a point:

- *"The queue is lost on a restart."* True, and the description
  says so, with a plan. A question about the plan is fine.
- *"Customers can enter internal addresses."* The most important
  question in a webhook system, but the client from
  `internal/egress` answers it, and the comment demands it.
- *"`Publish` holds a lock while it sends to a channel."* The send
  never blocks (`default`), and the lock protects against sending
  to a closed channel. That's correct.
- *"If `ErrFull` comes, some have been sent."* It's documented,
  with what the receiver has to do.

Good *small* comments: the comparison in `SortFunc` could be
`cmp.Compare`. All of the attempts have the same timestamp, so a
strict receiver might refuse a late one.

The proofs:

    go test -tags solution -run 'Proof|Quick' -v \
      ./23-expert-practice/gradlab/webhook

</details>

### The design document

It has a hidden consistency flaw and an operational trap.

```text
CLOSING AN ACCOUNT                                    for review

1 Why. If somebody closes their account, their data must be
  gone from all services within 30 days. Today, a person does
  this by hand, with a list. We forget about 2%.

2 How. The accounts service marks the account as closed and
  publishes "account.closed" (with an outbox, so nothing gets
  lost). Each service has its own consumer. It deletes what it
  has about this account, and confirms with "account.erased".
  After 7 days without a confirmation, there's an alarm.

3 Repeats. Messages can arrive twice. Deleting twice does no
  harm.

4 Example: orders. The orders service already consumes
  "order.placed" from the shop's topic. It gets a second
  consumer for the accounts topic. Both write to the same
  table. Invoices must be kept for ten years by law. They go to
  an archive without a login before the deletion.

5 Safety net. Every night, each service fetches the list of
  open accounts from GET /accounts?state=open, and deletes
  everything that belongs to no account on the list. So we also
  find what was forgotten in the past.

6 Backups. They're kept for 30 days and then deleted. If we
  restore one, we play the closings of the last 30 days again
  before we open.

7 Rollout. One service per week, beginning with the smallest.
  For the first week, it only writes down what it would delete.
```

<details>
<summary>Solution</summary>

**The consistency flaw: two topics have no common order**
(sections 2 and 4). An "order.placed" can wait in the shop's topic
while "account.closed" has already been processed. Then the order
is written *after* the deletion, and the closed account has data
again. The service has already sent "account.erased", so **the
system reports success.** A delay of one consumer is enough, and so
is a message that's played again from the dead letters.

*Repair:* each service keeps the *number* of closed accounts, without
personal data, and refuses to write for them. That's a tombstone
(Module 12). It must live longer than the oldest message that can
still come.

The nightly job hides the flaw, because it cleans up. That makes it
harder to notice, and it brings us to:

**The operational trap: "delete everything that isn't on the list"**
(section 5). Everything depends on the list being *complete*. If the
answer has pages and only the first one is read, or if the accounts
service has just restored an old state, or if a filter has a bug and
the list is empty with status 200, then this job deletes the data of
**living customers**, in every service, in the same night.

*Repair:* turn the question around. For each account that you want
to delete, ask "is it closed?", and delete only after a clear yes. A
missing answer is no yes. In addition: an upper limit, for example
stop if more than 0.1% would be deleted. And for the first days,
only mark things as deleted.

**Not planted, and good questions:** who checks the archive with the
invoices? What do the logs and the analysis database contain? What
does the customer see during the 30 days?

**What's good, and you should say so:** the outbox, the confirmation
with an alarm, the replay after a restore, and the week in which
nothing is deleted. That week would find the trap only if the list
happens to be broken in it.

The proofs: `go test -tags solution -v
./23-expert-practice/gradlab/closing`

</details>

**Passed**, says the graduation page, if you have all of them and no false alarm. If you have four of the five in the code, one of them the fourth or the fifth, and both in the document, you're close. Then repeat it in a few weeks with somebody else's pull request.

## The portfolio

Go through the [list](../00-orientation/06-graduation.md#portfolio) with this question for each point: **could a stranger use it without asking me?** Clone your repository into an empty directory and follow your own README. Whatever doesn't work there doesn't exist.

## The knowledge map

Open the [map](../00-orientation/08-knowledge-map.md) and don't go through it from top to bottom. That leads to a row of checkmarks. Instead:

1. Choose 20 concepts at random, from all stages.
2. For each, say *aloud* in one minute: what it is, when it breaks, and how you'd show it. That's layers 1, 4 and 5 of [Chapter 7](./07-interview-synthesis.md).
3. Only mark what worked without looking it up.
4. For each that didn't: is there an *experiment* in the chapter? Do that, instead of reading again.

If fewer than 14 of the 20 work, the weak areas come first, and then the assessments again. Only you mark something in the map. Nobody checks it, so there's no point in cheating.

## Afterwards

Get the sheet with your seven predictions. There are three kinds of difference:

| Prediction and result | What it means |
|---|---|
| you expected less | trust yourself with more of it at work |
| about the same | you can judge yourself: that's worth a lot |
| you expected more | *this* is your next quarter |

The third line is the reason for the whole thing. You can close a gap that you know. The others show up at three in the morning.

If you fail one, it isn't over. Wait at least two weeks, work on exactly this, and use *new* material: another system, another incident, a colleague's pull request.

## Experiment

Give your review of the pull request to a second person, *without* the solution, and let them work with it as if they were the author. Which of your comments did they misunderstand? A right comment that nobody follows has found nothing.

## Exercises

1. After assessment 7: write the *one* test with which the author would have found bug 1 themselves.
2. Which of the seven is missing in your current job? Not "which one can't you do", but which one does nobody do there?

<details>
<summary>Solutions</summary>

1. A real server that reads the body, answers with 503 once, and
   compares both bodies, **with TLS and HTTP/2**
   (`httptest.NewUnstartedServer`, `EnableHTTP2 = true`,
   `StartTLS`). In general: the fake has to do what the real thing
   does with the thing you're testing (Module 18). This one didn't
   read the body.
2. There's no fixed answer. Often it's the fourth (nobody measures
   before and after) or the review of designs. It's a good first
   suggestion in your next conversation with your team, because
   you now know how to do it.

</details>

## Common misconceptions

- **"I'm not ready yet."** You find out by doing it. The feeling comes later than the ability, or never.
- **"I passed, so I can do it."** You could do it *once*, with this material. It fades.
- **"Alone, it's just as good."** For 1, 2 and 7, almost. For 3, 5 and 6, you need somebody who doesn't know what you mean.

## What breaks this approach?

- **You're too kind to yourself.** Write the answer down before opening the solution. "I'd have said that" doesn't count.
- **You're too hard on yourself.** Four of five is a good review, even if it isn't a pass here.
- **The numbers become the goal.** Nobody asks for your seven results. They ask whether they can give you a system.

## Interview perspective

You now have seven pieces that few people can bring: a written analysis of someone else's system, a calculated failure, a design at three scales, a measured improvement, an incident, a defense and a review. If somebody says "tell me about yourself", tell them about one of these, with the number, and with what you got wrong at first.

## Summary

- Seven tasks, six weeks, three of them with a second person.
- Predictions first, solutions last.
- The differences between prediction and result are your plan.
- A check is only worth something if it can fail.

## Further reading

- [Graduation](../00-orientation/06-graduation.md) — the criteria for all seven.
- [The code reviewer's guide](https://google.github.io/eng-practices/review/reviewer/) — Google (type: guide). Before assessment 7.
- [Postmortem Culture](https://sre.google/sre-book/postmortem-culture/) — Google (type: book chapter). Before assessment 5.
