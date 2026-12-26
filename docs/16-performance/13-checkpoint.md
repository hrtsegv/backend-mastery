---
title: "Checkpoint: nobody deployed anything, and the p99 is 40 times as high"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 16: judge eight observations, find an incident without a deployment that the load test missed, choose among eight optimizations for a service, review five comparisons, and calculate six answers without a computer."
---

# Checkpoint: nobody deployed anything, and the p99 is 40 times as high

Set aside 140 minutes. Part A is about single observations, Part B is an incident, Part C is an optimization with a budget, Part D a code review with numbers, and Part E is arithmetic. Write down your answers before you open a solution.

:::warning[Attempt first]
Every suggestion in your answers needs a number: what you expect it to bring, *before* you read on. "Add a cache" without a hit rate doesn't count, and "profile it" doesn't without saying what you expect to see.
:::

The numbers in Part B come from a run with a real server. Names, times of day and the numbers of the other parts are constructed, and where they rest on measurements from this module, the solution says so.

## Part A: eight observations (25 minutes)

For each: what's the most likely explanation, and what's the *cheapest* test that could refute it?

1. A load test reports 4,000 requests per second with a p99 of 3 ms, and a maximum of 1,004 ms. In production, at 400 per second, the p99 is 850 ms.
2. A function was made ten times as fast. The CPU of the service falls by 0.4%.
3. In the CPU profile, `gcBgMarkWorker` has 28%. The team can't find a function above 6%.
4. CPU at 35%, mutex profile empty, database at 2 ms. The p99 rises from 8 to 90 ms whenever somebody exports a PDF.
5. After an update of the logging middleware, the CPU for the download of the same files rises to seven times its value.
6. An order needs 6 ms, almost all of it waiting. For one single product, not more than 160 per second can be ordered, however many instances are running.
7. The memory limit was reduced from 1 GB to 600 MB "because the service only uses 520". There was no crash. Since then, the CPU has been at 95%.
8. A parallel calculation takes 40 s with one core, 11 s with four, and 10.5 s with eight. All eight are at 100%.

<details>
<summary>Solution to Part A</summary>

