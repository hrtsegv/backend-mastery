---
title: "Checkpoint · Engineering Foundations"
sidebar_label: Checkpoint
description: Six scenarios that test estimation, queueing, distributions, failure-first design, trade-off reasoning, and investigation order — attempt each before opening its solution.
---

# Checkpoint · Engineering Foundations

This checkpoint tests the module's capabilities: estimation with error bars, Little's Law and the utilization curve, reasoning with latency distributions, failure-first design, constraint-driven decisions, and — as a first taste of what later modules will make concrete — the *order* in which a strong engineer investigates an incident.

Attempt every part in `notes/01-engineering-foundations/checkpoint.md` before opening a solution. Budget about three hours for all six parts, as if under interview or incident conditions. Write numbers, not adjectives. Where you assume something, say so.

## Part 1 — Estimation with a twist

:::warning[Attempt first]
A notification service sends ~20 notifications per user per day to 10 million users. Each notification is ~1 KB. Delivery goes through a push provider whose API takes ~50 ms per call and allows 5,000 calls per second per API key.

Seventy percent of all notifications are produced by a daily digest job that runs at 9 a.m. in each user's *local* timezone. Users fall into three timezone bands: 40%, 35%, and 25% of users. The remaining 30% of notifications are event-driven and arrive throughout the day.

Product's requirement: a digest is "on time" if delivered within 15 minutes of 9 a.m. local.

Estimate: (1) the *average* send rate; (2) the send rate the system must sustain to meet the digest requirement; (3) how many API keys that needs; (4) the number of in-flight provider calls at that rate; (5) storage for 30 days of notification history with 3× replication. Then name the single assumption that most changes the answer, and the single question you would ask product.
:::

<details>
<summary>Solution</summary>

**Average.** 10⁷ × 20 = 2 × 10⁸ notifications/day ÷ 86,400 ≈ **2,300/s.** This number is nearly useless, which is the point of the exercise.

**The digest burst.** 70% of daily volume — 1.4 × 10⁸ notifications — is produced at 9 a.m. local. The largest timezone band has 40% of users, so its digest is 0.4 × 1.4 × 10⁸ = **5.6 × 10⁷ notifications** that must all be delivered within 15 minutes (900 s): **~62,000/s.** The other bands are smaller (55k/s and 39k/s) and happen at different wall-clock times, so the 40% band sets the peak. Twenty-seven times the average.

**API keys.** 62,000 / 5,000 = 12.4 → **13 keys**, plus one or two for headroom and failure: ~15. If the provider's limit is per key *and* per account, this is a conversation with the provider before anything is built.

**In-flight calls.** Little's Law: 62,000/s × 0.05 s = **3,100 concurrent calls** — goroutines, HTTP connections, and memory for 3,100 in-progress requests, for 15 minutes, three times a day. A worker pool sized at 100 sends 2,000 per second, and needs almost eight hours for the largest band.

**Storage.** 2 × 10⁸ × 1 KB = 200 GB/day; × 30 days × 3 replicas = **18 TB**, or 4–6 TB compressed (notifications compress well). With a database index or two, closer to 25 TB uncompressed.

**Dominant assumption.** The 15-minute window. It is a product decision, and it moves the required send rate from ~2,300/s (if the digest could be spread across the day) to 62,000/s. Every other input — payload size, timezone split, even the 20/day — moves the answer only as far as the input itself is wrong.

**The question for product.** *"Can the digest be delivered between 8:30 and 9:30 rather than by 9:15?"* Spreading the burst over 60 minutes instead of 15 cuts the peak to ~15,500/s and the keys to 4. Most users cannot tell the difference; the engineering cost differs by 4×. Estimation exists to surface exactly this kind of question — the biggest lever was not technical.

**What a weak answer misses.** Computing 2,300/s and sizing for it. Forgetting that "9 a.m. local" means three separate bursts rather than one (which would be worse: 1.4 × 10⁸ / 900 s = 155k/s). Not applying Little's Law to the provider calls, and therefore not noticing that the worker pool is the real bottleneck.

**Follow-ups.** What happens if the provider degrades to 500 ms per call during the burst? (In-flight goes to 31,000; the pool must be bounded and the digest will be late; the service needs to shed or defer.) What is the retry policy when a call times out, and what does it do to the 5,000/s limit?

