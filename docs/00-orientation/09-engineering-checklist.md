---
title: Engineering Checklist
description: The questions to ask automatically when designing, reviewing, or operating a backend system. Grows with the curriculum.
---

# Engineering Checklist

Questions a strong backend engineer asks *automatically* — of a design, of a PR, of a running system. The goal is not to answer every question every time; it is to notice, reflexively, which ones the current design has not answered.

This list grows. Each module adds the questions it teaches you to ask (marked with the module number). Add your own; the ones you add after being burned are the most valuable.

**Last updated:** 2026-12-29 (questions from all 23 modules).

## Load and capacity

- What is the expected load — requests/s, events/s, bytes/s — now, at 10×, at 100×? *(01, 10)*
- What is the peak-to-average ratio, and is the system sized for the peak? *(10)*
- Did the load test send at a fixed rate, measure from the planned start, and use realistic keys, sizes and customers? Would it have found our last incident? *(16)*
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
- How far is the live heap below `GOMEMLIMIT`, and who is told before the distance is gone? *(16)*
- What is the largest buffer that goes back into this pool? Does anything that outlives its request point into a large body? *(16)*
- Is there a memory limit the runtime knows about (`GOMEMLIMIT`), or only one the kernel knows about? *(02, 04)*
- Does `GOMAXPROCS` match the CPU actually available to this process? *(02, 04)*
- What bounds in-flight work here — a deadline, a semaphore, a pool size — and which of them actually engages first? *(06)*
- Is the connection pool sized from target throughput × mean query latency with headroom (÷ 0.6–0.7), and does `instances × MaxOpenConns` fit under the database's limit with headroom? *(06)*
- Does a bigger pool solve this, or does it just move the queue into the dependency? *(06)*
- What does one request cost on each resource, and which one has the smallest ratio of servers to cost? What is the next limit after that one? *(10)*
- Is this utilization an average over things that can't help each other (partitions, cores, seconds)? What does the busiest one show? *(10)*
- Which 1% of the requests cause most of the work, and what keeps them from occupying all workers? *(10)*
- Which factors are in the capacity plan (peak, event, growth, headroom, failure), who owns each one, and which combination is left out? *(10)*
- How much can the load grow while new capacity is ordered, started and warmed up, and do the running machines cover that? *(10)*
- What share of the load does the hottest key have, and at what total does it fill one partition? *(08, 10)*
- Which state, timer or counter in this process would be wrong with ten instances? *(10)*
- For each queue: throughput × allowed wait? What happens when it is full, and who watches the age of the oldest entry? *(10)*
- Is the load below (n−1)/n at the peak, for servers *and* for zones? Who is told when it isn't? *(17)*
- Does the autoscaler's maximum fit the limits behind it: connections, quotas, licenses? *(17)*

## Latency

- What is the latency requirement — p50, p99, p99.9 — and who decided? *(01, 16)*
- How many sequential network round trips are on the critical path? *(03)*
- What fraction of requests reuse a pooled connection, and do we export that number? *(03)*
- What is the idle timeout at **every** hop — client pool, server, load balancer, NAT — and is the client's the shortest? *(03)*
- Is throughput here bounded by the window (`min(rwnd,cwnd)/RTT`) rather than by the link? *(03)*
- How many services does a request fan out to, and what does that do to the tail? *(16)*
- What is the slowest dependency, and is it on the critical path? *(16)*
- Where is time actually spent? Has anyone measured, or is this a guess? *(16)*
- What does the best imaginable repair of this part bring, for latency and for CPU? Is that enough? *(16)*
- How many messages does one request send one after the other, and what happens if each takes 1 ms longer? *(16)*
- Is a lock, a lease or a row held while a message is on its way? What throughput does that allow? *(16)*
- If we send requests a second time (hedging, retries), what limits the additional load when everything is slow? *(06, 16)*
- Is this latency figure a mean, a percentile, or an average of percentiles — and from which population? *(01, 15)*
- What per-backend percentile does the end-to-end target require, given the fan-out? *(01, 16)*
- Is this a throughput question or a latency question? A CPU profile cannot see time spent *not running*. *(04, 16)*
- How many runnable goroutines are there relative to `GOMAXPROCS`? Is anything CPU-bound sharing the process with the latency-sensitive path? *(04)*
- `GOMAXPROCS` minus the goroutines of the background job, or minus a quarter during a mark phase: is that still more than the requests need at peak? *(04)*
- Is `/sched/latencies:seconds` on a dashboard, and what limits the number of long calculations at the same time? *(16)*
- Does the tail have a shelf at a suspicious constant (1 ms, a timeout value, a retry interval)? What mechanism has that constant? *(03, 04)*
- Does every outbound call carry a deadline, and does the deadline come from the caller rather than from a constant someone picked? *(06)*
- Is the per-attempt timeout above the dependency's measured p99, or near its median? A timeout near healthy latency converts a slowdown into a dial storm. *(06)*
- Is latency recorded per outcome? An undifferentiated percentile improves during an outage when failing is cheaper than succeeding. *(06)*
- How many times does one request cross between regions, one after the other? Could the computation move instead of the data? *(12)*
- Which regions form the majority, and what is the round trip to the *nearest* one, today and when it fails? *(12)*

