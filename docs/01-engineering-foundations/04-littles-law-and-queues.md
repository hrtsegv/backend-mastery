---
title: "Little's Law and the shape of queues"
description: The one equation that relates throughput, latency, and concurrency; utilization and why latency rises nonlinearly toward saturation; what a queue is, what it is not, and why every backend engineer needs the intuition before the arithmetic.
---

# Little's Law and the shape of queues

A service runs at 2,000 requests per second with a 30 ms mean latency. A dependency degrades and latency goes to 3 seconds. Nothing else changed — same request rate, same code — and yet the service falls over: connection pools exhaust, memory climbs, the load balancer marks instances unhealthy. The dependency did not kill the service. Arithmetic did: 2,000 × 0.03 = 60 requests in flight became 2,000 × 3 = 6,000, and nothing in the service was sized for 6,000 of anything.

Every backend system is a network of queues: requests waiting for CPU, queries waiting for a connection, connections waiting for a database's disk, messages waiting for a consumer. One equation relates the rate, the wait, and the number waiting, and one curve describes what happens as a queue approaches saturation. This chapter gives you both, with a simulation you can run. [Module 10](../10-scalability/01-queueing-for-engineers.md) goes deeper into the theory; this is the intuition every later module assumes.

:::tip[Predict first]
A service has 8 cores. Each request needs 20 ms of CPU and nothing else. (1) What is its maximum throughput? (2) At 300 requests per second, what is the utilization? (3) Roughly, how does mean latency at 300 req/s compare to latency on an idle system — 1.1×, 2×, 5×? (4) A marketing campaign doubles traffic to 600 req/s for ten minutes. Describe what happens to latency during those ten minutes, and what the service looks like one minute after the campaign ends.
:::

## Little's Law

For any system in steady state:

> **L = λ · W**
>
> *the average number of items in the system* = *the average arrival rate* × *the average time each item spends in the system*

That is the whole law. It is **[Guaranteed]** as a theorem: it holds for any stable system regardless of arrival pattern, service-time distribution, scheduling discipline, or number of servers, as long as the averages exist and the system is not growing without bound. It is the most useful equation in backend engineering because it lets you compute any one of the three quantities from the other two, and because "the system" can be anything with a boundary.

**Requests in flight.** λ = 2,000 req/s, W = 30 ms → L = 60 concurrent requests. Each holds a goroutine, some memory, perhaps a pooled connection. At W = 3 s, L = 6,000. That is the opening story, and it is the reason timeouts exist: a timeout bounds W, and therefore bounds L, and therefore bounds resource consumption.

**Connection pool sizing.** A service makes 14,000 database queries per second (7k req/s × 2 queries) at 3 ms per query. L = 14,000 × 0.003 = **42 connections busy on average.** With a margin for variance and peaks, a pool of 60–80 suffices. The 480 connections estimated in the previous chapter (24 instances × 20) is six to eight times more than the work requires — and, since PostgreSQL connections are expensive, that overprovisioning is itself a cost. Little's Law turned a guess into a number.

**Queue depth.** Messages arrive at 500/s and each waits 4 s before a consumer picks it up → 2,000 messages are in the queue. Or backwards: the queue has 2,000 messages and arrivals are 500/s → the average message waits 4 s. Consumer lag, in time, *is* Little's Law applied to the queue.

**Users on the site.** 100 new sessions per second, each lasting 6 minutes → 36,000 concurrent sessions. Sizing session storage, WebSocket connections, or presence tables starts here.

**Measuring latency you cannot instrument.** A load balancer reports 1,200 active connections and 40,000 req/s → mean latency behind it is 30 ms. If you can count and you can rate, you can time.

The habit to build: whenever you see two of the three quantities, compute the third. It is often the number nobody wrote down.

## Utilization

A server — one core, one connection, one consumer, one disk — can be busy or idle. Its **utilization** ρ is the fraction of time it is busy:

> **ρ = λ · S / c**
>
> arrival rate × mean service time ÷ number of servers

The 8-core service from the prediction: S = 20 ms, c = 8. Capacity is c/S = 400 req/s. At λ = 300, ρ = 300 × 0.02 / 8 = **0.75**. At λ = 600, ρ = 1.5: **the system is not stable.** Work arrives faster than it can be done; the queue grows without bound; latency grows without bound; the only exits are shedding load, adding capacity, or the arrivals stopping.

