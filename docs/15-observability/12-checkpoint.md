---
title: "Checkpoint: everybody is fast, and the bookings are slow"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 15: judge eight observations, find out from metrics, traces, logs and stacks why bookings are slow although every service is fast, repair five alert rules, cut a bill by four fifths, and make six decisions."
---

# Checkpoint: everybody is fast, and the bookings are slow

Set aside 130 minutes. Part A is about single observations, Part B is an incident in a railway company, Part C about alerts, Part D about costs, and Part E a set of short decisions. Write down your answers before you open a solution.

:::warning[Attempt first]
Two sentences are forbidden in your answers: "add more monitoring" and "look at the logs". Say which signal, with which field, and what you expect to see there.
:::

The numbers in the tables and in the first trace of Part B come from a run with real HTTP servers. Times of day, names, log lines and the other parts are constructed.

## Part A: eight observations (25 minutes)

For each: is it a **fault in the system**, a **fault in the measurement**, or **normal**? How does it come about, and what would you look at next?

1. The p99 of an API has been exactly 10.0 s for an hour, as a perfectly horizontal line.
2. An alert on `increase(payment_errors_total{reason="currency"}[5m]) > 0` stayed silent. The counter shows 3.
3. After every deployment, the chart "orders per second" shows a peak of three million for a minute. It uses `rate()` over the recording rule `sum(orders_total)`.
4. In a trace, the server span in `stock` begins 3 ms *before* the client span in `orders` that called it.
5. The trace tool says 11% errors, and the metrics say 0.2%.
6. All charts of the service `search` look healthy. For three minutes, their lines have been completely horizontal.
7. Since yesterday, 45% of all traces have begun in `payments`, without a parent. `payments` wasn't deployed.
8. The p99 of a route with 30 requests per minute jumps between 150 and 700 ms. The p50 stands still.

<details>
<summary>Solution to Part A</summary>

