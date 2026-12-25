---
title: Engineering Checklist
description: The questions to ask automatically when designing, reviewing, or operating a backend system. Grows with the curriculum.
---

# Engineering Checklist

Questions a strong backend engineer asks *automatically* — of a design, of a PR, of a running system. The goal is not to answer every question every time; it is to notice, reflexively, which ones the current design has not answered.

This list grows. Each module adds the questions it teaches you to ask (marked with the module number). Add your own; the ones you add after being burned are the most valuable.

**Last updated:** 2026-10-23 (Module 01–07 questions; storage recovery/checkpoint review).

## Load and capacity

- What is the expected load — requests/s, events/s, bytes/s — now, at 10×, at 100×? *(01, 10)*
- What is the peak-to-average ratio, and is the system sized for the peak? *(10)*
- What is the working set, and does it fit in memory? Where? *(09)*
- What saturates first: CPU, memory, disk I/O, network, connections, a lock, a single partition, a downstream dependency? *(10)*
- What is the utilization target, and what happens to latency above it? *(01, 10)*
- Is there a queue anywhere? Is it bounded? What happens when it fills? *(05, 10)*
- How many requests are in flight right now (rate × latency), and what does each one hold while it waits? *(01)*
- If the slowest dependency gets 10× slower at the same request rate, what resource runs out first? *(01)*
- What are this process's cgroup limits — `cpu.max`, `memory.max`, `pids.max` — and does the runtime know about them (`GOMAXPROCS`, `GOMEMLIMIT`)? *(02)*
- Which code paths make blocking system calls (files, cgo, DNS), and what bounds the threads they hold? *(02)*
- How many system calls does one request make, and is any of them per-byte, per-line, or per-item? *(02)*
- What is the allocation *rate*, not the heap size? GC frequency follows the rate. *(04)*
- Is there a memory limit the runtime knows about (`GOMEMLIMIT`), or only one the kernel knows about? *(02, 04)*
- Does `GOMAXPROCS` match the CPU actually available to this process? *(02, 04)*
- What bounds in-flight work here — a deadline, a semaphore, a pool size — and which of them actually engages first? *(06)*
- Is the connection pool sized from target throughput × query latency, and does `instances × MaxOpenConns` fit under the database's limit with headroom? *(06)*
- Does a bigger pool solve this, or does it just move the queue into the dependency? *(06)*

## Latency

- What is the latency requirement — p50, p99, p99.9 — and who decided? *(01, 16)*
- How many sequential network round trips are on the critical path? *(03)*
- What fraction of requests reuse a pooled connection, and do we export that number? *(03)*
- What is the idle timeout at **every** hop — client pool, server, load balancer, NAT — and is the client's the shortest? *(03)*
- Is throughput here bounded by the window (`min(rwnd,cwnd)/RTT`) rather than by the link? *(03)*
- How many services does a request fan out to, and what does that do to the tail? *(16)*
- What is the slowest dependency, and is it on the critical path? *(16)*
- Where is time actually spent? Has anyone measured, or is this a guess? *(16)*
- Is this latency figure a mean, a percentile, or an average of percentiles — and from which population? *(01, 15)*
- What per-backend percentile does the end-to-end target require, given the fan-out? *(01, 16)*
- Is this a throughput question or a latency question? A CPU profile cannot see time spent *not running*. *(04, 16)*
- How many runnable goroutines are there relative to `GOMAXPROCS`? Is anything CPU-bound sharing the process with the latency-sensitive path? *(04)*
- Does the tail have a shelf at a suspicious constant (1 ms, a timeout value, a retry interval)? What mechanism has that constant? *(04, 03)*
- Does every outbound call carry a deadline, and does the deadline come from the caller rather than from a constant someone picked? *(06)*
- Is the per-attempt timeout above the dependency's measured p99, or near its median? A timeout near healthy latency converts a slowdown into a dial storm. *(06)*
- Is latency recorded per outcome? An undifferentiated percentile improves during an outage when failing is cheaper than succeeding. *(06)*

## Failure