## Failure

- What happens when each dependency is unavailable? Slow? Returning errors? Returning garbage? *(01, 11, 17)*
- What is the timeout on every outbound call, and what happens when it fires? *(03, 06, 17)*
- Do the timeouts decrease inward (client > proxy > handler), and does the handler honour `r.Context()` so a client timeout cancels its work? *(03, 06, 17)*
- For each failure class — refused, reset, dial timeout, post-connect timeout — do we know whether the request may have been processed, and is the retry safe? *(03, 11)*
- Is this operation idempotent? What happens if the request is retried — by the client, by a proxy, by a queue? *(11, 14)*
- After a timeout, is the next step safe whether the operation happened, did not happen, or is still happening? *(01, 11)*
- For each side-effecting step: what if it fails before, fails after with the reply lost, is slow, is retried, or the process dies right there? *(01)*
- What is the retry policy, and what does it do to the downstream system during an outage? Is every retry and reconnect jittered, so clients that failed together do not retry together? *(05, 06, 17)*
- When a hot cache key expires, how many requests reach the backend at once? *(05, 09)*
- What is the failure domain? What else fails when this fails? *(17)*
- What is the blast radius of a bad deploy of this component? *(21)*
- Can the system recover on its own after a transient outage, or does it need a human? *(10, 17)*
- If the region is gone: where are the key of the backup, the images, the DNS and the login of the people who move it? *(17, 21)*
- What is the behavior when the disk is full? When the clock jumps? When DNS fails? *(02, 11)*
- Does `SIGTERM` actually reach the process (exec form, no shell wrapper), and does the drain fit inside the grace period? *(02, 21)*
- What does the health check measure — the kernel's ability to accept, or the application's ability to serve? Would it notice a deadlock? *(05, 17)*
- If the accept queue fills, what do clients see, and would we know (`ss -tln`, listen overflows)? *(02, 03)*
- Is this error retryable, and is the operation idempotent? If a timeout leaves the outcome unknown, what carries the idempotency key? *(06)*
- What multiple of normal load does our retry policy deliver to a dependency that is failing, and what bounds it fleet-wide — a budget, or only a per-request cap? *(06)*
- Does a circuit breaker here reject requests that would have succeeded? Is this dependency's failure load-induced? *(06)*
- When we shed load, what does our caller do with the rejection — and do they have a budget too? *(06)*
- What is normal load × the highest number of attempts over all layers? Is it below the capacity, so that we recover from any disturbance by ourselves? *(10)*
- Can one slow dependency occupy every worker or connection, or does each have a limit of its own? *(10)*
- Which requests are refused first under overload, how much does a refusal cost, and is there enough time left to finish what is started? *(10)*
- Does a server that fails quickly attract more traffic? What removes it, and what prevents all servers from being removed at once? *(10)*
- Who can cut the traffic to 10% at the edge within a minute, and when was that last tried? *(10, 17)*
- What do clients see while the member list is changing, and does a node forget the keys that it no longer owns? *(10, 13)*
- What happens to this limit when the central store is gone: open, closed, or a local share? *(10)*
- Is work abandoned when its caller goes away, or does the request context stop at the handler? *(06)*
- Into which *state* does this operation go after a timeout, and who resolves that state if the user has left? *(11)*
- Who else repeats this request: browser, SDK, proxy, mesh, driver? What is the ratio of attempts at the last service to user requests? *(06, 11)*
- If the client library repeats by itself, do we judge by the error of the last attempt, or by whether anything was ever sent? *(03, 11)*
- Is every caller's timeout longer than all attempts of its callee together, or does the remaining time travel with the request? *(11)*
- If this timeout is wrong, do we become slow or wrong? *(11)*
- What does a false alarm of this failure detector cost, and is the threshold chosen for that reaction? *(11)*
- Can the observer itself have been asleep? Does it check its own pulse before it judges others? *(11)*
- Which of these dependencies is hard, which is soft, and when was each soft one last switched off? *(11, 17)*
- Which fallback has never run under real load? *(11, 21)*
- What proves to the two *ends* that it worked, and which job looks for everything that got stuck in between? *(11)*
- If the lock service fails over, can it hand out the same fencing token twice? *(12)*
- Does the protected resource check the token on *reads* too, or is there a condition on the version? What if the holder stands still for 30 seconds? *(13)*
- From which moment does the client count its lease, and from which moment the server? *(13)*
- What does this lock protect: correctness, or only work that would be done twice? *(13)*
- What happens to running leases when the leader of the lock service changes? *(13)*
- How does a new leader prove that it has every confirmed write? *(12, 13)*
- Before the old primary is attached again: who saves what only it has? *(12)*
- When was a backup last restored, and who is alarmed if the newest one is three days old? *(08, 12, 17)*
- What do our copies have in common: version, settings, login, keys, account? What fails with it, and are the alerts and the deployment tool among it? *(17)*
- Can the system start if everything is off at once, or does something wait for something that waits for it? *(17)*
- What is the longest a user can wait, and how many calls can one click become, over all layers? Which attempts does nobody see? *(17)*
- Does every breaker have a timeout inside, a window, and exactly the scope that fails together? *(17)*
- What may be missing on this page, who decided that, and does the user see that it's missing? *(17)*
- If this health check fails: would another instance do better? Would a restart help? Can it fail everywhere at once? *(17)*
- How much capacity may each automatic system remove per minute, before it stops and calls somebody? *(17)*
- Which of our assumptions about failures have we tried, with a number written down before? *(17)*
- Who may decide to move to the other region, by which rule, without asking? How do we get back? *(17)*