1. **Coordinated omission.** The generator waits for its answers, so a stop of one second only hits as many requests as it has connections. The maximum gives it away. Test: the same tool against a server with a known stop, or measure from the planned start ([Chapter 2](./02-load-testing.md)).
2. **The share was 0.4%.** Nothing is wrong, except for the choice. Test: none needed. The profile from before the change contains the number ([Chapter 1](./01-where-the-time-goes.md)).
3. **Somebody makes a lot of garbage**, and its cost stands under nobody's name. Test: an allocation profile, sorted by `alloc_space`. If no place has more than a few percent of the bytes there, the explanation "one culprit" is refuted ([Chapter 4](./04-cpu-profiling.md#who-pays-for-garbage)).
4. **The queue in front of the processor.** The PDF calculates on all the cores for a short time, and the average of 35% hides it. Test: `/sched/latencies:seconds` during an export. If its p99 stays below 1 ms, it's something else ([Chapter 6](./06-contention-and-scheduling.md)).
5. **`sendfile` is lost.** The new wrapper has no `ReadFrom`. Test: count the system calls with `strace -c`. Many `read` and `write` instead of `sendfile` confirm it ([Chapter 8](./08-io-and-compression.md)).
6. **A lock on the row, held across round trips.** 1 / 160 is 6.25 ms, which is the complete duration of an order: they go one after the other. Test: two different products at the same time. If each of them reaches 160, it's the row ([Chapter 9](./09-round-trips.md#a-lock-across-the-network)).
7. **The live heap is close to the limit**, and the collector runs without a break. Test: the number of collections per second, before and after, or raise the limit on one instance ([Chapter 5](./05-memory-and-allocations.md#more-memory-instead-of-more-work)).
8. **The memory bandwidth is used up.** The cores wait, and waiting for memory counts as busy. Test: instructions per cycle with 1 and with 8 cores, or a smaller data type. If half the bytes make it twice as fast, it's the bandwidth ([Chapter 7](./07-cache-locality.md#eight-cores-and-not-faster-than-four)).

</details>

## Part B: nobody deployed anything (45 minutes)

A wholesaler for tools. The service `quotes` calculates prices for shopping carts: it reads the products from the database and then applies the discount rules of the customer. One instance with 4 cores, about 150 requests per second, 300 customers.

Since 10:40, the alert for the p99 has been firing. The last deployment was nine days ago.

**1. Metrics**

| | 10:00 | 11:00 |
|---|---:|---:|
| Requests per second | 150 | 152.5 |
| p50 | 11 ms | 11 ms |
| **p99** | **13 ms** | **535 ms** |
| Errors | 0 | 0 |
| CPU (of 4 cores) | 9% | 47% |
| Database query, p50 / p99 | 8.3 / 9.0 ms | 8.3 / 10.8 ms |
| Share of the garbage collector in the CPU | 0.3% | 9.6% |
| `/sched/latencies`, p99 | 0.0 ms | 0.9 ms |
| Mutex waiting time per second | 0 | 0 |

**2. The team's load test**, repeated at 11:05 against a second instance with the same data:

```text
20 virtual users, 5 s, GET /quote?customer=c7
1627 requests/s   p50 12 ms   p99 19 ms   errors 0
```

> "Ten times the load, and a p99 of 19 ms. The service is fine. It must be the network in production."

**3. A slow trace**

```text
GET /quote         ├────────────────────────────────────────┤ 598 ms
  SELECT products  ├┤ 8 ms
```

**4. A CPU profile**, 5 s during the incident:

```text
Total samples = 8.52s (170.37%)
      flat  flat%        cum   cum%
     0.10s  1.17%      5.70s 66.90%  main.best
     1.44s 16.90%      5.35s 62.79%  strings.ToLower
     0.40s  4.69%      3.16s 37.09%  strings.(*Builder).Grow
     1.97s 23.12%      1.99s 23.36%  main.render
     0.29s  3.40%      1.94s 22.77%  runtime.mallocgc
         0     0%      0.56s  6.57%  runtime.gcBgMarkWorker
```

**5. The code**

```go
// best returns the highest discount for a product.
func best(rules []rule, sku string) int {
	p := 0
	for _, r := range rules {
		s, prefix := strings.ToLower(sku), strings.ToLower(r.prefix)
		if strings.HasPrefix(s, prefix) {
			p = max(p, r.percent)
		}
	}
	return p
}

// in the handler:
for _, line := range cart.Lines {
	total += discounted(line, best(rulesOf[customer], line.SKU))
}
```

**6. From the log of the administration tool**

```text
10:38:12 INFO import finished
         customer=nordwind kind=discount_rules count=20000 replaced=30
```

**Your tasks**

1. Which four explanations do the metrics rule out, and by which line?
2. Explain the mechanism in three sentences. Then prove it with a calculation: from the length of the slow request, derive how long one comparison takes. Nordwind's carts have about 280 lines, and all others about 5. Is the result plausible?
3. Nordwind sends 2.5 requests per second. Show that this explains the 47% CPU. Why does the p99 react so violently, and the p50 not at all? What would the p99 be if Nordwind sent only 1 request per second?
4. Five suggestions from the call. Predict the p99 for each one *before* you open the solution:
   - (a) Calculate at most one large cart at a time, as in [Chapter 6](./06-contention-and-scheduling.md#five-remedies).
   - (b) 8 cores instead of 4.
   - (c) `GOGC=400`, because the collector's share has risen by a factor of 30.
   - (d) Convert the prefixes to lowercase once, when the rules are loaded.
   - (e) A map from the prefix to the discount, and for each product a few lookups with its possible prefixes.
5. Why did the load test find nothing? Name two independent reasons, and describe a test that would have found it. Which test without any load would have been enough?
6. What do you do today, and what this week?

<details>
<summary>Solution to Part B</summary>

**1. Ruled out**

- *The database*: 8.3 ms, unchanged. The slightly higher p99 is a consequence, not a cause.
- *Lack of CPU, or the queue in front of it*: 47%, and `/sched/latencies` has a p99 of 0.9 ms. A request doesn't wait for a processor. It *has* one.
- *A lock*: the waiting time is 0.
- *More load*: 2.5 requests per second more.

The network is excluded by the trace: 590 of 598 ms lie inside the service, without a child span. And because it's neither waiting for the processor nor for a lock, it's calculating.

**2. The mechanism.** At 10:38, one customer's rules were replaced: 20,000 instead of 30. For each line of a cart, the code goes through all of them, and converts both strings to lowercase each time. For Nordwind, that's 280 × 20,000 = 5.6 million comparisons per request, instead of 150 for an ordinary customer.

590 ms / 5.6 million = **105 ns per comparison**, for two calls of `ToLower`, at least one of which allocates memory because the text contains capital letters. That's plausible: [Chapter 11](./11-optimization-catalog.md) measured 20 to 60 ns for similarly small operations with an allocation. A result of 2 ns or 5 µs would have refuted the explanation.

Nobody deployed *code*. But the data is a part of the program too, and it was changed.

**3. The numbers.** 2.5 × 0.59 s = 1.5 cores, that's 37% of 4. Plus the 9% from before: **46%**. Measured: 47%.

Nordwind sends 2.5 of 152.5 requests: **1.6%**. That's more than 1%, so the 99th percentile lies *inside* Nordwind's group. With 1 request per second, it would be 0.7%, and the p99 would still be about 13 ms. Nobody would have received an alert, and Nordwind would wait for just as long. A percentile over all customers doesn't say how your largest customer is doing.

**4. The suggestions**

| | p99 of all | p99 of the others | Median for Nordwind | CPU |
|---|---:|---:|---:|---:|
| Before the import | 13 ms | 12 ms | 12 ms | 9% |
| The incident | 535 ms | 21 ms | 600 ms | 47% |
| (a) one at a time | **877 ms** | 12 ms | 1,069 ms | 33% |
| (b) 8 cores | 520 ms | 12 ms | 542 ms | 25% |
| (d) lowercase once | **28 ms** | 12 ms | 28 ms | 9% |
| (e) a map | **12 ms** | 12 ms | 11 ms | 8% |

- **(a) makes the p99 worse.** 2.5 requests per second with 0.4 to 0.6 s of calculation are at least as much as one place can handle, so a queue forms. It's nevertheless not useless: the *others* go back from 21 to 12 ms. As a first measure to protect the 299 other customers, it's justified. As a repair, it isn't.
- **(b) helps almost nothing.** One request calculates on *one* core. A second one doesn't make it faster.
- **(c)** can save at most the share of the collector, 9.6% of the CPU. The p99 would perhaps fall from 535 to 490 ms. (Not measured.) The collector is a symptom of the 11 million small strings.
- **(d) is a change of one line and brings a factor of 19.** It removes the expensive part, and leaves the number of comparisons as it is. With 200,000 rules, you'd have the next incident.
- **(e) removes the mechanism.** The effort per line no longer depends on the number of rules.

So: (d) today, because it's small and safe, and (e) this week. If you predicted for (a) that it helps, look at the difference to [Chapter 6](./06-contention-and-scheduling.md): there, *others* were the victims of the calculation. Here, the slow request is the calculation itself.

**5. The load test**

1. **The wrong data.** `c7` has 30 rules and 5 lines. The path that has the problem was never executed. No load on earth would have found it.
2. **The wrong kind of load.** 20 users in a loop: closed. Even with Nordwind among them, each slow answer would have kept its user from sending ([Chapter 2](./02-load-testing.md#the-generator-that-waits-politely)).

A test that finds it: open, 150 requests per second, customers and carts drawn from yesterday's log, *including the largest one*, and the p99 by size of the customer.

And without any load: a **growth test** for `best` or for the whole quote ([Chapter 10](./10-regression-testing.md#growth)). Eight times as many rules *and* eight times as many lines take 64 times as long. This test would have been red on the day the function was written.

**6. What to do**

- **Today:** (d), or restore the 30 old rules in agreement with Nordwind. If neither is possible at once: (a), to protect the others. Tell Nordwind.
- **This week:** (e). An upper limit for the import, with an error message (what's the largest number of rules that you've tested?). The growth test in CI.
- **So that it's found sooner next time:** a span around the calculation, with the number of rules and lines as attributes. A CPU profile with a label for the customer: here, it would have shown `nordwind` with 67% in the first minute ([Module 15](../15-observability/09-debugging-distributed-systems.md#who-is-using-the-processor)). And imports appear in the dashboard, next to the deployments.

You can run the incident yourself: `go run ./16-performance/rulelab` in `projects/labs`, 55 seconds. It also contains the repairs.

</details>

## Part C: optimize this service (30 minutes)

This part is judged by the method. The largest speed-up doesn't win.

`invoices` delivers lists of invoices to browsers. 40 instances with 2 cores each, at 65% of their CPU during the peak. The answers have 201 KB of JSON, compressed to 41 KB. The accounting department asks: **"Can it be done with 30 instances?"** Separately, customers complain that the page is slow.

The median takes 29 ms. The CPU per request, from a profile across all instances:

| Part | CPU |
|---|---:|
| Checks, permissions | 0.3 ms |
| 14 queries, one after the other (1.4 ms each, almost all of it waiting) | 0.7 ms |
| Calculating totals and taxes | 1.1 ms |
| JSON, from `map[string]any` | 2.5 ms |
| Compression, gzip 6 | 2.8 ms |
| Garbage collector (70% of the bytes come from the JSON) | 1.2 ms |
| HTTP, system calls | 0.4 ms |
| **Sum** | **9.0 ms** |

An instance has 1 GB of memory, of which 150 MB are live objects. Assume $30 per core and month, $0.05 per GB of traffic to the internet, and $800 for a day of work.

The suggestions of the team:

1. gzip 1 instead of gzip 6
2. zstd instead of gzip, for browsers that support it (80% of the requests)
3. JSON from structs instead of maps
4. 14 queries become 2 messages
5. PGO, with a profile from production
6. `GOGC=200`
7. Calculate the totals in parallel with goroutines
8. Remove `defer` and use `unsafe` for converting strings

**Your tasks**

1. How much CPU per request may be left for 30 instances to be enough? How many requests per second is that in total?
2. Estimate for each suggestion: CPU per request, latency, and what it costs. Use the measurements from Chapters 4, 5, 8, 9 and 11.
3. Choose an order for the accounting department's goal. When do you stop?
4. Which suggestion do you choose for the customers' complaint?
5. One of the suggestions looks good, and costs over ten times as much as it saves. Which one?
6. How do you prove the success, and what do you check before you switch off ten instances?

<details>
<summary>Solution to Part C</summary>

**1. The goal.** 40 × 2 × 65% = 52 cores. 52 / 9.0 ms = **5,800 requests per second**. With 30 instances at the same utilization, 9.0 × 30/40 = **6.75 ms** remain. So 2.25 ms have to go.

**2. The estimates**

| | CPU per request | Latency | Price |
|---|---:|---:|---|
| 1. gzip 1 | −1.8 ms | −2 ms | **27% more traffic** |
| 2. zstd for 80% | −1.6 ms (2.05 × 0.8) | −2 ms | a dependency, `Vary: Accept-Encoding`, two versions in every cache |
| 3. Structs | −1.7 ms, and about −0.5 ms for the collector | −2 ms | one or two days. The code gets clearer |
| 4. 2 messages | −0.5 ms at most | **−17 ms** (12 × 1.4) | the queries have to be rewritten |
| 5. PGO | −0.2 to −1.2 ms (2 to 14%) | hardly any | one file, longer builds |
| 6. `GOGC=200` | −0.6 ms (half of the collector) | hardly any | 150 MB more per instance. There's room |
| 7. In parallel | **0, or rather more** | −0.5 ms at most | the CPU stays the same, it's only spread out |
| 8. `defer`, `unsafe` | 0 | 0 | risk |

Where from: structs instead of maps took 39 instead of 126 µs and allocated 34 instead of 92 KB ([Chapter 5](./05-memory-and-allocations.md)); 2.5 ms × 39/126 = 0.8 ms. The collector: 70% of the bytes shrink by 63%, that's 44% of 1.2 ms. zstd needed 0.74 instead of 2.76 ms for the same size ([Chapter 8](./08-io-and-compression.md#compression-is-a-calculation)). These are transfers from another program with 20 times smaller answers. So they're hypotheses, and not results.

**3. The order**

**First 3.** The largest effect, and the code gets better. 9.0 − 1.7 − 0.5 = **6.8 ms**: just short of the goal.

**Then 6.** A setting, and it can be taken back in a minute. The collector now needs 0.7 ms, and half of it goes: about **6.4 ms**. The goal is reached, with 5% in reserve.

**And stop.** 10 instances × 2 cores × $30 = $600 per month. Two days of work cost $1,600, and that's paid back in less than three months. PGO (5) can follow, because it costs almost nothing. zstd only if you need more: it's good, but it touches the caches in front of the service.

Other orders are fine too, if they contain a prediction for each step and a point at which you stop.

**4. For the customers: suggestion 4.** 20 of the 29 ms are waiting for 14 queries. It brings the median to about 12 ms, and saves almost no instances. Both wishes are legitimate, and they have *nothing* to do with each other. Someone who only looks at the CPU profile never finds this one.

But is it 29 ms that the customers complain about? A page that feels slow probably has other reasons: the size, the distance, the browser, or the p99 for customers with 40,000 invoices. Before you rewrite the queries, ask to see one slow page.

**5. gzip 1.** 52 instead of 41 KB. That's 11 KB × 5,800 per second = 165 TB per month, or **$8,200 more for traffic**. It contributes to saving $600 for cores. The profile doesn't contain this price. The table with "what it costs" does.

**6. The proof**

- After each step, one instance with the new version next to the old ones, for an hour at peak time: **CPU per request**, side by side.
- Then remove instances in steps: 40, 37, 34, 30, and look at the p99 each time.
- Before that: is 65% during the peak really what determines the number? Or is it the loss of a zone (30 instances in three zones: after a loss, 20 have to carry everything, at 93%!), the number of database connections, or the memory? With the zone, the goal would perhaps have to be 36, and this would have to be said *before* the work, and not afterwards.

</details>

## Part D: five comparisons (20 minutes)

You're reviewing pull requests. For each: does it go in, does it not go in, or do you ask for something? What exactly?

**1.** *"No slowdown."*

```text
          │  old.txt   │           new.txt            │
          │   sec/op   │   sec/op     vs base         │
Parse-16    41.2µ ± 9%   43.9µ ± 11%  ~ (p=0.310 n=5)
```

**2.** *"3% faster. First I measured the old version 10 times, then the new one 10 times."*

```text
Encode-16   18.40µ ± 1%  17.85µ ± 1%  -2.99% (p=0.000 n=10)
```

**3.** *"Same speed, and the code is much shorter."*

```text
           │     sec/op      │       B/op        │   allocs/op   │
Handle-16    212µ → 214µ  ~    9.1Ki → 71.3Ki      31 → 32
```

**4.** *"I haven't touched the hot path, but CI is red."* Of 40 benchmarks, two have p < 0.05: `Split` +2.1% (p = 0.041), `Trim` −1.8% (p = 0.036).

**5.** *"The new version is worse."* One load test each: 50 requests per second for 20 s. p99 before: 41 ms, after: 58 ms.

<details>
<summary>Solution to Part D</summary>

1. **Ask for more.** `~` doesn't mean "equal", it means "not proven". With ± 10% and 5 runs, even a slowdown of 6% remains undetected, and that's just what the medians say. More runs, alternating, on a quieter computer. Or count something: allocations, bytes.
2. **Ask for an alternating run.** Both series are precise in themselves, but between them lies time: another clock, another temperature, another program. The p-value only says that the two *series* differ, and not why. Old, new, old, new, and it's settled ([Chapter 10](./10-regression-testing.md)).
3. **Doesn't go in like this.** The time doesn't show it, but there are 62 KB more garbage per call. At 1,000 calls per second, that's 62 MB per second that the collector pays for elsewhere. One more allocation with 62 KB: probably a buffer of 64 KB that used to be reused. This difference has no noise, so nobody needs a p-value.
4. **Goes in, and the rule has to be changed.** 40 comparisons at p < 0.05 give 2 false alarms on average. One is even *faster*. Require a minimum size in addition (for example 3%), repeat failed ones once, and only compare what matters.
5. **Decides nothing.** 1,000 requests each, so the p99 rests on the ten slowest. It can move by this much without any change ([Module 15](../15-observability/04-histograms.md#how-many-requests-does-a-p99-need)). Longer, or several alternating runs, and a second look at p90 and the CPU per request.

</details>

## Part E: calculate first (20 minutes)

Without a computer. Two significant digits are enough.

1. A page asks 30 services at the same time. 99% of the pages should be finished in 200 ms. Which percentile of a *single* service must be below 200 ms?
2. A transaction locks a row and then sends three more messages, the last one being `COMMIT`. A round trip takes 0.8 ms, the work in the database 1.2 ms in total. How many per second are possible for one row? What's possible if everything is sent in one message?
3. 300 KB of JSON become 60 KB. Compressing and decompressing take 4 ms together. Up to which speed of the connection is that worth it?
4. A service has 600 MB of live objects and allocates 900 MB per second. How often does the collector run with `GOGC=100`? And with an additional `GOMEMLIMIT` of 800 MB?
5. 20 instances use 0.4 cores each. You record a profile of 10 s on each one and add them together. A function has 2%. How exact is that?
6. 200 cores are paid for, at $30 per month each. A change saves 4% of the CPU and takes two people one week ($8,000). When has it paid for itself, and what do you need to check before you believe that number?

<details>
<summary>Solution to Part E</summary>

1. 0.99^(1/30) = 0.99966. So the **99.97th percentile**. That's nearly always unrealistic, and that's why there are hedging, deadlines and incomplete answers ([Chapter 3](./03-tail-latency.md)).
2. The lock is held for 3 × 0.8 + 1.2 = 3.6 ms: **280 per second** at most. In one message: 1 / 1.2 ms = **830**, and fewer if a part of the work must happen before the lock is taken. (More, if the contested row comes last.)
3. 240 KB × 8 = 1.92 Mbit in 4 ms: **480 Mbit/s**.
4. The goal is twice the live heap, so there's room for 600 MB of garbage: **1.5 times per second**. With the limit, 200 MB remain: **4.5 times per second**, and three times the cost. (Stacks and other memory also count towards the limit, so it's rather more.)
5. 20 × 0.4 × 10 s = 80 s of CPU = 8,000 samples. 2 × √(0.02 × 0.98 / 8,000) = 0.3%. So **between 1.7 and 2.3%**.
6. 8 cores × $30 = $240 per month: after **33 months**. Before that, check whether 4% less CPU really means fewer *machines*. If the number of instances is determined by memory, by a minimum number per zone or by reserved contracts, the change saves nothing at all.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with a test that could refute the explanation | The tests are *cheap*: minutes, not days |
| B | The mechanism, with the calculation of 5.6 million comparisons, and (a) and (b) rejected | Predicts that (a) makes the p99 worse *and* helps the others; explains why 1.6% matters; names the growth test |
| C | 6.75 ms, an order with predictions, a stop | Separates CPU and latency completely, finds the $8,200, and asks about the loss of a zone |
| D | At least four decisions with a reason | Demands an alternating run in 2, and finds the 64 KB buffer in 3 |
| E | At least five within 10% | Names in 6 what makes the saving zero |

**Ready to go on:** solid in all parts, and strong in B or C. If B was hard, run `mixlab` and `rulelab` one after the other and explain in two sentences why the same limit helps in one and harms in the other. If C was hard, do Chapter 1's budget table for a service that you know.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then start the [performance pass](./12-project-performance-pass.md), with the project that you know best.

You can now say why a system is slow, and what a repair will bring. In Part B, nobody had made a mistake on that day. A customer had used a function exactly as intended, and the system had no answer to it. How to build systems that remain standing when something like that happens, and how to decide how much of it is worth paying for: that's what [Module 17](../17-reliability/index.md) is about.
