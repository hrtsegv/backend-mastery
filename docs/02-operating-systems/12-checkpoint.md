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
memory.stat:    anon 970 MiB   file 40 MiB   kernel 12 MiB
memory.events:  oom_kill 3
```

`docker inspect` on a killed instance: `ExitCode 137, OOMKilled true`.

(1) Account for the 970 MiB of anonymous memory: list the components and estimate each. (2) Explain why doubling the limit to 2 Gi will not end the kills. (3) Set the runtime configuration you would ship, with numbers, and say what you would watch afterwards. (4) What does the `file 40 MiB` line tell you, and what would it have told you if it were 500 MiB?
:::

<details>
<summary>Solution</summary>

**The accounting.** Anonymous memory is what the kill is about. The Go heap at `GOGC=100` grows to twice the live heap before each collection: **410 MiB live → up to ~820 MiB of heap**, plus the runtime keeps the whole span resident because it is about to reuse it (Chapter 2 measured 210 MB RSS for 100 MiB live). Goroutine stacks and GC metadata add perhaps **30–60 MiB** for a mid-sized service. The cgo library's allocations are invisible to the Go heap and profile entirely; **100–150 MiB** would be typical for image processing buffers. Sum: ~950–1,030 MiB, and `anon` shows 970. Nothing is leaking; the process is simply twice its live heap plus what Go cannot see.

**Why 2 Gi does not fix it.** With no `GOMEMLIMIT`, the heap target is always 2× live. The live heap grows with traffic and data; at 900 MiB live the same arithmetic hits 2 Gi. The limit is being consumed by *headroom*, and doubling the limit doubles the headroom the collector is allowed to take. The kills return with the next growth in live data — the opening story of Chapter 2.

**Configuration.** `GOMEMLIMIT` at roughly 80–85% of the container limit, leaving room for cgo and kernel memory the runtime does not count: **`GOMEMLIMIT=800MiB`** for a 1 Gi limit with a 150 MiB C footprint. Keep `GOGC=100` so the collector is not fighting the limit under normal load. If the live heap is 410 MiB, the collector will now run a little earlier, when heap, stacks and metadata *together* reach 800 MiB, and the total stays under 1 Gi. More important: when the live heap grows, this ceiling doesn't grow with it. Watch: **GC CPU fraction** (from runtime metrics) — if it rises toward the runtime's ~50% cap, the limit is too tight for the live heap and the service is GC-bound rather than killed, which is a different outage; `memory.stat anon` against `memory.max`; and the C library's footprint, which `GOMEMLIMIT` does not bound — if it grows, the kills return regardless.

**The `file` line.** 40 MiB of page cache charged to this cgroup: the binary's pages and whatever files it reads. It is not part of the problem — the kernel reclaims cache before killing (Chapter 10 measured it). If it were 500 MiB, it would mean the service streams files through the cache and `memory.current` overstates the danger by that much; the kill still depends on `anon`.

**What a weak answer misses.** Treating the heap profile as the footprint. Proposing a bigger limit. Forgetting cgo. Setting `GOMEMLIMIT` equal to the container limit (no room for non-Go memory) or setting it at the live heap (GC death spiral).

</details>

## Part 2 — The 90-millisecond floor

:::warning[Attempt first]
A Go 1.22 service runs with `limits.cpu: 2`, `requests.cpu: 2`, no `GOMAXPROCS` set, on 32-core nodes. Its p99 has a floor of ~90 ms that persists at low traffic. Its own metrics report 45% CPU utilization. From the pod's cgroup, over ten seconds:

```
cpu.max          200000 100000
cpu.stat:        usage_usec 9000000
                 nr_periods 100   nr_throttled 42   throttled_usec 27400000
