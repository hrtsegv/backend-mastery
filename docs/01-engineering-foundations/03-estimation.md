---
title: "Estimation"
description: Turning requirements into numbers and numbers into constraints — the back-of-envelope method, the constants worth memorizing, worked examples with error bars, and the failure mode of precision without accuracy.
---

# Estimation

A capacity plan says the ingestion service needs 14 instances. It has three significant figures and a spreadsheet behind it. It is wrong by almost 5×, because the input "events per day" was divided by 86,400 to get events per second, and 80% of the events arrive in a four-hour window in one timezone. (Four hours is a sixth of the day; 0.8 ÷ 1/6 = 4.8.) The spreadsheet was precise. The assumption was not examined.

Estimation is the skill of getting the order of magnitude right, knowing which assumption dominates the answer, and saying how wrong you might be. It is used in every design review, every capacity plan, every incident ("is 40k connections a lot?"), and every system-design interview. This chapter gives you the method, the constants, and enough worked examples to make it reflexive.

:::tip[Predict first]
Ten million users each produce twenty events per day; an event is about 200 bytes. Write down: events per second on average, events per second at peak, bytes ingested per day, and storage after 90 days with three-way replication. Then write down which of your inputs you are least sure of. Two minutes, no calculator.
:::

## The method

1. **Write the question as a formula before touching numbers.** *Storage = events/day × bytes/event × days retained × replication × overhead.* Half of estimation errors are structural — a missing factor — and the formula makes them visible.
2. **Fill in what you know; flag what you assume.** Mark each assumed number. Those are the ones you will revisit.
3. **Round aggressively and compute in powers of ten.** 86,400 seconds per day is 10⁵ (16% error, irrelevant). 20 events × 10⁷ users = 2 × 10⁸. Carry exponents; the mantissas do not matter until the end.
4. **Carry units.** Bytes per second, requests per second, cores. Most nonsense estimates are unit errors (bits vs. bytes; per day vs. per second; per user vs. per request).
5. **Find the dominant assumption.** The input whose plausible range is widest usually determines the answer's range. Spend your effort pinning that one down — with a query against production data if you can get it.
6. **State the range, not the point.** "Roughly 2–20k events/s, dominated by the peak factor" is a useful answer. "2,315 events/s" is a false one.
7. **Sanity-check against something known.** The throughput table from the previous chapter, a system you operate, a public number.

The method takes two minutes once practiced. The rest of this chapter is practice.

## Constants worth memorizing

**Time.**

| Quantity | Exact | For estimation |
|---|---|---|
| Seconds per day | 86,400 | 10⁵ (or 9 × 10⁴ if you want 4% error) |
| Seconds per month | ~2.6 × 10⁶ | 2.5 × 10⁶ |
| Seconds per year | ~3.15 × 10⁷ | π × 10⁷ (memorable, and within 0.4%) |
| 1 request/s, sustained | 86,400/day | ~10⁵/day, ~2.5 M/month, ~30 M/year |

**Powers of two.** 2¹⁰ ≈ 10³ (KiB), 2²⁰ ≈ 10⁶ (MiB), 2³⁰ ≈ 10⁹ (GiB), 2⁴⁰ ≈ 10¹² (TiB). The 2.4% per step compounds to 10% at 2⁴⁰; ignore it. Note that storage vendors and network engineers use powers of ten and memory uses powers of two; when it matters (rarely), say which.

**Sizes.**

| Thing | Size | Notes |
|---|---|---|
| ASCII character | 1 B | UTF-8 non-ASCII: 2–4 B |
| `int64`, `float64`, pointer | 8 B | |
| UUID | 16 B binary; 36 B as a string | Storing UUIDs as strings costs 2.25× |
| Unix timestamp | 8 B; 20–30 B as ISO-8601 text | |
| A typical JSON event | 200–500 B | A typical *log line*: 100–300 B |
| A typical relational row | 100–500 B plus indexes | Indexes commonly add 50–100% |
| Go per-heap-object overhead | rounds up to a size class; 8–16 B typical waste | A `map[string]T` costs roughly 50–100 B per entry beyond key and value (**[Implementation detail]**, varies by Go version) |
| Small image thumbnail | 20–100 KB | Full photo: 2–10 MB |
| A minute of 720p video | ~10–30 MB | |