## State and consistency

- Where is state stored? Who owns it? Who else reads or writes it? *(08, 12)*
- What consistency does the reader actually need — and what does the storage actually provide? *(08, 12)*
- Is there a dual write? What happens if the second write fails? *(14)*
- What happens on concurrent writes to the same key? *(08, 12)*
- What is the source of truth, and what is derived? Can the derived data be rebuilt? *(14)*
- What is durable at the moment the client receives a success response? *(07, 12)*
- Which of the four buffers has the data after this write returns — process, page cache, drive cache, medium — and what call empties the next one? *(02, 07)*
- What filesystem is under this path (overlay, tmpfs, volume, network mount), and does `fsync` mean anything there? *(02)*
- Is this file replaced by rename, or overwritten in place while someone reads it? *(02)*
- What ordering is required, and what ordering is guaranteed? *(11, 14)*
- Are effect and message ID stored in one step? What happens with two copies of the message at the same moment? *(11, 14)*
- Who creates the idempotency key, at which moment, for which intention, and how long is it remembered compared with the longest way back of a message? *(11)*
- Does any decision compare times from two machines? Could a version number replace it? *(11)*
- Two replicas accept writes for the same record: who notices the conflict, and who merges? *(11, 12)*
- Can two servers believe that they are the leader? Which check at the storage refuses the old one? *(11, 13)*
- What do users on the smaller side of a partition see, per operation: a refusal, an old value with its age, or a limit? And what happens afterwards? *(11, 12)*
- For which of the four reasons does each copy exist (availability, durability, latency, reads), and can it do what this reason requires? *(12)*
- What happens to a commit if no replica answers: does it wait, or is it confirmed alone after a time limit? Who notices? *(12)*
- Is W + F > N, with F = the servers that the failover *hears from*? What does it do if they don't answer? *(12)*
- What does "synchronous" mean here: received, on disk, or visible to queries? *(12)*
- What does a user see right after their own write, and on a second device? *(12)*
- Does any request or job combine results from the primary and a replica, or from two replicas? *(12)*
- Which two changes are each permitted alone and break a rule together? Who prevents or repairs it? *(12)*
- If "the last one wins": how many changes are lost, and who counts them? *(12)*
- Which consistency does each *operation* need, what does an old value cost there, and what does a refusal cost? *(12)*
- Does this need agreement at all, or is a condition in one database enough? *(13)*
- What exactly is on disk before a server answers, and has somebody switched `fsync` off? *(13)*
- What does the client do with a write that got no answer? Does the repetition carry the same ID? *(13)*
- What is stored in the consensus store, how large does it get, and what works without it for ten minutes? *(13)*
- How is a dead server replaced: which command first, and is there a majority at every moment? *(13)*
- Where is the decision of a transaction across systems written down, and who completes it if the coordinator is gone? *(13)*
- Can an undo arrive before the request that it undoes? What does the service remember? *(13)*
- Which step can't be undone, and is it the last one? *(13)*
- While responsibility is handed over: are there two owners or none, and for how long? *(13)*
- What name does a scheduled run have, and is it the same after a failover? *(13)*
- Who can delete the data *and* its backups with one set of credentials? *(17)*
- How do we repair a wrong update that's noticed after two days, without losing what has been written since? *(17)*

