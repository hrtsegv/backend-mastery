---
title: "Observing the OS"
description: The tools that answer "what is this process doing" and "is this machine saturated" — /proc, vmstat, PSI, top, ps, pidstat, iostat, ss, strace, perf, bpftrace — organized by question, with real output from a loaded container.
---

# Observing the OS

An engineer is paged for a slow service. They open `top`, see 40% CPU and 60% memory, conclude "the machine is fine", and spend the next hour in application logs. The machine was not fine: the run queue was six deep on a two-CPU quota, the process was throttled in every period, and its one I/O thread was waiting on a journal commit — all visible in three files under `/proc` and `/sys` that nobody read.

Every chapter in this module ended with a way to *see* the mechanism it described. This chapter collects them into a method: for each question you ask of a machine or a process during an incident, the tool that answers it, what its output means, and what it cannot tell you. The outputs below were captured in the lab container while a controlled load ran — three CPU-bound processes on a two-CPU quota and a process doing `fsync`-heavy writes — so that every number has a known cause.

:::tip[Predict first]
On a machine where a service is slow, name the first three things you would read *before* opening the application's logs, and for each, the number that would tell you the OS is the problem. Then: `top` shows a process at 75% CPU with state `S` (sleeping). Is that a contradiction?
:::

## The method: USE, per resource

Brendan Gregg's **USE method** is the frame: for every resource — CPU, memory, disk, network, and their kernel-side queues — check **Utilization** (how busy), **Saturation** (how much work is waiting), and **Errors**. Saturation is the one people skip and the one that matters: a CPU at 60% utilization with a run queue of ten is saturated; a disk at 30% utilization with a queue of fifty is saturated. Module 01's queueing curve says why: latency comes from waiting, and waiting is saturation, not utilization.

The tools below are ordered the way you would use them: machine-wide first (is *anything* saturated?), then per-process (what is *my* process waiting on?), then per-thread and per-syscall (what exactly?).

## Is the machine saturated?

### `vmstat 1`

One line per second; the first line is an average since boot and should be ignored.

```
procs -----------memory---------- ---swap-- -----io---- -system-- ------cpu-----
 r  b   swpd   free   buff  cache   si   so    bi    bo   in   cs us sy id wa st
 6  1      0 14573800  53612 628568    0   19   173   219  242  424  2  1 97  0  0
 3  1      0 14573800  53612 628568    0    0     0 18036 11912 18068 12  4 81  4  0
 3  1      0 14573800  53612 628568    0    0     0 16772 12831 18729 12  4 80  4  0
```

- **`r`** — runnable tasks (running or waiting for a CPU). This is CPU saturation. `r` persistently above the CPU count means the run queue is deep and everything waits. Here `3–6` on a host with 16 CPUs is fine for the *host* — but the load lives in a cgroup with a 2-CPU quota, and `vmstat` does not know about cgroups (below).
- **`b`** — tasks blocked in uninterruptible sleep, almost always disk I/O. `1` here is the `fsync` writer.
- **`si` / `so`** — swap in/out per second. Anything sustained is memory saturation.
- **`bi` / `bo`** — blocks in/out per second. `bo` at 17,000 is the write load.
- **`in` / `cs`** — interrupts and context switches per second. 18,000 switches per second is the contention from Chapter 1 made visible.
- **`us` / `sy` / `id` / `wa` / `st`** — CPU time in user code, kernel, idle, waiting for I/O, and *stolen* by the hypervisor. `wa` is not "the CPU is busy with I/O"; it is idle time during which some task was blocked on I/O — a hint, not a measurement. `st` above a few percent on a VM means a noisy neighbour is taking your CPU.

`vmstat` sees the whole VM or host. A container's limits are invisible to it, which is why the next tool exists.

### Pressure stall information: `/proc/pressure/*`

PSI (kernel 4.20+) reports, per resource, the fraction of time tasks were *stalled* waiting for it — the direct measurement of saturation that `r` and `wa` only hint at. Inside a cgroup, the files reflect that cgroup:

```
--- /proc/pressure/cpu ---
some avg10=7.56 avg60=1.54 avg300=1.48 total=30165037
full avg10=0.00 avg60=0.00 avg300=0.00 total=0
--- /proc/pressure/io ---
some avg10=1.31 avg60=0.53 avg300=1.10 total=9072413
full avg10=1.31 avg60=0.53 avg300=1.10 total=8993862
```