**Rates you can compare against.** A single core does ~10⁹ simple operations per second. A well-written Go service does thousands of "real" requests per second per core, tens of thousands if trivial. A database primary does thousands of durable writes per second. 10 Gbps is 1.25 GB/s. (All **[Approximation]**; the previous chapter has the table.)

## Worked example 1: the event pipeline

Ten million users, twenty events per user per day, 200 bytes per event. Retain 90 days, replicate three ways.

**Rate.** 10⁷ × 20 = 2 × 10⁸ events/day. Over 10⁵ seconds: **2,000 events/s average.** (Exact: 2,315. The rounding error is 14%. It will not matter.)

**Peak.** Averages are the number that never happens. Traffic has a daily cycle: if the users are concentrated in a few timezones, the busiest hour carries 3–5× the average rate; if they are spread worldwide, 1.5–2×. Add a weekly cycle, product launches, or a 9 a.m. push notification, and 10× is common for the top minute. Without data: **peak ≈ 3–10× average ≈ 6k–20k events/s.** Design and capacity-plan for the peak; bill for the average.

**Bytes.** 2 × 10⁸ × 200 B = 4 × 10¹⁰ B = **40 GB/day raw.** Peak ingress: 20k × 200 B = 4 MB/s — trivial for any network; the constraint is not bandwidth.

**Storage.** Raw bytes on disk become more: encoding overhead and indexes, say 1.5×; replication 3×. 40 × 1.5 × 3 = **180 GB/day.** Over 90 days: **~16 TB.** If the storage compresses well (structured events often compress 3–10×), the number could be 2–5 TB; if there is a secondary index per event, it could be double. Range: **2–30 TB.**

**Dominant assumption.** "Twenty events per day" — is that a click, a page view, a purchase? The plausible range is 2 to 200. It moves every other number by 100×. Second: the peak factor (3–10×), which determines the fleet size but not the storage. Third: compressibility, which determines the storage bill but nothing else. The honest summary: *"On the order of 2k events/s average, 10k at peak, 10 TB retained; the event definition dominates — before sizing anything, sample a day of real events."*

## Worked example 2: from requests to a fleet

A consumer product with 5 million daily active users. Each session makes ~30 requests; ~1.5 sessions per user per day. A request costs ~15 ms of CPU on one core, mostly JSON and business logic; it also makes two database calls.

**Requests.** 5 × 10⁶ × 30 × 1.5 = 2.25 × 10⁸/day → **~2,300 req/s average.** Consumer traffic is strongly diurnal; assume **peak 3× → ~7k req/s.**

**CPU.** 7,000 req/s × 15 ms = 105 core-seconds per second = **105 cores fully busy.** Nobody runs at 100% (the next chapter is about why); at a 60% utilization target, **175 cores.** On 8-core instances that is 22; add two for failed instances and deployments: **~24 instances**, spread across three zones. If one zone is lost, eight of them are gone and the other sixteen run at 82% instead of 55%. Whether that is acceptable is a decision of its own ([Module 10](../10-scalability/02-capacity-planning.md)).

**Database.** 7,000 req/s × 2 calls = 14k queries/s at peak. If they are indexed point reads, one well-provisioned PostgreSQL primary handles this; if 20% are writes, that is 2.8k writes/s, which is fine with group commit and a fast disk, and a problem on a cloud volume with 2 ms `fsync` and no batching. **This is where the plan needs data**, not estimation: the read/write mix and the query shapes.