## Messages and events

- Does somebody wait for the answer? If so, why isn't it a call? If not, who notices that it never happened? *(14)*
- How long does it take to catch up after an outage of one hour, at the usual load? *(14)*
- What must stay in order, and is exactly that the key? What happens to the order after a retry, in the dead letter queue, and with more partitions? *(14)*
- Which `acks` does *each* producer use, and what is `min.insync.replicas` of the topic? What does "confirmed" mean here: in memory or on a disk? *(14)*
- Is the position committed before or after the work, and which threads aren't finished at this moment? *(14)*
- Where is a repetition recognized: at the place of the effect, or somewhere before it? *(14)*
- Which effects are outside of the transaction (mails, payments, other databases)? *(14)*
- Largest batch × slowest event: is it below the poll interval? Does a hanging handler ever lose its partition? *(14)*
- How long does a partition stand still in a deployment, and how long after a crash? *(14)*
- If the database is gone for a minute, does everything end up in the dead letter queue? *(14)*
- Who looks into the dead letter queue, after how many messages does the alarm ring, and has the way back been tried? *(14)*
- How *old* is the oldest unprocessed event, in the slowest partition, and is it rising? *(14)*
- Is the retention longer than noticing, repairing and catching up on the longest weekend? What does a consumer do if its position no longer exists? *(14)*
- Are the row and the event written in one transaction? Can the reader of the outbox skip a row that commits late? *(14)*
- Which replication slot keeps the log of the database, and what is the limit? *(14)*
- Can the oldest event that is still stored be read by the newest code, and the newest event by the oldest reader? *(14)*
- Which clock decides about the window: that of the event or that of the arrival? What happens to an event that comes too late? *(14)*
- How are last week's results calculated again while the live system goes on, and which effects must not happen again? *(14)*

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

## Caching

- What is slow or overloaded without this cache, and was an index, a better query or a summary table tried first? *(08, 09)*
- Which hit ratio do the request rate per key and the TTL allow? Is it above cache time ÷ database time? *(09)*
- How many misses per second reach the database, and how many would if the cache were empty? Is that more than it can do? *(09)*
- How old may this value be, who decided it, and do the TTLs of all tiers add up to less? *(09)*
- What deletes the key after each write, does it run after the commit, and what if the deletion fails? *(09)*
- Can a slow reader store an old value after the deletion? What refuses it: a lease, a version, or only the TTL? *(09)*
- Does the key contain everything that changes the answer: tenant, user, language, permission, format version? *(09, 19)*
- Can a shared cache store a personal response? Is `private` or `no-store` the default? *(09, 19)*
- Does this release change a key prefix or format, and so empty the cache? How long can it still be rolled back? *(09, 21)*
- Is the number of simultaneous database loads limited, and does a load finish when its caller gives up? *(05, 09)*
- What does a request get when the cache is slow, and not down? *(06, 09)*
- Which key is the most popular, and what share of one shard's capacity does it use? *(09, 10)*
- Is "does not exist" cached briefly, and an error never? *(09)*
- Is this data really a copy? If it exists only in Redis, how much may be lost, and which eviction policy applies? *(09)*
- Which command on this Redis can run longer than the latency goal of its most sensitive client? *(09)*

## Concurrency

