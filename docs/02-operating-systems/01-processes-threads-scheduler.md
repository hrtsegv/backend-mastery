---
title: "Processes, threads, and the scheduler"
description: What a thread is to the kernel, what a context switch costs and why, how the Linux scheduler divides CPU time, and why Go multiplexes goroutines onto threads — with every claim measured.
---

# Processes, threads, and the scheduler

A Go service that "only uses goroutines" is found running 2,000 operating-system threads. Another service pinned to two CPUs shows terrible tail latency while its dashboards say 40% CPU. A third, moved from one machine to another, gets slower because its threads now bounce between CPU sockets. None of these is a Go problem or a hardware problem; each is the kernel scheduler doing exactly what it was designed to do to a program that did not know it was there.

Everything a backend service does — every request handled, every lock waited on, every syscall made — happens on an OS thread the kernel schedules. This chapter gives you the kernel's view: what a process and a thread are, what it costs to switch between them, how the scheduler decides who runs, and where Go's runtime sits on top of it. Module 04 covers the Go side in depth; this chapter is the floor it stands on.

:::tip[Predict first]
A Go program starts 500 goroutines that each call `time.Sleep(2 * time.Second)`. How many OS threads does the process have? Now 500 goroutines each make a *blocking* system call that takes two seconds (say, `nanosleep(2)` directly). How many threads now? And: how much slower is handing control between two OS threads than between two goroutines — 2×, 10×, 100×? Write down three numbers.
:::

## What the kernel schedules

The Linux kernel does not schedule processes. It schedules **tasks** — each represented by a `task_struct` — and a "process" is a group of tasks that share an address space, a file-descriptor table, signal handlers, and credentials. A **thread** is a task created with `clone(2)` flags that say "share all of those with me" (`CLONE_VM | CLONE_FILES | CLONE_SIGHAND | CLONE_THREAD`, and a few more); a **process** is a task created without them. The scheduler treats both identically: a runnable task is a runnable task. The process ID you see in `ps` is the *thread group ID*, which is the ID of the first task in the group.

Each task has a state — running, runnable, sleeping (interruptible or not), stopped, zombie — and the scheduler's job is to pick, on each CPU, which runnable task runs next and for how long. `ps -eL` lists tasks rather than processes; `top -H` shows them; `/proc/<pid>/task/` has one directory per task. A Go process at rest looks like this in the lab container (a program spinning on one CPU, viewed with `ps -eLo pid,tid,pcpu,stat,wchan:16,comm`):

```
    PID     TID %CPU STAT WCHAN            COMMAND
     55      55 65.1 Sl   futex_do_wait    burn
     55      64  0.0 Sl   hrtimer_nanoslee burn
     55      65 49.8 Rl   -                burn
     55      68  0.0 Sl   futex_do_wait    burn
     55      71  0.0 Sl   futex_do_wait    burn
```

Five tasks. One (`65`) is running the program's loop; one (`64`) is sleeping in `nanosleep` — that is the runtime's `sysmon` thread, which wakes periodically to do housekeeping; the others are parked in `futex_do_wait`, which is what an idle runtime thread waiting to be handed work looks like from the kernel. `WCHAN` — "wait channel", the kernel function a sleeping task is blocked in — is one of the most useful columns in `ps`, and Chapter 11 returns to it.

## The scheduler

