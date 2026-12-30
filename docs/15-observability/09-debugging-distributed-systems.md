---
title: "Four hours, five theories, and one slow instance"
sidebar_label: Debugging distributed systems
description: "A method for finding the cause in a system of many services: from the symptom to the subsystem to the mechanism, with questions that each rule out half. One incident solved step by step with real metrics and traces, three more for you, and tools for looking inside a process."
---

# Four hours, five theories, and one slow instance

*This story is constructed. The numbers are measured below.*

The p99 of orders jumps from 90 to 770 ms. Ten minutes later, there are eight people in a call. The database team checks its queries. The payments team suspects the bank. Somebody remembers a similar case and restarts the cache. Somebody else is reading logs. After four hours, a new colleague asks a question: "Is it slow on both instances?"

It isn't. One of two instances is slow, and the other one is fine. This one question would have ruled out the database, the bank and the cache at once, because both instances use them.

Nobody in the call lacked knowledge. They lacked an order in which to ask.

:::tip[Predict first]
The p50 is unchanged, the p99 is eight times as high, and there are no errors. What does that tell you about the fault, before you've opened a single trace? And: one of two instances delays 30% of its requests by 700 ms. What do p50, p99 and the average of the *whole* service show?
:::

## From the symptom to the subsystem to the mechanism

Three questions, in this order. For each of them, there's a signal that answers it best:

| | Question | Answered by |
|---|---|---|
| **1. Symptom** | Who is affected, since when, how badly? | metrics |
| **2. Subsystem** | *Where* does it happen? | metrics by dimension, then a trace |
| **3. Mechanism** | *Why* does it happen there? | profiles, execution traces, logs with fields, the code |

The usual mistake is to begin with the third one. "It's surely the database" is a mechanism without a place. It can be right, and then you're a hero. On average, it costs hours.

The rules that keep a search short:

1. **Write the symptom down as a sentence with numbers.** "p99 of `POST /buy` rose from 90 to 770 ms at 14:20, p50 and errors unchanged." This alone excludes a lot. If everything were slow, the p50 would have moved.
2. **What changed at that time?** Deployment, configuration, flag, traffic, a certificate, a job. Most incidents begin with a change, so look at the marks in the dashboard first.
3. **If you can undo the change, do it now.** Limiting the damage comes before understanding. Save the evidence first (a trace, a profile, a goroutine dump), because it's gone after a restart.
4. **Choose the question that excludes most.** Not the one that you know how to answer.
5. **Before each step, say what you expect.** "If it's the pool, then the waiting time must have risen." If it hasn't, the theory is dead, and that's progress. Write it down, so that nobody examines it again.

### Two ways of halving

**By dimension.** The same metric, split up: by instance, route, client, version, region. Is it the same everywhere, or does one value stand out? If it's one instance, it's not a shared resource. If it's one client, it's probably what they send. If it's everywhere, it's something that all share.

**By path.** A request passes through several services. For each one, compare what the *caller* measures with what the *called* service measures:

- Both slow: go one step further down.
- Caller slow, called fast: it's lost in between (pool, network, queue).
- All calls fast, but the service itself slow: it's inside this service.

## One incident, step by step

`shoplab` is a small shop with five services, real metrics, traces and logs. After 30 seconds, something goes wrong. Here's incident 1. **The other three are yours, further down.**

**Symptom.** Orders per second: unchanged at 38. Errors: 0. p50: 50 → 52 ms. p99: **91 → 769 ms**. So most are fine, and some are very slow. That speaks against anything that every request needs in the same way.

**By path.** The p99 of the calls that `orders` makes: to `stock` 14 → 14 ms, to `payments` 77 → 75 ms. Unchanged. So the time is spent inside `orders`.

**By dimension.** p99 of `POST /orders` by instance:

| Instance | Before | During |
|---|---:|---:|
| `:52202` | 94 ms | 97 ms |
| `:52203` | 90 ms | **770 ms** |

Now you know the place, after three charts and without a theory. What's more, you could take the instance out of the load balancer *now*, and the customers would be fine.

