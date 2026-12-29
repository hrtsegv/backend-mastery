---
title: "System calls"
description: What crossing into the kernel costs and why, how Go makes system calls, how to read strace output from a Go server, why buffering is a 27× win, and when strace itself is the problem.
---

# System calls

A logging change ships: every log line is now written directly to the file instead of through a buffer, "to make sure nothing is lost on crash". Request latency rises 30%. A profile shows nothing in the application; the time is in `syscall.write`, two hundred thousand times a second. The same week, an engineer attaches `strace` to a production process to see what it is doing, and the process's throughput drops by 90% while the trace runs.

Every interaction between a program and the world — a byte written, a packet sent, a file opened, a thread parked — goes through a **system call**, the one controlled way into the kernel. Syscalls are individually cheap and collectively decisive: a service's syscall profile is a compact description of what it actually does, and its syscall *count* per request is one of the most reliable predictors of its CPU cost. This chapter is how a syscall works, what it costs, how Go issues them, how to read a trace of a Go server, and how not to hurt yourself with the tracing tool.

:::tip[Predict first]
How many system calls does a Go HTTP server plus client make per request over a kept-alive connection? Over a fresh connection per request? Which syscall is the most frequent in a Go program's trace, and what does that say about the program? Write down a number and a name.
:::

## The boundary

User code runs in a mode where it cannot touch hardware, other processes' memory, or the kernel's data. To do any of those things it executes a special instruction — `syscall` on x86-64 — which switches the CPU to kernel mode and jumps to a fixed entry point. The kernel saves the user registers, reads the syscall number and arguments from them, dispatches to the handler, does the work, stores the result, restores registers, and returns to user mode. That round trip — the **mode switch** — is the base cost of every syscall, before the syscall does anything.

The base cost has grown. In 2018 the Meltdown vulnerability forced **kernel page-table isolation** (KPTI): the kernel's mappings are no longer left in the user page table, so every entry and exit switches page tables, with TLB consequences (mitigated by tagged TLB entries on CPUs that have them). Spectre mitigations added more. A trivial syscall that cost ~50–100 ns in 2017 costs ~100–300 ns on bare metal today, and more under a hypervisor (**[Approximation]** — it depends on the CPU, the kernel's mitigation settings, and virtualization). Measured in the lab container, a Linux VM:

```
time.Now()          48.7 ns/op  (vDSO: no mode switch)
syscall.Getpid()   137.9 ns/op  (real syscall: user->kernel->user)
```

`getpid` does nothing but return a number; 138 ns is the boundary itself. And `time.Now()` is *not* a syscall: it is served by the **vDSO** — a small shared object the kernel maps into every process, containing user-space implementations of a few calls (`clock_gettime`, `gettimeofday`, `getcpu`) that read kernel-maintained data without entering the kernel. Go's runtime calls the vDSO for the clock on Linux (**[Implementation detail]**), which is why `time.Now()` costs tens of nanoseconds and why timestamping every request is affordable. (On the Windows laptop in Module 01 it measured 6.6 ns; the 49 ns here is the cost of the hypervisor's clock virtualization.)

## How Go makes a syscall

A Go program does not call the C library; the runtime issues syscalls directly, through assembly stubs in `syscall` and `internal/runtime/syscall/linux`. The interesting part is what happens around the instruction:

- `syscall.Syscall` (and everything built on it — `os`, `net`, `syscall`) brackets the call with `runtime.entersyscall` and `runtime.exitsyscall`. On entry, the goroutine's P is marked *in syscall*; if the call does not return promptly, `sysmon` retakes the P and gives it to another thread, as Chapter 1 described. On exit, the goroutine must reacquire a P (fast path: its old one is still free; slow path: queue for one). This bracketing costs a few tens of nanoseconds and is what lets a blocking syscall stall only one thread rather than the scheduler.
- `syscall.RawSyscall` skips the bracketing and is used for calls that cannot block: creating a socket, registering it with `epoll_ctl`, `getsockname`. A `read` is always bracketed, also on a non-blocking descriptor. If you use `RawSyscall` for something that blocks, you have stalled a P.
- Network and pipe descriptors are opened **non-blocking** (Chapter 6). A `read` that would block returns `EAGAIN` instantly, and the goroutine parks on the poller instead of the thread parking in the kernel. That is why a Go server's trace shows *errors* on `read` — they are not errors.
- Regular files are the exception: they are always "ready", so file `read`/`write` block the thread for the duration of the disk I/O. A Go program reading files from many goroutines will hold many threads (Chapter 1) and, under `strace`, will show long `read` calls.

## Reading a trace

`strace` records every syscall a process makes. With `-c` it produces a summary table instead of a log; with `-f` it follows threads, which for a Go program is mandatory (the work is spread across Ms). Here is a Go HTTP server and client in one process, 1,000 requests over a kept-alive connection, then the same with a new connection per request (`projects/labs/02-operating-systems/httpsrv`):

```
=== keep-alive, 1000 requests ===
% time     seconds  usecs/call     calls    errors syscall
------ ----------- ----------- --------- --------- ------------------
 48.76    2.040141         325      6269       823 futex
 24.81    1.037903         778      1334           nanosleep
 14.72    0.615977         189      3253           epoll_pwait
  6.60    0.276304          64      4310      2300 read
  4.55    0.190581          95      2001           write
  0.10    0.004198          71        59           mmap
  ...
100.00    4.184198         237     17626      3135 total

=== new connection per request, 1000 requests ===
 64.72   12.709079        1094     11614      1054 futex
 17.33    3.403813         938      3628           nanosleep
  7.45    1.462849         200      7313           epoll_pwait
  1.88    0.369805          36     10003           setsockopt
  1.68    0.329419          77      4226      2168 read
  1.41    0.276177          68      4005           epoll_ctl
  1.31    0.256747         127      2012           close
  1.17    0.228897         111      2049           write
  0.87    0.169978          84      2000      1000 accept4
  0.65    0.126711         126      1000      1000 connect
  0.45    0.087412          86      1005         1 socket
  0.36    0.070318          35      2001           getsockname
  ...
100.00   19.637264         366     53563      5235 total
```

Learn to read this table; it is the single most informative artifact about what a process does.

**The `total` line.** 17,626 syscalls for 1,000 kept-alive requests: **about 18 per request** for server and client together. 53,563 with a connection per request: **54 per request**. Three times the syscalls for the same work, which is a large part of why connection reuse matters (Module 03 adds the round trips).

**`futex` at the top.** `futex` is the kernel primitive under every Go runtime lock, semaphore, and thread park; 6,269 calls with 823 "errors" (a timed wait that expired, or `EAGAIN` when the value changed first — not failures). It is the most frequent syscall in almost every Go trace, and it usually means *threads handing work to each other and parking when idle*. It is not, by itself, a problem; a very high count relative to work done suggests lock contention or thread churn, which Module 04 and [Module 16](../16-performance/06-contention-and-scheduling.md) diagnose with the block and mutex profiles.

**`nanosleep`.** The `sysmon` thread's periodic wake-ups, plus the spinning-thread backoff in the scheduler. Background noise.

**`epoll_pwait`** — 3.3 per request. The poller asking the kernel which descriptors are ready (Chapter 6).

**`read` with 2,300 errors out of 4,310.** Those "errors" are `EAGAIN`: every `Read` in Go tries the syscall first, and only if the kernel says that there is nothing does the goroutine wait for the poller (Chapter 6). A connection that handles one message and then waits for the next therefore makes two calls per message: one that finds nothing, and one that gets the bytes. Roughly one wasted `read` per successful one, by design.