- What happens when each dependency is unavailable? Slow? Returning errors? Returning garbage? *(01, 11, 17)*
- What is the timeout on every outbound call, and what happens when it fires? *(03, 06, 17)*
- Do the timeouts decrease inward (client > proxy > handler), and does the handler honour `r.Context()` so a client timeout cancels its work? *(03, 12)*
- For each failure class — refused, reset, dial timeout, post-connect timeout — do we know whether the request may have been processed, and is the retry safe? *(03, 11)*
- Is this operation idempotent? What happens if the request is retried — by the client, by a proxy, by a queue? *(11, 14)*
- After a timeout, is the next step safe whether the operation happened, did not happen, or is still happening? *(01, 11)*
- For each side-effecting step: what if it fails before, fails after with the reply lost, is slow, is retried, or the process dies right there? *(01)*
- What is the retry policy, and what does it do to the downstream system during an outage? Is every retry and reconnect jittered, so clients that failed together do not retry together? *(05, 06, 17)*
- When a hot cache key expires, how many requests reach the backend at once? *(05, 09)*
- What is the failure domain? What else fails when this fails? *(17)*
- What is the blast radius of a bad deploy of this component? *(21)*
- Can the system recover on its own after a transient outage, or does it need a human? *(10, 17)*
- What is the behavior when the disk is full? When the clock jumps? When DNS fails? *(02, 11)*
- Does `SIGTERM` actually reach the process (exec form, no shell wrapper), and does the drain fit inside the grace period? *(02, 21)*
- What does the health check measure — the kernel's ability to accept, or the application's ability to serve? Would it notice a deadlock? *(02, 05, 17)*
- If the accept queue fills, what do clients see, and would we know (`ss -tln`, listen overflows)? *(02, 03)*
- Is this error retryable, and is the operation idempotent? If a timeout leaves the outcome unknown, what carries the idempotency key? *(06)*
- What multiple of normal load does our retry policy deliver to a dependency that is failing, and what bounds it fleet-wide — a budget, or only a per-request cap? *(06)*
- Does a circuit breaker here reject requests that would have succeeded? Is this dependency's failure load-induced? *(06)*
- When we shed load, what does our caller do with the rejection — and do they have a budget too? *(06)*
- Is work abandoned when its caller goes away, or does the request context stop at the handler? *(06)*

## State and consistency

- Where is state stored? Who owns it? Who else reads or writes it? *(08, 12)*
- What consistency does the reader actually need — and what does the storage actually provide? *(08, 12)*
- Is there a dual write? What happens if the second write fails? *(14)*
- What happens on concurrent writes to the same key? *(08, 12)*
- What is the source of truth, and what is derived? Can the derived data be rebuilt? *(14)*
- What is durable at the moment the client receives a success response? *(07, 12)*
- Which of the four buffers has the data after this write returns — process, page cache, drive cache, medium — and what call empties the next one? *(02, 07)*
- What filesystem is under this path (overlay, tmpfs, volume, network mount), and does `fsync` mean anything there? *(02, 08)*
- Is this file replaced by rename, or overwritten in place while someone reads it? *(02, 08)*
- What ordering is required, and what ordering is guaranteed? *(11, 14)*

## Storage engines

- What operation establishes durability here, and which bytes and names does it cover? Does acknowledgment follow every required barrier? *(07)*
- Which failure model is promised: process crash, power loss, corruption, device loss? Which tests actually exercise it? *(07)*
- Could this failed operation nevertheless persist, and how does the caller handle the unknown outcome? Does an I/O error poison later durable writes? *(07)*
- Are frame lengths, offsets, decompressed sizes and arithmetic bounded before allocation or reads? Which metadata is checksummed and versioned? *(07)*
- Can the observed incomplete tail only be an interrupted append, or could it conceal lost acknowledged history? What independent committed-end evidence exists? *(07)*
- Are all referenced outputs and their names durable before the manifest/root that publishes them? Is recovery membership authoritative rather than a directory glob? *(07)*
- Can recovery distinguish invalid metadata from corrupt dependencies of the selected root? Would falling back silently lose acknowledged history? *(07)*
- Which checkpoint permits this WAL segment to disappear, and which readers/backups still need it? *(07)*
- Are snapshot sequence, memtables, file membership and lifetime selected coherently, or is there a load-then-pin gap? *(07)*
- Could a tombstone dropped by partial compaction reveal an older value outside its inputs? Does any live snapshot still need that value? *(07)*
- Do Bloom filters include deletion keys and use the same persisted hash/encoding contract after restart? *(07)*
- Does the reader keep enough requests in flight, and are they large enough, to use the device it is given? *(07)*
- What are the amplification numerators and denominators? Are WAL, compaction input/output, old versions and temporary files included? *(07)*
- Does maintenance capacity exceed work created by ingress, with foreground traffic and headroom included? What bounds debt, L0 and frozen memtables? *(07)*
- How old is the oldest snapshot, and how many bytes/pages does it prevent reclaiming? Can either recovery root still reference a supposedly free page? *(07)*
- Is the benchmark cached or device-bound, durable or buffered, ingest-only or fully drained? Are competing engines tested at matched contracts? *(07)*
- Does this encoding preserve the comparator's order, and does its size include indexes, restart arrays, filters and checksums? *(07)*
- Does this checkpoint capture matching metadata and data at a bounded sequence, persist dependencies before completion, and restore independently? Does the backup live outside the source device's failure domain? *(07)*

