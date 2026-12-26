---
title: "Checkpoint · Operating Systems"
sidebar_label: Checkpoint
description: Six incidents that test memory accounting, CPU throttling, descriptor exhaustion, the listen backlog, durability under containers, and reading a syscall profile — attempt each before opening its solution.
---

# Checkpoint · Operating Systems

This checkpoint tests the module's capabilities: reasoning about what the kernel is counting and limiting, diagnosing from `/proc`, `/sys/fs/cgroup`, `ss`, and `strace` evidence, and knowing which mechanism produces which symptom. Every part is an incident with evidence provided; every solution names the mechanism, the confirming evidence, the fix, and what a weak answer misses.

Attempt every part in `notes/02-operating-systems/checkpoint.md` before opening a solution. Budget about three hours. Where the evidence is ambiguous, say what additional file or command you would read.

## Part 1 — Killed with a small heap

:::warning[Attempt first]
A Go 1.26 service runs in Kubernetes with `limits.memory: 1Gi`. It is OOM-killed several times a day. A heap profile taken minutes before a kill shows **410 MB** of live objects. `GOGC` and `GOMEMLIMIT` are unset. The service links a C image-processing library through cgo. From the container's cgroup, just before a kill:

```
memory.max      1073741824
memory.current  1072300032
memory.stat:    anon 1010 MiB   file 48 MiB   kernel 12 MiB
memory.events:  oom_kill 3
```

`docker inspect` on a killed instance: `ExitCode 137, OOMKilled true`.

(1) Account for the ~1,010 MiB of anonymous memory: list the components and estimate each. (2) Explain why doubling the limit to 2 Gi will not end the kills. (3) Set the runtime configuration you would ship, with numbers, and say what you would watch afterwards. (4) What does the `file 48 MiB` line tell you, and what would it have told you if it were 500 MiB?
:::

<details>
<summary>Solution</summary>

**The accounting.** Anonymous memory is what the kill is about. The Go heap at `GOGC=100` grows to twice the live heap before each collection: **410 MiB live → up to ~820 MiB of heap**, plus the runtime keeps the whole span resident because it is about to reuse it (Chapter 2 measured 210 MB RSS for 100 MiB live). Goroutine stacks and GC metadata add perhaps **30–60 MiB** for a mid-sized service. The cgo library's allocations are invisible to the Go heap and profile entirely; **100–150 MiB** would be typical for image processing buffers. Sum: ~950–1,030 MiB, which is what `anon` shows. Nothing is leaking; the process is simply twice its live heap plus what Go cannot see.

**Why 2 Gi does not fix it.** With no `GOMEMLIMIT`, the heap target is always 2× live. The live heap grows with traffic and data; at 900 MiB live the same arithmetic hits 2 Gi. The limit is being consumed by *headroom*, and doubling the limit doubles the headroom the collector is allowed to take. The kills return with the next growth in live data — the opening story of Chapter 2.

**Configuration.** `GOMEMLIMIT` at roughly 80–85% of the container limit, leaving room for cgo and kernel memory the runtime does not count: **`GOMEMLIMIT=800MiB`** for a 1 Gi limit with a 150 MiB C footprint. Keep `GOGC=100` so the collector is not fighting the limit under normal load. If the live heap is 410 MiB, the collector will now run at about 800 MiB instead of 820, and the *total* stays under 1 Gi. Watch: **GC CPU fraction** (from runtime metrics) — if it rises toward the runtime's ~50% cap, the limit is too tight for the live heap and the service is GC-bound rather than killed, which is a different outage; `memory.stat anon` against `memory.max`; and the C library's footprint, which `GOMEMLIMIT` does not bound — if it grows, the kills return regardless.

**The `file` line.** 48 MiB of page cache charged to this cgroup: the binary's pages and whatever files it reads. It is not part of the problem — the kernel reclaims cache before killing (Chapter 10 measured it). If it were 500 MiB, it would mean the service streams files through the cache and `memory.current` overstates the danger by that much; the kill still depends on `anon`.