**The per-connection cost.** The second table's new entries are exactly the price of a TCP connection: `socket`, `connect` (whose "error" is `EINPROGRESS` — the non-blocking connect in progress), `accept4` twice (one success, one `EAGAIN`), `getsockname`, **ten `setsockopt` calls per connection** (Go configures `TCP_NODELAY`, keep-alive and its three timing parameters, and a few more, on every socket it creates — **[Implementation detail]**), four `epoll_ctl` (register and unregister both ends), and two `close`. About 22 syscalls to create and destroy a connection, before a byte is exchanged.

**What is *not* there.** No `sendfile`, no `writev`, no `mmap` per request: the response is one `write`. No `open`: nothing touches the filesystem per request. A trace of a real service that shows `openat` per request (a config file read on every call), or `stat` storms (a template engine checking for changes), or thousands of tiny `write`s (unbuffered logging) is a trace with a fix in it.

## Strace is not free

The same program without the tracer:

```
1000 requests in 124.67ms (125 µs each), keepalive=true
1000 requests in 320.14ms (320 µs each), keepalive=false
```

Under `strace -c -f`: 989 µs and 3,170 µs per request — **8–10× slower**. `strace` works through `ptrace`: the traced process *stops* at every syscall entry and every exit, the tracer is scheduled, reads the tracee's registers, records them, and resumes it. Two context switches and a scheduler round trip per syscall, on top of the syscall. For a program that makes 50,000 syscalls a second, that is the whole CPU.

The unbuffered-write experiment below makes it starker: 198 ms of real time became **27.5 seconds** under `strace` — 140×, because the program was *nothing but* syscalls. The rule: **`strace` is a diagnostic for development, staging, and a process you are prepared to slow to a crawl. It is never attached to a production process that matters.** For production, `perf trace` uses kernel tracepoints and costs a few percent; eBPF tools (`bpftrace -e 'tracepoint:raw_syscalls:sys_enter { @[comm] = count(); }'`, or the `syscount` tool from BCC) cost less still and can aggregate across the machine. Chapter 11 covers them.

