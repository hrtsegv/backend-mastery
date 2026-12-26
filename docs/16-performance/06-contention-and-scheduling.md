---
title: "Four reports, and every request waits"
sidebar_label: Contention and scheduling
description: "A few long calculations in the same process make requests of 1 ms take 23, 127 or 499 ms, although no lock is involved. The queue that no dashboard shows, five remedies and what they cost, and when dividing work among goroutines makes it five times slower."
---

# Four reports, and every request waits

*This story is constructed. The numbers are measured below.*

A service answers small requests, with 1 ms of CPU each. Its processor has little to do, and the p99 is 3 ms. Then a new feature arrives: reports, calculated in the background. Each takes 200 ms, and the requests don't touch them. No common data, no lock, no database.

As soon as four reports are being calculated, the p99 is 23 ms. With 16, it's 127, and with 64, half a second. The team looks for a lock and finds none. The mutex profile is empty, and so is the block profile.

:::tip[Predict first]
4 cores, 64 goroutines that only calculate, and one new request that needs 1 ms. Go interrupts a goroutine after about 10 ms. How long does the request wait for its turn? And second: you divide a million jobs of 44 ns each among 16 workers, with a channel. How many times faster does that become?
:::

## The queue in front of the processor

[Module 04](../04-go-runtime/05-scheduler.md) explained how Go distributes goroutines to threads: `GOMAXPROCS` places (P), and in front of them queues of goroutines that *could* run. A goroutine that never waits for anything is interrupted after about 10 ms (**[Implementation detail]**, `forcePreemptNS` in Go 1.26) and goes to the back.

So a new request stands behind everyone who's already there:

> waiting time per turn ≈ (calculating goroutines / cores) × 10 ms

With 64 on 4 cores, that's 160 ms. And *per turn* means: whenever a request goes to sleep in between, for example because it reads from the network, it stands at the back again afterwards. A request over HTTP needs two or three turns.

`mixlab` sends 400 requests per second to a server with 4 cores, and lets reports be calculated in the same process:

| | Request p50 | **p99** | p99 of waiting for a P | Reports |
|---|---:|---:|---:|---:|
| No reports | 2.0 ms | **3.0 ms** | 0.8 ms | – |
| 4 at the same time | 8.9 ms | **23 ms** | 15 ms | 15.5/s |
| 16 at the same time | 64 ms | **127 ms** | 117 ms | 15.3/s |
| 64 at the same time | 308 ms | **499 ms** | 470 ms | 15.8/s |

The last column shows that the reports don't gain anything from being many: four cores finish 15 to 16 per second, however many are waiting.

The fourth column is the most important one in this chapter. It's a metric that Go has built in: `/sched/latencies:seconds`, a histogram of how long goroutines were ready to run but had no processor. **If this value is high, neither the database nor a lock is to blame.** It belongs on every dashboard of a Go service, and it's missing on nearly all of them.

Why don't you see it anywhere else?

- *CPU profile*: shows the reports, but not that somebody is waiting for them.
- *Block and mutex profile*: only record waiting for channels and locks, not waiting for a processor.
- *CPU utilization*: 100%. That could also be a well-used server.
- *Trace of the request*: gaps between the spans, without a name.

## Five remedies

| 64 reports are waiting, and … | Request p99 | Wait for a P | Reports |
|---|---:|---:|---:|
| … all are calculated at once | 499 ms | 470 ms | 15.8/s |
| … one at a time | **2.5 ms** | 1.3 ms | 4.9/s |
| … three at a time | **6.0 ms** | 1.6 ms | 13.3/s |
| … each calls `runtime.Gosched` every 0.2 ms | 22 ms | 11 ms | 15.3/s |
| … in a process of their own, with low priority | **2.5 ms** | 0.3 ms | 17.3/s |

**Limit how many calculate at once.** A semaphore with fewer places than cores, and there's always a free processor for the requests. It's one line, and it's almost always the right first measure. The table also shows its price: with three places instead of four, 13.3 instead of 15.8 reports per second.


```go
var heavy = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)-1))

heavy <- struct{}{}
defer func() { <-heavy }()
```

It belongs to *all* calculations that can take longer than a few milliseconds: reports, compressing, hashing passwords, images, large JSON documents. The limit is common to all of them, or it isn't one.