Utilization is the quantity that determines everything about queueing behavior, and the first question to ask of any component: *what is its ρ, and what is its ρ at peak?*

## The curve

Now the part that is not intuitive. In a system with random arrivals and random service times, the queueing delay is not proportional to utilization. For the simplest useful model — Poisson arrivals, exponentially distributed service times, one server, first-in-first-out, an unbounded queue, written **M/M/1** — the mean time a request spends in the system is:

> **R = S / (1 − ρ)**

The mean response time is the service time divided by the *idle fraction*. That denominator is the whole story:

| ρ | R / S | What it means |
|---|---|---|
| 0.30 | 1.4× | Almost no queueing |
| 0.50 | 2× | Half the time is waiting |
| 0.70 | 3.3× | |
| 0.80 | 5× | The usual planning ceiling |
| 0.90 | 10× | |
| 0.95 | 20× | |
| 0.99 | 100× | |

This is an **[Approximation]**: it depends on the model's assumptions, and real systems have burstier arrivals (worse), less variable service times (better), and multiple servers (better). But its *shape* — a hyperbola with a vertical asymptote at ρ = 1 — is universal, and it is the reason for three engineering facts:

**There is no "knee".** The curve is smooth; there is no utilization at which it suddenly breaks. But its slope explodes: going from 80% to 90% doubles latency; 90% to 95% doubles it again; 95% to 99% multiplies it by five. A system "at 85% and fine" is one modest traffic increase from being at 95% and broken. That is what "no headroom" means, numerically.

**Latency is the early warning.** Below saturation, throughput simply equals the arrival rate: it rises in step with load and looks healthy the whole way up. Latency is what bends. Only at ρ = 1 does throughput go flat, and by then the queue is already growing. A dashboard that shows requests per second and CPU utilization but not latency percentiles will look healthy until the moment the queue overflows.

**80% is not arbitrary.** At 80%, mean latency is already 5× the service time under M/M/1, and the tail is far worse (below). Above that, small variations in load produce large variations in latency. Add the need for headroom to absorb the failure of one zone (a third of the fleet gone means ρ rises by 1.5×: 0.6 becomes 0.9) and to deploy (one instance at a time out of rotation), and the practical ceilings are: **plan for 50–70% at peak; alarm at 80%; expect trouble above 90%.** Different resources have different tolerances — a multi-server pool tolerates more than a single-threaded consumer, as the simulation shows — but the shape is the same everywhere.

## The tail is worse than the mean

In M/M/1, the response time is exponentially distributed with mean R, so the 99th percentile is ln(100) ≈ 4.6 times the mean. At ρ = 0.9 with S = 10 ms: R = 100 ms and **p99 ≈ 460 ms.** A service whose work takes 10 ms shows users a half-second p99, from queueing alone, with no bug anywhere.

The simulation below confirms it. This is why the next chapter is about distributions: a mean of 100 ms and a p99 of 460 ms are the same system, and only one of them is what users experience.

## Experiment

The claim under test: *the M/M/1 formula predicts the simulation; constant service times halve the wait; multiple servers tolerate much higher utilization.*

The program is `projects/labs/01-foundations/queuesim`. It simulates a FIFO queue in front of *c* servers with Poisson arrivals, 10 ms mean service, 400,000 jobs per run, and reports response-time statistics as utilization rises. The core is a dozen lines:

```go
// simulate returns the response time of each job for a FIFO queue feeding
// `servers` identical servers at the given utilization.
func simulate(rng *rand.Rand, servers int, util float64, constant bool) []time.Duration {
	lambda := util * float64(servers) / meanService.Seconds() // jobs per second

	free := &minHeap{} // time at which each server becomes free
	for range servers {
		heap.Push(free, 0.0)
	}

	resp := make([]time.Duration, 0, jobs)
	t := 0.0 // simulation clock, seconds
	for range jobs {
		t += rng.ExpFloat64() / lambda // next arrival (Poisson process)
		service := meanService.Seconds()
		if !constant {
			service = rng.ExpFloat64() * meanService.Seconds()
		}
		earliest := heap.Pop(free).(float64)
		start := math.Max(t, earliest) // wait for the first free server
		done := start + service
		heap.Push(free, done)
		resp = append(resp, time.Duration((done-t)*float64(time.Second)))
	}
	return resp
}
```