**What a weak answer misses.** Treating the heap profile as the footprint. Proposing a bigger limit. Forgetting cgo. Setting `GOMEMLIMIT` equal to the container limit (no room for non-Go memory) or setting it at the live heap (GC death spiral).

</details>

## Part 2 — The 90-millisecond floor

:::warning[Attempt first]
A Go 1.22 service runs with `limits.cpu: 2`, `requests.cpu: 2`, no `GOMAXPROCS` set, on 32-core nodes. Its p99 has a floor of ~90 ms that persists at low traffic. Its own metrics report 45% CPU utilization. From the pod's cgroup, over ten seconds:

```
cpu.max          200000 100000
cpu.stat:        nr_periods 100   nr_throttled 97   throttled_usec 27400000
```

(1) Explain the floor with arithmetic. (2) Explain why "45% CPU" and "97% of periods throttled" are both correct. (3) List three fixes, each with its trade-off, and say which you would choose for a latency-sensitive service. (4) Would the problem exist on Go 1.26 with the same manifest?
:::

<details>
<summary>Solution</summary>

**The arithmetic.** `GOMAXPROCS` defaults to the visible CPU count on Go 1.22: 32. The quota is 200 ms per 100 ms period. Thirty-two runnable threads — during a GC cycle, a burst of requests, or any moment more than two goroutines are runnable — consume 200 ms of CPU in **6.25 ms** of wall-clock time and are then throttled for the remaining **93.75 ms**. Any request that arrives, or is mid-flight, during that window waits until the next period. The p99 floor of ~90 ms is the throttle window; at low traffic it persists because a single GC cycle (which uses a quarter of `GOMAXPROCS` — eight threads — in background workers) exhausts the quota by itself.

**Both numbers are correct.** The service's average usage is 45% of two CPUs — it does not have much work. But the work arrives in bursts that use many threads at once, each burst spends the period's quota in a few milliseconds, and the *rest of the period* is stalled. `throttled_usec` of 27.4 s over 10 s says the cgroup's threads spent, in aggregate, 27 thread-seconds stalled — with tens of threads, that is most of every period. Average utilization measures work; throttling measures *when* the work was allowed to happen.

**Fixes.** (a) **Set `GOMAXPROCS=2`** to match the quota (or use `uber-go/automaxprocs` on Go under 1.25): no throttling from parallelism; the trade-off is that GC and request handling share two Ps, and a fractional limit would still throttle a little. (b) **Remove the CPU limit and keep the request**: the service gets its weight-based share under contention and can burst when the node is idle; no throttling ever; the trade-off is less isolation from and for neighbours, and capacity planning that must account for bursts. (c) **Raise the limit** to cover the bursts (e.g., `limits.cpu: 8`): reduces the frequency of throttling but not its mechanism, and wastes reserved capacity. For a latency-sensitive service the strong answer is (a) plus a review of whether (b) is acceptable in this cluster — and either way, an alert on `nr_throttled / nr_periods`.

**On Go 1.26.** The runtime would set `GOMAXPROCS` to 2 from the quota automatically (Chapter 10 measured it), and the floor would disappear — *unless* a stale `GOMAXPROCS` environment variable in the manifest overrides it. Check the manifest before assuming the upgrade fixed it.

**What a weak answer misses.** Blaming a dependency. Raising the limit without the arithmetic. Not knowing that the GC's background workers count. Not checking `cpu.stat`.

</details>

## Part 3 — Healthy and not accepting

:::warning[Attempt first]
A service logs `http: Accept error: accept tcp [::]:8080: accept4: too many open files; retrying in 1s` continuously. Its Kubernetes readiness probe (an HTTP GET to `/healthz` on the same port) reports healthy. Clients see timeouts. Evidence:

```
/proc/<pid>/limits:   Max open files  65536  65536
ls /proc/<pid>/fd | wc -l:   65534
ss -tanp | awk '{print $1}' | sort | uniq -c:
   61890 CLOSE-WAIT      (all to 10.0.4.17:443, the "pricing" upstream)
    3021 ESTAB
      12 LISTEN
```

The code that calls the pricing upstream (`client` has no `Timeout`, and its dialer sets `KeepAlive: -1`, which turns TCP keep-alive off):

```go
resp, err := client.Get(url)
if err != nil {
    return nil, err
}
if resp.StatusCode != 200 {
    return nil, fmt.Errorf("pricing: status %d", resp.StatusCode)   // FLAWED: do not copy
}
defer resp.Body.Close()
return decode(resp.Body)
```

The pricing upstream began returning 503 for a subset of requests two hours ago. (1) Explain the `CLOSE-WAIT` state and why there are 61,890 of them. (2) Explain why the readiness probe passes. (3) Explain why this bug had been in production for months without incident. (4) Fix the code, and name the metric and alert that would have caught it in the first ten minutes.
:::

<details>
<summary>Solution</summary>

**`CLOSE-WAIT`.** The upstream sent a 503 and closed its side of the connection (a `FIN`). Our kernel acknowledged it and moved the socket to `CLOSE-WAIT`: *the peer has closed; we have not*. The socket stays there until *we* call `close` — which we never do, because on a non-200 status the function returns before `defer resp.Body.Close()` is registered. Each 503 leaks one descriptor holding one `CLOSE-WAIT` socket; two hours of partial 503s produced 61,890. The client's transport cannot reuse these connections (the body was never read), so each request opened a new one.

**The probe.** The listening socket exists and the kernel completes handshakes into its backlog regardless of the application (Chapter 5). The probe's connection was either already established (kept alive) or was accepted during one of the moments `accept` succeeded (whenever some other connection closes, it frees a descriptor). Its handler needs no new descriptor to respond. So `/healthz` returns 200 from a process that cannot accept new traffic — the health check measures the wrong thing. A readiness check should exercise what a request needs: here, at minimum, it should fail when the open-descriptor count is near the limit.

**Why not before.** The leak only happens on non-200 responses, which were rare: a few hundred a day against a limit of 65,536, and every deploy starts again from zero. Two hours of partial outage at about 8.6 failures per second (61,890 / 7,200 s) did what months had not. The code also has nothing that would limit the damage. `client.Get` uses `context.Background()`, and the client has no `Timeout`, so nothing ever closes a leaked connection (Chapter 3 measured it: a timeout or a cancelled context does, the garbage collector does not). With a 5 s timeout, the same outage would have held about 8.6 × 5 = 43 descriptors, and nobody would have noticed the bug.

Keep-alive explains why the sockets are still in the listing. With Go's default of 15 s, the kernel would probe the upstream, whose side forgets a closed connection after about a minute. The reset that comes back removes the socket from `ss`, while our descriptor stays open.

**The fix.** Register the close before the status check, and drain the body so the connection can be reused:

```go
resp, err := client.Get(url)
if err != nil {
    return nil, err
}
defer resp.Body.Close()
if resp.StatusCode != 200 {
    io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // drain (bounded) so the transport can reuse the connection
    return nil, fmt.Errorf("pricing: status %d", resp.StatusCode)
}
return decode(resp.Body)
```

**Metric and alert.** `process_open_fds` against `process_max_fds`, alerting at 80%; and, as a leading indicator, the count of `CLOSE-WAIT` sockets per process (from `ss` or a node exporter collector), alerting on any sustained non-trivial number. Either would have fired within minutes of the upstream's first 503s. With keep-alive on, the `CLOSE-WAIT` count levels off while the descriptors keep growing, so the descriptor alert is the one to rely on.

**What a weak answer misses.** Raising the descriptor limit (delays the same outage). Not explaining why the health check lies. Expecting the garbage collector to clean up. Closing without draining and losing connection reuse.

</details>

## Part 4 — Slow connects after every deploy