## Databases

- How many queries, round trips and commits does this request need? Does the number grow with the size of a list? *(08)*
- For each important query: how many index entries and pages are read per row returned? *(08)*
- Where do the estimated and actual row counts first differ in this plan? Would the plan change for the largest tenant, or as a generic plan? *(08)*
- What does this index cost each write, and does it end HOT updates for a column that changes often? *(08)*
- Which rule must hold when two of these transactions run at the same time? Which constraint, lock or isolation level enforces it? *(08)*
- Is every serializable or deadlock-prone transaction retried as a whole, and free of effects outside the database? *(08)*
- What is the longest transaction that can be open here, and what is it waiting for? Can it be waiting for something outside the database? *(08)*
- Does this migration set `lock_timeout` and retry? Which lock does it take, and does it scan or rewrite the table while holding it? *(08, 21)*
- Is a job that can run twice safe to run twice? *(08, 14)*
- If the connection breaks during `COMMIT`, how does the client find out what happened? *(08)*
- How old may the data be for each read that goes to a replica, and is the lag checked before traffic is moved there? *(08, 12)*
- On failover: how much confirmed data can be lost, and what makes the old primary unable to accept writes? *(08, 13)*
- What is the sum of all connection pools, including a deployment, and how many active connections does the database handle well? *(08)*
- Does any code depend on session state that a pooler in transaction mode would break? *(08)*
- Which limit stops a forgotten replication slot from filling the primary's disk? *(08)*
- When was a backup last restored, and how long did it take? *(07, 08)*
- Is the partition or shard key in nearly every query? What happens when one key becomes very large or very popular? *(08, 10)*
- Can two clocks disagree about which write came last, and does the store resolve conflicts by timestamp? *(08, 11)*
- Which question can this data model not answer, and who will ask it? *(08)*

## Concurrency

- Who starts this goroutine, who stops it, and who waits for it? *(05)*
- What does it hold — a lock, a pool slot, a buffer — and what happens to that if it never finishes? *(05)*
- What bounds the number of concurrent operations? *(05)*
- Is the bound on the scarce resource, process-wide — or per request, where bounds multiply? And what happens at the bound: wait, reject, or wait with a deadline? *(05)*
- Is every `go` statement inside a group or a component that waits for it? What is the panic policy for goroutines started from handlers, which `net/http` does not recover? *(05)*
- What is shared, and what protects it? *(04, 05)*
- Could we stop sharing it instead? Sharding, per-P or per-worker state, or an immutable snapshot behind an `atomic.Pointer` beat every choice of lock. *(04)*
- Does this read-mostly state need a lock at all, or can it be replaced wholesale rather than mutated? *(04)*
- Is this critical section long enough for `RWMutex` readers to actually overlap? *(04)*
- Does this code have a happens-before edge, or does it only work on x86? Has `-race` ever run over this path? *(04)*
- What happens on cancellation halfway through? *(05)*
- Which blocking operations on this path ignore the context (`Mutex.Lock`, `WaitGroup.Wait`, `time.Sleep`, a plain channel operation, a connection read, file I/O)? *(05)*
- Is any lock held across I/O, a blocking channel operation, a callback, or another lock? *(05)*
- Is every compound operation on shared state atomic, or is it a check-then-act that no tool will catch? *(05)*
- If locks are nested, is there a single order, keyed by something stable? *(05)*
- In a pipeline, does an error in any stage stop every other stage — including the ones blocked sending upstream? *(05)*
- How many children does this context have, and how long will `cancel()` block? *(04)*
- Is every derived context's `cancel` called, on every path? *(04)*
- What is the shutdown order, and how long can it take? Is it the reverse of the dependency order, with a budget per phase, and does it report what it abandons? *(05, 21)*
- Does shutdown end long-lived connections (streams, WebSockets) without cancelling in-flight requests? Is the shutdown context derived from one that is already cancelled? *(05)*

