---
title: "Trade-off reasoning"
description: How engineering decisions are actually made — constraints, options, costs, and what would change the answer — with a lightweight decision record, the cargo-cult taxonomy, and how to disagree with a best practice.
---

# Trade-off reasoning

Two engineers argue for forty minutes about whether a background-job system should use Kafka or a PostgreSQL table. One cites "industry standard"; the other cites "simplicity". Neither has said how many jobs per second there are, whether ordering matters, who will be on call for the broker, or what it would cost to be wrong in either direction. They are arguing about tools. The decision is about constraints, and nobody has listed them.

Every architecture decision is a trade-off, and the quality of a decision is determined less by the option chosen than by whether the constraints were stated, the alternatives were costed, and the reasons were written down for the person who will inherit the system. This chapter gives you the shape of a good decision, a format for recording it in ten minutes, a vocabulary for classifying the practices you will be asked to follow, and a method for pushing back on "best practice" without being a contrarian.

:::tip[Predict first]
A team has a background workload of about 400 jobs per second, a PostgreSQL primary running at 30% load, and no message broker. Someone proposes Kafka. Write down three constraints that, if true, would make Kafka the right choice — and three that would make a PostgreSQL job table the right choice. Numbers where possible.
:::

## The shape of a decision

"Use X because X is best" is not a decision; it is a preference. A decision has four parts, in order:

1. **Constraints.** What must be true. Functional requirements (ordering, delivery guarantees, latency), scale (with the numbers from Chapter 3), operational (who runs it, what the team knows, what is already deployed), economic (cost per month, cost to build), time (when it must ship), and risk (what happens if it is wrong, and whether it can be undone). Some constraints are hard — physics, compliance, a contractual SLA; most are soft and negotiable, and knowing which is which is half the work.
2. **Options.** Two to four genuinely different designs, including the boring one. If there is only one option, the decision was made before the analysis and the analysis is theatre.
3. **Costs.** Each option scored against the constraints that matter, in the same units where possible. Not "Kafka is more complex" but "Kafka adds a three-node cluster, a new on-call rotation, and ~2 engineer-weeks of client work; it removes a table that will need vacuuming at 10× volume."
4. **Decision, and what would change it.** The choice, the constraints that drove it, the costs accepted, and the *triggers* that should reopen the question: "revisit when sustained load exceeds 5k jobs/s or when a second consumer needs the same events."

The fourth part is what most decisions are missing, and it is the part that saves the next engineer. A decision without triggers is a decision that will be defended long after its constraints stopped holding.

### Reversibility changes the amount of analysis

Some decisions are cheap to undo: a library choice, a retry policy, a cache TTL. Some are not: a database engine, a data model, a public API, a message format with a year of retained history. The cost of being wrong — not the probability — determines how much analysis a decision deserves. Spend an hour on a reversible one and ship it; spend a week and a prototype on an irreversible one. Treating every decision as irreversible is paralysis; treating an irreversible one as reversible is how a company ends up with three databases. (The "one-way door / two-way door" framing is **[Common practice]**, popularized by Amazon; the underlying idea is expected cost of error.)

### Costs are not symmetric

Over-engineering costs time, money, and complexity that compounds. Under-engineering costs an outage, a migration, and the time to do it again under pressure. These are different currencies with different exchange rates in different situations: a startup with six months of runway should under-engineer almost everything; a payments system should over-engineer its ledger. Ask, for each option, "what does it cost to be wrong *in this direction*?" — the answer is rarely the same on both sides.

## A decision record in ten minutes

The format below is deliberately lighter than a full Architecture Decision Record. It fits in a pull request description, a wiki page, or a comment at the top of a package. The point is that it exists.