:::warning[Attempt first]
After each deploy of a service, clients (on a Linux 5.15 kernel) experience connect latencies of exactly 1 s or 3 s, and some connect timeouts, for about 40 seconds per new pod. The pod's readiness probe is a TCP socket probe on port 8080 and reports ready within a second of the container starting. On a freshly started pod during the window:

```
ss -tln:        LISTEN  4097  4096   *:8080
nstat -az:      TcpExtListenOverflows 1830   TcpExtListenDrops 1830
```

The service's `main` does, in order: open the listener with `net.Listen`; load a 3 GB dataset from local disk into memory (about 40 s); then call `srv.Serve(ln)`.

(1) Explain the exact delays (1 s, 3 s) and the timeouts. (2) Explain why the readiness probe says ready. (3) Explain the interaction between the ordering in `main` and the two facts above. (4) Propose the fix to `main` and the fix to the probe, and say what each one alone would leave broken.
:::

<details>
<summary>Solution</summary>

**The delays.** The listener exists, so the kernel completes handshakes into its accept queue — 4,096 deep, plus one. Nobody calls `accept` for 40 seconds, so the queue fills (`Recv-Q 4097 / Send-Q 4096`). Every further SYN is dropped silently (`ListenOverflows`/`ListenDrops` incrementing); the client retransmits its SYN **1 s**, **3 s** and 7 s after the first one — the exponential SYN retry schedule (since Linux 6.5 it would be 1, 2, 3, 4, 5, 7 s) — until the queue drains or the client's dial timeout expires. Clients whose first SYN found a free slot connected instantly and then waited for a response that came 40 seconds later; clients whose SYN was dropped saw the 1 s / 3 s delays; clients with short dial timeouts saw timeouts.

**The probe.** A TCP socket probe succeeds when the *kernel* completes the handshake, which it does the instant the listener exists — the application is not involved (Chapter 5). The pod was marked ready while its process was 39 seconds from serving anything, and Kubernetes routed traffic to it.

**The interaction.** `net.Listen` before the load meant the kernel was collecting connections on the application's behalf for 40 seconds. Had the listener been opened *after* the load, clients would have gotten `connection refused` — fast, unambiguous, retried by the load balancer to another pod — and the probe would have failed until the port existed. The ordering turned a clean "not yet" into a silent queue.

**Fixes.** In `main`: load the dataset *before* `net.Listen` (or listen only after readiness is established), so the kernel does not accept on behalf of a process that cannot serve. In the probe: use an **HTTP** readiness probe against a handler that returns 200 only after the dataset is loaded, so readiness reflects the application's state, not the kernel's. Each alone leaves a gap: fixing `main` without the probe still marks the pod ready the moment the listener appears (fine now, wrong the next time someone adds a slow step after `Listen`); fixing the probe without `main` still leaves a 40-second window in which direct connections — from clients not routed through the readiness-gated service, or from a service mesh that has its own view — queue and time out.

**What a weak answer misses.** Raising `somaxconn` (a bigger silent queue). Not knowing the SYN retry schedule explains the exact numbers. Not knowing TCP probes are answered by the kernel.

</details>

## Part 5 — "We call fsync, so it is durable"

:::warning[Attempt first]
A queue service persists messages to segment files, calls `fdatasync` after each batch, then writes a small index file by writing a temp file and renaming it over the old index (no directory fsync). It runs in Kubernetes with its data directory on an `emptyDir` volume. A proposal on the table: switch the `emptyDir` to `medium: Memory` "for a 10× write speedup we measured", and open the segment files with `O_DIRECT` "to skip the cache and go straight to disk".

(1) For the current design, what survives (a) a process crash, (b) a pod eviction, (c) a node reboot / power loss? (2) Why is the measured 10× real, and what does it mean? (3) What does `O_DIRECT` change about durability, and what would the write latency look like with and without a following `fdatasync`? (4) State the storage requirements a durable queue needs from the platform, and rewrite the index update to survive a crash.
:::