- Who starts this goroutine, who stops it, and who waits for it? *(05)*
- What does it hold — a lock, a pool slot, a buffer — and what happens to that if it never finishes? *(05)*
- Is every release a `defer` directly after the acquisition: lock, slot, response body, map entry, channel to close? If not, what stays behind when the line between them panics or returns early? *(03, 05, 06)*
- When several callers share one piece of work, whose context does it run with, and what do the others get when that caller leaves or the work panics? *(05, 06)*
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
- Which versions run at the same time during this change, and can each read what the others write? What does an *old* one do with new data: read it, refuse it, or write it back without the new part? *(03, 21)*
- Is there a test in which the old and the new version work side by side on the same data? *(21)*
- Until which step can we go back, and what happens to the data written after it? Does the plan say where "from here on, there's no way back" begins? *(21)*
- How many requests must the new version have seen before "no errors" means something? *(21)*
- What is the canary compared with? Would we notice if the new version harms the old one, or a neighbor? *(21)*
- Is the schema change lock-safe on the largest table? Is there a `lock_timeout`, and who waits behind it? *(08, 21)*
- Does a job that copies data find rows that an old and a new version have both changed? What does it do with a value that changes while the statement is running? *(08, 21)*
- Is the change behind a flag, and is the flag's failure mode safe? Has anybody ever turned it the other way? *(21)*
- What does the program do with a configuration that it can't read: stop, or keep the last good one? *(06, 21)*
- For how long after SIGTERM do requests still arrive, and does the program wait for it? Is the sum of all phases smaller than the grace period? *(05, 21)*
- After a new password or certificate: when has the last connection used the old one? What expires next, and who hears it if the renewal stops working? *(19, 21)*
- Who and what can put a version into production, and does every one of these ways pass the same checks? *(21)*
- Can the runbook be started a second time after it got stuck in the middle? *(17, 21)*
- Do settings and data go out in steps, as code does? What does the program do with an empty or a tenfold one? *(17)*
- How long did the last rollback take, and may the person on call do it without asking? *(17)*
- Does this change break a caller: a new struct field, a new interface method, a reordered field? Which of those does the compiler catch? *(06)*
- Is the configuration validated before the listener opens, with every bad field reported at once? *(06)*
- Would a reload of this configuration be observed partially by an in-flight request? *(06)*
- Would we notice before the release that this change makes the program 20% slower? How often does that check raise a false alarm? *(16)*
- Does a new middleware hide an optional interface (`ReadFrom`, `Flush`) of the `ResponseWriter`? *(06, 16)*
- Is the build reproducible — `-trimpath`, a pinned toolchain — and do we know what is running without consulting a build log? *(06, 21)*

## Observability

- How do we know this is working? Which metric, which alert? *(15)*
- Could we answer a question about one customer, one version or one flag that nobody prepared a chart for? *(15)*
- What does the service do if the reader of its logs hangs, or the collector is down? *(15)*
- Can a single request be followed across every service it touches? *(15)*
- Are network errors kept distinct by class on the dashboard, or collapsed into one "errors" counter? *(03, 15)*
- What does the dashboard show during the failure modes listed above? *(15, 17)*
- What is the cardinality of the labels we just added? Instances × values × buckets, and again with each deployment. *(15)*
- Does every known label value exist with 0 from the start, so that the first error is an increase? *(15)*
- Is there a histogram bound exactly at each promise, and one above the longest timeout? *(15)*
- Do we measure each call at the caller *and* at the called service? Is the waiting time for connections included? *(15)*
- Does the trace survive every queue, every goroutine that outlives its request, and every proxy? How would we notice that it doesn't? *(15)*
- Are errors and slow requests kept by the sampling, and does each kept record say how many it stands for? *(15)*
- Do we know how many spans and log lines we lose? *(15)*
- Does the alert describe what customers experience? Does it fire during a total outage *and* during a small leak that lasts for days? *(15)*
- What happens to each alert when its data is missing? *(15)*
- Has anybody seen this alert fire, at least in a test? *(15)*
- What does watching this service cost per month, and who sees the bill? *(15)*
- Are we watching saturation (run queue, PSI, throttled periods, queue depth, `CLOSE_WAIT`, open descriptors) or only utilization? *(02, 15)*
- Is there a runbook for the top three alerts? *(17, 21)*
- Has somebody who didn't write it carried this runbook out? *(17)*
- Which faults does our availability number not see: certificate, DNS, wrong content, one small group of customers? *(17)*
- What runs out by the calendar (IDs, certificates, tokens, quotas, disks), and does the alert leave time for the slowest repair? *(17)*
- Is goroutine count monitored against expected concurrency? A ratio far above it is a leak. *(04, 05)*
- Is the number of requests in progress exported, with an alert derived from Little's Law? It finds stuck work before memory, CPU or a restart does. *(01, 06)*
- Are `pprof` endpoints available on an internal port, and are mutex and block profiling sampled rather than off? *(04, 15)*
- Is every metric label bounded and enumerable? Identifiers belong in logs and traces; the route template, never the path. *(06, 15)*
- Is this error handled exactly once, at a boundary, or logged at every layer on the way up? *(06)*
- Can the deployed artifact say what commit it is, and whether the tree was dirty? *(06, 21)*