**An example.** In the panel with the latency, there are points above 700 ms. Those are the [exemplars](./06-sampling.md#exemplars-from-the-number-to-the-example), each with a trace ID. One click:

```text
  start   length
    0.0    776.1  gateway   POST /buy
    0.3    775.3  orders    POST /orders          instance :52203
  701.1      8.5  orders      db insert order     ← nothing at all before that
  709.7      6.7  orders      call stock
  716.4     59.1  orders      call payments
```

A **gap** of 700 ms at the beginning, without a child. All that comes after it is as fast as always. The trace can't say more, because nobody made a span there.

**Mechanism.** What's left are the things without a span: waiting for a lock, for a pool, for the garbage collector, a loop. From here on, you need a view into the process.

## Looking inside the process

A trace shows *that* `orders` waited, and the runtime knows *what for*. In Go, there are four tools. If the program offers them (on a port that's only reachable from inside), none of them needs a restart:

| Tool | Answers | Take it when |
|---|---|---|
| Goroutine dump, `/debug/pprof/goroutine?debug=2` | Where is everybody standing *right now*? | it's hanging at this moment |
| CPU profile | What is it calculating? | the processor is busy |
| Block and mutex profile | What is being waited for, in total? | contention over a longer time (has to be switched on) |
| Execution trace | What happened to *this* goroutine, in which order? | single requests are slow, and the reason is unclear |

### The flight recorder

The execution trace is the most precise, and it had an unpleasant property: you had to start it *before* the slow request. Since Go 1.25, there's a **flight recorder**. It constantly keeps the last seconds in memory, and when something bad has happened, the program saves them:

```go
fr := trace.NewFlightRecorder(trace.FlightRecorderConfig{
    MinAge: 2 * time.Second, MaxBytes: 16 << 20})
fr.Start()
// …at the end of a request:
if time.Since(began) > 500*time.Millisecond {
    // the past two seconds, with the slow request in them
    once.Do(func() { fr.WriteTo(file) })
}
```

`flightlab` does this. Of 2,000 requests, 59 are slow, and nobody knows why. The first one, `r-670`, took 120 ms and triggers a snapshot of 0.1 MB. It contains:

```text
waited for a mutex, most often:    main.(*store).get (49 times)
whose Unlock ended the waiting:    main.(*store).rebuild
```

The second line is the answer: a function that rebuilds the price list from time to time holds the lock for 120 ms. No span, no metric and no log line would have said this. With `go tool trace`, you can see it as a picture, with one line per goroutine.

The recorder costs little. In two runs with requests of about 16 µs, it was 0.2 and 0.5 µs per request (1 and 3%), less than the difference between two rounds without it. Only one recorder can be active per process (**[Implementation detail]**, Go 1.26). Limit the snapshots, for example to one every ten minutes: during an incident, *every* request is slow.

### Who is using the processor?

A CPU profile says which *functions* are expensive. Often the question is: for *which customer*? Labels answer it:

```go
pprof.Do(ctx, pprof.Labels("customer", id, "route", route),
    func(ctx context.Context) { handle(ctx) })
```

In the lab, three customers send the same number of requests. The profile by label: `c-871` 1.85 s (**91%**), the other two 90 ms each. In a metric, you would have needed one series per customer for this, and here it costs one label.

**[Common practice]** Collect a CPU profile from every instance all the time, for example 10 seconds per minute, and store it (**continuous profiling**). Then you can ask *afterwards*: what was different at 14:20 from 13:20, or in version 1.42 compared with 1.41? Google described this in 2010 for its whole data centers, with a negligible overhead. Today there are ready-made systems for it, and OpenTelemetry is adding profiles as a further signal.

## Three incidents for you

Start the stack and the shop, and open the dashboard (address in the output). Write down for each: the symptom as a sentence, what you ruled out with which question, the place, the mechanism, and what you'd do first.

```bash
cd projects/labs/15-observability && docker compose up -d --wait && cd ..
go run ./15-observability/shoplab -incident 2      # then 3, then 4
```

The logs are JSON, and their path is in the output. For example, all lines of one trace:

```bash
jq -c 'select(.trace_id == "92aaa3746c8646c5fa92db7b56f00999")' shop.log
```

Give yourself 15 minutes each. Only then open the solution. Don't read `incidents.go` before.

<details>
<summary>Incident 2: solution</summary>

**Symptom.** No errors. p50 51 → 63 ms, p99 86 → 410 ms. Both instances of `orders` are equally affected (411 and 407), so it's not a sick instance.

**The trap.** The p99 of the calls to `stock` is unchanged, 14 ms. So `stock` is healthy, and many stop looking there. But the panel *Do calls fail or repeat?* shows the **number** of calls: to `stock` 38 → **135 per second**, with the same number of orders. Every single call is fast, and there are too many of them.

**The example.** The slowest trace has 187 spans instead of 13: a staircase of 59 calls to `stock`, one after the other. The span of `orders` has `order.items = 59` and that of the gateway `client.name = partner-api`.

**Mechanism.** One call per item instead of one per order (N+1). Whoever orders three items hardly notices it. In the log, it can be counted:

```bash
jq -r 'select(.service=="stock") | .order' shop.log \
  | sort | uniq -c | sort -rn | head -3
#   59 o-002380
```

**First action:** roll back the version. **Afterwards:** a call for the whole list, and a metric "calls per order", since the ratio of two counters would have shown it at once.

</details>

<details>
<summary>Incident 3: solution</summary>

**Symptom.** No errors at the gateway. p50 unchanged (50 → 51 ms), p99 94 → **907 ms**, both instances alike. The average doubled, from 53 to 117 ms.

**By path.** Calls from `orders` to `payments`: p99 77 → 831 ms. And in the panel with the calls, there's a new line: `payments timeout`, 3.3 per second, 8% of the calls.

**The example.** Two calls to `payments` in the same trace. The first ends with an error after exactly **800.2 ms**, and the second succeeds after 98 ms. A round number like this is almost always a timeout.

**Mechanism.** `payments` doesn't answer 8% of the requests at all. The retry hides it: the customer gets their order, only 800 ms later. That's why the error rate of the shop is 0.

**What else you should ask:** was the money taken by the first attempt? The trace doesn't answer that, and with a payment, it's the most important question of the incident ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md) on retries and idempotency).