**Connections.** 24 instances × a pool of 20 = 480 database connections. PostgreSQL connections are expensive (Module 08); above a few hundred you want a pooler in front. This is a *derived constraint the estimate surfaced* — the kind of thing that, unestimated, becomes an incident.

**Dominant assumption.** The 15 ms CPU per request. It came from nowhere. Measured on a real handler it could be 3 ms or 40 ms, and it moves the fleet size linearly. A one-hour profiling session is worth more than the rest of the estimate combined.

## Worked example 3: will it fit in memory?

A cache of 100 million entries: 32-byte keys, 300-byte values.

Payload: 10⁸ × 332 B ≈ 33 GB. Overhead: a Go map adds roughly 50–100 B per entry (buckets, hashes, slack) and each value is a separately allocated object with size-class rounding, so 1.5–2× payload is realistic: **50–65 GB.** That does not fit on a mid-size node, and even on a large one a 60 GB heap is a garbage-collection cost (Module 04).

Then the question that estimation exists to raise: *do we need all 100 million?* Access is almost always skewed. If 20% of keys take 95% of the reads, a 12 GB cache of the hot 20% achieves nearly the same hit rate. The estimate did not solve the problem; it converted "we need a distributed cache cluster" into "we need to measure the access distribution", which is cheaper and might make the cluster unnecessary.

## Worked example 4: the bill

Same service as example 2, responses average 4 KB.

Egress: 7k req/s × 4 KB = 28 MB/s at peak, ~10 MB/s average. Per month: 10 MB/s × 2.6 × 10⁶ s ≈ **26 TB/month.** Cloud egress to the internet costs on the order of $0.05–0.09 per GB (**[Approximation]** — it varies by provider, region, and volume tier; check the current price list): **$1,300–2,300/month**, before any CDN.

Storage from example 1: 16 TB on object storage at ~$0.023/GB-month ≈ **$370/month**; on replicated NVMe-backed instances, 10–30× that.

The pattern: **egress and compute usually dominate; storage is cheap until it is on the wrong medium.** Money is a design constraint like latency, and it is estimable the same way.

## Error bars, honestly

Every input has a range. When you multiply inputs, the ranges compound *geometrically*: three inputs each uncertain by a factor of 2 give a result uncertain by roughly a factor of 3 if the errors are independent (log-errors add in quadrature: 2^√3 ≈ 3.3×), and by 8× if they all lean the same way — which, when the inputs came from the same optimistic person, they often do. This has two consequences.

**Precision without accuracy is a lie.** "2,314.8 events/s" communicates a confidence the estimate does not have. Write "~2k" and say what the range is. Engineers who present three significant figures on a two-minute estimate lose the trust of the people who know better, and mislead the people who do not.

**One input usually dominates.** Find it. If events/user/day ranges from 2 to 200 and everything else is within 2×, the answer's range is 100× and it is entirely that input's fault. Pinning it down with an hour of data analysis collapses the range; pinning down anything else is wasted effort. This is the single most useful habit in estimation: after the arithmetic, ask *"which number, if I could know it exactly, would change the answer most?"* — and go find that number.

## Sanity checks

An estimate is not done until it has been compared to something. Three checks that catch most errors:

- **Against the throughput table.** "One PostgreSQL primary handling 50k writes/s with per-commit `fsync` on a cloud volume" fails the table; stop and redesign before continuing.
- **Against a system you know.** If your team's 50-instance fleet serves 5k req/s and your estimate says 2 instances will serve 20k, one of the two is wrong, and it is probably the estimate.
- **Against a public number.** 10⁹ events/day is ~12k/s average; large social networks report post rates in that range. If your internal tool's estimate lands there, you have a units error.

## Experiment

Estimation is checked against reality, so the experiment is a measurement of your own guesses.