```

(1) Explain the floor with arithmetic. (2) Explain why "45% CPU" and "42% of periods throttled" are both correct, using `usage_usec`. (3) List three fixes, each with its trade-off, and say which you would choose for a latency-sensitive service. (4) Would the problem exist on Go 1.26 with the same manifest?
:::

<details>
<summary>Solution</summary>

**The arithmetic.** `GOMAXPROCS` defaults to the visible CPU count on Go 1.22: 32. The quota is 200 ms per 100 ms period. Thirty-two runnable threads — during a GC cycle, a burst of requests, or any moment more than two goroutines are runnable — consume 200 ms of CPU in **6.25 ms** of wall-clock time and are then throttled for the remaining **93.75 ms**. Any request that arrives, or is mid-flight, during that window waits until the next period. The p99 floor of ~90 ms is the throttle window. At low traffic it persists because a GC cycle can spend the quota by itself: its background workers use a quarter of `GOMAXPROCS`, eight threads, and those need only 25 ms for 200 ms of CPU time.

**Both numbers are correct.** The service used 9 of the 20 CPU-seconds that it could have had in ten seconds: 45%. But a period is only counted as throttled if its whole quota was spent, so 42 throttled periods account for 42 × 0.2 = 8.4 s of those 9 s. The remaining 58 periods share 0.6 s, about 10 ms each. The work arrives in bursts that use many threads at once, each burst spends the period's quota in a few milliseconds, and the *rest of that period* is stalled. `throttled_usec` says the same from the other side: 27.4 s / 42 = 650 ms per throttled period, for example eight threads that stood still for 80 ms each. Average utilization measures work; throttling measures *when* the work was allowed to happen.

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
After each deploy of a service, clients (on a Linux 5.15 kernel, with a dial timeout of 5 s) get many connect timeouts and some connect latencies of exactly 1 s or 3 s, for about 40 seconds per new pod. The pod's readiness probe is a TCP socket probe on port 8080 and reports ready within a second of the container starting. On a freshly started pod during the window:

```
ss -tln:        LISTEN  4097  4096   *:8080
nstat -az:      TcpExtListenOverflows 1830   TcpExtListenDrops 1830
```

The service's `main` does, in order: open the listener with `net.Listen`; load a 3 GB dataset from local disk into memory (about 40 s); then call `srv.Serve(ln)`.

(1) Explain the exact delays (1 s, 3 s) and the timeouts. (2) Explain why the readiness probe says ready. (3) Explain the interaction between the ordering in `main` and the two facts above. (4) Propose the fix to `main` and the fix to the probe, and say what each one alone would leave broken.
:::

<details>
<summary>Solution</summary>

**The delays.** The listener exists, so the kernel completes handshakes into its accept queue — 4,096 deep, plus one. Nobody calls `accept` for 40 seconds, so the queue fills (`Recv-Q 4097 / Send-Q 4096`). Every further SYN is dropped silently (`ListenOverflows`/`ListenDrops` incrementing); the client retransmits its SYN **1 s**, **3 s** and 7 s after the first one — the exponential SYN retry schedule (since Linux 6.5 it would be 1, 2, 3, 4, 5, 7 s) — until the queue has room or the client's dial timeout expires. So what a client sees depends on when it came. The first 4,097 connected instantly and then waited for a response that came up to 40 seconds later. Everybody after them found a full queue, and their retries did, too: they ran into the dial timeout of 5 s. Only those whose retry came *after* the 40 seconds got through: who had started less than a second before the end connected after exactly 1 s, and who had started one to three seconds before the end after exactly 3 s.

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

**What survives, today.** *(a) Process crash:* everything written — the page cache belongs to the kernel, and `fdatasync`ed segments are on the volume's disk. *(b) Pod eviction:* nothing — an `emptyDir` lives with the pod; when the pod is deleted or rescheduled, the directory is deleted. `fdatasync` made the bytes durable on a disk the service will never see again. *(c) Node reboot or power loss:* the `emptyDir` (default medium) is on the node's disk and lives as long as the *pod* is assigned to this node. If the node returns quickly, the same pod starts again and finds its files. If it stays away for longer than about five minutes (the default toleration), Kubernetes deletes the pod and starts a new one elsewhere, with an empty directory. So whether the data survives depends on how long a reboot takes. On power loss, additionally, the un-fsynced index rename (Chapter 7: the directory entry is metadata with its own dirty pages) may be rolled back, leaving segments without an index that references them.

**The 10×.** On `medium: Memory` the volume is tmpfs; `fdatasync` is a no-op (Chapter 7 measured 2 µs vs. 1.4 ms). The speedup is real and it is the durability, removed. On tmpfs the queue survives a process crash and nothing else — and the pod's memory limit now includes the queue's data (tmpfs is charged to the cgroup, Chapter 10), so the queue also becomes an OOM-kill risk.

**`O_DIRECT`.** It bypasses the page cache, not the drive's write cache. Without a following `fdatasync` (or `O_DSYNC`), a write completes in ~200 µs and sits in volatile drive memory, lost on power failure — Chapter 7 measured 216 µs vs. 1.5 ms with the flush. With the flush it costs the same as the buffered path did. `O_DIRECT` is a tool for managing your own cache, not a durability shortcut; for a queue that also *reads* recent segments, it removes the cache that makes those reads fast.

**Requirements and the rewrite.** A durable queue needs a **persistent volume** (a PVC on block storage that outlives the pod), with a known `fsync` cost on that storage class (cloud volumes: 1–5 ms — so batching is mandatory), and an explicit statement of what a node loss means (single-node durability is not replication; [Module 12](../12-replication-and-consistency/01-why-replicate.md)). The index update: write the temp file, `fdatasync` it, `rename` it over the index, then **`fsync` the directory** — and on startup, recover from the segments themselves if the index is missing or stale, because no sequence of syscalls makes the index *and* the segments atomically consistent; the segments are the source of truth (Module 07 builds exactly this).

**What a weak answer misses.** Believing `fdatasync` on an ephemeral volume means anything beyond a process crash. Accepting `O_DIRECT` as "straight to disk". Not knowing tmpfs counts against memory. Not requiring the directory fsync or a recovery path.

</details>

## Part 6 — Read the trace

:::warning[Attempt first]
A Go service answers 200 requests per second and is slower than its owners expect. Someone runs it under `strace` in staging for eleven seconds, 2,200 requests, and counts the calls (`strace -c -f -S calls -U calls,errors,name`; a real run, Go 1.26.6, Linux 6.8):

```
    calls    errors syscall