</details>

## Part 2 — The campaign

:::warning[Attempt first]
A service runs on 16 cores. Each request needs 40 ms of CPU and nothing else. It currently receives 300 requests/s. Clients time out after 10 s and retry once.

A campaign doubles traffic to 600 requests/s for ten minutes.

(1) What is the service's capacity and current utilization? (2) After the campaign starts, how long until the first client timeouts fire? (3) What is the effective arrival rate once they do? (4) Describe the state of the system one minute after the campaign ends. (5) Propose two mitigations, with numbers showing their effect.
:::

<details>
<summary>Solution</summary>

**Capacity and utilization.** 16 cores / 0.04 s = **400 req/s**; at 300 req/s, ρ = **0.75**. With 16 servers the queueing delay at 75% is mild (a few ms), so the service looks healthy.

**Time to first timeout.** At 600 req/s against 400, the backlog grows at 200 req/s. A request times out when its queue wait exceeds 10 s, which happens when the backlog exceeds 10 s × 400 req/s = 4,000 requests. That takes 4,000 / 200 = **20 seconds.** The ten-minute campaign produces timeouts after twenty seconds.

**Effective arrival rate.** Every timed-out request is retried once. Once the queue is 10 s deep, essentially every request times out, so arrivals become 600 (new) + 600 (retries) = **1,200 req/s, ρ = 3.** The retries also carry a subtler cost: the server does not know the client has given up, so it still spends 40 ms processing each abandoned request — *all* of the capacity is now spent on work nobody will receive. Effective goodput approaches zero while the CPUs are at 100%.

**One minute after.** Since the first timeouts, the queue has grown by 1,200 − 400 = 800 requests per second. After almost ten minutes, it holds about 460,000 requests, and nearly all of them are abandoned: the clients left, and the server does not know. A new request would wait for 460,000 / 400 ≈ 19 minutes, so it times out after 10 s and is retried, too. Arrivals are therefore 300 new + 300 retries = 600 req/s against a capacity of 400. The queue *is still growing*, although the campaign is over: the metastable state from Chapter 4. The campaign lasted ten minutes; without intervention, the outage does not end. (In practice, something else ends it first: memory or descriptors run out, the process dies, and its queue dies with it.)

**Mitigation 1 — admission control.** Bound the queue to what the latency target allows: at a 500 ms target, 0.5 s × 400 req/s = **200 requests.** Beyond that, reject immediately with a "retry later" response. During the campaign the service then serves 400 req/s with p99 around 500 ms and rejects 200 req/s in microseconds each; if clients honor a retry-after (or a retry budget caps retries at, say, 10% of requests), there is no amplification, and the moment the campaign ends the system is healthy. Goodput: 400/s throughout, versus near zero.

**Mitigation 2 — deadline propagation.** Have clients send their deadline; have the server drop any request whose deadline has passed *before* spending 40 ms on it. This removes the wasted work in the backlog: once timeouts begin, the server stops processing abandoned requests and its capacity goes back to 400 req/s of *useful* work, although every answer arrives just before its deadline. It does not by itself stop the retry amplification (that needs a budget), but it prevents the collapse to zero goodput. Combined with mitigation 1 it is the standard design; Modules 10 and 17 build it.

**Mitigation 3, for comparison — add capacity.** Scaling to 24 cores gives 600 req/s and ρ = 1.0 during the campaign — still unstable. To be comfortable at 600 req/s you need ρ ≈ 0.75, or 32 cores. Capacity is the right long-term answer and the wrong emergency one: it takes minutes to arrive and the retries make the target a moving one.

**What a weak answer misses.** Saying "latency doubles" at 600 req/s (it is unbounded). Not noticing the retries double the load. Not noticing that the server wastes capacity on abandoned requests. Proposing only "add instances."

</details>

## Part 3 — Twenty instances, one dashboard

:::warning[Attempt first]
A fleet of 20 identical instances serves equal traffic. Nineteen report a p99 of 120 ms; one reports a p99 of 900 ms (and roughly 40% of *its* requests exceed 200 ms). The dashboard shows "fleet p99" as the average of the twenty instance p99s: 159 ms. The SLO is p99 under 200 ms.

