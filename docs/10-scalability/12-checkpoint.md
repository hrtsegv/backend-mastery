---
title: "Checkpoint: ten times the traffic, and two minutes that lasted 36"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 10: a capacity plan at 10× with four resources, a metastable incident after a two-minute outage with metrics, and shorter problems on partition keys, load balancing and queues."
---

# Checkpoint: ten times the traffic, and two minutes that lasted 36

Set aside 130 minutes. Part A is a capacity plan, Part B an incident, and Parts C to E are shorter. Work in writing, with a calculator. For each part, commit to an answer before you open the solution.

:::warning[Attempt first]
In this module, nearly every question has a number as its answer. "It gets slow" is not an answer, "it is full at 5.1 times the traffic" is. Write down your numbers *and* the assumptions you made for them.
:::

All systems are constructed. Their mechanisms are the ones that you have simulated in this module's labs.

## Part A: ten times the traffic (45 minutes)

A delivery service shows customers where their package is. In twelve months, it will start in nine more countries, and management expects ten times the traffic. You are asked for a plan.

**The system today**

| | |
|---|---|
| Requests | 120 million per day, 4,200 per second in the busiest minute |
| Application | 12 instances with 8 cores, 4 in each of 3 zones. 8 ms of CPU per request |
| Load test | one instance keeps the goal (p99 below 200 ms) up to 600 requests per second |
| Cache | one Redis primary, 3 calls per request, 12 µs of its command thread per call |
| Database, reads | 30% of the requests cause one query with 2.5 ms of CPU. One primary with 32 cores |
| Database, writes | 20,000 couriers, each sends a position every 5 seconds. Measured limit of the primary: 22,000 of these writes per second |
| Position history | 120 bytes per position, kept for 90 days |

**Requirements:** ten times the requests and ten times the couriers. On New Year's Eve, another factor of 1.5 on both. The loss of one zone must not violate the goal. No plan for more than one region.

**Questions**

1. How busy are the application instances today in the busiest minute? And if a zone fails in that minute?
2. How many instances are needed in twelve months? Show each factor.
3. Today's traffic is multiplied by a growing factor. In which order do the four resources (application, Redis, database reads, database writes) reach their limits, if nothing is changed? Take 60% as the limit for the application and for the CPU of the database, 80% for the Redis thread, and 70% of the measured limit for writes. Leave out New Year's Eve and the loss of a zone.
4. Propose one change for each resource, except for the application. Which one would you begin with, and why?
5. A colleague wants to divide the positions among several databases by `city`. The largest city has 22% of the couriers. What do you say?
6. How much storage does the history need today, and how much in twelve months? What do you ask management?

<details>
<summary>Solution to Part A</summary>

**1.** 4,200 / 12 = 350 requests per second per instance × 8 ms = 2.8 of 8 cores = **35%**. Without a zone: 4,200 / 8 = 525 per second = **52.5%**. That is below 600 per second, so the goal is kept. Today, the service is well planned.

**2.**

| Step | Factor | Value |
|---|---:|---:|
| Busiest minute today | | 4,200/s |
| Growth | × 10 | 42,000/s |
| New Year's Eve | × 1.5 | 63,000/s |
| One instance can do | ÷ 600/s | 105 instances |
| One of three zones fails | × 3/2 | 157.5 |
| A spare one per zone for deployments, rounded up to equal zones | | **162**, 54 per zone |

The headroom is already contained in the 600 per second (60% busy). Whoever multiplied by it again has bought it twice. Also ask whether New Year's Eve and the loss of a zone have to be covered at the same time. If not, 108 are enough: 105 cover a normal peak without a zone (70 × 3/2), and 105 also cover New Year's Eve with all three. That is a decision for the business, and it is worth 54 instances.

**3.** The factor at which each limit is reached:

| Resource | Use today | Limit | Factor |
|---|---|---|---:|
| **Redis** | 12,600 calls × 12 µs = 15% of the thread | 80% | **5.3** |
| **Writes** | 4,000/s | 15,400/s | **3.9** |
| Reads | 1,260 queries × 2.5 ms = 3.15 cores = 10% | 19.2 cores | 6.1 |
| Application | 35% | 60% | 1.7 |

The order is: application (1.7), writes (3.9), Redis (5.3), reads (6.1). The application is first, and it is the *simplest*: order more instances. The first **real** problem is the writes. With a factor of 10, all four are beyond their limits.