**`Gosched` helps less than you'd hope.** The report voluntarily goes to the back after 0.2 instead of 10 ms. But there are still 64 in the queue, and the request waits for its turn after each of its pauses. Also, someone has to write the call into every loop, including those in libraries.

**A process of its own** leaves the decision to the kernel. It knows priorities (`nice`, CPU weights of cgroups), which Go doesn't have at all: *all goroutines are equal*. The requests don't notice anything, and the reports still use everything that's left over. The price is one more program to operate. If the heavy work is a large share of the whole, that's the clean solution.

**More cores** help with 4 reports, and not with 64. As long as there are more of them than cores, the queue remains.

## Many tiny jobs

The opposite mistake. A calculation should become faster by using several goroutines. The jobs are tiny, 44 ns each, and there are a million of them. 16 threads on 8 cores:

| | Time | Speed-up |
|---|---:|---:|
| One goroutine, a loop | 44 ms | 1.0 |
| One goroutine for each job | 208 ms | **0.2** |
| 16 workers, one job per message in a channel | 132 ms | **0.3** |
| 16 workers, a common counter, 1 job at a time | 14 ms | 3.1 |
| … 10 at a time | 4.2 ms | **10.4** |
| … 1,000 at a time | 4.9 ms | 9.0 |
| … 250,000 at a time | 13 ms | 3.3 |

A goroutine costs about 200 ns here and a message through a contended channel over 100, and the job itself only 44. So the workers are mainly busy with collecting work.