## Testing and measuring

- What must never happen here, where would this error live, and which is the smallest test that passes through that place? *(18)*
- Has this test ever been red? If I remove the line that it protects, does it notice? *(18)*
- Which inputs does this function have that aren't in its signature: clock, zone, map order, chance, environment? *(18)*
- What does our fake accept that the real thing refuses, and does the same suite run against both? *(18)*
- What do our database tests never see because they never commit? *(18)*
- Which consumers read this field, and would we know before the release if its *meaning* changed? *(18)*
- Does our generator hit the same key often enough? How many of the fuzzer's inputs get past the first check? *(18)*
- Two requests at the same moment: which test forces it, instead of hoping for it? *(05, 18)*
- What's on the disk if the power fails right here, and once more during recovery? Which answers are allowed afterwards? *(07, 18)*
- What does this program do after `fsync` has reported an error? *(07, 18)*
- Can we repeat this failure from a seed or a plan, on another computer? *(18)*
- Which faults has our test environment never produced? What can our simulator not show? *(18)*
- Does our load test contain errors? Are goroutines, files and connections back at their old number afterwards? *(16, 18)*
- What grows with every request, with every error, with time, and when's it full? *(18)*
- How many builds were red and then green with the same code last week? What did the repetition hide? *(18)*
- Did I predict the size of this improvement before making it, and was I right? *(04, 16)*
- Is this number from one run? What is its variation band, and what machine state produced it? *(04)*
- Would this benchmark still measure the right thing if the compiler optimized the work away, or if the value never escaped? *(04)*
- Does any test synchronize on `time.Sleep`? Which interleaving does this design claim is impossible, and which test forces it? *(05)*
- Does a `go.mod` version bump change semantics here (loop variables, timers)? *(05)*
- Does CI run `go vet ./...` as a step of its own? `go test` doesn't look for copied locks. *(05)*
- What exactly failed in this "flaky" test? A test that fails once in 300 runs has found something that happens once in 300 runs. *(05)*

## Security

- What's worth protecting here, who starts where, and what's the cheapest way? From *whom* does this control take *which* step? *(19)*
- Which risk have we accepted, who decided it, and when? *(19)*
- Who is the caller, how do we know, and what are they allowed to do? On whose behalf are they asking? *(19)*
- For whom was this token made, by whom, and for what? Who chooses the algorithm? *(19)*
- How long does somebody whom we've blocked go on working, also on an open connection? *(19)*
- What happens if another customer sends exactly this request, or their own with one number swapped? Which test does that? *(19)*
- Can a new endpoint be written without a permission check, and does anybody notice? *(19)*
- With whose rights does this worker, export or webhook run, and who has chosen the target? *(19)*
- What untrusted input reaches this code, and what does it flow into? Which machine reads the text that we build from it? *(19)*
- Can this address lead to the inside, also after a redirect or a second DNS answer? Is it checked at the moment of connecting? *(19)*
- Who reads this message before us, who after us, and do they all understand the same thing? *(03, 19)*
- What isn't under the signature although we decide on it? What happens if the message comes twice, later, or somewhere else? *(11, 19)*
- Which request costs us the most per byte, and how many of them run at the same time? *(10, 19)*
- What does this limit count by, and what does it cost an attacker to get a new one? *(10, 19)*
- Where are the secrets, who can read them, and how are they rotated? Could we do it on a Tuesday afternoon without one refused request? *(19)*
- What does this cryptographic tool promise, and what not: unread, unchanged, new, from whom? *(19)*
- Is this version pinned by a name or by a checksum? Which foreign code runs where our secrets are? *(06, 19)*
- Could our log say who read this customer's data yesterday, for whom, and with which key? Who can change that log? *(15, 19)*
- Which event never happens in ordinary operation, and would we hear about it? How many false alarms does a real one cost? *(15, 19)*
- If this key leaks tonight: who may block it without asking, and how do we find what it has created? *(17, 19)*
- Are certificates short-lived and rotated automatically, and what happens the moment one expires? *(03, 19)*
- Does any client set `InsecureSkipVerify`, and if so, why is that not a man-in-the-middle hole? *(03, 19)*
- Does this value reach a log, a JSON response, or an error string? Which redaction method covers which of those paths? *(06, 19)*
- Does an error returned to a caller contain internal detail — table names, SQL, hostnames? *(06, 19)*
- Is a vulnerable dependency version actually reachable from our code, and does our scanner answer that question or only the version one? *(06, 19)*

