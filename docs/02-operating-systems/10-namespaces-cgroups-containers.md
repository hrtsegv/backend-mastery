---
title: "Namespaces, cgroups, and containers"
description: What a container actually is, how CPU quotas throttle a Go service that does not know its limit, what a memory limit counts and when it kills, what a pids limit does to the Go runtime, and how Kubernetes requests and limits map onto all of it.
---

# Namespaces, cgroups, and containers

A service in Kubernetes has `limits.cpu: 2`. Its dashboards show 40% CPU. Its p99 is 90 ms, with a floor that never drops below it no matter how little traffic arrives. The engineers look for a slow dependency for a week. The cause is that the process has sixteen threads that want to run — the node has sixteen cores and the runtime was told nothing else — and the kernel is stopping all of them for 87 milliseconds out of every 100.

A container is not a virtual machine and not a process. It is an ordinary process (or a few) that the kernel has been told to *lie to* about what it can see — **namespaces** — and to *account and limit* in what it can use — **control groups**. Everything in this module so far — threads, memory, descriptors, sockets, signals — happens inside those limits, and the limits change the answers. This chapter is what the kernel does when you write `--cpus=2` or `limits.memory: 512Mi`, measured, with the Go runtime's responses to each.

:::tip[Predict first]
A Go 1.26 program runs in a container with `--cpus=2` on a 16-core host. What does `runtime.NumCPU()` return, and what does `runtime.GOMAXPROCS(0)` return? If `GOMAXPROCS` is forced to 16 and the program has 15 CPU-bound goroutines, what is the *worst* stall a latency-sensitive goroutine in the same process experiences — 1 ms, 10 ms, 100 ms? And: a container with `--memory=256m` reads a 1 GB file. Is it killed?
:::

## Namespaces: what the process can see

A namespace makes a global kernel resource appear private to a set of processes. Linux has eight; a container uses most of them:

| Namespace | Isolates | What it means inside a container |
|---|---|---|
| `pid` | process IDs | Your first process is PID 1 (Chapter 9), and it cannot see or signal host processes |
| `net` | network stack | Your own interfaces, routes, `iptables`, and **your own loopback**: `localhost` is not the host's |
| `mnt` | mount table | Your root is an overlayfs (Chapter 8); host paths exist only where mounted in |
| `uts` | hostname | The container's name |
| `ipc` | System V IPC, POSIX queues | Shared memory segments are private |
| `user` | UID/GID mapping | Root inside can be an unprivileged user outside (rootless containers) |
| `cgroup` | cgroup root | `/sys/fs/cgroup` shows the container's own subtree as the root — which is why `/proc/self/cgroup` reads `0::/` inside |
| `time` | clock offsets | Rarely used |

Namespaces are the *visibility* half. They cost almost nothing and enforce nothing about resources. `/proc/self/ns/` lists the ones a process is in; `nsenter` and `unshare` manipulate them; `docker exec` is `nsenter` with conveniences.

Alongside namespaces, a container runtime drops **capabilities** (the pieces of root: `CAP_SYS_ADMIN`, `CAP_NET_RAW`, …) and installs a **seccomp** filter that forbids syscalls the workload should not need. That is why `echo 3 > /proc/sys/vm/drop_caches` fails inside a container (a read-only `/proc/sys`, no `CAP_SYS_ADMIN`) and why the page-cache experiment in Chapter 7 used `posix_fadvise` instead. Neither is a security boundary on its own; together with namespaces they are what "container isolation" means, and it is weaker than a VM's.

## Cgroups: what the process can use

A control group is a node in a hierarchy under `/sys/fs/cgroup` (cgroup v2, the unified hierarchy, is what every current distribution and container runtime uses — **[Implementation detail]**, v1 still exists on old hosts and has a different layout). Every process belongs to exactly one cgroup; **controllers** attached to the hierarchy account and limit resources per cgroup, and the accounting is *hierarchical* — a parent's usage includes its children. Inside a container, the files are the interface. From `cginfo` in a container started with `--cpus=2 --memory=512m --pids-limit=64`:

```
/proc/self/cgroup:    0::/
cpu.max:               200000 100000
cpu.weight:            100
memory.max:            536870912
memory.high:           max
memory.current:        5652480
pids.max:              64
pids.current:          4
runtime.NumCPU():      16
runtime.GOMAXPROCS(0): 2
```

Four controllers matter for a service: **cpu**, **memory**, **pids**, and **io**. Each has a *limit* file, a *current* file, and a *stat* file with counters that are the first thing to read in an incident.

## CPU: weight and quota

The cpu controller offers two different controls, and conflating them is the opening story.