Each job arrives after an exponentially distributed gap, waits for the earliest-free server (FIFO), is served, and records its response time. There is no event loop because FIFO with identical servers can be simulated by assigning each arrival to the server that frees up first.

```bash
cd projects/labs && go run ./01-foundations/queuesim
```

```
M/M/1  (1 server, exponential service) — mean service 10ms
  util       mean        p50        p99      p99.9 M/M/1 theory
   30%    14.3 ms     9.9 ms    65.8 ms    97.8 ms      14.3 ms
   50%    20.1 ms    14.0 ms    93.2 ms   141.3 ms      20.0 ms
   70%    33.5 ms    23.0 ms   157.3 ms   243.5 ms      33.3 ms
   80%    49.6 ms    34.7 ms   223.4 ms   331.4 ms      50.0 ms
   90%   103.3 ms    70.1 ms   490.6 ms   651.1 ms     100.0 ms
   95%   201.9 ms   142.0 ms   881.2 ms  1307.5 ms     200.0 ms
   98%   484.3 ms   341.2 ms  2488.3 ms  3410.8 ms     500.0 ms

M/D/1  (1 server, constant service) — mean service 10ms
  util       mean        p50        p99      p99.9
   30%    12.1 ms     10.0 ms    28.8 ms    40.1 ms
   50%    15.0 ms     10.0 ms    43.3 ms    60.4 ms
   70%    21.8 ms     17.3 ms    76.3 ms   111.9 ms
   80%    30.0 ms     22.9 ms   111.7 ms   167.2 ms
   90%    55.1 ms     40.3 ms   227.5 ms   331.2 ms
   95%   100.9 ms     73.6 ms   433.4 ms   701.4 ms
   98%   250.1 ms    182.1 ms   949.7 ms  1438.8 ms

M/M/8  (8 servers, exponential service) — mean service 10ms
  util       mean        p50        p99      p99.9
   30%    10.0 ms      6.9 ms    46.1 ms    68.7 ms
   50%    10.1 ms      7.1 ms    46.2 ms    69.8 ms
   70%    11.1 ms      8.2 ms    47.8 ms    70.5 ms
   80%    12.9 ms      9.9 ms    51.6 ms    74.1 ms
   90%    19.3 ms     15.2 ms    75.4 ms   109.0 ms
   95%    31.8 ms     24.0 ms   131.5 ms   182.0 ms
   98%    57.0 ms     42.4 ms   210.9 ms   251.3 ms
```

Three things to read off it.

**The formula works.** The M/M/1 mean matches S/(1−ρ) to within simulation noise at every utilization. At 90% the p99 is 490 ms for 10 ms of work — the 46× predicted above.

**Variance is half the problem.** With constant service times (M/D/1), the *waiting* component is exactly halved (a classical result, the Pollaczek–Khinchine formula: for a single server, mean wait = S · ρ/(1−ρ) · (1 + C²)/2, where C is the coefficient of variation of service time; C = 1 for exponential, 0 for constant). Variability in service time — a slow path, a cache miss, a lock — costs latency at every utilization, not just when things are slow. The same is true of arrival variability: bursty traffic behaves like a higher utilization. Kingman's approximation, which [Module 10](../10-scalability/01-queueing-for-engineers.md) covers, makes both explicit; the practical lesson is that **reducing variance is as valuable as reducing mean.**

**Multiple servers change the game.** Eight servers at 80% utilization show a mean of 12.9 ms — barely above the 10 ms service time — where one server at 80% shows 50 ms. A request only queues when *all* servers are busy, which at ρ = 0.8 with c = 8 is rare. This is why an 8-core instance at 80% CPU can be fine while a single-partition consumer or a single-threaded event loop at 80% is in trouble; and why, for the same total capacity, fewer larger servers have better queueing behavior than many small ones (which trades against failure domains — a trade-off, not a rule).

Now change one thing before rerunning, and predict the result first: set `meanService` to 100 ms (the curve is identical in units of S); set `servers` to 64 (how flat does it get?); make arrivals bursty by drawing ten arrivals at once every tenth gap (exercise 4 below).