<details>
<summary>Solution</summary>

**What survives, today.** *(a) Process crash:* everything written — the page cache belongs to the kernel, and `fdatasync`ed segments are on the volume's disk. *(b) Pod eviction:* nothing — an `emptyDir` lives with the pod; when the pod is deleted or rescheduled, the directory is deleted. `fdatasync` made the bytes durable on a disk the service will never see again. *(c) Node reboot or power loss:* the `emptyDir` (default medium) is on the node's disk and survives a reboot only if the *pod* survives — which it does not; the data is gone either way. On power loss, additionally, the un-fsynced index rename (Chapter 7: the directory entry is metadata with its own dirty pages) may be rolled back, leaving segments without an index that references them.

**The 10×.** On `medium: Memory` the volume is tmpfs; `fdatasync` is a no-op (Chapter 7 measured 2 µs vs. 1.4 ms). The speedup is real and it is the durability, removed. On tmpfs the queue survives a process crash and nothing else — and the pod's memory limit now includes the queue's data (tmpfs is charged to the cgroup, Chapter 10), so the queue also becomes an OOM-kill risk.

**`O_DIRECT`.** It bypasses the page cache, not the drive's write cache. Without a following `fdatasync` (or `O_DSYNC`), a write completes in ~200 µs and sits in volatile drive memory, lost on power failure — Chapter 7 measured 216 µs vs. 1.5 ms with the flush. With the flush it costs the same as the buffered path did. `O_DIRECT` is a tool for managing your own cache, not a durability shortcut; for a queue that also *reads* recent segments, it removes the cache that makes those reads fast.

**Requirements and the rewrite.** A durable queue needs a **persistent volume** (a PVC on block storage that outlives the pod), with a known `fsync` cost on that storage class (cloud volumes: 1–5 ms — so batching is mandatory), and an explicit statement of what a node loss means (single-node durability is not replication; [Module 12](../12-replication-and-consistency/01-why-replicate.md)). The index update: write the temp file, `fdatasync` it, `rename` it over the index, then **`fsync` the directory** — and on startup, recover from the segments themselves if the index is missing or stale, because no sequence of syscalls makes the index *and* the segments atomically consistent; the segments are the source of truth (Module 07 builds exactly this).

**What a weak answer misses.** Believing `fdatasync` on an ephemeral volume means anything beyond a process crash. Accepting `O_DIRECT` as "straight to disk". Not knowing tmpfs counts against memory. Not requiring the directory fsync or a recovery path.

</details>

## Part 6 — Read the trace

:::warning[Attempt first]
A ten-second `strace -c -f` of a production-like service handling ~1,000 requests per second:

```
% time     seconds  usecs/call     calls    errors syscall
------ ----------- ----------- --------- --------- ------------------
 38.12    3.812400          19    200412           write
 22.04    2.204100        1102      2000           fdatasync
 15.30    1.530000          51     30000           openat
 12.20    1.220000          40     30412           close
  6.10    0.610000         102      6000      3000 read
  3.00    0.300000          31      9800           futex
  1.90    0.190000          63      3010           epoll_pwait
  0.80    0.080000          40      2000           fstat
  ...
100.00   10.000000                283634      3012 total
```

A sample with `-e trace=write -T` shows `write` calls of 30–60 bytes to descriptor 7, which is `/var/log/app/service.log`, and `openat` calls opening `/etc/service/config.yaml` and `/srv/templates/response.tmpl`.

(1) Attribute each of the top five syscalls to a cause in the application. (2) Rank the fixes by expected gain. (3) Which line is normal and should be left alone? (4) The service's total wall time was 10 s on 4 threads; what fraction of a core is being spent at the syscall boundary, and does that match the latency the users are complaining about?
:::

<details>
<summary>Solution</summary>