```
# ADR: Background job execution

## Context (constraints)
- ~400 jobs/s sustained, peaks ~1,200/s (measured over 30 days)
- Jobs are idempotent by design (Chapter 6); at-least-once is acceptable
- No cross-job ordering requirement; per-customer ordering is "nice to have"
- Latency: jobs must start within 5 s of enqueue (p99)
- One PostgreSQL primary at ~30% CPU, 8-core; the team operates it already
- No broker in the stack; the team of 6 has no Kafka operational experience
- Retention/replay: not required today; the analytics team "may want events later"

## Options
A. PostgreSQL job table, SELECT ... FOR UPDATE SKIP LOCKED
   + no new infrastructure; transactional with the writes that enqueue jobs
   + SKIP LOCKED sustains thousands of jobs/s on this hardware
   - table churn: 400 inserts+deletes/s → vacuum load; needs monitoring
   - one consumer group only; replay impossible without a second table
B. Kafka
   + replay, multiple consumers, partitioned ordering for free
   + scales far past our numbers
   - 3-node cluster + ZooKeeper/KRaft + on-call; ~2 eng-weeks client work
   - the dual-write problem: enqueue is no longer in the job's transaction (needs an outbox)
C. Managed queue (SQS-class)
   + nothing to operate; at-least-once matches our needs
   - ~$0.40/million requests (list price, late 2026); ~1B jobs/month × 3 requests
     (send, receive, delete) → ~$1,250/month, a tenth of it with full batches
   - added latency (tens of ms) and the same dual-write problem as B

## Decision
A. The constraints that decided it: no ordering/replay requirement, existing
PostgreSQL headroom, team expertise, and the transactional enqueue.

## Consequences accepted
- Vacuum/bloat on the jobs table must be monitored; partition by day if it grows.
- A future replay requirement means migrating to B; the job schema will be
  designed so an outbox can be added without changing producers.

## Revisit when
- sustained load > 5k jobs/s, or the primary exceeds 60% CPU at peak
- a second consumer needs the same events, or replay is required
- the analytics team's "may want events" becomes a requirement
```

Every number in the context is either measured or flagged; every option has a plus and a minus; the decision names its drivers; the triggers are checkable. When one of them fires in eighteen months, the engineer on duty knows exactly what to reconsider and why the original team chose as they did. That is the whole value of the document, and it costs ten minutes.

## The cargo-cult taxonomy

Much of what you are told to do in backend engineering is presented as a rule. Almost none of it is. Each practice belongs to one of seven categories, and knowing which lets you follow it for the right reason — or skip it when its reason does not apply.

**Useful abstraction.** A concept that hides complexity behind a stable boundary and earns its keep everywhere. `io.Reader`; a connection pool; a transaction. Use it without ceremony. The danger is the *premature* abstraction — the interface with one implementation, the "platform" for a single use case — which is a trade-off masquerading as an abstraction.

**Implementation detail.** True of a particular system at a particular version. PostgreSQL uses a process per connection (**[Implementation detail]**, and the reason its connections are expensive); Go randomizes map iteration order (**[Implementation detail]**, deliberately, so that you cannot depend on it). Know these; never build on them without a test that will fail when they change.

**Convention.** A shared choice that has value *because* it is shared, not because it is right. Health checks at `/healthz`; configuration in environment variables; port 8080; semantic versioning; REST's use of HTTP verbs. Follow conventions by default — the value is in not surprising people — and break them only when the reason is worth the surprise.

**Historical artifact.** A practice whose reason expired. Linux holds a closed TCP connection in `TIME_WAIT` for 60 seconds (**[Implementation detail]**, a constant in the kernel) because the 1981 TCP specification says to wait twice the "maximum segment lifetime" — a lifetime the specification set at two minutes for networks that no longer exist, and that Linux quietly shortened to thirty seconds. A default file-descriptor limit of 1,024 comes from a `select()` bitmap size. Eighty-column limits come from punched cards. Five-minute cache TTLs come from someone's first guess. Artifacts are harmless until one becomes your bottleneck; then knowing it is an artifact tells you it can be changed.