## What counts as a server

Every one of these is a queue with a utilization, and the bottleneck of a system is whichever has the highest ρ at peak:

| "Server" | λ | S | Symptom of saturation |
|---|---|---|---|
| CPU cores (`GOMAXPROCS`) | requests/s | CPU time per request | run-queue latency, rising p99 with flat throughput |
| Connection pool slots | queries/s | query latency | goroutines blocked in `pool.Acquire`; pool wait time metric |
| A mutex | critical sections/s | time held | block-profile contention; throughput ceiling |
| A single-partition consumer | messages/s on that partition | processing time | lag on one partition while others are idle |
| A database primary's disk | commits/s | `fsync` time | commit latency; WAL write wait |
| A downstream service | calls/s | its latency | its queue, not yours — but your L grows with its W |
| A human on call | incidents/week | hours per incident | burnout; the model applies |

The database is worth a second look: a single PostgreSQL primary is one server for writes (the disk, serially fsync-bound unless batched) and many servers for reads (cores × connections). Its write ρ and read ρ are different numbers with different ceilings; treat them separately.

## Open and closed systems

The simulation is an **open** system: arrivals come from outside at a rate that does not depend on how the system is doing — users on the internet, sensors, upstream services. That is why the queue can grow without bound.

A **closed** system has a fixed population of clients that each wait for a response before sending the next request: a load-testing tool with 50 workers, a batch job with a worker pool, a set of internal callers with bounded concurrency. Closed systems cannot overload the server: when it slows down, the clients slow down too, and the queue is bounded by the population. This is stabilizing in production and *disastrous in load testing*: a closed-loop load test at 100% server utilization reports pleasant latencies because it is only ever sending as fast as the server responds. Real users are not so polite. [Module 16](../16-performance/02-load-testing.md) covers the correct way to load test (open-loop, with a fixed arrival rate); for now, know that the distinction exists and that most load tests get it wrong.

## Beyond saturation

When λ exceeds capacity — the campaign in the prediction — the queue grows at λ − μ, where μ = c/S is the capacity. Six hundred requests per second arriving at a service that completes 400 leaves 200/s to pile up: 12,000 per minute, 120,000 over ten minutes, every one holding memory and a connection and, from the user's perspective, spinning. Latency is not "worse"; it is unbounded, until timeouts turn the oldest requests into errors. Then the clients retry, which raises λ. And when the campaign ends and λ drops back to 300, the backlog must still drain — at 100/s of spare capacity, 120,000 requests take twenty minutes to clear, during which the service is still slow and clients are still retrying. This is the shape of a metastable failure, and [Module 10](../10-scalability/11-metastable-failures.md) is where you learn to break it. The escapes, in order of preference, are: shed load early (reject fast at the door rather than queue), add capacity faster than the backlog grows, or bound the queue so the system fails cleanly instead of slowly.

## Common misconceptions