## Cost and simplicity

- What does this cost per month at current scale and at 10×, line by line? Which line grows faster than the load? *(21)*
- What can the autoscaler's signal not see? What does it do when a dependency is slow, and what if it orders hundreds of servers at once? *(10, 21)*
- Which work do people repeat by hand, does it grow with the number of customers, and when does it fill the week? *(21)*
- What is the simplest design that meets the actual requirements? *(23)*
- What are we adding that we could remove? What are we building that we could buy or not need? *(23)*
- Who operates this, and what does it cost them at 3 a.m.? *(17, 21)*

## Before the first box

- What's the *one* hard thing here, in one sentence? Has somebody else read that sentence? *(20)*
- Which question would change the design, and what would we build for each answer? *(20)*
- For each box: which number or promise put it there, and at which value would it go away? *(20)*
- Rate × CPU time per operation: how many processors is that, half busy? Is one machine enough? *(20)*
- What does the largest line of the bill pay for: existing, servers, or bytes? *(20)*
- How much agreement does this need: none, roughly the same number, a copy that's a little old, or exactly one? *(20)*
- Which limit is in a contract and can't be bought away, per key, per prefix, per address? *(20)*
- What will we do differently at ten times the load, and what do we *not* prepare for a hundred times? *(20)*

## Copies, lists and limits

- How do we *know* that a change has arrived everywhere? Does every server report its version? *(20)*
- Can a quiet connection be told apart from a dead one? *(03, 20)*
- What does a client do with a list that's old, empty, or suddenly half as long? What if the short list is true? *(20)*
- Does whoever uses an old address check who's answering there? *(19, 20)*
- Can one request see two versions of the same setting? Who decides once, for all services? *(20)*
- Can an ID be made twice after a restart, a failover, a clock that goes back, or a copied machine? *(20)*
- What can a stranger calculate from a few of our IDs? *(20)*
- Was this limit replayed against real traffic and run without refusing anybody? Which customers did it name? *(20)*
- What does the holder of a lock do while it doesn't know whether it still has it? *(13, 20)*
- When did we last switch off this very reliable service on purpose? *(17, 20)*

## Data that has weight

- How many terabytes are on one machine, how long does it take to copy them, and what may fail in the meantime? *(20)*
- What does the journey between zones cost, compared with the disks? Which boxes have to see the bytes, and which only need to know about them? *(20)*
- A zone is away. The data survives, but can the rest do the work? *(20)*
- What does a machine still believe when it comes back after five minutes? *(09, 20)*
- Whose memory is it? Can whoever suffers from a neighbor find out why? *(20)*
- How often is this written, and how often does somebody ask? So who does the work, the writer or the reader? *(20)*
- What's the smallest sum that answers the question, and can it be made before the data travels? *(15, 20)*
- If ten times as much arrives for an hour, what can be found *during* this hour? *(20)*
- Is this number preliminary or final, and does it say so? Which version of the rule made it, and how long does it take to count everything again? *(20)*
- When was each byte last read and compared with its checksum? *(07, 20)*
- What does the program that cleans up do with something it doesn't know? How would we undo its mistake? *(20)*
- How would we notice an answer that's quick and wrong? Where are the questions whose right answers are written down? *(20)*

## What can't be taken back

- After which step can this not be undone any more, and what do we check right before it? *(20)*
- Until when is this message of any use? Who throws it away afterwards? *(20)*
- Is the first step large enough that a mistake would reach us? How many letters would we get? *(20)*
- The correction: who may send it, and is it already written? *(20)*
- By when does somebody need this result? What has to be late if the night is too short, and who has decided that? *(20)*
- What should have happened tonight and didn't? Where is that a row, and not a silence? *(17, 20)*
- Do we sell *this* one or *one of them*? Do we have to decide that already? *(20)*
- Who ends the state "unknown", and by when? *(11, 20)*
- Against whose list do we compare ours every night, and what if this comparison didn't run? *(20)*
- Which limit would hold even if our own program were wrong? *(20)*
- How far does one person's change reach within a minute? Could we decide yesterday's requests with it first? *(17, 20)*
- Does the way back need anything that may be broken at that moment? *(20)*
- Can this decision be reversed? If it can, why is there a meeting? *(20)*

## Seams between parts