(1) Is the SLO being met? Show your reasoning. (2) A page makes 8 parallel calls to this service, each to a random instance. What fraction of page loads exceed 200 ms? (3) What should the dashboard compute instead, and what second panel would have caught this?
:::

<details>
<summary>Solution</summary>

**Is the SLO met?** The dashboard's 159 ms is not a p99 of anything — percentiles cannot be averaged. Reason from the population instead. The degraded instance carries 1/20 = 5% of requests, and 40% of those exceed 200 ms: that is **2% of all requests over 200 ms from that instance alone**. The healthy instances add at most 0.95% (1% of their requests take longer than 120 ms, and we do not know how many of those take longer than 200). So **2 to 3% of requests exceed 200 ms**, and the fleet p99 is *above* 200 ms — probably well above, since the slow instance's tail extends to 900 ms and beyond. **The SLO is being violated while the dashboard shows it comfortably met.**

**Page loads.** Each of the eight calls is slow with a probability of 2% because of the bad instance: 1 − 0.98⁸ ≈ **15%** of the page loads. If all of the healthy instances' slowest 1% also took longer than 200 ms, it would be 1 − 0.97⁸ ≈ 21%. So **one page load in five to seven exceeds 200 ms.** One bad host out of twenty made the product slow for at least 15% of the page views, and the dashboard said 159 ms.

**What to compute.** The fleet p99 from the *merged distribution* — sum the per-instance histograms (Prometheus classic or native histograms are designed for this) and take the quantile of the sum. And a second panel: **per-instance p99, all twenty lines, or the max across instances.** The merged number tells you the users' experience; the per-instance view tells you *why*, and would have shown one line at 900 ms the moment the host degraded. Alert on both: the merged p99 against the SLO, and the per-instance maximum against a threshold, because a single bad host is the most common cause of a tail regression and the easiest to fix (drain it).

**What a weak answer misses.** Accepting the 159 ms. Averaging in a different way (weighted by traffic) and thinking that fixes it — it does not; no combination of per-instance percentiles gives the fleet percentile. Not applying the fan-out formula to the "random instance" part.

</details>

## Part 4 — The upload flow

:::warning[Attempt first]
A file-upload endpoint does, in order: (1) write the bytes to object storage; (2) insert a metadata row in PostgreSQL; (3) enqueue a thumbnail-generation job; (4) return the file ID to the client. The client retries the whole request on any error or timeout.

Build the failure table from Chapter 6 for this flow (fails before / fails after with lost reply / slow / retried / process dies here — for each step). Identify every way the system can end up with orphaned bytes, orphaned metadata, a job for a missing file, or a duplicate file. Then redesign the flow so that every cell is either harmless or explicitly accepted. State what you require of the client.
:::

<details>
<summary>Solution</summary>

**The table, as designed.**

| Step | Fails before | Fails after (reply lost) | Slow | Retried | Dies here |
|---|---|---|---|---|---|
| 1. Write bytes | nothing happened; retry is clean | bytes written; client retries; **second copy of bytes** (new key) — orphan | client times out; retries; **two uploads in flight** | as above | bytes written, nothing else → **orphaned bytes** |
| 2. Insert metadata | orphaned bytes from step 1 | row exists; retry inserts **duplicate row** pointing at a new upload | client times out mid-transaction | duplicate rows and duplicate bytes | row and bytes, no job → **file never gets a thumbnail** |
| 3. Enqueue job | file exists, no thumbnail | job enqueued; retry enqueues **duplicate job** | — | duplicate jobs | job may or may not exist |
| 4. Return ID | client never learns the ID; retries everything → **full duplicate** | — | — | — | — |

Every column has a failure that produces garbage, and the retry column turns each into a duplicate. The root cause is that nothing identifies "this upload" across attempts.

**The redesign.**

*Require an upload ID from the client* (a UUID generated per logical upload, reused on retry). This is the idempotency key, and without it no server-side design is safe.