Flags you will use: `-f` (threads), `-c` (summary; its seconds are CPU time in the kernel, and with `-w` they are elapsed time, which is what you want for calls that wait), `-p PID` (attach), `-e trace=network` or `-e trace=file` or `-e trace=read,write` (filter), `-T` (time in each call), `-tt` (timestamps), `-s 200` (longer string dumps), `-o file` (do not mix with the program's output), `-k` (stack trace per call, expensive). Start with `-c -f` for the shape, then `-e trace=... -T` for the specific calls that look wrong.

## Batching: the 27× rule

Because every syscall pays the boundary plus its own work, **doing more per syscall** is the most reliable syscall optimization there is. Measured — 200,000 log lines to a file, once with a `write` per line, once through a 64 KiB `bufio.Writer`:

```
unbuffered: 200000 lines in 197.678986ms      (200,001 write calls)
buffered:   200000 lines in 7.289422ms        (218 write calls)
```

Twenty-seven times faster, a thousand times fewer syscalls. Each unbuffered `write` costs about 1 µs — the boundary plus copying 70 bytes into the page cache (Chapter 7) — and a service logging 200,000 lines a second unbuffered spends a fifth of a core on the boundary alone. The trade-off the opening story got wrong: buffering delays the bytes reaching the kernel by up to one buffer's worth; on a crash the buffered tail is lost. The correct response is a bounded buffer *plus* a flush on a timer and on shutdown — not an unbuffered write per line. And note what buffering does *not* protect against: the kernel's page cache is also a buffer, and a power loss loses it too, unless `fsync` was called (Chapter 7). "Written" has three meanings — in the process, in the kernel, on the medium — and each is a different syscall.

The same rule everywhere:

- **`bufio` on readers and writers**; `io.Copy` with a reasonable buffer; never `read` one byte at a time.
- **`writev`/`readv`** to move several buffers in one call (Go's `net.Buffers` uses `writev`).
- **Larger socket reads** so fewer `read`s drain a burst; larger `MaxIdleConns` so fewer connections are created.
- **Batched database writes**: one round trip and one `fsync` for many rows (Module 08).
- **Zero-copy paths**: `io.Copy` from an `*os.File` to a `*net.TCPConn` uses `sendfile(2)` on Linux, and TCP-to-TCP uses `splice(2)`, moving bytes inside the kernel without copying through user space (**[Implementation detail]**, `net.(*TCPConn).ReadFrom`); `copy_file_range` for file-to-file. The bytes never touch your process; the syscall count is one per chunk instead of two.
- **`io_uring`**, conceptually: a shared submission ring and completion ring between process and kernel, so many I/O operations can be submitted with a single syscall — or none, with polling. It is the Linux answer to the boundary cost for I/O-heavy programs. The Go runtime does not use it as of Go 1.26 (**[Implementation detail]**; there are proposals and third-party libraries), and its adoption elsewhere has been slowed by its security history.

## A cost model

A trivial syscall costs ~150–300 ns; a `read`/`write` that copies data costs that plus ~0.3 ns per byte (memory copy at 3–5 GB/s in the kernel); a syscall that blocks costs a thread for its duration (Chapter 1) plus two context switches (~2–4 µs). Per request, a Go service typically makes 15–30 syscalls over kept-alive connections (measured: 18 for the trivial server; a real handler with a database call and a cache lookup adds the calls those make). At 20,000 requests per second that is 300,000–600,000 syscalls per second, about 0.05–0.2 CPU-cores on the boundary — real, not dominant. It becomes dominant when a hot path does something per byte, per line, or per item that should be done per batch, and the trace's `total` line tells you when that has happened.

## Experiment

The claim under test: *syscalls have a fixed cost you can see; a Go server makes ~18 per request; buffering removes almost all of them; strace multiplies the cost of every one.*

```bash
go run ./02-operating-systems/vdso
go build -o /tmp/httpsrv ./02-operating-systems/httpsrv
/tmp/httpsrv -n 1000; /tmp/httpsrv -n 1000 -no-keepalive
strace -c -f -o /tmp/ka.txt  /tmp/httpsrv -n 1000;               sort -k4 -nr /tmp/ka.txt | head
strace -c -f -o /tmp/nka.txt /tmp/httpsrv -n 1000 -no-keepalive; sort -k4 -nr /tmp/nka.txt | head
go build -o /tmp/bufwrite ./02-operating-systems/bufwrite
/tmp/bufwrite
strace -c -f -o /tmp/u.txt /tmp/bufwrite -mode unbuffered; grep -E 'write|total' /tmp/u.txt
```

Predict, then change:

1. Trace with `-e trace=network -T` instead of `-c` and find the `setsockopt` calls for one connection. Which options does Go set? Cross-check against `net/sockopt_linux.go` and `net/tcpsockopt_unix.go`.
2. Change the handler to write the response in three `w.Write` calls instead of one. Does the `write` count triple? (Read about `net/http`'s response buffering before guessing.)
3. Make the handler read a small file per request with `os.ReadFile`. Count the new syscalls per request. Then cache the file. This is the "config file per request" anti-pattern, measured.
4. In `bufwrite`, try buffer sizes of 4 KiB, 64 KiB, and 1 MiB. Where does the benefit stop, and why? (Chapter 7's page cache is part of the answer.)

## Exercises

1. **Estimation.** A service makes 25 syscalls per request at 40,000 requests per second on 16 cores. Estimate the fraction of CPU spent at the boundary. Now assume 200 of the requests per second each read a 1 MB file in 4 KiB `read`s; how many syscalls does that add, and what is the fix?
2. **Debugging.** An `strace -c` summary of a service shows 400,000 `write` calls per second averaging 40 bytes, and 300,000 `futex` calls. Name the most likely cause of each, the confirmation step for each, and the fix for the first.
3. **Design.** You are writing a metrics library that records a timestamp and a counter increment on every request. Decide, with the numbers from this chapter, whether each of `time.Now()`, an atomic add, a mutex, and a channel send is acceptable on that path, and why.
4. **Reading.** Find `entersyscall` and `exitsyscall` in `runtime/proc.go`. What does the fast path of `exitsyscall` check, and what happens on the slow path? Then find what `(*FD).Read` in `internal/poll/fd_unix.go` does when the kernel answers `EAGAIN`.
5. **Measurement.** Attach `strace -c -f -p` to a service of yours in a staging environment for ten seconds. List the top ten syscalls and, for each, say what in the code produces it. Anything you cannot attribute is the exercise.

## Common misconceptions

- **"Syscalls are expensive; avoid them."** They are ~200 ns. Avoid *unnecessary* ones — per-byte, per-line, per-item — and batch the rest. Twenty per request is fine; twenty thousand is not.
- **"`time.Now()` is a syscall."** On Linux it is a vDSO call, tens of nanoseconds. On some platforms and under some hypervisors it falls back to a real syscall; measure.
- **"Errors in `strace -c` mean something is failing."** `EAGAIN` on `read`, `EINPROGRESS` on `connect`, and expired `futex` waits are normal operation for a non-blocking, multi-threaded program.
- **"Go uses libc for syscalls."** It does not; it issues them directly and wraps them in `entersyscall`/`exitsyscall`. This is why `LD_PRELOAD` tricks do not affect Go programs and why the runtime can hand off Ps around blocking calls.
- **"`strace` is safe to run in production."** It slows the process 10–100× for its duration. Use `perf trace` or eBPF there.

## Interview perspective

"What happens when you call `write`?" is a question about layers — the syscall boundary, the page cache, the disk — and strong answers name each with its cost. "How would you find out what a process is doing?" wants `strace -c -f` for the shape, its overhead named, and `perf`/eBPF for production. "Why is buffered I/O faster?" wants a number (27× here) and the trade-off (data in the buffer is lost on crash — and so is data in the page cache without `fsync`).

## Solution to the prediction

About **18 syscalls per request** kept-alive, **54** with a new connection each time; the most frequent is **`futex`** — threads parking and waking — which says the program is a multi-threaded runtime handing work between threads, not that anything is wrong. If you guessed `read` or `write`, you were thinking of the work rather than the machinery around it.

## Summary

- A syscall is a mode switch (~150–300 ns after Meltdown/Spectre mitigations, more in VMs) plus the work; `time.Now()` avoids it via the vDSO.
- Go issues syscalls directly, bracketed by `entersyscall`/`exitsyscall` so a blocking call stalls a thread, not the scheduler; non-blocking descriptors return `EAGAIN` and park the goroutine on the poller.
- A Go server makes ~18 syscalls per kept-alive request and ~54 with a connection per request; `futex` dominates every Go trace; ten `setsockopt`s per new connection.
- Buffering removed 99.9% of `write` calls and made writes 27× faster; batching, `writev`, `sendfile`/`splice`, and `io_uring` are the same idea at other layers.
- `strace` costs 10–100× while attached; use it in development and `perf trace`/eBPF in production.

## Further reading

- [`syscalls(2)`](https://man7.org/linux/man-pages/man2/syscalls.2.html), [`strace(1)`](https://man7.org/linux/man-pages/man1/strace.1.html), [`vdso(7)`](https://man7.org/linux/man-pages/man7/vdso.7.html) — Linux manual pages (docs). The list of syscalls, every `strace` flag, and what the vDSO provides on each architecture.
- [Meltdown and Spectre](https://meltdownattack.com/) — meltdownattack.com and the KPTI documentation, `Documentation/arch/x86/pti.rst` (papers/docs, 2018). Why syscalls got more expensive and what the mitigations do on every entry.
- [Efficient IO with io_uring](https://kernel.dk/io_uring.pdf) — Jens Axboe (design doc, 2019). The shared-ring model that removes the per-operation boundary cost; read to understand what Go's poller does not yet do.