**Trade-off.** A choice with costs on both sides where the right answer depends on constraints. Monolith vs. microservices. Sequential vs. random primary keys. Synchronous vs. asynchronous. Strong vs. eventual consistency. Kubernetes vs. something simpler. There is no correct default; there is a correct *process*, which is the one above. Anyone who presents a trade-off as a rule — in either direction — has stopped thinking.

**Workaround.** A practice that compensates for a limitation somewhere else. `sync.Pool` exists because allocation costs GC time. PgBouncer exists because PostgreSQL connections are expensive. Retries exist because networks drop packets. Sidecars exist because polyglot fleets cannot share a library. A workaround is legitimate as long as its limitation exists; when the limitation goes away (a cheaper allocator, a database with cheap connections), the workaround becomes an artifact.

**Production pattern.** A practice with a mechanism and a known failure mode behind it. Exponential backoff *with jitter*: the backoff bounds retry load, the jitter desynchronizes a thundering herd of clients that all failed at the same instant — without jitter, they all retry at the same instant again. Circuit breakers; the transactional outbox; readiness vs. liveness probes. Patterns are the most valuable category and the most cargo-culted: every one is followed by people who do not know the mechanism, and they get it subtly wrong — jitter without backoff, a breaker that never closes, an outbox without a relay. Learn the mechanism; the pattern follows.

When someone says "we should do X because everyone does", classify X. If it is a convention, agree. If it is a pattern, ask what mechanism it implements and whether the failure mode it prevents applies. If it is a trade-off, ask for the constraints. If it is an artifact, ask when its reason expired. If it is a workaround, ask whether the limitation still exists.

## How to disagree with a best practice

A "best practice" is a trade-off whose constraints someone forgot to write down. To disagree with one productively:

1. **Find the constraint it assumes.** "Always use UUIDs for primary keys" assumes IDs must be generated without coordination and that index locality does not matter. "Never `SELECT *`" assumes wide tables and column-order fragility. "Keep services stateless" assumes the state has somewhere better to live. "Cache everything" assumes reads dominate and staleness is tolerable.
2. **Show a case where the constraint does not hold.** A single-writer table with billions of rows and range scans on insertion order is a case where random UUIDs (v4) cost real I/O — every insert lands on a random B-tree page — while a time-ordered ID (a `bigserial`, or a UUIDv7) does not. Now the "best practice" has a boundary.
3. **Test cheaply.** Insert ten million rows both ways on a laptop; measure the index size and the insert rate. Twenty minutes, and the argument is over. Chapter 9 sets up the lab for exactly this.
4. **Write it down** as a decision record with the constraint made explicit, so the next person does not have the argument again.

The goal is not to reject practices; most of them are right most of the time. The goal is to know *why* they are right, which is the same as knowing *when* they are wrong.

## Explaining a decision

A decision that cannot be explained cannot be reviewed, inherited, or corrected. When you explain one — in a document, a review, or an interview — the audience needs four things: the constraints with numbers, the options you rejected and why, what you are giving up with the option you chose, and what would make you change your mind. Adjectives ("scalable", "robust", "simple") carry no information; numbers and mechanisms do. "Kafka is more scalable" is an opinion; "Kafka handles our 100× case and the job table does not, but we are at 1× and the table is transactional with our writes" is a reason.

Write for the reader who arrives in two years with none of your context and an incident to resolve. They do not need to agree with you; they need to understand what you knew and what you assumed.

## Exercises