**First action:** ask the payments team, with a trace ID, and check for double charges. A shorter timeout reduces the damage (normal calls take 77 ms at p99). **The alert** would have to be on the attempts, and not on the result.

</details>

<details>
<summary>Incident 4: solution</summary>

**Symptom.** Everything over HTTP is as fast as before (p99 99 → 93 ms), no errors. Only one panel moves: the age of the mails, from 0 to 22 s in less than 40 seconds, and rising steadily. 879 mails are waiting.

**Place.** The mailer. Each of its traces shows a long span, `smtp greeting`, 60 ms instead of 4 for the whole mail.

**Mechanism.** Arrival rate against service rate. 40 mails per second arrive, and one mail at a time takes 64 ms: about 16 per second. The queue grows by 24 per second, without end. It's the arithmetic of [Module 01](../01-engineering-foundations/04-littles-law-and-queues.md).

**First action:** more mails in parallel. At 40 × 0.064 = 2.6, at least three, better six. That's possible because waiting for a mail server costs no CPU. Customers are only affected later, so it's no reason to wake anybody up as long as the age stays below what was promised.

**The lesson:** no HTTP dashboard shows this. Each asynchronous path needs its own symptom, and that's the age, not the length.

</details>

## Correlation, and what it doesn't prove

With enough charts, there's always one that rises at the same time. During an incident, *many* things change: more goroutines, more memory, more retries, longer queues. Most of them are consequences. Three tests:

- **Time.** What moved *first*? With a resolution of 15 seconds, that's often undecidable, but the events in the traces and logs have milliseconds.
- **Dose.** Does the effect grow with the assumed cause? With instances that are affected to different degrees, do both agree?
- **Intervention.** Change only the assumed cause. If the symptom doesn't disappear, it wasn't the cause (or not the only one).

And one trap that belongs to observability itself: **what's missing doesn't stand out.** The instance that crashed no longer sends slow values. The requests that didn't get through the load balancer aren't in any trace. After each explanation, ask: would I see it if it were otherwise?

## What breaks this method?