`some` is the percentage of time *at least one* task was stalled on the resource; `full` is the percentage of time *all* non-idle tasks were stalled (nothing productive could run). `cpu some avg10=7.56` means that over the last ten seconds, 7.6% of the time some task wanted a CPU and could not get one — the throttling from Chapter 10 and the contention from Chapter 1, in one number. `io full 1.31` means 1.3% of the time everything was waiting on disk. Cgroup v2 also exposes `cpu.pressure`, `memory.pressure`, and `io.pressure` per cgroup. PSI is the best single saturation signal Linux has; export it.

### `top` and `htop`

```
%Cpu(s): 50.0 us,  0.0 sy,  0.0 ni, 50.0 id,  0.0 wa,  0.0 hi,  0.0 si,  0.0 st
MiB Mem :  15853.6 total,  14227.8 free,   1199.4 used,    675.3 buff/cache
MiB Swap:   4096.0 total,   4096.0 free,      0.0 used.  14654.2 avail Mem

    PID USER      PR  NI    VIRT    RES    SHR S  %CPU  %MEM     TIME+ COMMAND
     55 root      20   0 1227272   2460   1724 S  80.0   0.0   0:03.42 burn
     57 root      20   0 1227272   2368   1724 S  73.3   0.0   0:03.33 burn
     59 root      20   0 1227016   2276   1724 S  73.3   0.0   0:03.38 burn
     82 root      20   0 1227212   2324   1664 S  13.3   0.0   0:00.08 writepa+
```

