---
title: "70% of their payments failed, and every dashboard was green"
sidebar_label: Questions nobody prepared
description: "Monitoring answers questions that somebody asked in advance. Observability is about the others. A fault that hits one combination of app, bank and feature flag, invisible in the metrics and found in three steps with one wide event per request."
---

# 70% of their payments failed, and every dashboard was green

*This story is constructed. The numbers are measured below.*

At four in the afternoon, support calls: "Eleven customers can't pay. All on Android." The team opens the dashboard. Error rate 0.46%, a bit more than yesterday. No region stands out, no instance, no route. The latest deployment was two days ago. Somebody writes: "We can't reproduce it."

It takes three hours until a developer with an Android phone happens to have an account at the right bank. For this group, 70% of all payments had failed since noon.

:::tip[Predict first]
A million requests per hour, 0.2% of them usually fail. Now 70% of the payments fail for one combination: a certain app version, a certain payment provider and a certain feature flag. That's 0.36% of the requests. What does the error rate show? Which labels would your metrics need so that you see it? And how many time series would that be?
:::

## What the metric can see

`widelab` generates this hour. The metric has the labels that somebody chose when the service was built. For each label, the lab looks for the value with the worst error ratio:

| Label | Values | Worst value | Errors |
|---|---:|---|---:|
| region | 4 | eu-west | 0.47% |
| instance | 40 | i-18 | 0.55% |
| route | 25 | route-7 | 0.51% |
| build | 2 | b772 | 0.49% |

All around the average of 0.46%. The dashboard isn't broken: it answers its question correctly. The fault simply doesn't lie along any of these four lines. It's spread evenly over all regions, instances and routes, and there it disappears in the crowd.

If somebody had *also* thought of these labels, it would look different:

| Label | Worst value | Errors |
|---|---|---:|
| client | android-8.2 | **4.45%** |
| provider | nordpay | **2.33%** |
| flag_new_checkout | on | 0.72% |

This isn't an argument for more labels. It's the core of the problem: **a metric is an answer that was calculated before you knew the question.** What you didn't choose as a label was added up when the number was written, and nobody can take it apart again.

## Two kinds of questions

- **Known unknowns:** is the disk full? How many requests fail? You know the question and wait for the value. That's **monitoring**, and metrics are ideal for it: cheap, fast, and good for alarms.
- **Unknown unknowns:** why can't *these* eleven customers pay? Nobody prepared that question, and there will be another one next week. A system is **observable** if you can answer it from what the system has already sent, *without deploying new code first*.

The second sentence is the test. If your team's first reaction to an incident is "let's add a log line and deploy", you have monitoring, but not observability.

### Not three products