## Deployment and change

- What happens during a deploy — to in-flight requests, connections, queues, leases? *(21)*
- Is the change backward compatible with the previous version running at the same time? *(21)*
- Can it be rolled back? Including the data? *(21)*
- Is the schema change lock-safe on the largest table? *(08, 21)*
- Is the change behind a flag, and is the flag's failure mode safe? *(21)*
- Does this change break a caller: a new struct field, a new interface method, a reordered field? Which of those does the compiler catch? *(06)*
- Is the configuration validated before the listener opens, with every bad field reported at once? *(06)*
- Would a reload of this configuration be observed partially by an in-flight request? *(06)*
- Is the build reproducible — `-trimpath`, a pinned toolchain — and do we know what is running without consulting a build log? *(06, 21)*

## Observability

- How do we know this is working? Which metric, which alert? *(15)*
- Can a single request be followed across every service it touches? *(15)*
- Are network errors kept distinct by class on the dashboard, or collapsed into one "errors" counter? *(03, 14)*
- What does the dashboard show during the failure modes listed above? *(15, 17)*
- What is the cardinality of the labels we just added? *(15)*
- Are we watching saturation (run queue, PSI, throttled periods, queue depth, `CLOSE_WAIT`, open descriptors) or only utilization? *(02, 11, 15)*
- Is there a runbook for the top three alerts? *(17, 21)*
- Is goroutine count monitored against expected concurrency? A ratio far above it is a leak. *(04, 05)*
- Are `pprof` endpoints available on an internal port, and are mutex and block profiling sampled rather than off? *(04, 15)*
- Is every metric label bounded and enumerable? Identifiers belong in logs and traces; the route template, never the path. *(06, 15)*
- Is this error handled exactly once, at a boundary, or logged at every layer on the way up? *(06)*
- Can the deployed artifact say what commit it is, and whether the tree was dirty? *(06, 21)*

## Security

- Who is the caller, how do we know, and what are they allowed to do? *(19)*
- What untrusted input reaches this code, and what does it flow into? *(19)*
- Can this be replayed? Can it be used to reach something internal (SSRF)? *(19)*
- Where are the secrets, who can read them, and how are they rotated? *(19)*
- Are certificates short-lived and rotated automatically, and what happens the moment one expires? *(03, 19)*
- Does any client set `InsecureSkipVerify`, and if so, why is that not a man-in-the-middle hole? *(03, 19)*
- Does this value reach a log, a JSON response, or an error string? Which redaction method covers which of those paths? *(06, 19)*
- Does an error returned to a caller contain internal detail — table names, SQL, hostnames? *(06, 19)*
- Is a vulnerable dependency version actually reachable from our code, and does our scanner answer that question or only the version one? *(06, 19)*

## Cost and simplicity

- What does this cost per month at current scale and at 10×? *(21)*
- What is the simplest design that meets the actual requirements? *(23)*
- What are we adding that we could remove? What are we building that we could buy or not need? *(23)*
- Who operates this, and what does it cost them at 3 a.m.? *(17, 21)*

## Judgment

- Why does this component exist? What problem does it solve? What does it assume? *(01)*
- What would we do if this technology did not exist? *(01)*
- What would a skeptical staff engineer ask first? *(23)*
- Which single assumption dominates this estimate, and has anyone measured it? *(01)*
- Is this practice an abstraction, an implementation detail, a convention, a historical artifact, a trade-off, a workaround, or a production pattern — and does its reason apply here? *(01, 23)*
- What constraint would flip this decision, and is it written down as a revisit trigger? *(01)*
- What did we decide *not* to do, and did we write it down? *(23)*

---

*Sections that will be added as modules are written:* messaging-specific questions (14), testing questions (18), system-design pre-flight (20).
- Did I predict the size of this improvement before making it, and was I right? *(04, 16)*
- Is this number from one run? What is its variation band, and what machine state produced it? *(04)*
- Would this benchmark still measure the right thing if the compiler optimized the work away, or if the value never escaped? *(04)*
- Does any test synchronize on `time.Sleep`? Which interleaving does this design claim is impossible, and which test forces it? *(05)*
- Does a `go.mod` version bump change semantics here (loop variables, timers)? *(05)*