1. Pick a service you operate. Without looking at dashboards, estimate: peak requests/s, mean CPU per request, number of database queries per request, response size, and instance count. Write them down.
2. Look at the dashboards. Compute the ratio of estimate to reality for each.
3. Which input were you furthest from? That is your calibration data. Most engineers overestimate CPU per request and underestimate peak factors; find your own bias.

Repeat this every few weeks with a different service until the ratios are within 2×.

## Exercises

1. **Estimation.** 200 services × 50 instances each, every instance emitting 100 log lines/s of ~200 B. Log volume per day, per month, and — assuming logs are indexed at ~2× raw size and retained 30 days — the storage. What would you do about the number?
2. **Estimation.** A social feature: a post by a user with 2 million followers must appear in each follower's feed. If feeds are precomputed (fan-out on write, one 64-byte entry per follower), how many writes is one post, and how long does it take at 50k writes/s? If 1,000 such users post daily, what is the write load? At what follower count would you switch to fan-out on read for that user?
3. **Estimation.** A database primary has a connection limit of 500. A fleet of 40 instances each has a pool of 25. Autoscaling doubles the fleet during peak. What happens, and what are the three ways out?
4. **Estimation with a twist.** A B2B product has 5,000 customers; 95% of usage is Monday–Friday, 9 a.m.–6 p.m., in two timezones six hours apart. Average request rate is 500 req/s. Estimate the peak-minute rate. Then estimate it again assuming every customer's nightly batch export runs at exactly midnight local time.
5. **Reflection.** Find a number in a design document you have access to. Identify the formula behind it, the assumed inputs, and the dominant one. Was the range stated? Would the decision change at the edges of the range?

## Interview perspective

System-design interviews open with estimation for a reason: it shows whether you can turn requirements into constraints before choosing components. What strong looks like: formula first, round numbers spoken aloud, units carried, peak factor applied, the dominant assumption named, and a sanity check ("that's a few thousand writes per second — one primary can do that"). What weak looks like: silent arithmetic, three significant figures, forgetting peak or replication, and — the most common trap — computing an average and then designing for it.

Follow-ups a strong interviewer will ask: "what if that assumption is 10× off?", "which of these numbers would you go verify first?", and "what does that number cost per month?". Have answers ready; they are the same questions this chapter trained.

## Solution to the prediction

Average: 10⁷ × 20 / 86,400 ≈ **2,300 events/s** (2k is fine). Peak: **3–10× → 7k–23k/s**; if you gave a single number without a peak factor, that is the thing to fix. Ingest: 2 × 10⁸ × 200 B = **40 GB/day**. Storage at 90 days with 3× replication: 40 × 90 × 3 = **~11 TB before overhead, 16 TB with indexing overhead, possibly 5 TB with compression** — any answer from 2 to 30 TB with a stated reason is right; "10.8 TB" with no range is wrong in the way that matters. The input to be least sure of: events per user per day.

## Summary

- Formula first, then numbers; round to powers of ten; carry units; find the dominant assumption; state the range; sanity-check.
- Memorize the constants: 10⁵ seconds per day, π × 10⁷ per year, the powers of two, the sizes of common things.
- Design for the peak (3–10× average), bill for the average, and remember replication and indexing multiply storage.
- Errors compound geometrically; one input usually dominates; go measure that one.
- Precision without accuracy is worse than a stated range.

## Further reading

- *Programming Pearls*, 2nd ed. — Jon Bentley (book). Column 7, "The Back of the Envelope", is the classic short treatment; the rule of 72 and the "safety factor" discussion are directly applicable.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (book). Chapter 2's sections on capacity planning and "the USE method" connect estimation to measurement; Module 10 uses them.
- [Google SRE Book](https://sre.google/sre-book/software-engineering-in-sre/), chapter 18 "Software Engineering in SRE" and the capacity-planning material in [The Site Reliability Workbook](https://sre.google/workbook/table-of-contents/) (book, free online). Real capacity-planning practice, including how intent-based planning replaces per-service spreadsheets at scale.