The usual list is "logs, metrics, traces". These are three *formats*. [Module 06](../06-go-production/11-observability-baseline.md#traces-logs-and-metrics-answer-different-questions) covers what each is good for. A team can have all three and still not find the eleven customers, because no line says which app, which bank and which flag were involved. What decides is **which facts are recorded together**.

## One wide event per request

The alternative to many small pieces: each service writes *one* record per request, at the end, with everything it knows by then.

```json
{"time":"…","service":"payments","version":"b772","instance":"i-18",
 "region":"eu-west",
 "route":"POST /charge","status":502,"outcome":"provider_error","ms":412,
 "trace_id":"4bf92f35…","customer_id":"c-32868","plan":"pro","client":"android-8.2",
 "provider":"nordpay","flag_new_checkout":"on","db_shard":"shard-3",
 "db_ms":9,"db_queries":3,
 "cache":"hit","retries":1,"amount_class":"10-100"}
```

It doesn't matter much whether you call this a log line or a span with attributes. What matters is that all facts are in the *same* record. Six lines with two facts each can't be combined any more, or only with a slow and expensive join.

With such events, the search is always the same, and a program can do it. **Which value is more common among the failures than among the rest? Look only at this value, and ask again.** `widelab` does exactly that:

| Step | Stands out | Among the failures | Among the rest | Left | Of them failed |
|---:|---|---:|---:|---:|---:|
| 1 | client = android-8.2 | 58% | 6% | 59,958 | 4.5% |
| 2 | provider = nordpay | 96% | 8% | 7,266 | 35.4% |
| 3 | flag_new_checkout = on | 100% | 22% | 3,622 | **70.9%** |
| 4 | nothing more | | | | |

Three steps, no prior knowledge, and at the end there's a list of the 2,492 affected customers. Support can write to them before they call.

Notice the direction. The metric asks: "What share of *Android* requests fails?" and you have to go through all candidates yourself. This method turns it around: "What do the *failures* have in common?" You can ask that without having any suspicion.

### How many events do you need?

The same search in a sample:

| Kept | Failures in it | Found |
|---:|---:|---|
| 100% | 4,596 | all three, and nothing false |
| 10% | 493 | all three, and nothing false |
| 1% | 55 | all three, and a fourth by chance (region = us-east) |
| 0.1% | 3 | nothing. Too few to compare |

To find a *pattern*, a sample is enough, as long as a few hundred failures are in it. For the question "what happened to customer c-32868 at 14:03?", it isn't. [Chapter 6](./06-sampling.md) shows how to keep all failures and still throw most of the rest away.

With 55 failures, the lab also found something that isn't true. A step that rests on a few dozen failures is a suspicion, not a result.

### Why not simply a metric with all labels?

The ten attributes without the customer have 37 million possible combinations. Each would be a time series, and each instance would send its own. With the 50,000 customers, it's 2 trillion. In the hour, a million requests came, and almost every one had a combination of its own: **999,998 different ones.**

A metric is cheap because many requests share one number. If each request has a number of its own, that's no longer a metric but a badly stored event. Then store the event ([Chapter 3](./03-metrics-and-cardinality.md) measures the difference).

So the division of labour is:

- **Metrics** say *that* something is wrong, for a promise you've made. Few labels, precise, kept for a year.
- **Wide events** say *for whom and under which circumstances*. Many fields, sampled if necessary, kept for days or weeks.
- **Traces** say *where in the chain* the time or the error arose.
- **Profiles** say *which line of code* used the processor or held the lock.

## Begin with the questions

Most teams start with the tool: install it, collect everything, build dashboards. Start instead with the night you want to survive. These eight questions come up in almost every incident:

| At 3 a.m. | What has to be recorded |
|---|---|
| Are customers affected? How many, which ones? | outcome per request, with customer, plan, client |
| Since when? | the metric for the promise, with enough history |
| Is it getting worse? | the same, as a rate |
| What changed at that time? | version, flags and configuration in *every* record, deployments as marks in the chart |
| Which service does it come from? | trace, or the metric of the caller *and* of the called |
| Is it one instance, or all? | instance as a field |
| Is something full? | the limits: pool, queue, memory, file descriptors ([Module 10](../10-scalability/03-bottleneck-analysis.md)) |
| Did the countermeasure work? | the metric for the promise, with a resolution of seconds |

Then go through your last three incidents and ask for each: which question took the longest? What was missing in order to answer it? That's a better plan than any list of best practices.

Three well-known shortcuts say where to begin:

- **RED** (rate, errors, duration) for each *service*, from the view of its callers.
- **USE** (utilization, saturation, errors) for each *resource*, from the inside.
- **The four golden signals** (latency, traffic, errors, saturation) from [Google's SRE book](https://sre.google/sre-book/monitoring-distributed-systems/), which are RED plus saturation.

RED tells you that customers suffer, and USE tells you why it might be. All three are for known questions. **[Common practice]** They're the beginning, not the end.

## What breaks this design?

- **Sensitive data.** The more fields, the greater the harm if they leak. `customer_id` yes, name and card number no ([Chapter 2](./02-structured-logging.md#what-must-never-be-in-it)).
- **Every team names things differently.** `customer`, `customer_id`, `custId`, `user`. Then the search across two services fails because of spelling. Agree on 15 names and check them in the code review.
- **The event is only written at the end.** If the process dies in the middle, it's missing. Exactly the worst requests leave no trace. The caller's event helps, because it knows that no answer came.
- **The fault lies in a field that nobody recorded.** This method finds only what's in the record. Adding a field after an incident is normal. Not adding it is the mistake.
- **Correlation.** All failures use shard 3, but maybe only because all customers of one bank are there. The search gives you a suspect. The proof is an experiment: turn off the flag.

## Experiment

```bash
cd projects/labs
go run ./15-observability/widelab      # 5 seconds, no server needed
```

First predict, then change it in `generate`:

1. Let the fault hit only 7% instead of 70% of the combination. In which step does the search now fail, and with how many events would it work?
2. Give the app version `android-8.2` a share of 60% instead of 6%. What happens to the table of single labels?
3. Add a field that has nothing to do with the fault, but always has the same value as `provider` (for example `currency`). What does the search report? How would you find out which one of the two is the cause?

## Exercises

1. **Design.** For a service of yours: write down the 20 fields of its wide event. For each, name a question from the table above that it answers. Delete all without a question.
2. **Reasoning.** "0.46% instead of 0.20% should trigger an alarm anyway." Should it? Which threshold would you choose, and how often would it ring in a month without an incident? ([Chapter 8](./08-slo-alerting.md) comes back to this.)
3. **Debugging.** The failures have these in common: region eu-west 95% (rest: 40%), build b772 94% (rest: 20%), shard-7 12% (rest: 6%). b772 was first rolled out in eu-west. What's your suspicion, what's the next question, and which experiment decides?
4. **Code review.** A handler writes nine log lines per request: "start", "user loaded", "cache miss", … What can nobody answer with them that a single event would answer? What do the nine lines have that you'd lose?

## Common misconceptions

- **"We have logs, metrics and traces, so we have observability."** You have three formats. The test is a question that nobody expected.
- **"More dashboards."** Each dashboard is an old question. After the fiftieth, nobody finds the right one.
- **"An average of all requests is representative."** It's representative of those who are fine.
- **"We'd see a big fault."** For those affected, it's 70%. For the metric, it was a quarter of a percentage point.

## Interview perspective

"How do you find out why some users get errors?" Weak answers list tools, or say "I look into the logs". A strong answer describes a *procedure*: confirm with the metric that and since when, compare the failing requests with the successful ones over all recorded attributes, narrow down, then look at the trace of one example, and prove it by changing the suspect. And it names the condition: "This only works if version, flags, client and customer are in the same record." If you're asked about the difference between monitoring and observability, avoid the definition and give an example of a question that you couldn't have prepared.

## Solution to the prediction

The error rate rises from 0.20% to 0.46%. Of the usual labels, none shows anything. You'd need `client` or `provider`, and for the whole picture both and the flag. With all ten attributes, that's up to 37 million series per instance, and with the customer 2 trillion.

## Summary

Metrics are answers to questions from the past. They tell you quickly and cheaply *that* something is wrong, but what wasn't a label can't be separated afterwards. To answer unexpected questions, record all facts about a request together in one wide event, and compare the failures with the rest: what stands out? Look only at that, and ask again. For patterns, a sample with a few hundred failures is enough. Start your design with the questions of the next night, not with a tool, and put version, flags, client and customer in every record.

## Further reading

- [Monitoring distributed systems](https://sre.google/sre-book/monitoring-distributed-systems/) — Rob Ewaschuk, Google (type: book chapter). Symptoms and causes, the golden signals, and what is worth waking someone for.
- [Is it time to version observability?](https://charity.wtf/2024/08/07/is-it-time-to-version-observability-signs-point-to-yes/) — Charity Majors (type: blog). The argument for one wide event instead of three pillars. The author sells such a system, so read it as a position.
- [Canopy: an end-to-end performance tracing and analysis system](https://research.facebook.com/publications/canopy-end-to-end-performance-tracing-at-scale/) — Kaldor et al., Facebook (type: paper). How traces become tables with a column per property, so that questions can be asked afterwards.