*Reorder so the durable record comes first, in a pending state.* (1) `INSERT INTO files (id, state) VALUES ($upload_id, 'pending') ON CONFLICT (id) DO NOTHING` — idempotent; a retry finds the row. (2) Write the bytes to object storage at a key *derived from the upload ID* (`files/{id}`), so a retry overwrites the same object rather than creating a second one — object storage PUTs are idempotent when the key is fixed. (3) `UPDATE files SET state = 'ready' WHERE id = $upload_id` — idempotent. (4) Enqueue the thumbnail job *from the state change*, not from a separate call: either a transactional outbox row written in the same transaction as step 3, or a poller that looks for `ready` files without thumbnails. Either way the job is derived from durable state, and a duplicate job is harmless if the thumbnail is written to a deterministic key (`thumbs/{id}`) with the same PUT-is-idempotent property. (5) Return the ID; on retry after a lost reply, the row is already `ready` and the response is the same.

*Accept and clean up the residual.* A crash between steps 1 and 3 leaves a `pending` row, possibly with bytes. That is the one state the design permits, and it is bounded: a janitor deletes `pending` rows (and their objects) older than, say, 24 hours. The client, whose retry would have completed the upload, has either done so or given up.

**The table, redesigned.** Every "fails after" cell becomes "retry converges to the same state"; every "dies here" cell becomes "pending row, cleaned up by the janitor"; every "retried" cell becomes "idempotent". Orphaned bytes without a row cannot occur (the row comes first); a row without bytes is `pending`, never `ready`; a job for a missing file cannot occur (the job is derived from `ready`); a duplicate file cannot occur (one ID, one key).

**What a weak answer misses.** Trying to fix it with ordering alone (there is no order of these three writes that is safe under retry without an idempotency key). Wrapping steps 1–3 in "a transaction" — object storage and the queue are not in the database's transaction. Not specifying who generates the ID.

**Follow-up.** What if the client cannot be changed? (Derive the key from a content hash: two uploads of the same bytes map to the same object — but the client must send the hash first, or the server must buffer the whole upload before writing, which changes the memory story. There is no free lunch; that is the point of asking.)

</details>

## Part 5 — The caching decision

:::warning[Attempt first]
A team of four runs a read-heavy service on 10 instances at ~8,000 requests/s total. Each request reads one price list from the database and answers with a few prices from it. The database is at 70% CPU and product wants a 3× traffic increase to be survivable. A measured trace shows: 85% of the reads are for the same 2,000 price lists, about 100 KB each, 200 MB together; a list changes roughly every 10 minutes; product confirms 30 seconds of staleness is acceptable.

Options on the table: (A) an in-process cache per instance; (B) a managed Redis cluster shared by all instances; (C) both, as two tiers.

Write the decision record — constraints, options with costs (use the numbers from Chapter 2), decision, consequences accepted, revisit triggers. Then state the constraint that, if changed, flips the decision.
:::

<details>
<summary>Solution</summary>

**Constraints.** 8,000 req/s today, 24,000 req/s target; 85% of the reads go to a working set of 2,000 objects, 200 MB; 30 s staleness acceptable; values change every ~10 min; database at 70% CPU is the resource under pressure; team of four with no cache infrastructure today; 10 instances, so 10 cold starts on every deploy.

**Option A — in-process.** 200 MB fits comfortably in each instance. A hit costs ~100–200 ns. Staleness: a 30 s TTL meets the requirement with no invalidation machinery at all. But is the hit ratio still 85% if ten caches forget everything every 30 seconds? Calculate it: each instance loads each object at most once per TTL, that is 2,000 / 30 s ≈ 67 loads per second, **670 for the fleet, no matter how much traffic there is**. Compared with 24,000 × 0.85 = 20,400 reads of these objects, that is 3%. Cost: 10 copies of 200 MB (2 GB fleet-wide — trivial); each instance warms independently, so a deploy produces 10 cold caches and a burst of database misses (the stampede risk from Module 09 — mitigated by single-flight and TTL jitter, and by rolling deploys that warm one instance at a time). No new infrastructure; no new on-call.

