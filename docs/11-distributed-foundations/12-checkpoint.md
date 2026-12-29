---
title: "Checkpoint: three refunds, and a cluster that kills itself"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 11: refunds that were paid out twice with logs from three services, a cluster that declares healthy servers dead, a trace to order without clocks, a leader lock in review, and decisions for the smaller side of a partition."
---

# Checkpoint: three refunds, and a cluster that kills itself

Set aside 130 minutes. Parts A and B are incidents with data, Part C is an exercise on paper, Part D a code review, and Part E a set of short decisions. Write your answers down before you open a solution.

:::warning[Attempt first]
In this module, the difficult part isn't knowing the words. It is saying precisely *what you don't know*. For each statement in your answers, note whether the data **proves** it, or whether you **assume** it.
:::

All systems and logs are constructed. The mechanisms are those of this module's labs.

## Part A: three refunds (40 minutes)

A shop refunds canceled orders. The call goes from the `api` to the service `refunds`, and from there to a payment provider.

| | Timeout per attempt | Attempts | Idempotency key |
|---|---|---|---|
| `api` → `refunds` | 2 s | 2 | none |
| `refunds` → provider | 1 s | 3 | a new UUID for each request that `refunds` receives. All its three attempts use the same one |

On an afternoon, the provider was slow for 18 minutes: each call took 5 seconds instead of 200 ms. A customer who had canceled order 812 complained, because the shop had shown an error and the refund arrived anyway, **three times**.

The log of `api` (its own clock):

```text
14:03:04.000 order=812 refund attempt=1 -> refunds
14:03:06.000 order=812 refund attempt=1 error="context deadline exceeded"
14:03:06.000 order=812 refund attempt=2 -> refunds
14:03:08.000 order=812 refund attempt=2 error="context deadline exceeded"
14:03:08.001 order=812 status=refund_failed -> user "Something went wrong"
14:20:31.000 order=812 refund attempt=1 -> refunds
14:20:31.240 order=812 refund attempt=1 ok -> user "Refund on its way"
```

The log of `refunds` (its own clock):

```text
14:03:04.020 order=812 key=a7 -> provider attempt=1
14:03:05.020 order=812 key=a7 timeout attempt=1
14:03:05.020 order=812 key=a7 -> provider attempt=2
14:03:06.020 order=812 key=a7 timeout attempt=2
14:03:06.020 order=812 key=a7 -> provider attempt=3
14:03:06.030 order=812 key=c1 -> provider attempt=1
14:03:07.020 order=812 key=a7 timeout attempt=3, giving up, status=failed
14:03:07.030 order=812 key=c1 timeout attempt=1
14:03:07.030 order=812 key=c1 -> provider attempt=2
14:03:08.030 order=812 key=c1 timeout attempt=2
14:03:08.030 order=812 key=c1 -> provider attempt=3
14:03:09.030 order=812 key=c1 timeout attempt=3, giving up, status=failed
14:20:31.015 order=812 key=f4 -> provider attempt=1
14:20:31.225 order=812 key=f4 ok status=refunded
```

The report of the provider (its clock):

```text
14:03:06.500 refund created key=a7 38.00 EUR
14:03:08.510 refund created key=c1 38.00 EUR
14:20:28.700 refund created key=f4 38.00 EUR
```

**Questions**

1. How many calls did the provider receive for this order, and why are there exactly three refunds?
2. According to the timestamps, the refund `f4` was created more than two seconds *before* it was requested. What do you conclude about the provider's clock? Give a range, if you know nothing else than these logs, and assume that a refund is created after the request was sent and before the answer arrived.
3. Which line in the log of `api` is a statement that `api` can't know to be true?
4. The timeouts have two mistakes, even without the missing key. Which ones?
5. What is the *smallest* change that prevents a second refund? What will the user from 14:03 then see, and is that good enough?
6. In the 18 minutes, `api` received 720 refund requests from users for 540 different orders. The table of `refunds` shows "failed" for all of them. Assume that every request went like the first one of order 812. How many refunds were created, how many of them were too many, and how much money is it at 38 € on average? How do you find the affected customers, since your own database is wrong?
7. Draw the states of a refund as they should be.

<details>
<summary>Solution to Part A</summary>

**1.** **Seven calls**: 3 with `a7`, 3 with `c1`, 1 with `f4`. The provider recognizes keys, so each *key* is one refund. There are three keys because `refunds` creates one per received request, and it received three: two attempts of `api` and one new click by the customer. The key protects against repetitions *within* `refunds`, and not against those further outside.

