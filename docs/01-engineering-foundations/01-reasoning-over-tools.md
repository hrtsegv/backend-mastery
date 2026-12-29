---
title: "Reasoning over tools"
description: What this curriculum optimizes for, the question framework that runs through every chapter, and how to work through the material so that it changes how you think rather than what you have read.
---

# Reasoning over tools

An engineer has used Redis in production for four years. Asked "what happens to your service if the Redis node restarts during peak traffic?", they say "we'd get cache misses for a while". Asked how long "a while" is, what the database's load looks like during it, whether the service survives it, and what they would change if it did not, they have nothing — not because they are weak, but because nothing they did with Redis ever required them to know. The tool worked, so the mechanism stayed invisible.

That gap — between *having used* something and *understanding* it well enough to predict its behavior under load, failure, and change — is what this curriculum closes. This chapter explains what that means in practice, gives you the question framework you will apply hundreds of times, and shows you how to work through the material so it sticks.

:::tip[Predict first]
Service A calls service B with a 2-second timeout and up to 3 retries with no backoff. B goes down completely. Write down: (1) how long a single request to A takes to fail, and (2) how much load B's *health check endpoint and network* see from A, relative to normal, while B is down. Do it before reading on; it takes thirty seconds.
:::

## What "reasoning over tools" means

A tool is a thing you configure. A mechanism is the thing the tool does, which exists whether or not the tool does. Connection pooling is a mechanism; `database/sql`'s pool is a tool. A write-ahead log is a mechanism; PostgreSQL's WAL is a tool. Consensus is a mechanism; etcd is a tool.

Tools change every few years. Mechanisms do not: a log-structured merge tree in 2026 solves the same problem, with the same trade-offs, as the one in the 1996 paper. If you learn tools, your knowledge depreciates; if you learn mechanisms, every new tool becomes a few hours of reading: *which mechanisms is this, configured how, and where will it break?*

Concretely, "understanding" a mechanism in this curriculum means you can answer ten questions about it without looking anything up:

| # | Question | What it forces you to know |
|---|---|---|
| 1 | **Why does this exist?** | The failure or limit that made someone build it. |
| 2 | **What problem does it solve — precisely?** | The boundary of the problem; what is *not* solved. |
| 3 | **What does it assume?** | The conditions under which its guarantees hold. |
| 4 | **What does it cost?** | Latency, throughput, memory, money, complexity, operational burden. |
| 5 | **What happens when it fails?** | Its own failure modes and what they do to the system around it. |
| 6 | **What happens at 10× scale?** | Which resource saturates first. |
| 7 | **What happens at 100× scale?** | Whether the design survives at all, or must change shape. |
| 8 | **What happens under partial failure?** | Behavior when a dependency is slow, or when half the network is gone. |
| 9 | **What are the alternatives?** | The design space it sits in, and the neighbors it was chosen over. |
| 10 | **When should you *not* use it?** | The constraints under which it is the wrong answer. |

These are the same questions a strong interviewer asks, in the same order a strong engineer asks them of their own design. They are the spine of every module.

## The framework, applied

Frameworks are cheap to state and expensive to apply. Here it is applied to something you have used many times: **an asynchronous queue between two services** — an order service publishes "order placed" and a fulfillment service consumes it.

**1. Why does it exist?** Because a synchronous call couples the two services in *time* (fulfillment must be up and fast for orders to succeed), in *load* (a burst of orders is a burst of fulfillment work, immediately), and in *failure* (fulfillment's outage is the order service's outage). The queue exists to break those three couplings.

**2. What problem does it solve — precisely?** It lets the producer finish without the consumer being available, and it absorbs bursts. It does *not* solve: exactly-once processing (the consumer will see duplicates), ordering across keys (only within a partition, if the broker has partitions), or the question of what happens to the order if the consumer never manages to process it.

**3. What does it assume?** That the work can be done later — the user does not need fulfillment to have happened when the order response returns. That the consumer is idempotent, or that duplicates are acceptable. That the broker is at least as available as the two services combined, since it is now on the path. That the queue is bounded in practice — that consumers keep up on average — because an unbounded queue is a promise to store infinite work.

**4. What does it cost?** A broker to run, with its own storage, replication, and failure modes. A second write on the producer side, which is now a *dual write* (database *and* queue) with its own consistency problem. Latency: the consumer sees the message milliseconds to seconds later, and much later during a backlog. Debuggability: a request is now a trace across a broker; "did the order get fulfilled?" becomes a question about offsets and consumer lag rather than a response code.