**`cpu.weight`** (1–10,000, default 100; cgroup v1 called it `cpu.shares` with a default of 1,024) is *proportional sharing*: when CPUs are contended, cgroups receive time in proportion to their weights, exactly as `nice` did for tasks in Chapter 1. When there is no contention, weight does nothing — a cgroup with a tiny weight can use the whole machine if nobody else wants it. Kubernetes maps `requests.cpu` to weight (**[Implementation detail]**).

**`cpu.max`** is a *quota*: `200000 100000` means the cgroup may consume at most 200,000 µs of CPU time in every 100,000 µs **period** — "two CPUs' worth", spread across as many CPUs as it likes. When the cgroup has used its quota for the period, **every runnable thread in it is throttled** — descheduled — until the period ends. Kubernetes maps `limits.cpu` to `cpu.max` (**[Implementation detail]**). `cpu.stat` counts the damage: `nr_periods`, `nr_throttled`, `throttled_usec`.

The quota's arithmetic is the trap. Two CPUs' worth of quota is 200 ms per 100 ms period. Sixteen runnable threads consume 200 ms of CPU time in **12.5 ms of wall-clock time**, and are then stopped for the remaining **87.5 ms** — all of them, including the one that was about to send a response. Measured, with CPU-bound goroutines and one goroutine that wants to run every millisecond ("heartbeat"), under `--cpus=2`:

```
=== GOMAXPROCS=2 (derived from the quota) ===
1 CPU-bound goroutines + 1 heartbeat goroutine
heartbeat gaps over 5 s: p50 1.1ms   p99 1.6ms   max 12.6ms
cpu.stat delta: usage_usec=5082805 nr_periods=50 nr_throttled=0 throttled_usec=0

=== GOMAXPROCS=16 forced ===
15 CPU-bound goroutines + 1 heartbeat goroutine
heartbeat gaps over 5 s: p50 1.2ms   p99 90.4ms   max 186.2ms
cpu.stat delta: usage_usec=10048535 nr_periods=50 nr_throttled=50 throttled_usec=67239692

=== no CPU limit, GOMAXPROCS=16 ===
heartbeat gaps over 5 s: p50 1.1ms   p99 2.6ms   max 9.9ms
cpu.stat delta: nr_periods=0 nr_throttled=0 throttled_usec=0

=== GOMAXPROCS=4 on a 2-CPU quota ===
heartbeat gaps over 5 s: p50 1.1ms   p99 2.2ms   max 32.9ms
cpu.stat delta: usage_usec=10109105 nr_periods=50 nr_throttled=49 throttled_usec=5528382
```

With a runtime that knows it has two CPUs: p99 of 1.6 ms, no throttling. With sixteen threads on the same quota: **every period throttled, a p99 of 90 ms, a worst case of 186 ms** — the 87.5 ms from the arithmetic, plus a period in which the heartbeat lost the race twice. `throttled_usec` of 67 seconds in a 5-second run is the sum over the 15 throttled threads.

The spinners in this experiment never rest, so the average is 200% of a CPU, the full quota. A real service works in bursts, and that is how the opening story's dashboard can say 40%. A garbage collection or twenty requests at once spend one period's 200 ms in the first 13 ms, and everything stands still for the rest of it. In the next two periods, there is almost nothing to do. The average over the second is low, and yet a third of all requests meet a standstill. So don't alert on the average, alert on the share of periods with throttling: `nr_throttled / nr_periods`.

The Go runtime's response, since Go 1.25 (**[Implementation detail]**): `GOMAXPROCS` defaults to the CPU quota, rounded up, with a floor of 2, and is re-read periodically (the open `cpu.max` descriptor from Chapter 3):

```
--cpus=0.5 -> GOMAXPROCS 2
--cpus=1.5 -> 2
--cpus=2.5 -> 3
--cpus=3.2 -> 4
```

Before 1.25, every Go service in a container needed `uber-go/automaxprocs` or an explicit `GOMAXPROCS` to avoid the trap, and many still run with it set wrong by an old environment variable — the `GOMAXPROCS=16` run above is exactly a stale setting. The rounding up means that a fractional quota can still throttle a little: with `--cpus=2.5`, three busy threads spend 250 ms of quota in 83 ms and stand still for 17. The `4-on-2` run above shows the same effect in a stronger form (49 of 50 periods throttled, but a worst case of 33 ms instead of 186). That is the argument for whole-number CPU limits on latency-sensitive services.