1. **Design.** Write a decision record, in the format above, for a real decision your team has made or is making. Include numbers. Then read it as the engineer who inherits it in two years: is anything missing that they would need?
2. **Classification.** Classify each of these using the taxonomy, with one sentence of justification: (a) exponential backoff, (b) `SELECT ... FOR UPDATE SKIP LOCKED`, (c) 4 KiB filesystem pages, (d) Go's 2 KiB initial goroutine stack, (e) "one service per team", (f) JSON over HTTP for internal RPC, (g) `GOMAXPROCS` defaulting to the CPU count, (h) a 30-second HTTP client timeout.
3. **Design.** For the configuration service you will build in Module 06, clients need to learn about config changes. Options: poll every N seconds; long-poll; a server-streaming gRPC call; a message topic. Write the constraints (how many clients, how fresh, what happens when the service is down, what the clients can run), then cost each option against them. Do not decide yet; the decision is made in Module 06 with the mechanisms in hand.
4. **Reflection.** Find a "best practice" in your codebase or your team's guidelines. Identify the constraint it assumes. Describe a system you have seen where the constraint did not hold. Was the practice followed there anyway?
5. **Review.** Take the job-queue ADR above and argue for option B. What constraint would you have to add or change to the context for B to win? Is that constraint plausible for the team described?

## Common misconceptions

- **"Simplicity is always the right choice."** Simplicity is a cost function, not a decision. The simplest design that meets the constraints is right; the simplest design that does not is a rewrite waiting to happen.
- **"Industry standard" is a reason.** It is evidence that the option works under *someone's* constraints. Whether those are yours is the question.
- **"We can always change it later."** Sometimes. A data model with a billion rows, a wire format with a year of history, and a public API each have a migration cost that can exceed the original build. Classify the reversibility before relying on it.
- **"A decision record is bureaucracy."** Ten minutes now, or an hour-long argument every time the topic comes up for the next three years.
- **"Best practices are for juniors."** Best practices are trade-offs with the constraints erased. Seniors are the people who can put the constraints back.

## Interview perspective

"Why did you choose X?" and "what would you do differently?" are the questions that separate engineers who have made decisions from engineers who have followed them. A strong answer names the constraints, the alternatives and their costs, what was given up, and what would have changed the decision — the four parts above — in about a minute. A weak answer names the tool and its reputation. Interviewers at strong companies will push on the rejected alternatives ("why not just a table?") and on reversibility ("what did it cost when you had to change it?"); if you have written decision records, you have already rehearsed.

## Solution to the prediction

Constraints that favor Kafka at 400 jobs/s: a *replay* or *audit* requirement (the table cannot replay); *multiple independent consumers* of the same events; *per-key ordering* at high fan-out (partitions give it cheaply); *sustained volume* headed toward tens of thousands per second; an existing Kafka platform with someone already on call for it. Constraints that favor the table: *transactional enqueue* with the business write (no dual-write problem); *no broker* and no expertise for one; *low volume* relative to a primary with headroom; *jobs, not events* — consumed once and deleted; a small team that must minimize the systems it operates. If your list mentioned team and operations as constraints, not just throughput, you are reasoning the way this chapter intends.

## Summary

- A decision is constraints → options → costs → decision plus what would change it; without constraints there is no basis for choosing.
- Reversibility determines how much analysis to spend; the cost of being wrong is asymmetric, and both directions should be priced.
- Record decisions in ten minutes: context with numbers, options with costs, decision, consequences accepted, revisit triggers.
- Classify every practice: abstraction, implementation detail, convention, historical artifact, trade-off, workaround, production pattern — and follow it for its actual reason.
- A best practice is a trade-off with its constraints erased; disagree by putting them back and testing cheaply.

## Further reading

- [Documenting Architecture Decisions](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions) — Michael Nygard (blog, 2011). The original ADR proposal; short, and the source of the "context, decision, consequences" structure.
- [A Philosophy of Software Design](https://web.stanford.edu/~ouster/cgi-bin/book.php) — John Ousterhout (book). Chapters 2–3 on complexity and strategic vs. tactical programming give the cost model behind "simplicity", and chapter 4 on deep modules is the best argument for when an abstraction is worth its cost.
- [Choose Boring Technology](https://mcfunley.com/choose-boring-technology) — Dan McKinley (blog/talk, 2015). The "innovation tokens" framing: a practical model for the operational cost of every new system, and the best short argument for option A in the ADR above.