**5. What happens when it fails?** If the broker is down, the producer must choose: fail the order, or store the event locally and retry (which is the outbox pattern, and needs a design). If the consumer crashes after processing but before acknowledging, the message is redelivered — a duplicate. If the consumer is slow, lag grows; nobody notices until the "order placed 40 minutes ago, not fulfilled" tickets arrive. If a message cannot be processed (bad data), it is retried forever and blocks everything behind it unless there is a dead-letter policy.

**6. At 10×?** Say 50 orders/second becomes 500. The broker does not care. The consumer's throughput must go up 10×; if its work is 40 ms per message and it is single-threaded, it maxes out at 25/s and lag grows without bound at 500/s. The fix is parallelism, which requires partitioning, which raises the ordering question from item 2.

**7. At 100×?** 5,000 orders/second. Now the broker's own capacity, retention (5,000 × 1 KB × 86,400 s ≈ 430 GB/day), partition count, and the downstream database writes from the consumer all matter. The design probably survives, but the operational surface is now a platform team's job.

**8. Under partial failure?** The consumer's database is slow (not down). The consumer's per-message time goes from 40 ms to 400 ms. Throughput drops 10×; lag grows; if the consumer has a processing timeout and retries, it now generates duplicate database writes on top of a slow database. The queue did not cause this, but it hides it: the producer sees nothing wrong.

**9. Alternatives?** A synchronous call with a timeout and a compensating "fulfillment pending" state. A database table used as a queue with `SELECT ... FOR UPDATE SKIP LOCKED` — no new infrastructure, transactional with the order write, entirely adequate at 50/s and probably at 500/s. A change-data-capture stream off the orders table, which removes the dual write. A scheduled batch job, if fulfillment does not need to be near-real-time.

**10. When not?** When the producer needs the result (then it is a synchronous call in disguise). When volume is low enough that a database table does the job with strictly less machinery. When the team cannot operate a broker. When ordering or exactly-once semantics are required and nobody is prepared to design for them at the consumer.

Notice what the ten questions produced: a list of *design obligations* (idempotent consumer, dead-letter policy, lag alerting, outbox or CDC, partition key) and a *decision boundary* (below some volume, use the database). That is what understanding looks like. "We use Kafka for that" is what it looks like when the questions were skipped.

## How to work through this curriculum

The material is built so that you cannot read it passively for long. Every chapter has at least one of the following, and most have several.

**Predict first.** A prompt before an explanation. Write your prediction in `notes/` — a sentence is enough — then read on. When the prediction is wrong, that is the most valuable moment in the chapter: it marks the exact place where your model of the system diverged from the system. Keep the wrong predictions. Over months they become a map of what you actually learned.

**Experiments.** Runnable programs or shell sessions that let you *observe* a claim. Run them. Then change one variable and predict the new result before running again. Chapters 2, 4, and 5 in this module each have one; by the end of the curriculum you will have run dozens and written a few yourself.

**Exercises.** Typed by what they train: *design*, *debugging* (deliberately flawed code you must diagnose), *estimation*, *implementation*, *performance*, *failure injection*, *code review*. Do the ones in your weakest category first, not your strongest.

**Checkpoints.** The last chapter of every module is a set of scenarios with an *Attempt first* section. The solutions are collapsed. The rule is simple: do not open a solution until you have written your answer. An answer you write and then compare to the solution teaches you something; a solution you read teaches you that the solution was reasonable, which is nearly worthless.

**Projects.** Introduced when the theory makes them meaningful. Their difficulty is at the boundaries — shutdown, cancellation, crash, partition, overload — not in the happy path. The happy path is the easy part and is usually done first; do not stop there.

**The loop.** Where a chapter can, it runs *Concept → Example → Reasoning → Implementation → Experiment → Exercise → Reflection*. Reflection is the step people skip: a few lines in your notes on what surprised you and what you would now do differently in a system you actually operate.

## How claims are tagged

You will see four tags on claims about system behavior throughout the book. They exist because "how it works" answers are only useful if you know how much weight they bear.

- **[Guaranteed]** — specified behavior: a language spec, a memory model, an RFC, a documented API contract. `sync.Once.Do` does not return until `f` has completed — **[Guaranteed]**, it is in the documentation, and code may depend on it.
- **[Implementation detail]** — true of a named version of a named implementation, and liable to change. Go's `map` uses Swiss tables — **[Implementation detail, Go 1.24+]**; nothing in the spec says so, and code must not depend on it.
- **[Common practice]** — what the industry usually does. Exposing health checks at `/healthz` — **[Common practice]**; a convention, not a rule.
- **[Approximation]** — a model that is useful for reasoning and wrong in the corners. "Main memory access costs about 100 ns" — **[Approximation]**; in the next chapter you will measure it and find it is often two or three times that.