Whether to set a CPU *limit* at all is a live trade-off. A limit guarantees a noisy neighbour cannot take more than its share and makes capacity predictable; it also introduces the throttling cliff for any process whose parallelism exceeds it, even briefly (a garbage-collection cycle uses 25% of `GOMAXPROCS` in background workers — Module 04 — and that burst counts against the quota). Many teams set `requests.cpu` (weight) and no limit for latency-sensitive services, accepting less predictability for no throttling; others set limits equal to requests for isolation. Decide with `cpu.stat` in front of you, per service, and write the decision down.

## Memory: what counts and what happens at the limit

**`memory.max`** is the hard limit; **`memory.current`** is usage; **`memory.high`** is a soft limit above which the kernel throttles the cgroup's allocations (reclaiming aggressively) without killing; **`memory.stat`** breaks usage down, and the two lines that matter are `anon` (anonymous memory: heap, stacks) and `file` (page cache charged to this cgroup). **`memory.events`** counts `oom_kill`.

Three behaviours to know, all measured with the `oom` program, which allocates and touches memory in steps:

**Page cache counts, and is reclaimed first.** A 1 GiB file read inside a 256 MiB container:

```
after reading the file       memory.current=  255 MiB  anon=    1 MiB  file=  252 MiB
allocated   32 MiB anon      memory.current=  254 MiB  anon=   33 MiB  file=  218 MiB
allocated   96 MiB anon      memory.current=  255 MiB  anon=   97 MiB  file=  154 MiB
...
allocated  224 MiB anon      memory.current=  255 MiB  anon=  226 MiB  file=   26 MiB
Killed
```