- **"Latency grows linearly with load."** It grows as 1/(1−ρ): slowly at first, then explosively. Linear thinking is why "we have 30% headroom" turns out to mean "we have one bad afternoon of headroom".
- **"80% is a rule of thumb someone made up."** It is where 1/(1−ρ) = 5 and where the tail passes 20× the service time; and it leaves room to lose one instance in five. It is derived, not decreed. If you have to survive the loss of a whole zone out of three, the same arithmetic gives a lower limit: 67%.
- **"Doubling the servers halves latency."** Doubling capacity halves ρ. From ρ = 0.9 to 0.45, mean response goes from 10× S to 1.8× S — better than half. From ρ = 0.3 to 0.15, it goes from 1.4× to 1.2× — nearly nothing. Where you are on the curve determines what capacity buys.
- **"A queue smooths out load."** A queue absorbs *transient* bursts by trading latency for throughput. Sustained ρ ≥ 1 is not smoothed; it is deferred, and it must still be paid.
- **"Utilization is 50%, so we have 2× headroom."** A one-minute average of 50% can contain ten seconds at 100%. Utilization must be measured at a resolution close to the latency you care about; [Module 15](../15-observability/03-metrics-and-cardinality.md#2-between-two-scrapes) shows what a gauge misses and what to count instead.

## Exercises

1. **Estimation.** A fleet handles 12k req/s; each request makes 3 queries averaging 4 ms. Size the total connection pool, then decide how to split it across 30 instances, then say what happens when the fleet autoscales to 60 instances during peak.
2. **Estimation.** The campaign from the prediction: 600 req/s against 400 capacity for ten minutes, then back to 300. Compute the peak backlog, the time to drain it, and — assuming clients time out at 30 s and retry once — the *effective* arrival rate during the backlog. Does the system ever recover on its own?
3. **Design.** A Kafka topic has one partition; its consumer runs at ρ = 0.85. A ten-minute burst at 1.3× normal rate arrives. How much lag (in messages and in seconds) has accumulated when the burst ends, and how long until it clears? Now propose two changes and compute their effect.
4. **Implementation.** Modify `queuesim` so that arrivals come in bursts: every tenth inter-arrival gap, ten jobs arrive at once. Predict the effect on mean and p99 at ρ = 0.7 before running. Then implement a bounded queue that rejects arrivals when 50 jobs are waiting, and report the rejection rate and the p99 of the accepted jobs at ρ = 0.95. Which system would you rather operate?
5. **Measurement.** From a service you operate, take request rate and mean latency from a dashboard and compute L. Compare it to the goroutine count or active-request gauge. If they disagree by more than 2×, find out why — the discrepancy is usually a leak or a mis-instrumented metric.

## Interview perspective

"How many servers do you need?" and "what happens at 10× load?" are Little's Law questions; "why is p99 bad at 75% CPU?" is a queueing-curve question. A strong answer computes ρ, places the system on the curve, names which resource saturates first, and distinguishes the mean from the tail. A weak answer says "add more instances" without saying which ρ that changes. Traps: designing for the average; assuming linear scaling of latency with load; forgetting that a single-threaded component behaves like M/M/1 while a pool behaves like M/M/c; confusing a closed-loop load test with production traffic.

## Solution to the prediction

(1) Capacity is 8 cores ÷ 20 ms = **400 req/s.** (2) ρ = 300 × 0.02 / 8 = **75%.** (3) With eight servers, the multi-server effect makes queueing mild: mean latency is about **1.2×** the service time (the M/M/8 table shows 1.1× at 70% and 1.3× at 80%). In that table p99 is already about 5× the mean service time, but nearly all of that comes from variable service times, not queueing: it is 4.6× at 30% load too. If you answered 4–5×, you applied the single-server curve; that is the right instinct for a single-threaded component and pessimistic for an 8-core one. (4) At 600 req/s, ρ = 1.5: **the queue grows at 200 req/s, latency is unbounded** until timeouts convert it into errors, and clients retry. One minute after the campaign ends, the service is still degraded: a backlog of over 100,000 requests drains at only 100/s of spare capacity, and the retries are still arriving. The campaign lasted ten minutes; the incident lasts thirty.

## Summary

- L = λW, always; use it to compute in-flight requests, pool sizes, queue depths, and latencies from counts.
- ρ = λS/c; stability requires ρ below 1; everything about queueing behavior follows from ρ.
- Mean response time scales as 1/(1−ρ) and the tail is several times worse; the curve has no knee but its slope explodes past 80%.
- Variance costs latency at every utilization; multiple servers tolerate much higher utilization than one; the bottleneck is the resource with the highest ρ.
- Beyond saturation the queue grows linearly, latency is unbounded, retries make it worse, and recovery takes longer than the overload.

## Further reading

- [Performance Modeling and Design of Computer Systems](https://www.cs.cmu.edu/~harchol/PerformanceModeling/book.html) — Mor Harchol-Balter (book). The standard modern text; chapters 1–2 and 13–14 cover everything in this chapter rigorously and readably. Module 10 draws on it.
- [The Essential Guide to Queueing Theory](https://web.archive.org/web/20191209202240/https://www.vividcortex.com/resources/queueing-theory) — Baron Schwartz, VividCortex (short ebook, free). A practitioner's introduction with database examples; the best twenty pages to read after this chapter.
- [Little's Law as Viewed on Its 50th Anniversary](https://doi.org/10.1287/opre.1110.0940) — John D. C. Little (paper, 2011). Where the law came from, why it is so general, and its limits; short and surprisingly readable.
