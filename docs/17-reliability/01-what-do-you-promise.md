---
title: "99.91% available, and 4,400 customers had a bad month"
sidebar_label: What do you promise?
description: "One month of a shop with six faults, and eight definitions of available that give answers between 99.9% and 92.6%. Where to measure, what counts as good, what to count, and how to find a number that's worth promising."
---

# 99.91% available, and 4,400 customers had a bad month

*This story is constructed. The numbers are measured below.*

At the end of the month, the head of operations shows a green number: 99.91%. The goal was 99.9%. In the same meeting, customer service shows its own list. The certificate expired on a Saturday evening. For three hours, pages took twelve seconds. The large customers couldn't open their old orders for nine days, and one of them has canceled.

Both are telling the truth. The green number comes from a program that asks `/healthz` once a minute, and it got an answer nearly every time.

:::tip[Predict first]
The shop had two complete outages of 40 minutes each: one on Saturday at 20:00, because of the certificate, and one on Tuesday at 3:30, because all servers were down. Which of the two does the log of the load balancer show? And how many times more customers did the first one hit?
:::

## One month, eight answers

`slilab` invents a month with 4.3 million requests from 60,000 customers, and puts six faults into it. Then it asks eight definitions, all common, about the *same* requests:

| Definition | Available | Budget of 99.9% used |
|---|---:|---:|
| Probe: `/healthz`, once a minute, from inside | **99.91%** | 0.9 times |
| Servers: answers without a 5xx | 99.73% | 2.7 times |
| Load balancer: answers without a 5xx | 99.69% | 3.1 times |
| Load balancer: without a 5xx, and within 1 s | 99.51% | 4.9 times |
| Browser: right content within 1 s | 99.25% | 7.5 times |
| Browser: the same, only payments | 99.17% | 8.3 times |
| Load balancer: *minutes* with less than 5% errors | 99.15% | 8.5 times |
| Customers without a single bad page | **92.6%** | 74 times |

The last line means that 4,439 customers saw at least one bad page. Among the 600 large customers, it was every single one.

None of these definitions is wrong. Each answers a different question. The mistake is to answer the first question and to believe that it was the last one.