1. **Fault in the measurement, and probably also in the system.** The highest finite bound of the histogram is 10 s, and `histogram_quantile` returns this bound for everything above. So more than 1% take *longer than 10 s*, and nobody knows how long. Next: the count above the last bound, and the trace of an example ([Chapter 4](./04-histograms.md)).
2. **Fault in the measurement.** The series was created by the first error and began with a value above 0. `increase` only sees differences between samples. The program has to create the label value with 0 at the start ([Chapter 3](./03-metrics-and-cardinality.md#1-born-with-the-first-error)).
3. **Fault in the measurement.** When an instance restarts, the *sum* falls, and `rate` takes this for a restart of a counter with a huge value. First `rate`, then `sum` ([Chapter 3](./03-metrics-and-cardinality.md#3-first-add-then-calculate)).
4. **Normal.** Two machines, two clocks. 3 ms are an ordinary deviation. The order is given by the parent ID, and not by the times. It only becomes a problem if somebody calculates "network time" from such differences.
5. **Normal, if it's tail sampling**: all errors are kept, and few of the others. Without weights, the ratio is meaningless ([Chapter 6](./06-sampling.md#calculating-with-a-sample)). Next: do the kept traces carry their probability?
6. **Fault in the measurement, and nobody knows about the system.** Real lines tremble. Horizontal ones are old values: probably the scrape is being refused, for example because of `sample_limit` after a new label. Next: `up{job="search"}` and `scrape_samples_scraped`. In two more minutes, the lines will end ([Chapter 3](./03-metrics-and-cardinality.md#a-limit-and-what-it-does)).
7. **Fault in the measurement.** The connection between caller and `payments` is broken. Candidates: a caller was deployed with a client that has no instrumentation; a new proxy drops the header `traceparent`; or a second collector for tail sampling was added, and the spans of a trace go to different ones. To tell them apart: does the caller have a client span for this call at the same time, with a *different* trace ID? Then it's one of the first two ([Chapter 5](./05-tracing.md#six-ways-to-break-it)).
8. **Normal.** With 30 values, the p99 is simply the slowest request. A larger window, or a lower percentile ([Chapter 4](./04-histograms.md#how-many-requests-does-a-p99-need)).

</details>

## Part B: everybody is fast (45 minutes)

A railway company. `booking` (four instances) takes bookings. For each, it asks `seats` for free seats and then calls the payment service. `booking` also passes on **passenger lists** from `seats` to the tablets of the train crews.

Since about 08:57, customers have been complaining that booking "hangs". At 09:30, three teams are in a call:

> **seats:** We're at 15 ms, as always. The database is bored. It's not us.
>
> **booking:** Our CPU is at 12%, no garbage collection worth mentioning, no errors. We're only waiting for `seats`.
>
> **network:** Not a single lost packet, 0.4 ms between the machines.
>
> **booking:** `seats` was deployed at 09:05. Please roll that back.

**1. Metrics**, all instances together:

| | | Per second | p50 | p99 | Over 300 ms |
|---|---|---:|---:|---:|---:|
| `booking` `POST /bookings` | 08:30 | 239 | 56 ms | 58 ms | 0% |
| | 09:30 | 240 | **299 ms** | **1,148 ms** | **50%** |
| `booking` `GET /lists/{train}` | 08:30 | 0.4 | 8.5 s | 8.5 s | 100% |
| | 09:30 | 9.1 | 8.6 s | 9.4 s | 100% |
| `seats` `GET /seats/{train}` | 08:30 | 239 | 15 ms | 16 ms | 0% |
| | 09:30 | 240 | 15 ms | 16 ms | 0% |
| `seats` `GET /lists/{train}` | 08:30 | 0.4 | 256 ms | 957 ms | 33% |
| | 09:30 | 9.0 | 180 ms | 4,979 ms | 37% |

Failed bookings: 0, before and during. All four instances of `booking` look about the same.

**2. A slow booking**

```text
 start    length
     0     1,304 ms   booking   POST /bookings          client.name=web
     0     1,264 ms   booking     HTTP GET  → seats
 1,248        15 ms   seats         GET /seats/{train}
 1,264        40 ms   booking     charge
```

**3. Another trace**, kept by the rule "slow ones"

```text
 start    length
     0     8,601 ms   booking   GET /lists/{train}
                                  client.name=crew-app  client.version=5.0
     1     8,600 ms   booking     HTTP GET  → seats
                                    http.response.body.size=3145728
     2       180 ms   seats         GET /lists/{train}
```

**4. Changes of the day**

```text
08:55  crew-app 5.0   rollout to 50% of the tablets
                       ("list is there at once when the train departs")
09:05  seats   3.12   new index for seat maps
```

**5. Goroutines** in one instance of `booking` at 09:30, the two largest groups:

```text
30 @ [select]
     net/http.(*Transport).getConn
     net/http.(*Transport).roundTrip
     …
     booking.(*Server).createBooking

20 @ [IO wait]
     internal/poll.(*FD).Write
     net/http.(*response).Write
     io.Copy
     booking.(*Server).trainList
```

**6. From the code** of `booking`

```go
// One client for all calls to seats. The limit protects seats from us.
var seats = &http.Client{Transport: otelhttp.NewTransport(&http.Transport{
	MaxConnsPerHost: 20, MaxIdleConnsPerHost: 20,
})}

func (s *Server) trainList(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequestWithContext(r.Context(), "GET",
		s.seatsURL+r.URL.Path, nil)
	resp, err := seats.Do(req)
	if err != nil { http.Error(w, "seats", http.StatusBadGateway); return }
	defer resp.Body.Close()
	io.Copy(w, resp.Body)
}
```

**Questions**

1. Write the symptom as one sentence with numbers. What can you rule out from it at once?
2. Everybody in the call is telling the truth. For each of the three teams: what does their number *not* contain?
3. In the first trace, where are the 1,248 ms? Why is there no span for it?
4. Explain the mechanism from beginning to end. Which evidence proves which step?
5. `seats` says that a list takes 180 ms, and `booking` says 8.6 s. How can both be right? Which of the two numbers matters here?
6. Calculate how many connections all the bookings together need, and how many the lists. On average, 73.9 of 80 connections are in use. Why is it so slow, although 6 are free on average?
7. What do you say about the request to roll back `seats`? What do you do first instead?
8. Judge four repairs, also for the day on which *all* tablets have version 5.0:
   - (a) 40 connections instead of 20
   - (b) a client with its own pool for the lists
   - (c) read the list completely into memory, then send it
   - (d) the tablet gets a short-lived link and downloads the list directly from a file store
9. Which *one* metric would have shown the cause within a minute? With which labels? And which alert would have reported the *symptom*? Write its rule. The promise: 99% of all bookings under 300 ms in 30 days.

<details>
<summary>Solution to Part B</summary>

**1.** "Since 08:57, half of all bookings have taken over 300 ms (before: none), p50 56 → 299 ms, p99 58 → 1,148 ms, equally on all instances, no errors, same traffic." From this: it's not a single instance, not more customers, and not a rare special case. Something that *all* bookings share.

**2.**

- **seats** measures from the start of the handler. What a request waits for *before* it arrives isn't in it.
- **booking** looks at CPU and errors. Waiting uses no CPU and isn't an error. The sentence "we're only waiting for `seats`" is a wrong conclusion from the client span: it's waiting for a *connection to* `seats`.
- **network** measures packets that are being sent. These requests haven't been sent yet.

**3.** They lie between the start of the client span and the start of the server span: a request that exists but hasn't left. `otelhttp` begins its span before `Transport` looks for a connection, and there's no separate span for the search. The stacks show it: 30 goroutines stand in `getConn`.

**4.**

| Step | Evidence |
|---|---|
| Version 5.0 loads the list by itself at each departure, instead of when somebody opens it | 0.4 → 9.1 lists per second; `client.version=5.0`; 08:55, two minutes before the first complaint |
| A list is 3 MB, and the tablet in the train takes 8.6 s for it | second trace |
| `io.Copy` reads from `seats` only as fast as it can write to the tablet. Until then, the connection to `seats` is occupied | 20 goroutines in `trainList`, in the state `IO wait`, in **Write** |
| 20 of 20 connections of this instance are in use by lists | `MaxConnsPerHost: 20`, and the number 20 in the dump |
| Bookings use the same client, so they wait for a free connection | 30 goroutines in `getConn` below `createBooking` |

So a slow reader in a train slows down customers who have nothing to do with it. These are [slow requests in the same queue as fast ones](../10-scalability/01-queueing-for-engineers.md), and the shared thing is the pool.

**5.** They have different clocks. The handler of `seats` is finished when it has written the last byte *into the socket*. Then the data is in buffers of the kernel, on both sides. For `booking`, the request is over when the tablet has everything. For the pool, only one thing counts: how long is the connection *occupied*? That's close to `booking`'s number. The 180 ms are the reason why the team of `seats` didn't mention the lists at all.

(The p99 of 5 s at `seats` is a hint, though: when the buffers are full, the handler has to wait too.)

**6.** Little's law. Bookings: 240 × 0.015 s = **3.6** connections. Lists: 73.9 − 3.6 = 70.3, so with 9.1 per second, each occupies one for 7.7 s. (A little less than 8.6 s, because the last part comes from the buffers.) 3% of the requests use 95% of the connections.

Two reasons why it's slow with 6 free ones on average. The average is over all instances and over time: when one instance has 20 lists at the moment, *every* booking there waits, although another has 5 free. And at 92% utilization, waiting times are long in any case, especially if single customers occupy a place for 7.7 s ([Module 01](../01-engineering-foundations/04-littles-law-and-queues.md)). A booking doesn't wait for another booking of 15 ms. It waits until one of the 20 lists is finished.

**7.** The problem began before 09:05, and its handler is as fast as before. So a rollback changes nothing and costs time. Say it in this order: "Started at 08:57, `seats` deployed at 09:05, so it can't be the cause."

First: **stop the rollout of `crew-app` 5.0** or switch off the automatic download. If this takes long, because tablets update slowly: limit the lists in `booking`, for example to 5 at once per instance, and refuse the others with 503. The crew can load a list by hand, and customers can book.

**8.** During the incident, (a), (b) and (c) all repair it in the lab: p99 back to 57 ms. The differences show later.

| | Now | With 18.2 lists per second | |
|---|---|---|---|
| (a) | 74 of 160 connections | 18.2 × 7.7 + 3.6 = 144 of 160, so 90% | the same incident, at a later date |
| (b) | bookings are independent | the lists need 140 connections and have 80: they wait, and time out. **Bookings are still fast** | the right separation (bulkhead). Needs a limit for waiting |
| (c) | the connection is free at once | 18.2 × 8.6 s × 3 MB = 470 MB in all instances | works, but only with a limit for the number at once. Otherwise you've exchanged connections for memory |
| (d) | `booking` is no longer involved | the same | the best in the long run: a service that takes bookings shouldn't be a pipe for files. Needs protection of personal data in the link |

So: (b) this week, with a limit, and (d) afterwards.

**9.** **The cause**: the waiting time for a connection as a counter or histogram, `http_client_connection_wait_seconds{target="seats"}`, per instance. In Go, `httptrace.ClientTrace` delivers it (`GetConn`, `GotConn`). The number of connections in use would show it too, but only as a snapshot, and only if somebody knows the limit of 20.

**The symptom**: 50% of the bookings are over the limit, and 1% is allowed. That's a burn rate of 50.

```yaml
- record: booking:slow:ratio_rate1h
  expr: |
    1 - sum(rate(http_request_duration_seconds_bucket{
          route="POST /bookings",le="0.3"}[1h]))
      / sum(rate(http_request_duration_seconds_count{route="POST /bookings"}[1h]))
# the same for 5m, 30m and 6h

- alert: BookingsSlow
  expr: |
    (booking:slow:ratio_rate1h > 14.4 * 0.01
      and booking:slow:ratio_rate5m > 14.4 * 0.01)
    or
    (booking:slow:ratio_rate6h > 6 * 0.01
      and booking:slow:ratio_rate30m > 6 * 0.01)
  labels: { severity: page }
```

It fires after 14.4 ÷ 50 × 60 = 17 minutes, so at about 09:14, with 2% of the budget gone. An alert on the error ratio would have remained silent: nobody got an error.

**Check your repair:** `go run ./15-observability/trainlab` runs the incident and the repairs (a), (b) and (c) at the same time, in 45 seconds. The code gives the solution away, so do it only now.

</details>

## Part C: five alert rules (25 minutes)

A team shows you its rules. All of them are active, and nobody trusts them any more.

```yaml
- alert: HighCPU
  expr: avg(rate(process_cpu_seconds_total{job="shop"}[5m])) > 0.8

- alert: Errors
  expr: sum(http_requests_total{outcome="error"}) / sum(http_requests_total) > 0.05
  for: 30m

- alert: SlowRequests
  expr: |
    avg(histogram_quantile(0.99,
      sum by (instance, le) (rate(http_request_duration_seconds_bucket[1m])))) > 0.5

- alert: QueueGrows
  expr: rate(queue_length[5m]) > 100

- alert: NoPayments
  expr: sum(rate(payments_total[5m])) == 0
```

1. For each rule: what's wrong, in which situation is it silent although it should fire, or the other way round? What do you replace it with, if anything?
2. The shop promises that 99.5% of all requests succeed within 30 days. It has 100 requests per second. How many may fail, and how many minutes of a total outage is that?
3. Yesterday, 4% of the requests failed for three hours. Which of the three burn-rate rules (14.4 in 1 h, 6 in 6 h, 1 in 3 days) fired? Is that right?

<details>
<summary>Solution to Part C</summary>

**1.**

- **HighCPU.** A cause, not a symptom. The average hides an instance at 100% among nine at 60%. And the value is in cores, not percent: a process on 8 cores can reach 8.0, so 0.8 would be 10%. Delete it, and show the CPU in the dashboard, relative to the limit.
- **Errors.** No `rate`: it divides the counts *since the start of the processes*. After ten days with little trouble, a total outage of an hour moves this ratio by 0.4 percentage points. It's practically blind, and after a deployment, it's suddenly nervous. In addition, `for: 30m` misses every shorter outage. Replace it with the burn rate.
- **SlowRequests.** The average of percentiles isn't a percentile. One of ten instances at 3 s and nine at 0.1 s are 0.39 on average: silent. A window of 1 minute holds only two to four samples with the usual intervals, and at night a handful of requests. Replace it with the share under 0.5 s, for all instances together, with a bucket bound exactly there.
- **QueueGrows.** `rate` belongs on counters. On a gauge, each fall is taken for a restart. A queue that oscillates between 0 and 500 gets a high "rate" although it's healthy. And the length says nothing about the customers. Replace it with the age of the oldest entry.
- **NoPayments.** If the service is down, the series doesn't exist. Then the expression has no result, and the rule is silent, exactly in the case it was written for. At night, on the other hand, 5 minutes without payments may be normal. Use `absent(...)` with `up`, plus an artificial payment once a minute.

**2.** 100 × 86,400 × 30 × 0.005 = **1,296,000** requests, or 0.005 × 43,200 min = **216 minutes**.

**3.** The burn rate is 4% ÷ 0.5% = 8.

- 14.4 in 1 h: needs 7.2% errors. Doesn't fire.
- 6 in 6 h: needs 3% on average over 6 hours, and at 4% that takes 4.5 hours. After three, it's at 2%. Doesn't fire.
- 1 in 3 days: needs 9 hours at 4%. Doesn't fire.

So **none of them**. The fault used 8 × 3 ÷ 720 = 3.3% of the budget. According to the promise, that's not worth waking anybody up for, and that's intended. If your gut says otherwise, then the *promise* is wrong, and not the rule: 43,200 failed requests in three hours are bearable at 99.5%, and not at 99.9%. (There, the burn rate would be 40, and the page would come after 22 minutes.) But it should appear in the weekly review, because whoever looks at the dashboard will ask.

</details>

## Part D: the bill (15 minutes)

3,000 requests per second, each of which passes through 10 services on 200 instances. A provider charges $0.50 per GB received.

| | Now | Size (raw) |
|---|---|---:|
| Logs | 5 lines per request and service | 206 bytes |
| Traces | 100%, 3 spans per service | 333 bytes |
| Metrics | 1,500 series per instance, every 15 s | 16 bytes |

1. What does each item cost per month (30 days)?
2. The goal is $15,000. Write a plan. An event with all fields has 478 bytes. 0.5% of the requests have an error.
3. What does your plan give up? Name a question that you could answer before, and now no longer can.
4. A product manager wants a label `customer` with 2,000 values on *one* counter with 5 outcomes. How many series is that, and how much memory in Prometheus? What do you suggest?

<details>
<summary>Solution to Part D</summary>

**1.**

| | GB per day | Per month |
|---|---:|---:|
| Logs: 3,000 × 10 × 5 × 206 × 86,400 | 2,670 | $40,000 |
| Traces: 3,000 × 10 × 3 × 333 × 86,400 | 2,589 | $38,800 |
| Metrics: 200 × 1,500 ÷ 15 × 16 × 86,400 | 28 | $400 |
| | **5,287** | **$79,300** |

**2.** One wide event instead of five lines would be 1,239 GB per day. Together with tail sampling, that's still $20,000, so you have to select as well:

| | GB per day | Per month |
|---|---:|---:|
| Events: all errors and 10% of the rest (10.5%) | 130 | $1,950 |
| Traces: errors, slow ones (1%) and 1% of the rest (2.5%) | 65 | $970 |
| Metrics | 28 | $400 |
| | **222** | **$3,300** |

That's far below the goal. So you can afford more than 10%, for example 50% of the normal events. Whoever goes straight to the smallest number has optimized the wrong thing. The choice for an event and a trace should depend on the trace ID, so that both are kept or neither.

**3.** For example: "What did *this* customer do yesterday at 14:07?" if the request was successful and wasn't selected. For support, that may be the most frequent question. A way out: keep one short line per request (time, customer, route, outcome, trace ID, about 100 bytes) completely, from the gateway only: 26 GB per day, $390.

**4.** 200 × 5 × 2,000 = **2,000,000** series, about 1.6 GB of memory, for one counter. And with each deployment, all of it again. Suggestions: a query on the events (with weights); a daily table from the database, if it's about business numbers; or the 20 largest customers by name and `other`. First ask which decision depends on this number.

</details>

## Part E: six decisions (20 minutes)

For each: your decision, the reason in one sentence, and what you accept with it.

1. A start-up. Three services, 40 requests per second, four developers, nobody on call at night. They ask for "a complete observability platform".
2. The mobile app sends its own `traceparent` to the public API. Should the API accept it?
3. The billing job runs once a night for 40 minutes. How does somebody learn that it didn't run?
4. The Collector is down for 10 minutes. What should the services do in the meantime, and which data may be lost?
5. "We need the exact number of orders per country for the quarterly report. We have the metric `orders_total{country}`."
6. A service was instrumented automatically with eBPF. Is that enough?

<details>
<summary>Solution to Part E</summary>

1. **Buy, and little of it.** One wide event per request, 100% of the traces, ready-made metrics, from one provider, sent with OpenTelemetry. One alert: "customers can't order", tested from outside. You accept a growing bill, and can leave because the instrumentation is yours. At 40 requests per second, any discussion about sampling is wasted time.
2. **No.** Begin a new trace at the border and link to the foreign one, or store its ID as an attribute. Otherwise, strangers decide what's recorded, and can mix up traces deliberately. You accept that app and server are two traces.
3. **An alarm on absence.** The job writes the time of its last success as a metric (`billing_last_success_timestamp_seconds`), and the rule is `time() - … > 26 * 3600`, plus `absent`. Better still, an external service that expects a sign of life. An alarm on errors isn't enough, because a job that doesn't start has no error.
4. **Keep working, buffer a little, then throw away and count.** Traces and normal events may be lost. Metrics that Prometheus fetches itself aren't affected. Audit records must not run through this path at all. You accept a hole in the traces of 10 minutes, and know its size.
5. **From the database**, not from the metric. `increase` estimates, restarts lose counts, and 15 days of retention aren't a quarter. Telemetry is for trends and alarms, and not for accounting.
6. **For the beginning and for foreign programs, yes.** You get requests, calls and durations. What's missing is what happens inside, and everything about the business: customer, items, decisions. You accept that the question "which customers?" stays open until somebody adds the attributes.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with the mechanism | Says for 6 that nobody knows the state of the service, and names a test for 7 |
| B | The pool and the slow readers, with evidence from at least three sources | Calculates 3.6 and 70 connections, explains the two clocks, and sees that (a) only postpones it |
| C | A real mistake in each rule, and 216 minutes | Accepts that no alarm fires in question 3, and can explain what would have to change |
| D | The three amounts, and a plan under $15,000 | Sees that the first plan saves too much, and names what's lost |
| E | At least four with a reason *and* a price | Separates telemetry from records and accounting in 4 and 5 |

**Ready to go on:** solid in all parts, and strong in B plus one other. If Part B was hard, do the incidents of `shoplab` again, and write down for each step which half it excludes. If it was Part C, run `burnlab` and explain each "never" in its tables aloud.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then do the [instrumentation pass](./11-project-instrumentation-pass.md) for at least two of your projects, including the exam in Milestone 6.

You can now find out *where* a system loses its time. In Part B, that was enough, because the repair was obvious. Often it isn't: the place is known, the code is correct, and it's still too slow. That's where [Module 16](../16-performance/index.md) begins.