**4.** Sensible changes, in this order:

- **Writes.** The best answer doubts the requirement: must each position be stored durably? The customer sees the *current* one. Keep it in Redis or in memory, overwrite it every 5 seconds, and write to the history in batches, or only every 30 seconds. That divides the statements by at least 6: 60,000 become 10,000 per second, below the limit of a single server. Sharding comes only after that.
- **Redis.** At 63,000 requests per second, it would be 189,000 calls = 2.3 threads. Either five shards (each about 45% busy), or fewer calls. Three calls per request can probably become one `MGET`, which is cheaper than three calls, though not by a factor of three. And if you move the positions into Redis, their load is added here.
- **Reads.** 63,000 × 0.3 × 2.5 ms = 47 cores. Two or three replicas, or a better hit ratio: with 15% instead of 30% misses, half of it is gone.

Begin with the writes: they are the first limit that can't be removed with money and an afternoon, and the change needs the most time.

**5.** The busiest shard limits the total: 22,000 / 0.22 = 100,000 writes per second, however many shards there are. With 60,000 on New Year's Eve, the shard with this city gets 13,200 per second, 60% of what it can do. It would work, barely, and only if this city doesn't grow faster than the others. The key is still wrong, because of the *reads*: a customer asks for one package, and therefore for one courier. `courier_id` divides evenly, and each query asks one shard. The question "which couriers are in this city?" is a different one, and it needs a separate structure in memory. Also, couriers cross the city limits.

**6.** 4,000 × 120 bytes × 86,400 s = **41.5 GB per day**, 3.7 TB for 90 days, without indexes. In twelve months **415 GB per day and 37 TB**, and more with indexes. The question: *who* needs positions from 89 days ago with a resolution of 5 seconds? Perhaps one point per minute after the first day is enough (a twelfth), and object storage instead of the database.

**What a weak answer misses.** Calculating only the application. Multiplying the headroom twice. Planning shards before anyone has asked whether the data is needed.

</details>

## Part B: two minutes that lasted 36 (40 minutes)

The service *Catalog* has 8 instances. Each one has 10 workers and needs 20 ms per request. In front of the workers is a queue with 2,500 places per instance, "so that we never lose a request". The gateway calls Catalog with a timeout of 1 second, and tries up to three times with exponential backoff and jitter. The mobile app tries twice if the gateway returns an error.

**Timeline**

| Time | Event |
|---|---|
| 14:00 | A database node fails. Catalog becomes twenty times slower |
| 14:02 | The database is healthy again. Queries need 3 ms, as always |
| 14:06 | The Catalog team: "No errors in our logs, we are at maximum throughput. It must be an attack" |
| 14:12 | The number of instances is raised from 8 to 16. No effect |
| 14:18 | All instances are restarted, one after the other. No effect |
| 14:27 | The edge lets in only 10% of the traffic |
| 14:28 | All admitted requests are answered in 25 ms |
| 14:36 | The traffic is back at 100%. Everything is normal |

**Evidence**, all values per second, for the whole of Catalog:

```text
time   attempts   refused       completed   within 1 s   waiting   wait    CPU
       arriving   (queue full)
13:59     2,600           0         2,600        2,600         3    1 ms    65%
14:01    15,500      15,300           200            0    20,000   100 s     9%
14:03    15,600      11,600         4,000            0    20,000   5.0 s   100%
14:10    15,600      11,600         4,000            0    20,000   5.0 s   100%
14:16    15,600       7,600         8,000            0    40,000   5.0 s   100%
14:22    15,600       7,600         8,000            0    40,000   5.0 s   100%
14:28       260           0           260          260         0    0 ms     3%
```

**Questions**

1. Where do the 15,600 attempts per second come from? The number of users hasn't changed.
2. The queue *is* limited. Why is it nevertheless part of the problem? Explain the 5.0 s, before and after 14:12.
3. How many instances would have been needed to end the incident with capacity alone?
4. Why did the restart at 14:18 have no effect, and why did the limit at 14:27 work within a minute?
5. What was the hidden capacity of this system on the day before, in requests per second? What does it say about "65% busy"?
6. Change the design. Which *two* changes would each have been enough on their own? Calculate it. Which others do you add?
7. Which metric and which test would have shown the danger earlier?

<details>
<summary>Solution to Part B</summary>

