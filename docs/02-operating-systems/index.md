---
title: "02 · Operating Systems for Backend Engineers"
description: Enough of the kernel to explain what a Go service is actually doing — processes, memory, file descriptors, syscalls, sockets, epoll, the page cache, filesystems, signals, cgroups — every claim measured.
---

# 02 · Operating Systems for Backend Engineers

<span class="status status--draft">draft</span> · Stage 1 · Size M · Prerequisites: [01](../01-engineering-foundations/index.md)

## Why this module exists

A Go service in a container is being OOM-killed. Its heap profile says 400 MB; the container limit is 1 GB; the kernel says it used 1 GB. The service's p99 is fine at 60% CPU but terrible at 70% — because CFS bandwidth throttling has been stalling every goroutine for 90 ms slices. A connection pool "leaks" until `ulimit` is hit. A write returns successfully and the data is gone after a power loss.

None of these can be understood, let alone fixed, without a working model of the operating system underneath the runtime. This module gives you that model — not to make you a kernel developer, but so that every subsequent module (the Go scheduler on OS threads, sockets in networking, the page cache under storage engines, cgroups under deployment) has solid ground. Every mechanism in it is demonstrated by an experiment you can run, and every number in the chapters was measured in the Linux lab container on a laptop (Docker Desktop's WSL2 VM, kernel 6.18, 16 vCPUs, Go 1.26).

## You should be able to

- Explain what a Go service is doing at the syscall level when it accepts a connection and serves a request, and observe it with `strace -c -f`; know that a kept-alive request costs ~18 syscalls and a fresh connection ~54, and why `futex` tops every Go trace.
- Explain the difference between processes and threads, what a context switch costs (~2 µs on one CPU, tens of µs across CPUs in a VM, ~250 ns for a goroutine), and how the scheduler divides a CPU by weight — enough to reason about why Go multiplexes goroutines onto threads and why goroutines in blocking syscalls each cost a thread.
- Explain virtual memory: pages, faults, the TLB, RSS vs. virtual size, why a process's RSS is roughly twice its live Go heap at `GOGC=100`, what `GOMEMLIMIT` trades for that, and why a container is killed while the heap profile looks small.
- Explain file descriptors as the three-layer model (descriptor → open file description → inode), what a Go program holds and why, how a leak surfaces as `EMFILE` on whichever call comes next while the health check still passes, and what makes leaks intermittent (a timeout or a cancelled context closes the connection, the garbage collector does not).
- Explain the listen backlog: the kernel completes handshakes without the application, a full accept queue drops SYNs silently and clients retry after whole seconds; read `ss -tln`'s `Recv-Q`/`Send-Q`; explain `TIME_WAIT`, the 28k-ports-per-60-s arithmetic, and the options Go sets on every socket.
- Explain `epoll` (level vs. edge triggered), how Go's netpoller registers every descriptor once with `EPOLLET` and waits only after `EAGAIN`, why 5,000 idle connections cost eleven threads, and why regular files are the exception that blocks threads.
- Explain the four buffers on the write path and what `write`, `fdatasync`, `fsync`, `O_DIRECT`, and `O_SYNC` each empty — with the measured costs (4 µs, 1.4 ms, 1.6 ms, 216 µs, 1.5 ms) — plus the directory-fsync rule and why `fsync` on tmpfs promises nothing.
- Explain what a filesystem promises: `rename` is atomic and overwrite-in-place is not (98.7% partial reads measured), deleted-but-open files keep their space, journals protect metadata not data, and what is under a container's paths (overlay, tmpfs, 9p).
- Explain signals and the Go runtime's contract with each; implement graceful shutdown that fits the grace period; explain why a shell wrapper swallows `SIGTERM` (measured: 10.7 s and exit 137), what PID 1 changes (exit code 2, zombies), and what `SIGPIPE` and `SIGURG` do in your traces.
- Explain namespaces and cgroups well enough to say what a container *is*, do the CPU-quota throttling arithmetic (16 threads on 2 CPUs of quota stall 87 ms per 100 ms period), read `cpu.stat`/`memory.stat`/`memory.events`/`pids.current`, know what `memory.max` counts and when it kills, and map Kubernetes requests and limits onto the kernel.
- Use `/proc`, `vmstat`, PSI, `top`, `ps -eLo`, `pidstat`, `iostat`, `ss`, `strace`, `wchan`, and the cgroup files to answer "what is this process doing right now" and "is this machine saturated" in sixty seconds.

## Chapters

1. [Processes, threads, and the scheduler](./01-processes-threads-scheduler.md) — tasks, the weight-based scheduler (CFS/EEVDF), context-switch costs measured three ways, voluntary vs. involuntary switches, why Go multiplexes and when it cannot.
2. [Virtual memory](./02-virtual-memory.md) — pages, faults, the TLB; reserve vs. touch vs. release measured; what RSS is made of; the Go heap vs. the kernel's view under `GOGC` and `GOMEMLIMIT`; overcommit and the OOM killer.
3. [File descriptors and the VFS](./03-file-descriptors.md) — the three-layer model; what a Go program holds; limits; `EMFILE` from both sides of a socket; what closes a leaked connection and why leaks are intermittent; finding leaks.
4. [System calls](./04-syscalls.md) — the boundary and its cost, the vDSO, Go's `entersyscall`/`exitsyscall`; reading `strace -c` of a Go server; buffering as a 27× rule; `strace` overhead.
5. [Sockets from the kernel side](./05-sockets-from-the-kernel-side.md) — the SYN and accept queues, backlog overflow measured; what a connection costs; `TIME_WAIT` and port exhaustion; the options Go sets; refused vs. reset vs. timed out.
6. [I/O multiplexing](./06-io-multiplexing.md) — select/poll/epoll; level vs. edge; the netpoller read from `runtime/netpoll_epoll.go`; goroutine-per-connection vs. thread-per-connection measured; files as the exception; readiness vs. completion.
7. [The page cache and the write path](./07-page-cache-and-the-write-path.md) — hits, misses, readahead; the four buffers; every durability regime measured; `fsync`'s fine print; `O_DIRECT`, `O_SYNC`, `mmap`; cache accounting in containers.
8. [Filesystems](./08-filesystems.md) — inodes and names; what is atomic (rename, `O_APPEND`, `O_EXCL`) and what is not; what survives a crash; ext4, xfs, tmpfs, overlayfs, 9p; operational habits.
9. [Signals and the process lifecycle](./09-signals-and-process-lifecycle.md) — dispositions; the runtime's contract; graceful shutdown timed; the shell-wrapper trap; PID 1 and zombies; `SIGPIPE` from both sides; `SIGURG` preemption.
10. [Namespaces, cgroups, and containers](./10-namespaces-cgroups-containers.md) — what a container is; `cpu.weight` vs. `cpu.max` and the throttling arithmetic measured; memory accounting, swap, and the kill; the pids limit aborting the runtime; the Kubernetes mapping.
11. [Observing the OS](./11-observing-the-os.md) — USE per resource; `vmstat`, PSI, `top`, `iostat`; per-process and per-thread views; `wchan`; the cgroup counters; `perf` and eBPF; the 60-second checklist.
12. [Checkpoint](./12-checkpoint.md) — six incidents: killed with a small heap, the 90 ms floor, healthy and not accepting, slow connects after deploy, "we call fsync", and reading a trace.

## Experiments

All Linux-only, under `projects/labs/02-operating-systems/`, run on Linux, in WSL2, or in the lab container (`projects/labs/linux/Dockerfile`; the labs README has the commands and the `docker run` flags each one needs):

| Experiment | Chapter | Shows |
|---|---|---|
| `threads` | 1 | 500 goroutines in `time.Sleep` cost 2 threads; 500 in a blocking syscall cost 500 |
| `ctxswitch` | 1 | goroutine switch ~250 ns vs. thread switch ~2 µs (one CPU) to ~32 µs (unpinned VM) |
| `burn` | 1 | nice 0 vs. nice 19 on one CPU: 97% / 3%; involuntary switch counts |
| `vmem` | 2 | 1 GiB reserved costs 2 MiB of RSS; touching costs 262k faults and 0.9 s; release returns it |
| `heapvsrss` | 2 | 100 MiB live → 210 MB RSS (`GOGC=100`), 530 MB (`GOGC=400`), 135 MB and 2.5× the GCs (`GOMEMLIMIT=150MiB`) |
| `oom` | 2, 10 | page cache charged but reclaimed; the kill at the anon limit; Docker's default swap doubling the limit |
| `memlimit` | 2 | Go 1.26 does not derive `GOMEMLIMIT` from `memory.max` (reports `MaxInt64`) |
| `fds` | 3 | the descriptor table at startup, `dup` sharing an offset, `EMFILE` at a lowered limit |
| `fdleak` | 3 | one leaked body per request; `net/http` backing off on `accept`; clients hanging; what closes a leaked connection (`-rescue`) |
| `vdso` | 4 | `time.Now()` 49 ns vs. `getpid` 138 ns |
| `httpsrv` | 4, 6 | ~18 syscalls per kept-alive request, ~54 per fresh connection; `strace` 8–10× overhead |
| `bufwrite` | 4 | 200k lines: 198 ms unbuffered vs. 7 ms buffered; 200,001 vs. 218 `write` calls |
| `backlog` | 5 | backlog + 1 connections accepted by the kernel; the rest time out; `ss -tln` at `9/8` |
| `timewait` | 5 | 3,000 short connections → 3,000 `TIME_WAIT` sockets against 28k ephemeral ports |
| `c10k` | 5, 6 | 5,000 connections on 11 threads and 28 MB vs. 2,000 threads reserving 26 GB |
| `coldwarm` | 7 | `fadvise(DONTNEED)` evicts; `mincore` residency; cold vs. warm bandwidth |
| `writepath` | 7 | write 4 µs; fdatasync 1.4 ms; fsync 1.6 ms; `O_DIRECT` 216 µs; tmpfs 2 µs for all |
| `atomicrename` | 8 | overwrite-in-place: 98.7% partial reads; temp + fsync + rename: zero |
| `unlinkopen` | 8 | 512 MiB not freed until the last close; `(deleted)` in `/proc` |
| `gracefulsrv`, `noterm` | 9 | `docker stop`: 2.3 s / exit 0 in exec form; 10.7 s / exit 137 behind `sh -c`; exit 2 as PID 1 |
| `zombies` | 9 | orphans become zombies under a Go PID 1; none under `--init` |
| `sigpipe` | 9 | the first write to a closed socket succeeds; stdout to a closed pipe exits 141 |
| `spin` | 9 | 204 `SIGURG` preemptions per second of spinning |
| `cginfo` | 10 | what the cgroup files say and what the runtime concluded (`GOMAXPROCS` from the quota) |
| `throttle` | 10 | 16 threads on a 2-CPU quota: p99 90 ms, every period throttled; matched: p99 1.6 ms |
| `pids` | 10 | a pids limit makes thread creation fail and the Go runtime aborts |

No project. The graceful-shutdown server and the lease runner from Module 01 are the seeds of the production service in Module 06.

## Source expedition

`runtime/netpoll_epoll.go` in Chapter 6 — read in full: the epoll instance and eventfd, `netpollopen`'s `EPOLLIN | EPOLLOUT | EPOLLRDHUP | EPOLLET` registration, and `netpoll`'s event loop. Also touched: `runtime/signal_unix.go` (`dieFromSignal` and the PID 1 fallback), `net/sock_linux.go` (`maxListenerBacklog`).

## Interview perspective

Interviewers at systems-focused companies probe OS understanding indirectly: "why is your service slow at 40% CPU in Kubernetes?", "what happens when you run out of file descriptors?", "what does `fsync` actually guarantee?", "how does Go handle ten thousand connections?". Strong answers name the kernel mechanism and a number; weak answers name a tool. Each chapter's interview section says what strong and weak look like for its topic.

## Checkpoint

[Six incidents, about three hours](./12-checkpoint.md): attempt first, then compare. Strong on four or more: proceed to [Module 03](../03-networking/index.md).