Reading the file pinned `memory.current` at the limit — with 1 MiB of anonymous memory — and **nothing was killed**: the cache is reclaimable, and the kernel evicted it, page by page, as anonymous allocations grew. `docker stats` and any dashboard built on `memory.current` show "99% memory" for a process that is using 1 MiB. The number that predicts a kill is `anon` (or the *working set*: `memory.current` minus inactive file pages, which is what Kubernetes' `container_memory_working_set_bytes` reports and what its eviction logic uses — **[Implementation detail]**). Chapter 7's warning, quantified.

**The kill comes at the limit, and it is `SIGKILL`.** With swap disabled, allocating 32 MiB at a time:

```
allocated  224 MiB anon      memory.current=  231 MiB  anon=  225 MiB  file=    2 MiB
exit code: 137 OOMKilled=true
```

The next step would have exceeded 256 MiB; the cgroup OOM killer chose the largest process in the cgroup — the only one — and killed it. No signal the process could handle, no chance to shed load or write a diagnostic; `memory.events` records `oom_kill 1`, `dmesg` on the host has the details, and Docker sets `OOMKilled=true`. Chapter 2's advice applies: `GOMEMLIMIT` at 80–90% of `memory.max`, so the Go runtime collects harder *before* the kernel kills, and so the anon-plus-cgo total stays under the limit.

**Swap can silently double the limit.** The same program with Docker's default settings:

```
allocated  480 MiB anon      memory.current=  255 MiB  anon=  250 MiB  file=    2 MiB
exit code: 137 OOMKilled=true
memory.swap.max = 268435456     (default: equal to memory.max)
memory.swap.max = 0             (with --memory-swap=256m)
```

`memory.current` stayed pinned at the limit while the program allocated nearly twice it: the kernel was **swapping** the cgroup's anonymous pages out. Docker's `--memory` without `--memory-swap` allows swap equal to the memory limit (**[Implementation detail]**, Docker's documented default) — so a "256 MB container" on a host with swap is a 512 MB container with the second half on disk, at page-fault latency. Kubernetes disables swap for pods by default; on a bare Docker host or a misconfigured node, check `memory.swap.max`.

## Pids: the limit the Go runtime cannot survive

**`pids.max`** bounds the number of tasks — threads included — in a cgroup. Docker's `--pids-limit` sets it directly; Kubernetes sets one per pod when the kubelet is configured with `podPidsLimit` (**[Implementation detail]** — not on by default, and many managed clusters do set it). Chapter 1 established that goroutines in blocking syscalls each need a thread. With `--pids-limit=64` and goroutines parking in `nanosleep`:

```
runtime: failed to create new OS thread (have 65 already; errno=11)
runtime: may need to increase max user processes (ulimit -u)
fatal error: newosproc
```

followed by a dump of every goroutine and exit code 2. The runtime asked the kernel for a thread, the kernel said `EAGAIN` because the cgroup was at its pids limit, and the Go runtime — which has no way to continue without the thread it needed — **aborted the entire process**. This is a fork bomb's containment mechanism applied to a service with a blocking-syscall path: the same pattern that produced 2,000 threads in Chapter 6 produces a crash here, at whatever number the limit is. Know the limit, bound your blocking concurrency below it, and watch `pids.current` against `pids.max`.

## I/O

The io controller (`io.max`, `io.stat`, `io.weight`) limits and accounts block-device bandwidth and IOPS per cgroup. Kubernetes does not set it by default; some platforms do. If a service's `writepath`-style latencies are far worse in a container than on the host, `io.max` and `io.stat` are the second place to look, after the filesystem under the path (Chapter 8).

## Kubernetes, translated

| Kubernetes field | Kernel mechanism | Behaviour |
|---|---|---|
| `requests.cpu` | `cpu.weight` (via shares) | Guaranteed share under contention; no effect when idle; used for scheduling |
| `limits.cpu` | `cpu.max` quota, 100 ms period | Throttling when the container's runnable threads exceed the quota, regardless of node load |
| `requests.memory` | scheduling only (plus OOM priority via `oom_score_adj`) | **Not enforced at runtime** |
| `limits.memory` | `memory.max` | `SIGKILL` at the limit; page cache counted but reclaimed first; no swap |
| QoS class Guaranteed (requests == limits) | lowest `oom_score_adj`, exclusive cpuset optional | Killed last under node pressure |
| pod pids limit | `pids.max` | Thread creation fails; Go aborts |

Everything in this table is **[Implementation detail]** of Kubernetes and its container runtime, stable for years and worth knowing exactly, because the failure modes above are what "my pod is unhealthy" usually means.

## Operational habits

- **Match the runtime to the limits.** Go 1.25+ sets `GOMAXPROCS` from the quota; make sure no stale `GOMAXPROCS` environment variable overrides it. Set `GOMEMLIMIT` from `memory.max` (read `/sys/fs/cgroup/memory.max` at startup, or set it in the deployment) at 80–90%.
- **Alert on the cgroup counters**, not the averages: `cpu.stat`'s `nr_throttled` / `nr_periods` ratio, `memory.stat`'s `anon` against `memory.max`, `memory.events`' `oom_kill`, `pids.current` against `pids.max`. Node exporter and cAdvisor expose all of them.
- **Prefer whole-CPU limits** for latency-sensitive services, or no CPU limit with a request; decide per service with the throttling data.
- **Read exit codes** (Chapter 9): 137 with `OOMKilled=true` is the memory cgroup; 137 without it is a grace-period expiry or a manual kill; 2 with a `newosproc` message is the pids limit or `ulimit -u`.
- **Do storage experiments where the container's I/O actually goes** — a volume on a real filesystem — and know whether `io.max` is set.

## Experiment

The claim under test: *a quota throttles all threads together; a mismatched `GOMAXPROCS` produces stalls of most of a period; page cache counts but does not kill; the kill is at the limit unless swap intervenes; a pids limit aborts the runtime.*

```bash
docker run --rm --cpus=2 --memory=512m --pids-limit=64 -v bem-bin:/out bem-lab /out/cginfo
docker run --rm --cpus=2 -v bem-bin:/out bem-lab /out/throttle
docker run --rm --cpus=2 -e GOMAXPROCS=16 -v bem-bin:/out bem-lab /out/throttle
docker run --rm --pids-limit=64 -v bem-bin:/out bem-lab /out/pids
docker run --name o --memory=256m --memory-swap=256m -v bem-bin:/out bem-lab /out/oom; docker inspect -f '{{.State.OOMKilled}}' o
docker run --rm --memory=256m -v bem-bin:/out bem-lab cat /sys/fs/cgroup/memory.swap.max
```

Predict, then change:

1. Run `throttle` under `--cpus=2 --cpu-period=10000 --cpu-quota=20000` (a 10 ms period). Same quota, shorter period: what happens to the p99 and to the number of throttled periods? What does this suggest about the trade-off in the period length?
2. Set `--cpus=1` and `GOMAXPROCS=1` and add a second CPU-bound goroutine. No throttling — but what is the heartbeat's p99 now, and which mechanism from Chapter 1 explains it?
3. Run `oom` with `-step-mb 8` and `GOMEMLIMIT=200MiB` after modifying it to keep its allocations reachable through a Go slice (they already are). Does the limit change when the kill happens? Why not — what is the program's live heap?
4. In the file-cache run, replace `io.Copy(io.Discard, f)` with reads through `posix_fadvise(DONTNEED)` every 64 MiB. What does `memory.current` show afterwards, and what would that mean for a service that streams large files inside a small container?

## Exercises

1. **Debugging.** A pod has `limits.cpu: 500m`, `GOMAXPROCS` unset, Go 1.22. Its p99 has a 200 ms floor. Explain the arithmetic with a 100 ms period, name the metric that proves it, and give the two fixes with their trade-offs.
2. **Estimation.** A Go service has a 1.2 GB live heap, `GOGC=100`, 20,000 goroutines, and streams 4 GB of files per hour through the page cache. Choose `limits.memory` and `GOMEMLIMIT`, and say what `memory.current` will read on the dashboard and why that is fine.
3. **Design.** Argue for and against setting CPU limits on a latency-sensitive service in a shared cluster. State the constraint that would flip your recommendation, and the counters you would watch after deploying either choice.
4. **Reasoning.** A container has `memory.max = 512 MiB`, no swap, and a Go process with `GOMEMLIMIT=480MiB` and a cgo library that allocates 100 MB. Trace what happens as the Go heap grows: which limit binds first, what the runtime does, and what the kernel does.
5. **Reading.** In Go's `runtime/cgroup_linux.go` (or wherever your version reads the cgroup), find how the CPU quota is converted into `GOMAXPROCS`, including the rounding and the minimum, and how often it is re-read.

## Common misconceptions

- **"A container is a lightweight VM."** It is a process with namespaces, cgroups, capabilities, and seccomp. Same kernel, same scheduler, same page cache.
- **"CPU at 40% means no CPU problem."** Throttling can stop a cgroup for most of a period, several times per second, while its average stays low. `nr_throttled` is the metric.
- **"`docker stats` memory is what the process uses."** It is `memory.current`, which includes reclaimable page cache. `anon` or the working set predicts kills.
- **"`requests.memory` is a reservation."** It affects scheduling and OOM priority; only `limits.memory` is enforced.
- **"Go handles containers automatically now."** `GOMAXPROCS` since 1.25, yes; `GOMEMLIMIT`, no; and a stale `GOMAXPROCS` environment variable still wins.

## Interview perspective

"Your container has 2 CPUs and your p99 has a floor — why?" is the throttling question, and the strong answer does the period arithmetic (200 ms of quota, 16 threads, 12.5 ms of running, 87.5 ms of stall) and names `cpu.stat`. "Why was my pod OOM-killed when the heap was small?" wants `anon` vs. `file`, GC headroom, cgo, and `GOMEMLIMIT`. "What is a container?" wants namespaces and cgroups, with an example of each doing something surprising. Weak answers raise the limits.

## Solution to the prediction

`runtime.NumCPU()` returns **16** — the CPUs the process can see; `runtime.GOMAXPROCS(0)` returns **2**, derived from the quota (Go 1.25+). With `GOMAXPROCS=16` and 15 spinners, the worst stall is **~90 ms per period, up to ~190 ms** — the quota is exhausted in 12.5 ms and everything stops for the rest of the 100 ms period. Reading a 1 GB file in a 256 MB container: **not killed** — the page cache is charged but reclaimed; only anonymous memory triggers the kill.

## Summary

- Namespaces control visibility (PID 1, private loopback, overlay root); capabilities and seccomp restrict privilege; cgroups account and limit resources hierarchically under `/sys/fs/cgroup`.
- `cpu.weight` is proportional sharing under contention; `cpu.max` is a hard quota per 100 ms period that throttles every thread once spent — 16 threads on 2 CPUs' quota stall ~87 ms per period; Go 1.25+ derives `GOMAXPROCS` from the quota (ceil, minimum 2).
- `memory.max` kills with `SIGKILL` at the limit; page cache is charged but reclaimed first; `anon`/working set predicts the kill; Docker allows swap equal to the limit unless told otherwise; set `GOMEMLIMIT` at 80–90%.
- `pids.max` makes thread creation fail, and the Go runtime aborts the process when it cannot create a thread.
- Kubernetes: requests → weight and scheduling; limits → quota and `memory.max`; alert on the cgroup counters, not the averages.

## Further reading

- [Control Group v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) — kernel documentation, `Documentation/admin-guide/cgroup-v2.rst` (docs). Every file named in this chapter, its exact semantics, and the memory controller's reclaim and OOM behaviour.
- [CPU Throttling — Unthrottled: Fixing CPU Limits in the Cloud](https://engineering.indeedblog.com/blog/2019/12/unthrottled-fixing-cpu-limits-in-the-cloud/) — Indeed Engineering (blog, 2019) and the kernel fix discussion it references. The throttling trap as it was discovered in production, including a kernel bug that made it worse.
- [Go 1.25 release notes, runtime section](https://go.dev/doc/go1.25#runtime) and the `runtime` package documentation on `GOMAXPROCS` (docs). What the runtime now reads from the cgroup, how often, and how to turn it off.