**Attribution.** `write` — 20,000 per second at 30–60 bytes to the log file: **unbuffered logging**, one syscall per line, ~20 lines per request (Chapter 4's 27× problem). `fdatasync` — 200 per second at 1.1 ms each: **a flush per write batch or per request** to some data file; 2.2 s of a 10 s window spent waiting for the disk, one thread at a time (Chapter 7). `openat` and `close` — 3,000 per second, exactly three per request: **the config file and the template are opened and read on every request** instead of once (plus one more file to find — the `fstat` count suggests a stat-then-open pattern). `read` with 3,000 `EAGAIN`s — half the reads are the edge-triggered poller's drain (Chapter 6): **normal**. `futex` — thread parking: **normal** at this ratio.

**Ranking.** (1) **Buffer the logging** — removes ~199,000 syscalls per ten seconds, 38% of traced time, and the largest CPU cost; a `bufio.Writer` with a periodic and shutdown flush. (2) **Cache the config and template** — removes 60,000 `openat`/`close` (and the `fstat`s), 27% of traced time; reload on `SIGHUP` or a watcher, not per request. (3) **Batch the `fdatasync`** — group commit: if the 200 flushes per second can be made 20 by batching 50 ms of writes, the disk time drops 10× and the per-request latency *improves* for most requests (they wait for the group, not their own flush); this is the only fix that touches a durability contract and needs the most care.

**Leave alone.** The `read`/`EAGAIN` line and `futex`. They are the runtime working correctly.

**The fraction.** 283,634 syscalls in 10 s ≈ 28,000 per second. At ~200 ns of boundary each, that is ~6 ms per second of CPU — under 1% of a core — *for the boundary alone*. The 3.8 s of `write` time is mostly the page-cache copy and lock, not the boundary; the 2.2 s of `fdatasync` is disk wait. So the syscall *count* costs little CPU; the syscall *choices* cost a lot of latency: every request pays three file opens and, if its writes are on the flush path, a 1.1 ms `fdatasync` — that, not the boundary, is what users feel. The trace's `% time` column already told you where to look; the rest was attribution.

**What a weak answer misses.** Blaming `futex` or the `read` errors. Fixing the `openat` before the `write`. Removing the `fdatasync` instead of batching it. Confusing syscall count with syscall cost.

</details>

## Rubric

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| Memory accounting | Raises the limit | Names GC headroom | Accounts for heap ×2, stacks, cgo; sets `GOMEMLIMIT` with a margin; names the GC-CPU failure mode |
| CPU throttling | Blames a dependency | Identifies throttling | Does the period arithmetic; explains average vs. stall; ranks fixes with trade-offs; checks for stale `GOMAXPROCS` |
| Descriptors | Raises `ulimit` | Finds the missing close | Explains `CLOSE-WAIT`, the lying health check, why no timeout made the leak permanent; fixes with drain; names the metric |
| Listen backlog | Raises `somaxconn` | Identifies the full queue | Explains the SYN retry schedule, the kernel-answered probe, the `Listen`-before-load ordering; fixes both |
| Durability | Trusts `fdatasync` | Knows tmpfs is not durable | Distinguishes crash/eviction/power loss; knows `O_DIRECT` needs a flush; requires a PVC, directory fsync, and recovery |
| Reading a trace | Fixes the loudest line | Attributes each line | Attributes, ranks by gain, leaves the normal lines alone, separates count from cost |

Strong on four or more: proceed to Module 03. Adequate on most: reread the chapters behind the weak parts, note them in the knowledge map, and proceed. Weak on two or more: redo those parts after running the module's experiments again with the chapter beside you.

## After the checkpoint

Update the [Knowledge Map](../00-orientation/08-knowledge-map.md) with Module 02's concepts and any weak areas. Add to the [Engineering Checklist](../00-orientation/09-engineering-checklist.md) the questions this module taught you to ask — what the container's limits are, what is under the path, what the health check actually measures. Then start [Module 03 · Networking](../03-networking/index.md), which begins where Chapter 5 stopped: the packets themselves.