- Which numbers do two parts share, and where is the one place in which each is written down? *(22)*
- If we double this number, which parts have to change? *(22)*
- After how many days did all parts run together for the first time? *(22)*
- Which test stands behind this promise? *(22)*
- When data moves from one place to another: is it in both for a moment, or in none, and do all readers know? *(07, 21, 22)*
- How long does it take after a crash until the first request is answered, with the largest log that's possible? *(07, 22)*
- What do two programs believe about each other after one of them has restarted? *(22)*
- What does each part do with its backlog after an outage, and what does it send first? How many times the normal load can the receiver take? *(10, 22)*
- Does this data ever change? If not, why should copies vote? *(12, 22)*
- Which copy has a gap, and does the answer say so? *(22)*
- What exactly does this number on the dashboard mean if only one event happened? *(15, 22)*
- When a request fails, can we say whether anybody has seen it? Does the customer hear that? *(11, 22)*
- Which side closes an idle connection first? Is the difference larger than the way? *(03, 22)*
- Who repeats a request: the app, the gateway, the library, the service? How many attempts is that together? *(06, 17, 22)*
- In which order do we check, and what does each step cost an attacker? *(19, 22)*
- Is a request decided by one version of the configuration from beginning to end, and is its number in the log? *(22)*
- Has this code ever run in production, or is it only installed there? *(21, 22)*
- What does the program load when it starts again after its configuration has killed it? *(22)*
- Which check lets requests through if it fails, and which one doesn't? *(17, 22)*
- Where do the connections go when this process stops, and how much does it cost the others? *(21, 22)*
- Between which two numbers does this promise lie, and who may move each of them? *(22)*
- "All", "alive", "current": all of whom, and who says so? *(13, 22)*
- Who might lead next, and does it have the record? *(12, 13, 22)*
- What does a new leader believe that was true only before it was one? *(13, 22)*
- What has this process forgotten after a restart that others still rely on? *(22)*
- Is this message still valid if it arrives a second time, two seconds later? *(11, 22)*
- For how many files, connections or partitions does this one `Sync` count? *(07, 22)*
- What do we remember per client, for how long, and what if there are a hundred times as many? *(22)*
- What can't our tests reach, and which other tool can? *(18, 22)*
- Do the measured parts of a request add up to what the client sees? *(16, 22)*
- Would this test be red if the `Sync` were missing? Has anybody tried? *(18, 22)*
- How does this process know who's at the other end, and what happens if that's a mistake? *(19, 22)*
- What does "ready" allow others to do? *(17, 21, 22)*
- Can the *old* version read what the new one writes, and until when can we go back? *(21, 22)*
- Which effects happen again if we calculate this again? *(14, 22)*

## Judgment

- Why does this component exist? What problem does it solve? What does it assume? *(01)*
- What would we do if this technology did not exist? *(01)*
- What would a skeptical staff engineer ask first? *(23)*
- Which single assumption dominates this estimate, and has anyone measured it? *(01)*
- Is this practice an abstraction, an implementation detail, a convention, a historical artifact, a trade-off, a workaround, or a production pattern — and does its reason apply here? *(01, 23)*
- What constraint would flip this decision, and is it written down as a revisit trigger? *(01)*
- What did we decide *not* to do, and did we write it down? *(23)*
- Which five changes do we expect next, and how many parts does each of them touch? *(23)*
- Is this debt in the busy tenth of the files? What does it cost per year, and what would the repair cost? *(23)*
- Did somebody look at every caller of what this change modifies, also outside the diff? *(23)*
- Where does a comment promise safety ("idempotent", "opaque", "always up to date"), and what makes it true? *(23)*
- Which sentence does the whole design depend on? What happens if it's false? *(23)*
- If we switch back: what happens to the data written in between, and until which day is it possible? *(21, 23)*
- Is this confirmation a fact or an intention? How do we know? *(23)*
- Which number is compared with this limit, and when exactly does it go down again? *(23)*
- What does this library do if our process is killed right now? Have we read it, or tried it? *(23)*
- Which jobs were given up before their attempts were used, and who sees that? *(14, 23)*
- If we remove the trigger now, what keeps the incident going? *(10, 23)*
- Is any queue longer than the callers' patience? (length ÷ throughput against the timeout) *(10, 23)*
- What do we watch while we let people back in, and when do we go a step back? *(23)*
- Does this job delete what's *missing* from a list? What if the list is incomplete? *(23)*
- Do our HTTP clients follow redirects, and does a retry send its body again? *(06, 23)*
- The error budget is empty: what do we work on now, and who may sign an exception? *(17)*

---

*The best questions on this list will be the ones you add yourself.*