**1.** 2,600 users per second × 3 attempts of the gateway × 2 attempts of the app = **15,600**. All of them fail, so everyone uses up all attempts. The jitter distributes them nicely over time, and doesn't change the number.

**2.** An instance completes 10 / 0.020 = 500 requests per second. 2,500 places are therefore **5 seconds** of work, and the caller only waits for one. Whoever is accepted has already lost. The limit protects the memory, but not the users.

After 14:12, there are twice as many workers *and* twice as many queues. 40,000 / 8,000 is again 5.0 seconds. The new instances made the same mistake at twice the speed.

**3.** The queue only becomes shorter if the capacity exceeds the arriving attempts: 15,600 / 500 = 31.2, so **32 instances**, four times as many as normal, for a load that 8 can serve at 65%.

**4.** During a rolling restart, seven eighths and more of the queues stay full. But even a simultaneous restart would only have helped for a moment: 15,600 attempts arrive, 8,000 can be done, so the queues are longer than one second again after about one second.

At 14:27, 260 requests per second were let in. The backlog of 40,000 was worked off in 40,000 / 8,000 = 5 seconds. After that, each request was answered at the first attempt, and the factor of 6 disappeared.

**5.** 4,000 / 6 = **667 requests per second**. The normal load of 2,600 was almost four times that. The system had been vulnerable for months. "65% busy" was correct, and described only the good state. Against a *disturbance*, there was no reserve at all.

**6.** Each of these is enough:

- **A short queue.** With an allowed wait of 0.2 seconds: 500 × 0.2 = **100 places** per instance instead of 2,500. After 14:02, everything that is accepted is answered in time. That is 4,000 per second, while only 2,600 users are waiting. The successes don't try again, and so the attempts fall to 2,600 by themselves.
- **A retry budget of 10%** in the gateway, and none in the app: 2,600 × 1.1 = 2,860 < 4,000. The full queue of 20,000 is worked off after 20,000 / 1,140 = 18 seconds.

Additionally: pass on the deadline, and don't begin requests that can't be finished in time. Retry in one layer only. "Overloaded" as an answer that the gateway doesn't repeat. A tested switch at the edge.

**7.** The metric: answers *in time* divided by completed requests. It was 100% at 13:59, and 0% from 14:01 on, while the throughput looked great. As a leading indicator: normal load × highest number of attempts / capacity = 3.9. Everything above 1 is vulnerable. The test: at peak load, slow Catalog down to a twentieth for one minute, and measure how long it takes *after that* until everything is normal.

**What a weak answer misses.** "The queue was unlimited" (it was not). "Backoff was missing" (it was there). And the proposal to scale faster, which would have cost four times as much and arrived later.

</details>

## Part C: one partition lags behind (15 minutes)

A message queue has 48 partitions, and one consumer per partition. The key is the merchant. 30,000 messages arrive per second, and one consumer can process 900. The consumers are 64% busy on average. Since a large merchant joined, partition 17 has been falling further and further behind, and all its merchants see their orders hours too late. This merchant causes 9% of all messages.

1. Show with a calculation why partition 17 can't keep up. Do 96 partitions help?
2. The messages of one *order* must stay in sequence. Which key do you choose?
3. Another team depends on all messages of a merchant arriving at the same consumer. What do you offer?

<details>
<summary>Solution to Part C</summary>

**1.** 9% of 30,000 = **2,700 per second** for a consumer that can do 900. In addition, there are the other merchants of this partition, about 570 per second. The backlog grows by about 2,400 per second. With 96 partitions, the 2,700 remain together, because they have one key. The limit of the whole system with this key is 900 / 0.09 = 10,000 messages per second.

And the 64%? One consumer is at 100%, and the other 47 are at about 63%. The average has hidden the problem.

**2.** The **order number**. Sequence is only required within an order, so the key must not be coarser than that. Each partition then gets about 625 per second, 69% of what a consumer can do.

**3.** A key with suffixes only for large merchants. 2,700 / 900 = 3 suffixes at 100%, so 5 or more for reasonable utilization. The other team has to combine the 5 streams for these merchants. The better question is *why* they need this. If they calculate totals per merchant, then each consumer can add up its part, and a second step adds the parts.

**What a weak answer misses.** The other merchants in partition 17, who have done nothing and suffer the most. For them, the first measure is to move the large merchant to partitions of its own, today.

</details>

## Part D: the green instance (15 minutes)