When you write design documents or explain a decision, use the same distinctions. An engineer who says "PostgreSQL guarantees X" when X is a default setting, or "TCP guarantees delivery" when they mean "TCP retransmits", loses credibility with the people who know the difference — and those are the people who decide whether you are senior.

## What a strong answer looks like

The bar for this curriculum is set by one comparison. Take the question: *"Why do we set timeouts on outbound calls?"*

A **weak** answer: "So that requests don't hang forever." True, and it tells the listener nothing they could not have guessed.

An **adequate** answer: "Without a timeout, a slow dependency ties up our goroutines and connections; enough of them and we exhaust the pool and stop serving even the requests that don't need that dependency."

A **strong** answer adds mechanism, numbers, and consequences: "A timeout bounds how long a request holds resources — a goroutine, a pooled connection, a slot in an upstream's accept queue. Without it, a dependency that goes from 20 ms to 20 s multiplies our in-flight requests by a thousand at the same request rate — Little's Law — and we run out of something long before that. The timeout also *defines* the failure: a request that times out is ambiguous, because the dependency may have done the work, so whatever we do next — retry, fail, fallback — has to be safe under that ambiguity. And the value matters: a timeout longer than the caller's own deadline is a timeout that never fires, and a timeout shorter than the dependency's p99 turns one percent of good requests into failures and retries, which raises load on the dependency exactly when it is struggling."

The strong answer is not longer for the sake of length. It is longer because it contains the mechanism (resource holding), the quantitative reasoning (Little's Law), the consequence (ambiguity, retry safety), and the trade-off (the value). That is the shape of every answer this curriculum is trying to make reflexive.

## Solution to the prediction

A single request to A makes four attempts (one plus three retries), each waiting the full 2 s because B is down and, say, the connection is accepted by a load balancer or refused slowly. That is **8 seconds** to fail — during which A's goroutine, memory, and possibly an inbound connection are held. If B's failure is "connection refused" rather than "accepted then silent", each attempt fails in a millisecond and the whole thing takes a few milliseconds; the *mode* of failure changes the answer by three orders of magnitude, which is the first lesson of failure-first thinking.

B's inbound load during the outage is **4× normal** — every request that would have been one call is now four. If B is *partially* down (say it is slow, not dead), that 4× is applied to a system that is already struggling, which is how retries turn a slow dependency into a dead one. [Module 17](../17-reliability/04-timeouts-across-the-graph.md) makes this quantitative; for now, notice that the "helpful" retry policy is the most dangerous line in the configuration.

If your predictions were right, good — the rest of the module will move faster. If they were wrong, you have just learned exactly what this curriculum is for.

## Exercises

1. **Design.** Take a component you operate today — a connection pool, a cache, a retry policy, a cron job, a load balancer — and answer the ten questions in writing, with numbers where you have them. Two pages maximum. Note which questions you could not answer; those are your first entries in the knowledge map's weak-areas section.
2. **Reflection.** Find one claim in your team's documentation or code comments that is stated as guaranteed but is actually an implementation detail or a convention. Write down what would break if it stopped being true.
3. **Estimation (warm-up for Chapter 3).** Your service handles 2,000 requests per second with a mean latency of 30 ms. How many requests are in flight at any moment? Now the mean latency goes to 3 s because a dependency degrades. How many are in flight? What resource runs out first in your service?

## Summary

- The curriculum teaches mechanisms, not tools, because mechanisms do not depreciate and every tool is a configuration of mechanisms.
- Ten questions define what "understanding" means; apply them until they are reflexive.
- Work actively: predict before reading, run experiments, attempt checkpoints before opening solutions, keep wrong predictions.
- Claims carry tags — guaranteed, implementation detail, common practice, approximation — and so should yours.
- The bar is the strong answer: mechanism, numbers, consequences, trade-offs.

## Further reading

- [Notes on Distributed Systems for Young Bloods](https://www.somethingsimilar.com/2013/01/14/notes-on-distributed-systems-for-young-bloods/) — Jeff Hodges (blog, 2013). Short, dense, and still the best statement of the mindset this curriculum is trying to build; nearly every paragraph is a chapter here.
- [A Philosophy of Software Design](https://web.stanford.edu/~ouster/cgi-bin/book.php) — John Ousterhout (book). The chapter on complexity and the one on "define errors out of existence" are the best short treatment of engineering judgment about design; Module 23 returns to it.
- [The Go Memory Model](https://go.dev/ref/mem) — go.dev/ref/mem (docs). Read the first two sections now, not for the details, but to see what a **[Guaranteed]** claim looks like when it is written carefully.