A definition like this is called a **service level indicator** (SLI): a share of good events among all the events that count. With a goal, it becomes a **service level objective** (SLO), as in [Module 15](../15-observability/08-slo-alerting.md#the-promise-as-a-budget). A **service level agreement** (SLA) is a contract that says what it costs to miss it. This chapter is about the first one, because everything else is built on it.

## Who sees which fault?

The same month, fault by fault. Each number is the share of the budget that this fault uses up, if the indicator sees it at all:

| Fault | Servers | Load balancer | … and 1 s | Browser | Payments |
|---|---:|---:|---:|---:|---:|
| Certificate expired, Sat. 20:00, 40 min | – | – | – | **210%** | 198% |
| All servers down, Tue. 03:30, 40 min | **–** | 43% | 43% | 42% | 42% |
| 6% of the payments fail, 2 days | 6% | 6% | 6% | 6% | **409%** |
| 20% of the pages take 12 s, 3 h | – | – | 176% | 176% | 176% |
| Search finds nothing, status 200, 5 h | – | – | – | 54% | – |
| Old orders of large customers fail, 9 days | 265% | 265% | 265% | 265% | – |

Read it column by column, and you find out what each one is blind to.

**Servers can't report that nobody reaches them.** With an expired certificate, wrong DNS or a broken load balancer, the log is empty, and an empty log has no errors. Even a complete crash is invisible to the servers: whoever is down doesn't count. The share of errors is 0 of 0.

**Fast and wrong looks perfect.** Search answers in 5 ms, with status 200 and an empty list. The only trace is something that you have to know: that normally, 4% of searches find nothing, and today it's all of them.

**A small group disappears in the average.** Payments are 1.5% of the requests. A fault there that uses *four times* the monthly budget of the payments costs 6% of the budget of the whole. That's the reason for having more than one indicator.

## Three decisions in every indicator

**1. Where do you measure?** The closer to the user, the more you see, and the less of it is your fault. In the browser, you also count bad mobile networks and laptops that have been closed.

| Place | Sees in addition | Costs |
|---|---|---|
| Server | bugs, slow code | nothing, you have it already |
| Load balancer | crashed servers, timeouts | nothing, but look at how it logs its own 502 |
| Test from outside, every minute | certificate, DNS, routing | small. It tests one path, and it isn't a user |
| Browser or app | everything | noise, privacy, and a slow release cycle |

**[Common practice]** The load balancer for the number itself, plus a test from outside for everything that lies in front of it. The browser if your product lives there.

**2. What is good?** Status, *and* time, *and* content. For time, take a limit and count (“faster than 1 s”), and not a percentile. Shares can be added across servers and days, and percentiles can't ([Module 15](../15-observability/04-histograms.md)). For content, one simple rule per answer is enough: a search with fewer than normal results, a cart whose sum doesn't match.

**3. What do you count?** This changes the result the most, and it's discussed the least:

- **Requests**: a busy hour counts more than a quiet one. That's fair to the majority. But one customer with a script can outvote a thousand others.
- **Minutes**: 40 minutes at night cost as much as 40 on Saturday evening. In the lab, the first outage hit 719 customers and the second 144. With minutes, both are the same. And in a quiet minute with 15 requests, a single error makes the minute "bad".
- **Customers**: says the most about how many people are annoyed. It's hard to compare, because somebody who comes every day has more chances of seeing a fault.

Google's office products use a version of the third, [windowed user-uptime](https://www.usenix.org/conference/nsdi20/presentation/hauer), because the other two didn't match what the users reported. For most services, requests are the right start, if you separate the important paths.

## Write it down

An indicator without an exact definition is renegotiated in every incident. This is enough:

```text
Payment works
  Counts:       POST /payments, at the load balancer
                without bots, without tests of our own
  Good:         status 200, 201 or 402 (card refused), within 2 s
  Goal:         99.9% in 28 days
  Doesn't see:  DNS, certificate, app
                the outside test "buy-from-berlin" covers these
  Owner:        team checkout
  Agreed with:  customer service, product, 2026-12
```

Three details often lead to arguments later:

- **4xx.** A wrong password isn't your fault. But if `400` suddenly makes up 30% of the answers after a deployment, it is. So: don't count them as bad, but alert on a jump.
- **Your own refusals.** A `429` or `503` from load shedding is *bad*, even if it was right. Otherwise, a service that refuses everything is perfect.
- **28 days instead of a month.** Four complete weeks always contain the same number of Saturdays.

Two to four such definitions per service are enough: one for each thing that a user *wants to do*. Not one per endpoint.

### Not everything is a request

| System | Good means |
|---|---|
| Job queue (P2.7) | the job was started within 30 s after it was due, and finished successfully |
| Data pipeline | the table is younger than 15 minutes; and it contains as many rows as the source |
| Replicated store (P3.1) | a write is confirmed within 50 ms; a read returns the last confirmed write |
| Storage | an object that was confirmed is still there. Measured with samples, because nobody reports the loss |
| Consensus (P3.2) | there is a leader who can confirm an entry. Counted in seconds, because without a leader there are no requests to count |

The first line shows why you need *due* and not *started*. A queue that has stopped starts no jobs, and so it has no late ones.

## Which number?

Now the goal. The wrong question is "how good can we be?" The right one is: **below which number does somebody behave differently?**

1. **Measure for four weeks** without a goal. If you're at 99.7%, then 99.99% isn't a goal but a wish.
2. **Ask what a miss costs.** The user repeats the click? 99.5% is enough. A shop loses the sale? 99.9%. A machine stops? Then talk about a second way, and not about a third nine.
3. **Look at what lies in front of you.** If the user's own mobile connection works 99.5% of the time, they can't distinguish 99.99% from 99.95%. **[Approximation]**
4. **Look at what lies behind you.** Three hard dependencies at 99.9% each give 99.7% ([Module 11](../11-distributed-foundations/10-designing-for-partial-failure.md#availability-is-a-product)). A goal above that means working on the dependencies first.
5. **Every nine costs.** From 99.9 to 99.99%, 43 minutes per month become 4. In the [next chapter](./02-error-budgets.md), you'll see that no human can hold that any more.

And don't be much better than your promise. Google's lock service Chubby was so reliable that other teams began to assume that it never fails. The answer was unusual: if a quarter went *too well*, it was [switched off on purpose](https://sre.google/sre-book/service-level-objectives/), so that everybody noticed what depended on it. Users rely on what they get, and not on what you've written down.

## What breaks this design?

- **The indicator is optimized, and not the service.** The slow report is moved to an endpoint that isn't counted. Have customer service look at the list of definitions once a year.
- **Few requests.** With 200 payments per day, one error is 0.5%. Then use a longer window, or an artificial test that buys something every minute.
- **One large customer.** They make 40% of the requests and are fine. All the others aren't. Look at the worst tenth of customers in addition to the total.
- **Nobody decides anything with it.** Then it's decoration, and it's cheaper to leave it out.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/slilab      # 2 seconds
```

1. Add a ninth definition that sees all six faults without measuring in the browser. Which additional signals do you need?
2. Move the certificate outage to Tuesday at 3:30. Which definitions change, and which don't?
3. Add a seventh fault that *none* of the eight sees. (There are some. Think of what the customer notices three days later.)

## Exercises

1. **Design.** Define the indicators for a service that you know, in the form above. Then take the last three complaints of users. Would your indicators have seen them?
2. **Estimation.** Your payments run at 2,000 per day, and the goal is 99.9% in 28 days. How many errors is that? How long may a complete outage at the busiest hour (10% of the day) last?
3. **Design review.** "Our SLO: CPU below 80%, 99.9% of the time." What's wrong with it, and what might the author really want?
4. **Decision.** The payment provider has 99.8%. Product management wants 99.95% for checkout. Name three ways to reach that, with their costs. (One of them changes what "good" means.)

## Common misconceptions

- **"No errors in the log" means that everything works.** It can also mean that nothing arrives.
- **"99.9% for everything."** A number for everything hides the 1.5% of requests that bring in the money.
- **"More nines are better."** Above a certain point, nobody notices, and you pay for it with features.
- **"The SLO is what the customer gets in the contract."** That's the SLA, and it should be looser, so that you're alarmed before you have to pay.

## Interview perspective

"What's your availability, and how do you know?" A weak answer is a number. A good one begins with *for whom, doing what, measured where*, and then names a fault that this measurement doesn't see. If you're asked to choose a goal, ask about the consequence of missing it. And if somebody says "five nines", ask how many seconds per month that is (26), and who's supposed to react in that time.

## Solution to the prediction

Only the one at night. With an expired certificate, the connection already fails before a request exists, and the load balancer's log stays empty. The outage on Saturday hit 8,997 requests and **719 customers**, the one at night 1,819 requests and 144. That's five times as many, for the same 40 minutes. So the outage that nobody sees in the log is the more expensive one.

## Summary

"Available" is a definition, and the same month was anywhere from 99.91% to 92.6%. An indicator consists of three decisions: where you measure, what counts as good, and what you count. Every choice makes you blind to something, so write down what the indicator *doesn't* see. Have a few of them, one for each thing that users want to do. Choose the goal by what happens when you miss it.

## Further reading

- [Service Level Objectives](https://sre.google/sre-book/service-level-objectives/) — Google, Site Reliability Engineering (type: book). The standard text, with the story of Chubby.
- [Meaningful Availability](https://www.usenix.org/conference/nsdi20/presentation/hauer) — Tamás Hauer and others, NSDI 2020 (type: paper). Why counting requests and minutes both mislead, with data from Google's office products.
- [Implementing SLOs](https://sre.google/workbook/implementing-slos/) — Google, The SRE Workbook (type: book). A complete example, from the first measurement to the document.