**Option B — shared Redis.** Only 67 loads per second instead of 670. But a hit costs ~500 µs (a same-zone round trip) plus the transfer and decoding of 100 KB — at least 2,500× slower than A per hit — and 20,400 hits/s × 100 KB = 2 GB/s, 16 Gbit/s out of the cache servers. Cost: a managed cluster (money, and a new dependency on the request path — if Redis is down, is the service down?); invalidation is not needed either (TTL suffices); one warm cache survives deploys, which is the real advantage. Adds a failure domain and a lot of network traffic for a benefit the constraints do not require.

**Option C — two tiers.** A's latency plus B's warm-after-deploy property, at the cost of both systems and two staleness windows to reason about. Justified when the working set does not fit in one instance *and* deploy stampedes are a real problem. Neither is true here.

**Decision: A.** The constraints that decided it: the working set fits per instance; 30 s staleness makes TTL sufficient; the team should not take on a cluster for no requirement it has. Effect on the database at 24,000 req/s: 15% of the reads (3,600/s) plus 670 loads = **about 4,300 reads/s, a little more than half of today's 8,000**. The 3× target is met with no database change.

**Consequences accepted.** Ten cold starts per deploy — mitigate with rolling deploys and single-flight on miss. Per-instance staleness can differ by up to 30 s between instances (a user could see a new value then an old one across two requests) — acceptable per product; if not, that is the trigger below.

**Revisit when.** The working set exceeds ~25% of instance memory (then it no longer fits, and B or C wins); staleness tolerance drops under ~5 s (then TTL is no longer enough and you need event-driven invalidation — at which point a shared cache with pub/sub invalidation becomes attractive); or per-instance inconsistency becomes a product complaint.

**The flipping constraint.** Staleness tolerance. At 30 s, A wins outright; at 1 s, you need invalidation, and invalidation across 10 in-process caches requires a broadcast, which is most of the way to running the shared system anyway. The *number* of objects is the other, and it is the one that people miss. Take the same 200 MB as 200,000 objects of 1 KB. At the target, one instance reads 2,040 of them per second, so an object is asked for 0.3 times per TTL: most reads find nothing, and the hit ratio of the in-process cache falls to about 23% (0.3 / 1.3). Shared by ten instances, it is 3 reads per TTL and 75%. Now B wins. [Module 09](../09-caching/01-why-caching-works.md) has the formula.

**What a weak answer misses.** Choosing Redis because "it is what people use for caching" without pricing the per-hit cost against the requirement. Not noticing that a 200 MB working set fits per instance. Taking the 85% for granted without asking how often an entry is read before it expires. Not naming staleness as the deciding constraint.

</details>

## Part 6 — Investigation order

:::warning[Attempt first]
You operate a service at 20,000 requests/s across 30 instances. Over fifteen minutes, p99 latency rose from 80 ms to 2 s. CPU utilization is 40% and flat. Nothing was deployed. You have dashboards, logs, and shell access.

List, in order, the first eight things you would look at. For each, say what evidence it would give you and what it would rule in or out. You are being graded on the *order and the reasoning*, not on finding the cause — you have not learned most of the mechanisms yet.
:::

<details>
<summary>Solution</summary>

A defensible order, with the reasoning. Yours need not match exactly; it must move from *confirming and scoping* to *what changed* to *what is saturated* to *shape* before it reaches mechanisms, and it must mitigate before it root-causes if users are affected.

**1. Confirm and scope the symptom.** Which percentiles moved — p50 too, or only p99? Which endpoints? All 30 instances, or a few? One zone? A p50 that moved says the whole path slowed (a dependency, a lock on the hot path, saturation); a p50 that did not says a tail cause (contention on a rare path, GC, one bad host, a slow subset of requests). Three instances at 2 s and twenty-seven at 80 ms is a host problem, not a system problem, and the mitigation is to drain them. *Rules out:* half the hypothesis space in two minutes.

**2. What changed.** No deploy — but configuration, feature flags, a dependency's deploy, a certificate rotation, a scheduled job, a traffic change (volume, mix, a new client, a crawler), or *data* growth (a table crossed a size where an index stopped fitting in memory; a hot key appeared). "Nothing changed" is never true; something did. Look at the request rate and mix over the last hour first — a traffic change is the most common "nothing changed".