Since Linux 2.6.23 the default scheduler class has been weight-based fair sharing: the **Completely Fair Scheduler** (CFS) until kernel 6.5, and its successor **EEVDF** (Earliest Eligible Virtual Deadline First) from 6.6 onward (**[Implementation detail]**; the lab container's WSL2 kernel is 6.18, so it runs EEVDF). The details differ; the model you need does not:

- Each CPU has its own **run queue** of runnable tasks. Tasks are placed on a CPU when they wake and migrated between CPUs by periodic load balancing when queues become uneven. Migration costs cache and TLB warmth, so the scheduler is deliberately reluctant.
- Each task has a **weight** derived from its `nice` value. Nice 0 is weight 1024; each step is a factor of about 1.25; nice 19 is weight 15, nice −20 is 88,761. Competing tasks on a CPU receive CPU time in proportion to their weights (**[Guaranteed]** as the design intent; the actual division is approximate over short windows).
- The scheduler tracks each task's **virtual runtime** — its CPU time scaled by weight — and runs the task that is furthest behind. A task that has been sleeping accumulates no runtime and is therefore favoured when it wakes: interactive and I/O-bound tasks get the CPU promptly, CPU-bound tasks share what is left.
- A running task is **preempted** when a more deserving one is runnable and its slice is up. Slices are a few milliseconds (**[Implementation detail]**; the base slice scales with CPU count and is tunable), so a CPU with many runnable tasks switches between them hundreds of times a second.

Here is the weight rule, measured. Two copies of a CPU-bound program pinned to the same CPU with `taskset -c 0`, one at nice 0 and one at nice 19, for five seconds; then two at equal nice; then one alone:

```
nice0     14157 million iterations in 5s   voluntary_ctxt_switches: 4  nonvoluntary_ctxt_switches: 1038
nice19      405 million iterations in 5s   voluntary_ctxt_switches: 3  nonvoluntary_ctxt_switches: 37

A          6258 million iterations in 5s   voluntary_ctxt_switches: 4  nonvoluntary_ctxt_switches: 781
B          6187 million iterations in 5s   voluntary_ctxt_switches: 4  nonvoluntary_ctxt_switches: 769

alone     14991 million iterations in 5s   voluntary_ctxt_switches: 2  nonvoluntary_ctxt_switches: 563
```

Weights 1024 and 15 predict a 98.6%/1.4% split; the measurement gives 97.2%/2.8% — the nice-19 task gets slightly more than its weight because the scheduler guarantees it a minimum slice each period. Two equal tasks split evenly to within 1%. And the two involuntary-switch columns tell you *how* the division was done: the nice-0 task was preempted about 200 times per second so that the nice-19 task could take its tiny slices.

The `alone` row is worth a second look: with nothing else to run, the task was still preempted 563 times in five seconds. Pinned to CPU 0 with `taskset`, it shares that CPU with the Go runtime's own threads (the `sysmon` wake-ups, garbage-collector workers) and with kernel threads that happen to run there. There is no such thing as a task that has a CPU to itself.

`/proc/<pid>/sched` exposes the scheduler's bookkeeping for a task, including the weight:

```
burn (55, #threads: 5)
se.exec_start                                :       1700774.285295
se.vruntime                                  :           738.143956
se.sum_exec_runtime                          :           806.374636
se.nr_migrations                             :                    1
nr_switches                                  :                  121
nr_voluntary_switches                        :                    2
nr_involuntary_switches                      :                  119
se.load.weight                               :              1048576
```

`se.load.weight` is 1024 shifted left by ten — nice 0 — and `nr_migrations` says the task moved between CPUs once. When a service's latency changes after a migration to different hardware, this file is where "how often is it bouncing between CPUs" is answered.

### Voluntary and involuntary switches

A **voluntary** context switch happens when a task blocks — on I/O, a lock, a sleep, a pipe with nothing in it. An **involuntary** one happens when the scheduler takes the CPU away from a task that could keep running, because its slice expired or something more deserving woke up. `/proc/<pid>/status` counts both; so does `pidstat -w`. The ratio is diagnostic: a service with many involuntary switches is competing for CPU (the run queue is deep, or a cgroup quota is throttling it — Chapter 10); a service with many voluntary switches is waiting on something (the next question is *what*, and `wchan` answers it).

## What a context switch costs

Switching a CPU from one task to another means saving the outgoing task's registers, switching the address space if the tasks are in different processes (a page-table-base register write, which historically flushed the TLB and on modern CPUs is mitigated by tagged entries), restoring the incoming task's registers, and running the scheduler code that made the choice. That is the **direct** cost. The **indirect** cost is that the incoming task finds the caches and TLB full of the outgoing task's data, and pays cache misses for a while — often larger than the direct cost, and invisible in any counter.

Measured, with two tasks handing a byte back and forth through a pipe, each side pinned to an OS thread, so that every hand-off is a kernel switch — compared with two goroutines handing a token through a channel, where the hand-off is a Go scheduler switch that never enters the kernel:

```
                                     both on CPU 0    on CPUs 0,1    unpinned (16 vCPUs)
goroutine ping-pong via channels:      265 ns           194 ns          240 ns   per switch
thread ping-pong via pipes:           1981 ns          2854 ns        32193 ns   per switch
```

Three rungs. **Same CPU, thread to thread: ~2 µs.** That is the direct cost of two `read`/`write` syscalls plus a scheduler decision plus the switch itself. **Two CPUs: ~3 µs**, because waking a task on another CPU requires an inter-processor interrupt and the woken task starts cold. **Unpinned on a 16-vCPU virtual machine: 32 µs**, an order of magnitude worse — the scheduler spreads the two tasks across CPUs, every wake-up is a cross-CPU interrupt, and in a VM each of those is a VM exit handled by the hypervisor. (This last number is a property of the lab environment, **[Approximation]** for bare metal where 3–5 µs is typical; it is also a fair warning about what "the same code" costs on cloud VMs.) And the goroutine switch, in all three cases, is **~200–250 ns**, ten to a hundred times cheaper, because it is a function call and a few register saves in user space.

This ratio is the reason Go's runtime exists in the shape it does.

## Why Go multiplexes

A Go program's runtime maintains three kinds of thing (Module 04 covers each in depth): **G**s are goroutines — a stack and a program counter, a few kilobytes each; **M**s are OS threads; **P**s are scheduling contexts, of which there are `GOMAXPROCS`, and only a goroutine holding a P can run Go code. Goroutines switch among themselves on a P in user space at the ~200 ns cost above; the kernel sees only the Ms, which it schedules like any other threads.

The design assumes goroutines mostly block on things the *runtime* can manage — channels, mutexes, timers, and network I/O through the poller in Chapter 6 — in which case a blocked goroutine costs no thread at all. When a goroutine blocks in the *kernel* instead, by making a system call that does not return promptly, the thread it is on is stuck, and the runtime must find another thread to keep the P busy. Measured:

```
GOMAXPROCS=16  NumCPU=16
at start                                         Threads: 5
500 goroutines in time.Sleep                     Threads: 7
500 goroutines in syscall.Nanosleep              Threads: 507
after they return (idle threads are kept)        Threads: 509
```

Five hundred goroutines sleeping through the runtime's timers cost two extra threads. Five hundred goroutines sleeping in a raw `nanosleep` system call cost five hundred threads, one each, because the kernel — not Go — is doing the waiting, and a kernel wait needs a kernel task. When they return, the threads stay: the runtime keeps idle Ms parked (those `futex_do_wait` entries) rather than paying to recreate them.

The runtime's mechanism for this is worth knowing by name: on entering a system call a goroutine's P is marked as *in syscall*; if the call has not returned after a short interval (on the order of 20 µs, **[Implementation detail]**), the `sysmon` thread **retakes** the P and hands it to another thread so Go code keeps running. The original thread is left blocked in the kernel until the syscall returns, whereupon it must reacquire a P before continuing. Every blocking syscall that outlasts that window therefore costs a thread for its duration — and a thread creation if none is idle.

Where do blocking syscalls come from in a real service? File I/O: reads and writes on regular files always block the thread, because regular files are always "ready" to the poller (Chapter 6). `cgo` calls into C libraries. DNS resolution through the C resolver. Direct use of `syscall` for things the poller does not cover. A service that reads large files with many goroutines, or calls a C library that blocks, will show hundreds or thousands of threads — and the runtime will refuse to create more than 10,000 (**[Implementation detail]**, adjustable with `debug.SetMaxThreads`) and crash with `runtime: program exceeds 10000-thread limit`. Chapter 10 shows what happens when the *kernel* refuses first, under a `pids` cgroup limit: the runtime aborts the entire process.

`GOMAXPROCS` bounds the number of threads *running Go code*, not the number of threads. It is the count of Ps. Threads blocked in syscalls, plus a few for the runtime, are on top.

## Consequences for a backend service

**Thread count is a metric.** Export it (the Go runtime metric `/sched/threads/total:threads` since Go 1.26, or `Threads:` from `/proc/self/status`) and alert on growth. A count that climbs with load and does not come back down is a blocking syscall path you did not know you had.

**Runnable tasks beyond CPUs are latency.** With more runnable tasks than CPUs, each waits in a run queue for a slice; with a few milliseconds per slice and a queue depth of five, a task waits tens of milliseconds to run — the queueing curve from Module 01, applied to the CPU. `vmstat`'s `r` column and the `/proc/pressure/cpu` file (Chapter 11) measure exactly this.

**Pinning and topology matter at the tail.** A thread migrated to another CPU starts cold; one migrated to another socket pays cross-socket memory latency for everything in its working set. Latency-sensitive services on large machines sometimes pin themselves (`taskset`, cgroup `cpuset`) for this reason, at the cost of losing the scheduler's balancing. A trade-off, and one to make with measurements from `nr_migrations`.

**Nice is coarse and per-thread.** Lowering a background job's priority helps a CPU-bound competitor, as measured above, but does nothing for a job that is I/O-bound (its waits are not CPU) and nothing for contention on locks or memory bandwidth. Cgroup weights (Chapter 10) do the same job for whole groups of processes and are what Kubernetes uses for `requests.cpu`.

## Experiment

The claim under test: *blocking syscalls pin threads; a thread switch costs an order of magnitude more than a goroutine switch; the scheduler divides a CPU by weight.*

From `projects/labs` in the lab container:

```bash
go run ./02-operating-systems/threads
go build -o /tmp/ctxswitch ./02-operating-systems/ctxswitch
taskset -c 0 /tmp/ctxswitch; taskset -c 0,1 /tmp/ctxswitch; /tmp/ctxswitch
go build -o /tmp/burn ./02-operating-systems/burn
taskset -c 0 nice -n 0 /tmp/burn -label nice0 & taskset -c 0 nice -n 19 /tmp/burn -label nice19 & wait
```

Then change one thing and predict first:

1. In `threads`, replace `syscall.Nanosleep` with a read from a pipe that never receives data (`syscall.Pipe`, then `syscall.Read` on the read end). Same thread count? Now do the read through `os.Pipe` and `(*os.File).Read` instead. Predict before running; the difference is Chapter 6.
2. Run `ctxswitch` with `GOMAXPROCS=1`. Does the goroutine number change? Does the thread number?
3. Run three `burn` copies on one CPU with nice values 0, 5, and 10. Compute the expected split from the weights (1024, 335, 110) before running.
4. Watch `/proc/<pid>/status` of a running server of yours over a day. What is its thread count at idle, at peak, and after peak? If the last number is much larger than the first, find the blocking syscall.

## Exercises

1. **Estimation.** A service handles 5,000 requests per second and each request reads a 1 MB file from local disk (a blocking read that takes 2 ms). Using Little's Law, how many threads are blocked in reads on average? What is the thread count at 3× peak? At what point does the 10,000-thread limit end the service?
2. **Debugging.** A Go service shows 1,800 threads, 40% CPU, and rising p99. `ps -eLo tid,stat,wchan` shows most threads in `futex_do_wait` and a few hundred in a function whose name contains `nfs`. Explain what is happening, what the goroutines are doing, and what two changes would fix it.
3. **Design.** You are deploying a latency-sensitive service on a 64-core, 2-socket machine. Argue for and against pinning it to one socket's cores, and say which measurement would settle the question.
4. **Reading.** Find in `runtime/proc.go` where `sysmon` retakes a P from a goroutine in a syscall (search for `retake`). What is the threshold, and what does the comment say about why it exists?
5. **Reasoning.** The nice-19 task received 2.8% instead of its weight's 1.4%. Read about the minimum slice guarantee in the scheduler's documentation (`Documentation/scheduler/sched-design-CFS.rst` or the EEVDF notes) and explain the discrepancy.

## Common misconceptions

- **"Goroutines are green threads; the kernel never sees them."** The kernel sees the threads they run on, and a goroutine that blocks in a syscall pins one. Five hundred blocking calls, five hundred threads — measured.
- **"`GOMAXPROCS` limits the number of threads."** It limits the number of threads running Go code simultaneously. Threads in syscalls are additional.
- **"A context switch costs about a microsecond."** On one CPU, on bare metal, roughly. Across CPUs it is more; in a virtual machine it can be tens of microseconds; and the cache-miss aftermath is not counted at all.
- **"CPU utilization is 40%, so scheduling is not the problem."** Utilization is an average over a window and over CPUs. A cgroup quota (Chapter 10) or a run queue that is deep for milliseconds at a time produces stalls that 40% cannot show.
- **"`nice` makes a process slower."** It changes its share *when there is competition*. Alone on a CPU, a nice-19 process runs at full speed.

## Interview perspective

"What happens when a goroutine makes a blocking system call?" is a standard question at Go shops, and the strong answer is the mechanism: the P is handed off by `sysmon`, the thread stays blocked, thread count grows, and there is a limit. "Why are goroutines cheaper than threads?" wants the two costs — memory (a small growable stack vs. a kernel task and a fixed stack) and switching (user space vs. kernel) — with numbers. Weak answers say "green threads" and stop. Follow-ups: "how would you find out which syscall is blocking?" (`wchan`, `strace -p`, a goroutine dump) and "does `GOMAXPROCS` help?" (no).

## Solution to the prediction

500 goroutines in `time.Sleep`: about **7 threads** (5 at rest plus a couple) — timers are managed by the runtime. 500 goroutines in a blocking syscall: about **507** — one thread each. A thread-to-thread hand-off costs **~8–10× a goroutine hand-off on one CPU** (2 µs vs. 250 ns) and **over 100× unpinned in a VM** (32 µs). If you guessed 2×, the rest of this module will be full of surprises; if you guessed 100×, you have the right instinct about kernel boundaries.

## Summary

- The kernel schedules tasks; threads are tasks sharing an address space; a process is a thread group. Five tasks is a Go program at rest.
- The scheduler is weight-based fair sharing (CFS, then EEVDF from 6.6): per-CPU run queues, nice-derived weights, virtual runtime, preemption every few milliseconds; measured 97/3 for nice 0 vs. 19.
- A thread switch costs ~2 µs on one CPU, more across CPUs, tens of microseconds in a VM, plus cache-miss aftermath; a goroutine switch costs ~250 ns.
- Goroutines that block in the runtime cost no thread; goroutines that block in the kernel cost one each, via `sysmon` retaking the P; `GOMAXPROCS` bounds running threads, not threads.
- Thread count, involuntary switches, and migrations are metrics; `/proc/<pid>/status`, `/proc/<pid>/sched`, `ps -eLo`, and `pidstat -w` read them.

## Further reading

- *Linux Kernel Development*, 3rd ed. — Robert Love (book). Chapter 4 is the clearest short description of the process scheduler's data structures; dated on CFS details, right on the model.
- [EEVDF Scheduler](https://docs.kernel.org/scheduler/sched-eevdf.html) — kernel documentation, `Documentation/scheduler/sched-eevdf.rst`, and Peter Zijlstra's LWN coverage (docs/articles, 2023). What replaced CFS and why; short.
- [Scalable Go Scheduler Design Doc](https://docs.google.com/document/d/1TTj4T2JO42uD5ID9e89oa0sLKhJYD0Y_kqxDv3I3XMw/edit) — Dmitry Vyukov (design doc, 2012). The origin of the P abstraction and the syscall hand-off; read it before Module 04.
