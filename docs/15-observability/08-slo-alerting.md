---
title: "36 alarms in six hours, and everybody had muted the channel"
sidebar_label: Alerting on the error budget
description: "When should somebody be woken up? Six alert rules against six months: a total outage, a slow leak, a flapping fault, a nightly backup. Why thresholds are either too loud or too late, how burn rates solve it, how to test a rule, and what they can't do."
---

# 36 alarms in six hours, and everybody had muted the channel

*This story is constructed. The numbers are measured below.*

The rule was simple: "error rate over 5% for 5 minutes". On Tuesday, a connection flaps: every ten minutes, all orders fail for one minute. The alarm fires, resolves, fires, resolves. After the ninth message, the person on call mutes the channel, because "it always recovers by itself".

At the end of the day, 83% of the errors that were allowed for the whole *month* are used up. The rule fired 36 times, and never said that.

:::tip[Predict first]
You've promised that 99.9% of all orders succeed within 30 days. How many minutes of a total outage is that? Now two faults: (a) 2% of the orders fail for five hours; (b) 0.3% fail for four days. Which of them uses up more of the promise? Which one does the rule "over 5% for 5 minutes" report?
:::

## Who is woken up, and for what?

An alarm is an interruption of a person. So the first question isn't "what can we measure?" but: **is there something that a person has to do *now*?** If the answer is "no", it's a ticket for the morning. If the answer is "nothing", it's a chart.

From this follows the most important distinction in this chapter:

| Cause | Symptom |
|---|---|
| CPU over 90% | Orders take longer than promised |
| A replica is down | Orders fail |
| Disk 80% full | (none, yet) |
| Many goroutines | (maybe none at all) |

You can't list all causes in advance: that was the point of [Chapter 1](./01-questions-nobody-prepared.md). But the symptoms are few, and every cause that matters ends in one of them. CPU at 95% with fast answers is a well-used machine, and not an emergency.

**[Common practice]** Wake people up for symptoms, and show causes in the dashboard they open next. The exception is a cause with a known deadline: a disk that's full in four hours, a certificate that expires in ten days. There you can still act before the symptom.

## The promise as a budget

A **service level objective** (SLO) is a promise about a symptom, with a number and a time: *99.9% of all orders succeed, measured over 30 days*. The other side of it is the **error budget**: 0.1% may fail. As a duration, 0.1% of 30 days is 43 minutes of a total outage.

How to find [the right number](../17-reliability/01-what-do-you-promise.md), and what a team does [when the budget is empty](../17-reliability/02-error-budgets.md), are topics of Module 17. Here it's about something smaller: the budget is the *unit* in which you can compare faults.

| Fault | Budget used |
|---|---:|
| Everything fails for 30 minutes | 69% |
| 2% fail for 5 hours | 14% |
| 0.3% fail for 4 days | **40%** |
| Every 10 minutes, everything fails for 1 minute, 6 hours long | **83%** |

The third row is invisible in most dashboards, and costs almost three times as much as the second.

### Burn rate

The **burn rate** says how many times faster than allowed the budget is being used:

```text
burn rate = error ratio ÷ allowed error ratio        2% ÷ 0.1% = 20
```

At 1, the budget lasts for exactly 30 days. At 20, a day and a half. At 1,000 (everything fails), 43 minutes. So an alert no longer says "over 5%", but "at this speed, we'll have a problem in two days".

## Six rules against six months

`burnlab` plays through situations minute by minute. When does each rule fire, and how much of the budget is gone by then?

| Rule | Total outage, 30 min | 2% for 5 h | 0.3% for 4 days | Flapping for 6 h | Healthy month with nightly backup |
|---|---|---|---|---|---|
| over 0.1% for 5 min | 1 min | 1 min | 2 min | 1 min, **36 alarms** | **30 alarms** |
| over 5% for 5 min | 1 min | **never** | **never** | 1 min, **36 alarms** | 0 |
| over 0.1%, `for: 1h` | **never** | 61 min | 62 min | **never** | 0 |
| burn 14.4 in 1 h | 1 min | 43 min | never | 1 min, 1 alarm | 0 |
| **page**: two windows each (below) | 1 min | 43 min | never | 1 min, **3 alarms** | 0 |
| **ticket**: burn 1 in 3 days and 6 h | 4 min | 2.9 h | **19 h** | 31 min, 1 alarm | 0 |

Row by row:

- **A low threshold** sees everything and is therefore ignored. Every night at 3 a.m., the backup triggers it, although the month as a whole is fine: it uses only 24% of its budget.
- **A high threshold** misses two of the four faults completely, one of which costs 40% of the budget.
- **`for: 1h`** is the worst idea of the table, although it looks so careful. The condition has to be true without interruption. In a total outage of 30 minutes it *never* fires, and neither does it when everything flaps, because each good minute resets the clock. `for` says how long, but not how bad.
- **The burn rate** makes the waiting time depend on the severity: a total outage after 1 minute, 2% errors after 43. In both cases, about the same share of the budget is gone by then, 2%.