**3. Saturation, resource by resource — with Little's Law.** CPU at 40% says the time is not being spent computing; it is being spent *waiting*. Waiting on what has a queue: in-flight request count (in-flight = rate × *mean* latency: if the mean rose as much as the p99, there are 25× as many — did the goroutine count follow?), connection-pool wait time, downstream call concurrency, memory and GC (is the heap growing? are GC pauses visible?), file descriptors, disk I/O on the instances, network errors. Each is a queue with a utilization; find the one near 1. *This is the Chapter 4 step.*

**4. Dependencies' latency and error rates.** Database query latency, cache hit ratio (a cache node that restarted 15 minutes ago produces exactly this signature: hit ratio drops, database load rises, latency follows), downstream services' p99, DNS resolution time. The service is waiting; the dependencies are the usual suspects. Compare their latency *as seen from this service* with their own dashboards — a discrepancy points at the network or at connection handling between them.

**5. Errors, timeouts, retries.** Did the error rate move? Are timeouts firing and retries amplifying load on a dependency? A rising retry rate turns a mild dependency slowdown into a severe one, and the retry configuration is the thing to change first.

**6. The shape of the distribution over time.** Did the p99 climb gradually (a resource filling up: a leak, a queue growing, data growth) or step (an event: a restart, a config push, a partition)? Is it periodic (GC, a cron job)? Gradual over 15 minutes with flat CPU suggests something filling — a pool, a queue, memory, a cache going cold and staying cold.

**7. Per-instance and per-host signals.** If step 1 showed a subset, now look at those hosts: their neighbours, their disk, their network, their GC. If it showed the fleet, look for a shared cause: one dependency, one shard, one hot key.

**8. Mitigate, then root-cause.** By now there is usually a leading hypothesis. If users are affected, act on it before proving it: drain the bad hosts, shed load, disable the retry storm, fail over the dependency, restart the thing that is leaking. Then use the profile, the traces, and the logs to prove the mechanism — which is what Modules 04, 15, and 16 will teach you to do.

**Which modules make each step concrete.** Step 3 is [Module 10](../10-scalability/03-bottleneck-analysis.md) (the USE method) and Module 04 (GC, goroutines); step 4 is Modules 08 and 09; step 5 is [Module 17](../17-reliability/11-incidents.md); step 6 is [Module 15](../15-observability/09-debugging-distributed-systems.md); the tail mechanisms are [Module 16](../16-performance/03-tail-latency.md). The *order* is what this module teaches, and it does not change.

**What a weak answer looks like.** Starting with "take a CPU profile" (CPU is at 40%; the profile will show idle). Starting with "check the logs" (for what?). Guessing a cause ("probably the database") before scoping. Not mentioning traffic as a possible change. Root-causing while users wait.

</details>

## Rubric

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| Estimation | A single number, no peak factor, no units stated | Formula, peak factor, a range | Range with the dominant assumption named and the question that would collapse it |
| Queueing | "Latency doubles" | Computes ρ and identifies instability | Time-to-timeout, retry amplification, wasted work, and a mitigation with numbers |
| Distributions | Accepts averaged p99s | Rejects averaging; applies fan-out | Computes the population fraction, the page-load impact, and names the second panel |
| Failure-first | Reorders steps | Builds the table; finds the duplicates | Idempotency key, derived keys, state-first ordering, janitor for the residual, and what the client must provide |
| Trade-offs | Picks a tool by reputation | Lists options and costs | Constraints with numbers, the deciding constraint, accepted consequences, revisit triggers, and the flipping constraint |
| Investigation | Starts from a guess or a profile | Scopes first | Confirm → scope → change → saturation → dependencies → shape → mitigate, with what each step rules out |

Strong on four or more: proceed to Module 02. Adequate on most: proceed, but reread the chapters behind the weak parts first and note them in the knowledge map. Weak on two or more: redo those parts after a week; the material in later modules assumes them.

## After the checkpoint

Update the [Knowledge Map](../00-orientation/08-knowledge-map.md): mark Module 01's concepts, and record any weak areas this checkpoint exposed. Add to the [Engineering Checklist](../00-orientation/09-engineering-checklist.md) any question you wish you had asked before opening a solution. Then start [Module 02 · Operating Systems](../02-operating-systems/index.md).