After a deployment, 11% of all requests fail. One of 24 instances has a wrong database password. `/healthz` returns 200 there. Ten gateways distribute the requests, with "least requests in progress".

1. With an even distribution, you would expect 1/24 = 4.2%. Why is it 11%?
2. A colleague proposes that `/healthz` should check the database. What happens the next time the database is slow for 20 seconds?
3. Name three measures, and what each of them doesn't cover.

<details>
<summary>Solution to Part D</summary>

**1.** The instance fails after a millisecond, so it nearly always has the fewest open requests, and it attracts more. That it isn't far more than 11% is due to the ten gateways: each sees only a tenth of the traffic, and several instances often have the same number of open requests. With a single gateway, it could be 40%.

**2.** All 24 health checks fail at the same time, and the balancer removes everything. A slow database turns into a complete outage, including the requests that don't need it. Then all instances come back at the same moment.

**3.**

| Measure | Doesn't cover |
|---|---|
| Errors count as slow (1 s) in the balancer | wrong answers with status 200 |
| Outlier detection: remove an instance with far more errors than the *others*, at most 10% of them | an error in all instances at once |
| A check at the *start*: connect to the database once before the instance reports ready | a password that is changed later |
| Deployment in steps, with a comparison of the error rate between old and new | errors that only appear under load |

**What a weak answer misses.** That "better of two" would have limited the share to about 2/24 = 8% by itself, and that the check at the start would have prevented all of it.

</details>

## Part E: the preview queue (15 minutes)

Users upload pictures and wait for a preview. The workers can do 60 per second. During the day, 45 arrive per second, and every evening 150 per second for 20 minutes. Users wait for up to 10 seconds, then they leave the page. The same queue contains a job that will process two million old pictures again.

1. How long should the queue for previews be at most?
2. Today, it has no limit. How old is the oldest entry at the end of the evening peak? When is everything normal again?
3. How many workers are needed for the evening?
4. Design the solution, including the two million old pictures. How long do they take?

<details>
<summary>Solution to Part E</summary>

**1.** 60 per second × 10 s = **600**. Better 300, because the work itself takes time as well, and nobody likes to wait for 10 seconds.

**2.** 90 per second too many × 1,200 s = **108,000** waiting pictures. The last one waits for 108,000 / 60 = **30 minutes**. After that, 15 per second are left over to work off the backlog: 108,000 / 15 = 7,200 s = **2 hours**. During all this time, no user sees a preview in time.

**3.** 150 per second at 70% utilization = capacity for 214 per second, **3.6 times** as many workers. The peak comes every evening at the same time, so order them by the clock, and not by CPU.

**4.** Two queues with priorities. New pictures come first, with a limit on their age. Whoever has waited for more than 10 seconds moves to the second queue: the preview will still be made, but no longer before those who are still waiting. The old pictures are in the lowest class and use what is left. That is 15 per second during the day: 2,000,000 / 15 = **37 hours**, more because of the evenings. If you have the additional workers for the evening anyway, let them work on this for an hour longer.

If the workers for 214 per second are too expensive: newest first. Then 60 of 150 users get their preview immediately, instead of nobody.

**What a weak answer misses.** That the job with two million pictures blocks the queue completely if it is put into it at once: at 60 per second, it is 9 hours of work in front of every user.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | Reaches about 160 instances and finds that all four resources will be full | Puts them in order with factors, doesn't count the headroom twice, and questions the writes before dividing them |
| B | Explains 15,600 and the 5 seconds | Sees that new instances bring new queues, calculates the 667, and shows that a short queue *or* a budget is enough |
| C | Calculates 2,700 against 900 | Chooses the order as the key, and helps the other merchants first |
| D | Explains why fast errors attract traffic | Rejects the database check with a reason, and limits removals |
| E | Calculates 600, 30 minutes and 2 hours | Separates classes, and decides what happens to those who have waited too long |

**Ready to go on:** solid in all parts and strong in B plus two others. If Part B was hard, run `metalab` again, change the number of attempts and the queue, and predict each result first.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then finish [P2.5](../09-caching/11-project-distributed-cache.md) with milestones 8 to 10: versions of the list, and a sixth node under load.

You have now reached the end of Stage 3. So far, one place always knew the truth: a database, a list, a limiter. [Module 11](../11-distributed-foundations/index.md) begins where that is no longer the case.