### Why two windows?

With only the window of one hour, the alarm stays on for another 59 minutes after a 30-minute outage has ended, because the errors are still in the window. A second, short window (one twelfth of it) asks: *is it still happening?* Both have to be true. Then the alarm resolves after 29 minutes.

The numbers come from the [SRE Workbook](https://sre.google/workbook/alerting-on-slos/), and you can calculate them yourself. *2% of the budget in one hour* is 0.02 × 720 h ÷ 1 h = 14.4:

| | Long window | Short window | Burn rate | Budget gone when it fires |
|---|---|---|---:|---:|
| page | 1 h | 5 min | 14.4 | 2% |
| page | 6 h | 30 min | 6 | 5% |
| ticket | 3 days | 6 h | 1 | 10% |

As a rule for Prometheus:

```yaml
- alert: ShopErrorBudgetFast
  expr: |
    (shop:buy_errors:ratio_rate1h > 14.4 * 0.001
      and shop:buy_errors:ratio_rate5m > 14.4 * 0.001)
    or
    (shop:buy_errors:ratio_rate6h > 6 * 0.001
      and shop:buy_errors:ratio_rate30m > 6 * 0.001)
  labels: { severity: page }
  annotations:
    summary: "Orders fail: {{ $value | humanizePercentage }} in the last hours. ..."
    runbook: "https://runbooks.example/shop/orders-fail"
```

`shop:buy_errors:ratio_rate1h` and the others are recording rules ([Chapter 3](./03-metrics-and-cardinality.md)). For slow requests, it works the same way: "bad" is then everything that's over 300 ms, and for that you need the [bucket bound at the promise](./04-histograms.md#choose-the-bounds-by-the-question).

## Two holes

**No data.** If the gateway no longer sends anything, the error ratio isn't 0 and not 100%. It doesn't exist, and a comparison with nothing is never true. All the rules above are silent, during the greatest outage imaginable. So you need one more:

```yaml
- alert: ShopNoData
  expr: absent(shop:buy_errors:ratio_rate5m)
  for: 5m
```

And if Prometheus itself is down, this rule doesn't run either. The usual remedy is an alarm that *always* fires, sent to a service outside that reports when it stops coming (a "dead man's switch").

**Few requests.** A healthy month with one request per minute: the page rule fires **16 times**. A single error among 60 requests is 1.7%, and that's more than 14.4 × 0.1%. A promise of 99.9% allows this service 43 errors per month, and each one on its own looks like a disaster. What helps:

- artificial requests that add traffic (and test the path at night),
- combining several small services into one promise,
- a lower promise, or a longer window,
- a minimum number of errors in the condition, `and … > 5`.

## Rules are code, so test them

A rule for a rare event is code that never runs, until the day on which it matters. `promtool` runs it against invented data, in seconds:

```yaml
- name: 2% errors. The page comes when 2% of the budget are gone, after 43 minutes
  interval: 1m
  input_series:
    - series: 'shop_request_duration_seconds_count{route="POST /buy",outcome="ok"}'
      values: '0+6000x120 720000+5880x120'
    - series: 'shop_request_duration_seconds_count{route="POST /buy",outcome="error"}'
      values: '0+0x120 0+120x120'
  alert_rule_test:
    - { eval_time: 2h40m, alertname: ShopErrorBudgetFast, exp_alerts: [] }
    - eval_time: 2h50m
      alertname: ShopErrorBudgetFast
      exp_alerts: [ … ]
```

While writing the tests for this lab, one of them failed, and it was right to do so. After an outage of one minute, the page should be quiet again ten minutes later. It wasn't: in the test, the metric was only two hours old, so the window of six hours contained only two, and the one bad minute counted three times as much. **So a burn-rate alert is nervous for the first hours of a new metric.** Better to learn that from a test than at night.

## The message, the runbook, the dashboard

Somebody is woken up at 3:12 a.m. They read this on a phone:

> **ShopErrorBudgetFast**: Orders fail: 1.662% in the last hours. At this rate, the budget of the month is gone in days. [Runbook] [Dashboard]

It says *what the customer experiences*, *how bad* it is, and *where to continue*. "High error rate on prod-7" says none of that.

A **runbook** isn't an essay. It answers, in this order: What does this mean for customers? How do I check whether it's true? What can I do immediately to limit the damage (roll back, switch off the flag, shed load)? Where do I search for the cause? Whom may I wake up? Someone who doesn't know the service should be able to follow it. If a runbook only says "restart the service", it shouldn't be a person who's doing it.

A **dashboard** for an incident answers questions in the order in which they come up. That of the lab shop has six panels, and each title is a question:

1. Do customers get their orders through? 2. How long do they wait? 3. Which service is slow? 4. Which call is slow? 5. Do calls fail or repeat? 6. How late are the mails?

From top to bottom, from the symptom towards the cause. All panels have the same time axis, units, and marks for deployments, which are the first thing to compare with. Whatever nobody has looked at in the last three incidents is taken off.

## Keeping the number small

Google's SRE teams plan for at most two incidents per shift, because working on one properly, with all that follows, takes hours. More important than the exact number is that it's counted. Once a month, go through all the alarms: was something done? If not, the alarm is changed or deleted. An alarm that's ignored is worse than none, because it teaches people to ignore others.

## What breaks this design?

- **The average hides a customer.** 0.02% errors can mean 100% for one customer out of 5,000. The budget looks fine. For large customers, a list "worst ten" in the dashboard, or an SLO of their own.
- **The server doesn't see everything.** Requests that never arrive (DNS, certificate, load balancer) aren't in its error ratio. Measure as far out as possible, and let an artificial customer order something once a minute from outside.
- **"Success" with the wrong content.** An empty list with status 200. Only a check of the result helps here, like the reconciliation in [Module 14](../14-messaging/index.md).
- **30 days forget slowly.** After a large outage, the budget is gone for weeks. If all alarms referred to the *rest* of the budget, they would fire constantly. Burn rates don't have this problem, because they only look at the speed.

## Experiment

```bash
cd projects/labs
go run ./15-observability/burnlab       # less than a second, no server needed

cd 15-observability
docker run --rm -v ./stack:/rules --entrypoint promtool \
  prom/prometheus:v3.17.0 test rules /rules/rules_test.yaml
```

1. Invent a fault that none of the last three rules reports, but which uses more than half of the budget. Is that a mistake in the rules?
2. Add a rule for the quiet service: burn rate *and* at least five errors in the hour. How many alarms are left, and which real outage do you now notice too late?
3. Write a test for `ShopErrorBudgetSlow`: 0.3% for four days. When exactly do you expect it to fire?

## Exercises

1. **Calculation.** A promise of 99.5% over 28 days. How many minutes of total outage are allowed? Which burn rate uses 2% of the budget in one hour? From which error ratio does the page fire?
2. **Alert review.** Decide for each: page, ticket, dashboard, or delete? (a) CPU over 80% for 10 min; (b) a pod has restarted; (c) replication lag over 30 s; (d) a certificate expires in 14 days; (e) the oldest message in the queue is 20 min old; (f) p99 over 1 s; (g) disk full in 4 hours at the current rate.
3. **Writing.** Write the runbook for `ShopNoData`, at most ten lines. Give it to somebody who doesn't know the shop. Where do they get stuck?
4. **Design.** A nightly billing job that runs for 40 minutes. It has no requests per second. What's its promise, how do you measure it, and when does somebody get woken up?

## Common misconceptions

- **"`for:` makes an alarm robust."** It makes it blind for everything that flaps, and late for everything that's bad.
- **"The more alarms, the safer."** The more alarms, the less each one is worth.
- **"99.9% are only three nines, that's easy."** It's 43 minutes per month, including every deployment.
- **"The SLO alert replaces all others."** It says *that* something is wrong. It needs a rule for missing data, and dashboards for the why.

## Interview perspective

"How would you know that it's broken?" is the question behind every design interview, and usually comes at the end, when there are five minutes left. A good short answer: one or two promises from the customer's point of view, measured as far out as possible, a fast alert and a slow one on the burn rate, and one for missing data. Then name one cause with a deadline (disk, certificate). If you're asked why not simply "error rate over 1%", calculate the two examples: total outage and 0.3% for four days. The difference between symptom and cause is what's really being tested.

## Solution to the prediction

43 minutes. The second fault is much more expensive: 0.3% for four days uses 40% of the budget, 2% for five hours only 14%. The rule reports neither of them.

## Summary

An alarm interrupts a person, so it needs something they have to do now. Alert on symptoms, and compute them as the speed at which the error budget is burning: a total outage is reported after a minute, a small leak as a ticket, and a harmless blip not at all. The long window says that it matters, and the short one that it's still happening. Two holes remain: missing data and few requests. Test the rules with `promtool`, write messages that say what the customer experiences, and once a month delete whatever nobody acted on.

## Further reading

- [Alerting on SLOs](https://sre.google/workbook/alerting-on-slos/) — The Site Reliability Workbook, Google (type: book). The same path from the simple threshold to several windows, in six steps, and the section on services with little traffic.
- [My philosophy on alerting](https://docs.google.com/document/d/199PqyG3UsyXlwieHaqbGiWVa8eMWi8zzAn0YfcApr8Q) — Rob Ewaschuk (type: essay). Symptoms instead of causes, written from experience.
- [Unit testing for rules](https://prometheus.io/docs/prometheus/latest/configuration/unit_testing_rules/) — Prometheus (type: documentation). The notation for the series, and all fields.
- [Building dashboards for operational visibility](https://aws.amazon.com/builders-library/building-dashboards-for-operational-visibility/) — John O'Shea, Amazon Builders' Library (type: article). Which dashboards a team needs, and how they're kept alive.