Read `top` for what it is good at — a ranked view of who is using CPU and memory now — and know its traps. **`VIRT`** is virtual size, meaningless for Go (Chapter 2: 1.2 GB reserved, 2.4 MB resident). **`RES`** is RSS; **`SHR`** is the shared part. **`S`** is the state of the *main thread* at the sampling instant: a multi-threaded process shows `S` while another of its threads is running flat out — the 75%-CPU-yet-sleeping paradox in the prediction. **`%CPU`** can exceed 100 for multi-threaded processes. The three `burn` processes here sum to about 225%, which is the 2-CPU quota with sampling noise; `top` cannot tell you that the quota is what bounds them. `avail Mem` — not `free` — is the memory that could be had without swapping (Chapter 7's page-cache point). Press `H` in `top` for threads, `1` for per-CPU breakdown, `f` to add columns like `nMaj` (major faults) and `WCHAN`.

### `free -m`, `/proc/meminfo`

`free` summarizes `/proc/meminfo`: use `available`, watch `buff/cache` for the page cache, and check `Dirty` and `Writeback` in `/proc/meminfo` when writes are slow (Chapter 7).

### `iostat -xz 1`

```
Device   r/s   rkB/s  ... w/s     wkB/s   wrqm/s  %wrqm w_await wareq-sz ... f/s f_await  aqu-sz  %util
sdd     0.00    0.00  ... 1869.00 15384.00 1977.00  51.40    0.33     8.23 ... 1246.00 0.34    1.03  62.00
```

Per device: reads and writes per second and their bandwidth; **`w_await`** (average time a write spent from issue to completion, including queueing — 0.33 ms here); **`aqu-sz`** (average queue depth — saturation); **`%util`** (fraction of time the device had at least one request in flight — which for a parallel device like an NVMe drive is *not* saturation: 62% here with a queue of one is a lightly loaded disk). And **`f/s`**: **flushes per second**, 1,246 of them — the `fsync` calls from Chapter 7, individually visible at the device. `wrqm/s` is merged writes: the block layer combining adjacent requests, which is what buffering gives the disk.

### `sar -n DEV 1`, `ss -s`, `nstat`

Network: bytes and packets per interface (`sar`), socket counts by state (`ss -s`), and the protocol counters — retransmissions, listen overflows, resets — as deltas (`nstat`). Chapter 5 covered the socket side; retransmissions are the network's saturation signal and Module 03 reads them in detail.

## What is my process doing?

### `/proc/<pid>/status`

```
State:	S (sleeping)
VmSize:	 1227272 kB
VmRSS:	    2460 kB
Threads:	5
voluntary_ctxt_switches:	2
nonvoluntary_ctxt_switches:	119
```

The summary of everything this module measured: state, virtual and resident size, thread count, and the two switch counters. Sample it twice, ten seconds apart, and the *deltas* tell you whether the process is being preempted (involuntary — CPU contention or throttling) or blocking (voluntary — waiting on something). `/proc/<pid>/limits` has its resource limits; `/proc/<pid>/fd` its descriptors (Chapter 3); `/proc/<pid>/smaps_rollup` its memory by kind (Chapter 2); `/proc/<pid>/io` bytes read and written and syscall counts; `/proc/<pid>/cgroup` which cgroup — and therefore which limits — it lives under.

### `ps -eLo` and `pidstat -t`

Per-thread views. `ps -eLo pid,tid,pcpu,stat,wchan:16,comm` from Chapter 1 showed which of a Go process's five threads was running and what the others waited on. `pidstat -t -p <pid> 1` adds per-thread CPU over time and the `%wait` column (time runnable but not running — CPU saturation, per thread):

```
                 TID    %usr %system  %guest   %wait    %CPU   CPU  Command
                  71   62.00    0.00    0.00   38.00   62.00    15  |__burn
```

Thread 71 wanted the CPU 100% of the time and got it 62%; the other 38% it was runnable and waiting. That is the throttling quota, seen from inside one thread. `pidstat -w` gives the switch rates; `pidstat -d` per-process disk I/O; `pidstat -r` page faults.

### `wchan` and `/proc/<pid>/stack`

When a process is sleeping, the question is *on what*. **`wchan`** is the kernel function it is blocked in:

```
$ cat /proc/<writepath pid>/wchan
jbd2_log_wait_commit
```

The writer was waiting for the ext4 journal to commit — `fsync`. `futex_do_wait` is a runtime or application lock or a parked idle thread; `hrtimer_nanosleep` a sleep; `ep_poll` the netpoller in `epoll_wait`; `io_schedule`, `folio_wait_bit`, `wait_on_page_bit` are page I/O — a file read blocking the thread (Chapter 6); `sock_alloc_send_skb`, `tcp_sendmsg_locked` a socket send blocked on a full buffer; `do_wait` a parent waiting for a child. `/proc/<pid>/stack` (root) gives the full kernel stack; `/proc/<pid>/task/<tid>/wchan` per thread. A distribution of `wchan` values across a process's threads is a five-second diagnosis of what it is waiting on.

### `/proc/<pid>/sched`

The scheduler's view of a task (Chapter 1): runtime, switches, migrations, weight. `nr_involuntary_switches` growing fast is CPU contention; `se.nr_migrations` growing is the task bouncing between CPUs.

### `cpu.stat`, `memory.stat`, `memory.events`, `pids.current`

The cgroup files from Chapter 10, read from `/sys/fs/cgroup/` inside the container or from the container's cgroup path on the host. In the loaded container:

```
nr_periods 55
nr_throttled 51
throttled_usec 7400925
```

Fifty-one of fifty-five periods throttled: the process was CPU-limited, and no host-level tool would have said so. **In a container, read these before anything else.**

### `strace`, `perf trace`

What syscalls, how many, how long (Chapter 4). `strace -c -f -p <pid>` for ten seconds in staging; `perf trace -p <pid>` in production. `strace -p <pid> -e trace=... -T` when one syscall is suspect.

### `kill -QUIT`, `pprof`

For a Go process specifically: `kill -QUIT` dumps every goroutine's stack to stderr (Chapter 9); the `net/http/pprof` endpoints give goroutine, heap, CPU, block, and mutex profiles without stopping anything. Module 04 covers the profiles; the goroutine dump is the OS-level tool's counterpart — "what is each *goroutine* doing" beside "what is each *thread* doing".

## The deeper tools: perf and eBPF

**`perf`** samples the CPU (`perf top`, `perf record -g` and a flame graph) to show where time goes in kernel and user code together; `perf stat` counts hardware events (cycles, cache misses, branch mispredictions — [Module 16](../16-performance/07-cache-locality.md#what-the-processor-sees)); `perf sched` records scheduler latency; `perf trace` traces syscalls cheaply. It needs kernel symbols and, for Go, frame pointers (on by default on amd64 and arm64).

**eBPF** — through `bpftrace` one-liners or the BCC tool collection — attaches small programs to kernel tracepoints, kprobes, and user probes, and aggregates in the kernel with almost no overhead. Three that answer this module's questions directly:

```bash
bpftrace -e 'tracepoint:raw_syscalls:sys_enter { @[comm] = count(); }'     # syscalls by process
bpftrace -e 'kprobe:vfs_fsync_range { @[comm] = count(); }'                 # who is calling fsync
bpftrace -e 'tracepoint:sched:sched_switch { @[args->prev_comm] = count(); }' # who is being switched out
```

BCC's `runqlat` (run-queue latency histogram — CPU saturation as a distribution), `biolatency` (block I/O latency histogram), `tcpretrans`, `ext4slower`, and `syscount` are the packaged versions. They require a kernel with BTF and the tools installed; the lab container's VM kernel may or may not cooperate (Module 01's lab chapter noted the WSL2 caveat), so treat these as the next level, not the first.

## The 60-second checklist

Adapted from Gregg's, for a Linux host or container where a service is slow:

1. `uptime` — load averages: runnable-plus-uninterruptible tasks over 1, 5, 15 minutes; rising or falling?
2. `dmesg -T | tail` — OOM kills, disk errors, network resets.
3. `cat /proc/pressure/{cpu,memory,io}` — is anything stalling, right now?
4. `vmstat 1 5` — `r`, `b`, `si/so`, `bo`, `cs`, `st`.
5. `cat /sys/fs/cgroup/cpu.stat` and `memory.stat` (or the container's cgroup on the host) — throttling? anon vs. file?
6. `top -H` or `pidstat -t 1` — which threads, `%wait`.
7. `iostat -xz 1` — `await`, `aqu-sz`, `f/s`.
8. `ss -tlnp` and `ss -s` — listen queues, socket states.
9. `ls /proc/<pid>/fd | wc -l` and `/proc/<pid>/status` — descriptors, threads, switches.
10. `cat /proc/<pid>/task/*/wchan | sort | uniq -c` — what the threads are waiting on.

Sixty seconds, and you know whether the OS is the problem, which resource, and roughly which mechanism from this module. Then the application tools.

## Experiment

The claim under test: *each tool answers one question; the cgroup files answer the one the host tools cannot; `wchan` names the wait.*

```bash
# in a container with --cpus=2 --memory=512m, from projects/labs, with the binaries built:
(/out/burn -seconds 30 & /out/burn -seconds 30 & /out/burn -seconds 30 & while true; do /out/writepath -dir /tmp -n 300 >/dev/null; done &)
vmstat 1 3; cat /proc/pressure/cpu /proc/pressure/io; cat /sys/fs/cgroup/cpu.stat
top -bn1 -o %CPU | head -14
P=$(pgrep -x burn | head -1); grep -E 'Threads|ctxt' /proc/$P/status; ps -eLo tid,pcpu,stat,wchan:16,comm | grep burn
W=$(pgrep -x writepath); cat /proc/$W/wchan; iostat -xz 1 2 | tail -4; pidstat -t -p $P 1 1
```

Predict, then change:

1. Remove the CPU quota (no `--cpus`). Which numbers change — in `vmstat`, PSI, `cpu.stat`, `pidstat`'s `%wait` — and which do not?
2. Replace the `writepath` loop with a program reading a large file with `O_DIRECT`. What does `wchan` say now, and what happens to `f/s` in `iostat`?
3. Start 200 goroutines blocked in `nanosleep` (the Chapter 1 program) and look at `ps -eLo` and `/proc/<pid>/status`. Then look at `top`'s `S` column for that process.
4. Run `kill -QUIT` on the `throttle` program mid-run and read the goroutine dump next to `ps -eLo`'s thread list. Match the spinning goroutines to threads.

## Exercises

1. **Debugging.** You have only these numbers for a slow service: `vmstat r=2`, PSI `cpu some=0.1 io full=22.0`, `iostat aqu-sz=48 w_await=95ms f/s=900`, `wchan` for most threads `jbd2_log_wait_commit`. Diagnose, name the mechanism from Chapter 7, and propose the two-line fix and the design fix.
2. **Debugging.** A container's `cpu.stat` shows `nr_throttled/nr_periods = 0.95`; `top` on the host shows the process at 180% on a 2-CPU limit; the application reports 40% "CPU usage" from its own runtime metrics. Explain each number and why they are all correct.
3. **Design.** Choose ten OS-level metrics to export from every service host (or container) to your metrics system, with the alert condition for each. Justify each one with the chapter that motivates it.
4. **Reasoning.** `iostat` reports `%util 100` for an NVMe drive with `aqu-sz 1.2`. Is the disk saturated? What number would tell you, and why does `%util` mislead for parallel devices?
5. **Practice.** Run the 60-second checklist on a host you operate, at a quiet time, and record the baseline for each number. During the next incident, run it again and diff. The diff is the investigation.

## Common misconceptions

- **"`top` says 40% CPU, so CPU is not the problem."** `top` averages over CPUs and time and knows nothing of cgroup quotas. Read `r`, PSI, and `cpu.stat`.
- **"`%util` at 100% means the disk is saturated."** For a device that handles many requests in parallel, `%util` saturates at 100% long before the device does; `aqu-sz` and `await` are the saturation signals.
- **"`wa` is time the CPU spent doing I/O."** It is idle time during which a task was blocked on I/O. High `wa` with high `id` is a lightly loaded machine with a slow disk.
- **"State `S` means the process is idle."** It is the main thread's state at one instant. Look at the threads.
- **"Load average is CPU load."** On Linux it counts runnable *and* uninterruptible (I/O-blocked) tasks. A load of 20 on a 16-core box can be I/O.

## Interview perspective

"A service is slow; what do you check first?" is answered strongly by a *method* — USE, resource by resource, saturation before utilization, cgroup counters in containers — and weakly by "look at the logs" or "check CPU". Naming PSI, `cpu.stat`, `wchan`, and `iostat`'s queue depth, each with what it rules in or out, is the difference between having operated Linux and having run programs on it.

## Solution to the prediction

Three things before the logs: **PSI** (`/proc/pressure/*` — is anything stalling?), the **cgroup counters** (`cpu.stat` throttling, `memory.stat` anon vs. file — is the container at a limit?), and **`vmstat`** (`r`, `b`, `si/so`, `bo`). A process at 75% CPU showing `S` is **not a contradiction**: `S` is the main thread's state at the sampling instant, and the CPU is being used by another thread; `top -H` shows it.

## Summary

- USE per resource: utilization, saturation, errors — and saturation is the one that maps to latency.
- Machine-wide: `vmstat` (`r`, `b`, `si/so`, `bo`, `cs`, `st`), PSI (`some`/`full` stall time — the best saturation signal), `top` (with its `VIRT`, `S`, and averaging traps), `iostat -xz` (`await`, `aqu-sz`, `f/s`; `%util` misleads on parallel devices), `ss`/`nstat`.
- Per process: `/proc/<pid>/status` deltas, `ps -eLo`/`pidstat -t` per thread with `%wait`, `wchan` for what a thread waits on, `/proc/<pid>/sched`, and — in containers — the cgroup `stat` files first.
- Deeper: `strace`/`perf trace` for syscalls, `kill -QUIT` and `pprof` for goroutines, `perf` and eBPF (`runqlat`, `biolatency`, `bpftrace`) for distributions with low overhead.
- Run the 60-second checklist at baseline and again in the incident; the diff is the diagnosis.

## Further reading

- [Linux Performance Analysis in 60,000 Milliseconds](https://netflixtechblog.com/linux-performance-analysis-in-60-000-milliseconds-accc10403c55) — Netflix Technology Blog / Brendan Gregg (blog, 2015). The original checklist with one paragraph per tool; still the best first hour on any Linux host.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (book). Chapters 2 (USE method), 6 (CPUs), 7 (memory), 9 (disks), and 15 (BPF) are the reference behind this whole chapter; Module 16 returns to it.
- [PSI — Pressure Stall Information](https://docs.kernel.org/accounting/psi.html) — kernel documentation, `Documentation/accounting/psi.rst` (docs). What `some` and `full` mean exactly, and how to use the trigger interface for alerting.