- **Several causes at once.** Large outages rarely have one cause. If your explanation covers 60% of the effect, it's not finished.
- **Without a comparison, no search.** "The p99 of `stock` is 14 ms." Is that a lot? Without yesterday next to it, nobody can say. Keep the normal state visible.
- **The tool fails together with the system.** If metrics, login and chat run in the same cluster, they're gone when you need them.
- **Too many people.** One person leads the search and records what's been ruled out, and the others take on individual questions. How to organize that is part of [Module 17](../17-reliability/11-incidents.md#who-does-what).

## Experiment

The three incidents above are the main part. In addition:

```bash
cd projects/labs
go run ./15-observability/flightlab      # 15 seconds, no server needed
```

1. Open the snapshot with `go tool trace` and find `rebuild` in the picture. How long does it hold the lock, and how many goroutines are waiting at the end?
2. Invent a fifth incident in `incidents.go`, in which *two* services have to be compared. Give it to a colleague. Which question do they ask first?
3. Put the flight recorder into `shoplab` and start incident 1. Does the snapshot show the 700 ms? What does it say about the cause?

## Exercises

1. **Method.** p99 of the search rose from 200 to 900 ms, p50 from 80 to 85. Four data centers, 60 instances, 3 versions. Write down your first five questions, in order, and for each what's excluded by "yes" and by "no".
2. **Debugging.** The caller measures 400 ms, the called service 12 ms, and the ping between the machines is 0.4 ms. List four explanations, and for each the signal that confirms it.
3. **Reasoning.** An error rate of 8% per attempt and one retry. Which error rate does the customer see, if attempts fail independently? Which one if the same request always fails? How does the metric tell you which case you have?
4. **Design.** Which data should a service save *automatically* before it's restarted because of a failed health check? Where to, and how do you prevent it from delaying the restart?

## Common misconceptions

- **"An experienced engineer sees it immediately."** They ask the excluding questions faster.
- **"First the logs."** Logs are the largest amount of data with the weakest structure. They come third, when you know where to look.
- **"No errors, so it's no incident."** Incidents 1 to 4 have no failed order.
- **"The trace shows a gap, so tracing is incomplete."** The gap is the finding.

## Interview perspective

"The service is slow. What do you do?" It's the most frequent practical question, and it's about the order. Ask back first: slow for whom, since when, p50 or p99, and what was changed? Then halve: by dimension and by path. Say aloud what each answer *excludes*. Mention limiting the damage before finding the cause. Interviewers often have a hidden mechanism in mind (pool, garbage collector, N+1, a hot partition), and the candidates who go through symptom, place and mechanism find it reliably, while those who list mechanisms are guessing.

## Solution to the prediction

An unchanged p50 with a high p99 means: a *part* of the requests is affected. So look for what this part has in common (an instance, a client, a type of request), and not for something that affects everybody.

If one of two instances delays 30% of its requests, that's 15% of all. The p50 hardly moves (50 → 52 ms), the p99 shows the full delay (91 → 769 ms), and the average rises from 53 to 171 ms, although no request took 171 ms.

## Summary

Search from the symptom to the place to the mechanism, and not the other way round. State the symptom with numbers, look for the change, limit the damage, and then choose the questions that exclude the most: by dimension and along the path. Metrics tell you where to look, an exemplar takes you to an example, and the trace shows its shape. What it leaves as a gap is explained by tools inside the process: goroutine dumps, profiles with labels, and the flight recorder that has already recorded the slow request. A coincidence in time is a theory. It becomes a cause when you change it and the symptom disappears.

## Further reading

- [Effective troubleshooting](https://sre.google/sre-book/effective-troubleshooting/) — Site Reliability Engineering, Google (type: book). The same method with an example from practice, and a section on negative results.
- [Flight recorder in Go 1.25](https://go.dev/blog/flight-recorder) — The Go Blog (type: article). A slow request, solved with a snapshot, with pictures.
- [Diagnostics](https://go.dev/doc/diagnostics) — Go (type: documentation). Which tool answers which question, and which of them influence each other.
- [Google-Wide Profiling](https://research.google/pubs/google-wide-profiling-a-continuous-profiling-infrastructure-for-data-centers/) — Ren et al. (type: paper). Profiles of everything, all the time, and what you can do with them.