**2.** The provider's clock is **behind**. For `f4`: sent at 14:20:31.015 and answered at 31.225 (clock of `refunds`), created at 28.700 (clock of the provider). So the real moment lies between 31.015 and 31.225, and the provider's clock is behind that of `refunds` by **2.315 to 2.525 s**. With this, `a7` was created between 14:03:08.815 and 09.025 on the clock of `refunds`. This fits: sent at 04.020, plus 5 seconds. Nobody needs the assumption that a refund was created before its request.

**3.** `status=refund_failed`. It is not a fact, but the wrong translation of "I don't know". The same is true for `status=failed` in `refunds`. The user's message is also a request for a manual retry.

**4.** (a) `api` waits for 2 s, but `refunds` needs up to 3 × 1 s. The third attempt can never help, and the second attempt of `api` begins while the first one is still working: at 14:03:06.020 and 06.030, two attempts run side by side. (b) **Two layers repeat.** Together, that makes six calls for one click. And 1 s is far too short during a slowdown to 5 s: *no* attempt could succeed, however many there were.

**5.** `api` (better: the shop's page) creates the key and `refunds` passes it on. Here, it can be derived from the business: there is only one full refund per order, so `order-812/refund`. All seven calls would have led to **one** refund. This changes one line.

The user from 14:03 still sees "Something went wrong" although the refund was created. That isn't good enough: the customer calls or tries again. It takes a state `checking`, an honest text, and a job that asks the provider with the same key.

**6.** Each request caused two keys, so 2 × 720 = **1,440 refunds**. 540 would have been right, so **900 are too many: 34,200 €**. (An assumption is that everybody pressed during the slow phase. Clicks after the slowdown, such as the one with `f4`, come on top.)

The own database says "failed" for all, so it can't be the source. The truth is at the other *end*: get the provider's report, group it by order, and take all orders with more than one refund. This requires that the order number is part of what is sent to the provider. That comparison should have run every night anyway.

**7.**

```mermaid
stateDiagram-v2
    [*] --> Requested: key order-812/refund stored
    Requested --> Refunded: provider confirms
    Requested --> Refused: provider refuses with a reason
    Requested --> Checking: timeout, broken connection, 5xx
    Checking --> Refunded: asked with the same key
    Checking --> Refused: asked with the same key
    Checking --> Human: open for more than a day
```

**What a weak answer misses.** It proposes longer timeouts. With 6 seconds, this incident would not have happened, but the next one, with 7 seconds, would have.

</details>

## Part B: the cluster that kills itself (30 minutes)

Twelve servers each hold a twelfth of 600 GB of data in memory, plus a copy for a neighbor. Every server sends a heartbeat to all others once per second. The rule: *after 3 seconds of silence, a server is dead. Its part is copied to others. If it sends heartbeats again, it gets its part back.*

At 10:20, node 7 gets a noisy neighbor on its machine. In the following 20 minutes, it is declared dead and taken back 31 times. From 10:32 on, this also happens to nodes 3 and 9. At 10:41, the log of node 2 contains this:

```text
10:41:02.118 node=2 heartbeat round finished, took=3ms
10:41:07.301 node=2 node 1 is dead (silent for 5.1s)
10:41:07.301 node=2 node 3 is dead (silent for 5.1s)
10:41:07.302 node=2 node 4 is dead (silent for 5.2s)
   ... the same for nodes 5, 6, 8, 9, 10, 11 and 12
10:41:07.306 node=2 I am responsible for all partitions
```

Somebody has evaluated the last seven days before the incident. Silences between two heartbeats of the same server, all twelve together:

| Longer than | 2 s | 3 s | 5 s | 10 s | 15 s |
|---|---:|---:|---:|---:|---:|
| Number in 7 days | 1,930 | 412 | 9 | 2 | 0 |

In the last 90 days, two servers have really crashed.

**Questions**

1. What happened to node 2 at 10:41? How do you see it in the log, and who was really silent?
2. How much data did the 31 deaths of node 7 move? What does this mean per second?
3. Why are nodes 3 and 9 affected later, although they have no noisy neighbor? Describe the loop.
4. Which time limit would you choose for "copy the data"? Compare the cost of a wrong alarm with that of a later one, with numbers from the table.
5. Propose a new set of rules. It should contain at least two thresholds, a rule for coming back, a limit, and a line that would have stopped node 2.
6. At 10:41:07.306, node 2 believes that it is responsible for everything. What is the worst that it can do now, and what must prevent it?

<details>
<summary>Solution to Part B</summary>

**1.** **Node 2 stood still** for about five seconds, between 10:41:02.118 and 07.301. The evidence: all others are "silent" for the same time, their deaths are found within 5 milliseconds, and in the log there is a hole of exactly this length. The others sent their heartbeats. They were waiting in node 2's socket. The timer was evaluated before the messages were read.

**2.** 600 / 12 = 50 GB per part. Each death causes two moves, away and back: 31 × 2 × 50 GB = **3,100 GB** in 20 minutes = 1,200 s, which is **2.6 GB per second**. This is more than a network with 10 Gbit/s (1.25 GB/s) can carry on one connection, and it has to fit in next to the normal traffic.

**3.** The copying uses network and CPU on the *others*, so their heartbeats become late as well. They are declared dead, which means more copying. In addition, each of the remaining eleven now carries 9% more load (12/11). It is a metastable loop as in Module 10: the reaction to the failure creates the failure. Once it runs, node 7's noisy neighbor isn't needed any more.

**4.** With **15 seconds**, there would have been no wrong alarm in seven days, with 10 there would have been two, and with 3 there were 412, or nearly 59 per day. The price: a real crash is noticed 12 seconds later. With two crashes in 90 days, this is 24 seconds *per quarter*, in which a twelfth of the data comes from the copy or isn't available. On the other side are 412 × 100 GB = 41 TB of useless copying *per week*. The decision isn't close. (The two values above 10 s in one week should be looked at individually. Perhaps they were deployments, and a goodbye would have been the right way.)

**5.** For example:

| Rule | Value | Reason |
|---|---|---|
| Suspected: read from the copy, no new work | 3 s of silence | costs nearly nothing, so it may be wrong 59 times a day |
| Dead: copy the data | 15 s, and at least three others see it the same way | moves 50 GB |
| Return | only after 60 s of continuous heartbeats | stops the back and forth |
| Limit | at most one part is moved at a time. If more than two are dead, ask a human | then the cause is probably the network |
| **Self-doubt** | if my own round took more than 1 s longer than planned, I don't judge anybody and read all waiting heartbeats first | would have stopped node 2 |

"Three others see it" helps against a broken connection. It does not help against node 2, because that one only listens to itself. For "dead", a *decision by a majority* is needed, not an opinion.

**6.** It may accept writes for all partitions, while the real owners do the same. That is a split brain, with conflicts in all 600 GB. Rules in node 2's own code can't prevent this reliably, because it is the sick one. What can: a majority has to *grant* the responsibility, with a term, and whoever stores data refuses old terms ([Chapter 8](./08-partitions-and-split-brain.md)).

**What a weak answer misses.** That there are three different faults: a slow server, a reaction that is too expensive, and an observer that doesn't know that it was asleep. A longer timeout alone repairs only the first two.

</details>

## Part C: which came first? (25 minutes)

A customer ordered an article for 39 €. The price had been raised to 49 € "before that". Three services are involved: shop (S), cart (C) and prices (P). A message that arrives is an event of its own.

| Event | Service | What happens | Own clock |
|---|---|---|---|
| s1 | S | session begins | 12:00:00.050 |
| p1 | P | price is set to 39 € | 12:00:00.010 |
| s2 | S | "add article" is sent to C | 12:00:00.120 |
| c1 | C | receives the message of s2 | 12:00:00.095 |
| c2 | C | asks P for the price | 12:00:00.101 |
| p2 | P | receives the message of c2 | 12:00:00.140 |
| p3 | P | sends 39 € to C | 12:00:00.142 |
| p4 | P | **price is set to 49 €** | 12:00:00.150 |
| s3 | S | the customer opens another page | 12:00:00.130 |
| c3 | C | receives the message of p3 | 12:00:00.128 |
| c4 | C | sends the finished cart to S | 12:00:00.131 |
| s4 | S | receives the message of c4 | 12:00:00.180 |
| s5 | S | **order for 39 €** | 12:00:00.210 |

**Questions**

1. Draw the three lines and four messages. Give each event its Lamport timestamp and its vector in the order (S, C, P).
2. Which of these pairs are ordered: p1 and s5, p4 and s5, s3 and c4, c1 and p3?
3. "The price was raised at .150, and the order came at .210, so the shop has sold at an old price." What do you answer?
4. The first message arrives 25 ms *before* it was sent. From this message and the one from c4 to s4, calculate the range in which the difference between the clocks of S and C must lie.
5. Can the shop find out during s5 whether 39 € is still valid, without a common clock? What would you change so that support never has to answer this question again?

<details>
<summary>Solution to Part C</summary>

**1.** Calculated with the code of `orderlab`:

| Event | s1 | p1 | s2 | c1 | c2 | p2 | p3 | p4 | s3 | c3 | c4 | s4 | s5 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Lamport | 1 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 3 | 7 | 8 | 9 | 10 |
| S | 1 | 0 | 2 | 2 | 2 | 2 | 2 | 2 | 3 | 2 | 2 | 4 | 5 |
| C | 0 | 0 | 0 | 1 | 2 | 2 | 2 | 2 | 0 | 3 | 4 | 4 | 4 |
| P | 0 | 1 | 0 | 0 | 0 | 2 | 3 | 4 | 0 | 3 | 3 | 3 | 3 |

**2.**

- p1 (0, 0, 1) and s5 (5, 4, 3): **p1 happened before s5.**
- p4 (2, 2, 4) and s5 (5, 4, 3): 4 > 3, but 2 < 5. **Concurrent.**
- s3 (3, 0, 0) and c4 (2, 4, 3): **concurrent**, although the Lamport timestamps are 3 and 8.
- c1 (2, 1, 0) and p3 (2, 2, 3): **c1 happened before p3.**

**3.** The two times come from two clocks, so they prove nothing. What can be proved: the vector of s5 contains a 3 for P, and the raise was event 4. **The order didn't know about it and couldn't have known.** Both events are concurrent. "Too late" has no meaning between them, as long as nobody defines one.

**4.** Let *d* be the difference: clock of S minus clock of C. A message always takes some time, more than zero.

- s2 → c1: sent at .120 (S), received at .095 (C). The travel time is −25 ms + *d* > 0, so ***d* > 25 ms**.
- c4 → s4: sent at .131 (C), received at .180 (S). The travel time is 49 ms − *d* > 0, so ***d* < 49 ms**.

The clock of S is ahead of that of C by **25 to 49 ms**. The middle, 37 ms ± 12, is exactly what NTP would answer. Without a message in each direction, there would be only one limit.

**5.** Not without asking. And even if P is asked in s5, the price can change while the answer is on its way. The question "is it *still* valid?" can only be answered by the one who owns the price, in *one* step together with the order, or nobody can. The better solution is a rule from the business: the price comes with a **version and a guarantee**: "39 €, price version 3, valid for this cart for 15 minutes". Then s5 checks only what it has in its hand, and support can answer with one sentence.

**What a weak answer misses.** It sorts by the clock, or corrects the clocks and then sorts. Even with perfect clocks, the shop at .210 couldn't have known about the change at .150, because no message told it.

</details>

## Part D: review of a leader lock (20 minutes)

A colleague asks you for a review. The job writes daily totals into PostgreSQL, and only one instance may run it.

```go
// FLAWED: do not copy
func (j *Job) Run(ctx context.Context) error {
	ok, err := j.redis.SetNX(ctx,
		"totals-lock", "locked", 30*time.Second).Result()
	if err != nil {
		log.Print("redis is not available, continuing without a lock")
	} else if !ok {
		return nil
	}
	defer j.redis.Del(ctx, "totals-lock")

	for _, shop := range j.shops { // takes 10 to 60 seconds
		total, err := j.calculate(ctx, shop)
		if err != nil {
			return err
		}
		_, err = j.db.ExecContext(ctx,
			`UPDATE totals SET amount = amount + $1, updated_at = $2
			 WHERE shop = $3`,
			total, time.Now(), shop)
		if err != nil {
			return err
		}
	}
	return nil
}
```

1. Find at least six errors. For each, describe in one sentence the sequence of events in which it does harm.
2. Which *one* change removes most of the damage, even if the lock stays as it is?
3. Do you need Redis here?

<details>
<summary>Solution to Part D</summary>

**1.**

| Error | Sequence |
|---|---|
| The job takes up to 60 s, the lock 30, and nobody renews it | after 30 s, a second instance begins as well |
| `Del` without checking the owner | instance 1 finishes after 40 s and deletes the lock of instance 2. A third one begins |
| Without Redis, it continues | Redis is gone for a moment, and *all* instances run at once. For a lock, "continue without" is the opposite of safe |
| `amount = amount + $1` | any second run counts the total twice, also after a crash in the middle and a restart |
| `defer Del(ctx, ...)` with the canceled context | at shutdown, `ctx` is canceled, the deletion fails, and the next run is blocked for 30 s |
| No check before the write | a pause of 40 s in `calculate`, then an old leader writes |
| `updated_at` from the instance's clock | two instances, two clocks. Whoever synchronizes by this column misses rows |
| A crash after half of the shops | some have the new total and others don't, and nobody knows which |

**2.** Make the write **idempotent**: the total of a day is a *value* and not an addition.

```sql
INSERT INTO totals (shop, day, amount, run) VALUES ($1, $2, $3, $4)
ON CONFLICT (shop, day) DO UPDATE SET amount = excluded.amount, run = excluded.run
WHERE totals.run <= excluded.run;
```

Then it doesn't matter how often and by how many it runs. The lock only saves work. `run` is the fencing token: a counter that increases with each start. It stops an old, delayed run from overwriting the result of a newer one.

**3.** No. The data is in PostgreSQL, so the lock can be there as well: a row with `holder`, `run` and `expires_at` as in [Module 01](../01-engineering-foundations/06-failure-first.md), or `pg_try_advisory_lock` on a connection of its own. Then there is one system less that can fail, and if the database isn't available, there is nothing to do anyway. A scheduled task outside of the service would be even simpler.

**What a weak answer misses.** It replaces the lock by a better one (renewal, a random value, a script for deleting). All of that is right, and with `amount + $1`, one crash is still enough for a wrong number.

</details>

## Part E: the smaller side (15 minutes)

A company rents out scooters in 30 cities. Each city has a small server, and everything is brought together in one data center. The connection of a city breaks for ten minutes. For each operation, decide: **refuse**, **accept**, or **accept up to a limit**. Then say what has to be done when the connection returns.

1. A customer unlocks a scooter. Their credit was 12 € at the last contact.
2. A customer registers with an e-mail address.
3. A customer ends the ride, 14 minutes, 3.80 €.
4. An employee locks a stolen scooter in the central system.
5. The map shows free scooters.

<details>
<summary>Solution to Part E</summary>

| | Decision | Afterwards |
|---|---|---|
| 1 | **Accept up to a limit.** For example, one ride per customer and at most 30 minutes, if the last known credit is positive. The worst case is a loss of a few euros per customer, and it can be calculated | book all rides with their ID. Customers with a negative balance pay with the next ride |
| 2 | **Refuse**, or accept as "provisional" without a guarantee. An address may only exist once in the whole company, and only the central system can know that | – |
| 3 | **Accept, always.** The ride has taken place, this is a fact and not a question. Refusing would mean that the customer continues to pay | transfer it with the ride's ID. Repetitions are recognized by it |
| 4 | **Accept in the center, and show the truth**: "will take effect as soon as the city can be reached". The scooter hasn't been locked yet | the city applies it. If the scooter is moving, wait for the end of the ride |
| 5 | **Answer with old data**, with its age. A scooter that isn't there any more is annoying. An empty map is an outage | replace it |

Operation 3 shows the most useful question: **is this a request, or the report of something that has already happened?** Facts can't be refused. They can only be recorded late. Whoever models a ride as "ended" instead of as "please end it" has no conflict.

**What a weak answer misses.** It decides once for the whole system ("we are AP").

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | Explains three keys, and moves the key to the beginning | Recognizes `failed` as a false statement, calculates the range for the clock and the 900 refunds, and looks for the truth at the provider |
| B | Sees that node 2 was asleep, and chooses 10 to 15 s | Separates the cheap from the expensive reaction, describes the loop, and demands a majority for the responsibility |
| C | Correct vectors, and p4 and s5 are concurrent | Derives 25 to 49 ms, and replaces the question by a rule of the business |
| D | Finds six errors | Repairs the write first, not the lock |
| E | Decides per operation | Distinguishes requests from facts, and calculates a limit |

**Ready to go on:** solid in all parts, and strong in A plus two others. If Part A was hard, run `retrylab` and `oncelab` again and explain each line to somebody. If it was Part C, do the exercises of [Chapter 4](./04-logical-time.md) on paper.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then build [P2.6](./11-project-service-discovery.md), if you haven't done so yet: P3.1 will need it.

You now know why servers can't agree easily. [Module 12](../12-replication-and-consistency/index.md) copies data between them anyway, and asks what exactly a reader may see.