**Hand out portions.** From the table: ten jobs per portion already reach the maximum, if fetching costs only one atomic addition. (It's more than 8, because each core runs two threads.) With a channel, it takes more. A good rule of thumb is **[Approximation]** 10 to 100 µs of work per portion: then handing it out no longer matters.

**But not too large.** With four portions of 250,000, only four of the 16 workers have anything to do. Portions that are too large also mean that all wait for the last one, if some jobs take longer. That's why there should be many more portions than workers.

```go
var next atomic.Int64
for range runtime.GOMAXPROCS(0) {
    wg.Go(func() {
        for {
            from := int(next.Add(size)) - size
            if from >= len(jobs) {
                return
            }
            for _, j := range jobs[from:min(from+size, len(jobs))] {
                do(j)
            }
        }
    })
}
```

In a server, ask first whether you want this at all. If all cores are busy with requests, dividing up a request brings nothing. It only makes it take several places in the queue at the same time.

## And if it is a lock

[Module 05](../05-go-concurrency/06-lock-scope-and-contention.md) treated shorter sections, sharding and `singleflight`, and [Module 04](../04-go-runtime/07-sync-internals.md) what happens inside a `Mutex`. Here, only the way to find out:

| Observation | It waits for | Look at | Then |
|---|---|---|---|
| CPU at 100%, `/sched/latencies` high | a processor | CPU profile | reduce, limit, move elsewhere |
| CPU low, `/sync/mutex/wait/total:seconds` rises | a lock | **mutex profile** | shorter section, sharding, no lock |
| CPU low, many goroutines in `chan receive`, `select` | a channel, a pool, a semaphore | goroutine profile, statistics of the pool | size of the pool, or shorter use |
| CPU low, goroutines in `IO wait` | somebody else | trace of the request | [Chapter 9](./09-round-trips.md) |
| CPU high in `futex`, `lock2`, `findRunnable` | falling asleep and waking up | number of tiny messages | larger portions |

Three things about the mutex profile that often lead to misunderstandings. **[Implementation detail]**

- It's off. `runtime.SetMutexProfileFraction(100)` records every hundredth case, and that can stay on in production.
- It shows the stack of whoever **releases** the lock, and not of those who are waiting. That's what you want: the culprit is whoever holds it for too long.
- The time is the sum over *all* waiting goroutines. 100 goroutines that each wait for 10 ms make one second. It can therefore be larger than the duration of the recording.

And before you start: divide this sum by the number of requests. 40 s of waiting in an hour sounds terrible. With 4 million requests, it's 10 µs for each.

### How many goroutines are too many?

A sleeping goroutine costs memory: from about 2.5 KB, and often 10 to 20 KB with the buffers of a connection. The collector looks through its stack in every cycle. 100,000 sleeping ones are normal for a server with many connections.

A goroutine that *could run* costs waiting time, for everybody. That's why the total number says little. **[Implementation detail]** Since Go 1.26, there are separate metrics by state: `/sched/goroutines/runnable:goroutines`, `…/running`, `…/waiting`. If `runnable` is constantly larger than the number of cores, you have the queue from this chapter.

## What breaks this design?

- **The limit is per instance, and the work isn't.** Ten instances with three places each calculate 30 reports. If they all ask the same database, that's where the queue is now.
- **The queue in front of the semaphore grows.** 64 reports are waiting, and soon it will be 6,400. You need an upper limit and a "no" ([Module 10](../10-scalability/10-admission-control.md)).
- **The request itself is the long calculation.** One customer with a hundred times as much data as all the others. Then a limit protects the others from them, and they need a different repair.
- **The container has fewer cores than you think.** With a CPU limit, the kernel stops the *whole* process once its share is used up. Go has taken the limit into account since 1.25 ([Module 04](../04-go-runtime/05-scheduler.md#gomaxprocs-in-containers)), if it isn't fractional and nobody has set `GOMAXPROCS` by hand.
- **C code and system calls.** While they're running, they can't be interrupted by Go.

## Experiment

```bash
cd projects/labs
go run ./16-performance/mixlab      # 50 seconds, no server needed
```

1. Calculate the expected p50 for 32 reports, then add the row.
2. Use a limit of 4 on 4 cores. Is that closer to 3 or to "all"? Explain the jump.
3. Let the tiny jobs take 440 instead of 44 ns. At which portion size is the maximum reached now?
4. Record an execution trace during "16 reports" and open it with `go tool trace`. Find a request, and measure how long it's *runnable* and how long *running*.

## Exercises

1. **Calculation.** 8 cores, 40 image conversions of 300 ms each are running, and requests need two turns. What's the approximate latency of a request? What is it with a limit of 6?
2. **Code review.** `for _, item := range items { wg.Go(func() { results <- hash(item) }) }`, with 50,000 items of 100 bytes. Name two problems and write a better version.
3. **Debugging.** The p99 rises every day at 9:00 for ten minutes. The CPU goes from 30 to 60%, the pool has free connections. Which *one* metric do you look at first, and which two hypotheses does it separate?
4. **Decision.** Hashing passwords takes 80 ms of CPU per login. On Monday morning, 200 people per second log in. The service has 8 cores. Calculate, and design.

## Common misconceptions

- **"Goroutines are cheap."** They're cheap while they sleep.
- **"No lock, so no contention."** The processor is a shared resource too.
- **"In the background" means that it doesn't disturb.** Go has no background. All goroutines have the same priority.
- **"Parallel is faster."** With 44 ns per job: five times slower.

## Interview perspective

"The latency of your Go service rises, although it hardly does more than before. No lock, no slow database." Someone who mentions the *scheduler latency* here has operated Go services before. Describe the mechanism in two sentences (queue, 10 ms per turn), name the metric, and suggest a limit below the number of cores as the first measure. If they ask about goroutine priorities: there are none, and that's why a separate process can be the right answer.

## Solution to the prediction

64 goroutines on 4 cores are 16 rounds, with 10 ms each: about 160 ms for one turn. A request over HTTP needs two or three, and the measured median is 308 ms.

A channel with one job per message isn't faster, but **three times slower**: 132 instead of 44 ms. The work was smaller than the handing over.

## Summary

In front of the processor, there's a queue, and Go serves it fairly: a request of 1 ms waits behind everybody who's calculating, 10 ms for each. You recognize it by `/sched/latencies:seconds`, and in no profile. The best measure is a limit for heavy work, below the number of cores. For strict separation, you need a process of its own, because goroutines have no priorities. If you divide up work, hand out portions of 10 to 100 µs. For locks, there's the mutex profile, and it shows who releases, not who waits.

## Further reading

- [Package `runtime/metrics`](https://pkg.go.dev/runtime/metrics) — Go (type: documentation). The list of all metrics. Read those that begin with `/sched/`.
- [Go's work-stealing scheduler](https://rakyll.org/scheduler/) — Jaana Dogan (type: article). How a P looks for work when its own queue is empty.
- [Scheduling Multithreaded Computations by Work Stealing](https://doi.org/10.1145/324133.324234) — Robert Blumofe and Charles Leiserson (type: paper). Why the approach works, and why the size of the portions matters.