--------- --------- ------------------
    44442           write
    42663           nanosleep
    17830        55 futex
    17616           fcntl
    15412      4399 read
     6644         2 epoll_pwait
     4413           close
     4410      4402 epoll_ctl
     4410         1 openat
     4403           fstat
      440           fsync
      ...
   163165      8864 total
```

Some lines from a second run, with `-y -T` (the time of each call is at the end, shortened here):

```
openat("/tmp/app/config.yaml", O_RDONLY|O_CLOEXEC) = 9     <0.000034>
read(9</tmp/app/config.yaml>, "..."..., 701)       = 700   <0.000026>
read(9</tmp/app/config.yaml>, "", 1)               = 0     <0.000021>
write(3</tmp/app/service.log>, "req=1 step=1 ...") = 23    <0.000019>
write(3</tmp/app/service.log>, "req=1 step=2 ...") = 23    <0.000026>
openat("/tmp/app/response.tmpl", O_RDONLY|...)     = 9     <...>
fsync(6</tmp/app/events.dat>)                      = 0     <0.002256>
```

(1) Divide the counts by the number of requests, and attribute `write`, `openat`, `read` and `fsync` to causes in the application. (2) Which "errors" are there, and which of them are normal? (3) Rank the fixes by expected gain, for CPU and for latency separately. (4) Which lines should be left alone? (5) What fraction of a core does this service spend at the syscall boundary? Is that what the users feel?
:::

<details>
<summary>Solution</summary>

**Per request.** `write` 20.2, `openat` 2.0, `fstat` 2.0, `close` 2.0, `fcntl` 8.0, `epoll_ctl` 2.0, `read` 7.0, `fsync` 0.2.

**Attribution.** `write`: 19 log lines of about 25 bytes, each with its own syscall (**unbuffered logging**, Chapter 4's 27× problem), one response, and 0.2 writes to the data file. `openat`: **the configuration and the template are opened and read on every request.** Each file costs ten calls: `openat`, two `fcntl` that make the descriptor non-blocking, an `epoll_ctl` that fails, two `fcntl` that undo it, `fstat`, two `read`s (one gets the content, one finds the end), and `close`. `read`: 4 of the 7 belong to these two files. `fsync`: **every fifth request waits for the disk**, 2.3 ms each time (Chapter 7).

**The errors.** Two groups, both normal. 4,399 of the `read`s answer `EAGAIN`, two per request: `net/http` watches the connection in the background while the handler runs, and afterwards it waits for the next request. Both times there is nothing yet (Chapter 6). And 4,402 `epoll_ctl` calls answer `EPERM`: Go offers every opened file to the poller, and regular files refuse.

**Ranking.** For the CPU: (1) **Read the configuration and the template once** and keep them; reload on `SIGHUP` or with a watcher. That removes about 20 of the 47 calls per request that aren't thread management. (2) **Buffer the log**, with a flush on a timer and at shutdown. That removes almost 19 more. For the latency, the order is different: (1) **batch the `fsync`** (group commit), because 2.3 ms is more than everything else in this request together. It is also the only fix that touches a promise about durability, so it needs the most care. The two others save microseconds.

**Leave alone.** `futex`, `nanosleep` and `epoll_pwait`: threads that park, wake, and look for work. `nanosleep` in second place looks alarming, but it is the runtime's `sysmon` thread and idle spinning. It is a sign of a service with little to do. The `EAGAIN`s as well.

**The boundary.** 163,165 calls in 11 s are 14,800 per second. At ~200 ns each, that is 3 ms per second, **0.3% of a core**. So the *number* of syscalls isn't what the users feel. What they feel is one kind of call that waits: a fifth of the requests take at least 2.3 ms longer than the others, and if several of them arrive together, they stand in line at the same disk.

**What a weak answer misses.** Blaming `nanosleep` or `futex` because they are at the top. Calling 8,800 errors a problem. Starting with the most frequent call when the complaint is about latency. Removing the `fsync` instead of batching it. Confusing the number of calls with their cost.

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
