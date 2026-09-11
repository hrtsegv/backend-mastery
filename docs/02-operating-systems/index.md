---
title: "02 · Operating Systems for Backend Engineers"
description: Enough of the kernel to explain what a Go service is actually doing — processes, memory, file descriptors, syscalls, sockets, epoll, the page cache, cgroups.
---

# 02 · Operating Systems for Backend Engineers

<span class="status status--planned">planned</span> · Stage 1 · Size M · Prerequisites: [01](../01-engineering-foundations/index.md)

## Why this module exists

A Go service in a container is being OOM-killed. Its heap profile says 400 MB; the container limit is 1 GB; the kernel says it used 1 GB. The service's p99 is fine at 60% CPU but terrible at 70% — because CFS bandwidth throttling has been stalling every goroutine for 50 ms slices. A connection pool "leaks" until `ulimit` is hit. A write returns successfully and the data is gone after a power loss.

None of these can be understood, let alone fixed, without a working model of the operating system underneath the runtime. This module gives you that model — not to make you a kernel developer, but so that every subsequent module (the Go scheduler on OS threads, sockets in networking, the page cache under storage engines, cgroups under deployment) has solid ground.

## You should be able to

- Explain what a Go service is doing at the syscall level when it accepts a connection and serves a request, and observe it with `strace`.
- Explain the difference between processes and threads, what a context switch costs, and how the Linux scheduler decides what runs — enough to reason about why Go multiplexes goroutines onto threads.
- Explain virtual memory: pages, page faults, the TLB, RSS vs. virtual size, overcommit, and what "memory usage" means for a process in a cgroup — and why a container is killed while the Go heap looks small.
- Explain file descriptors as the universal handle, fd limits, and how to detect and diagnose leaks.
- Explain `epoll` (level- vs. edge-triggered), why it beats `select`/`poll`, how Go's netpoller uses it, and what `io_uring` changes.
- Explain the path of a `write()` through the page cache to the disk, what `fsync` guarantees, what `O_DIRECT` and `mmap` change, and what a filesystem's journal does.
- Explain signals, `SIGTERM` vs. `SIGKILL`, the PID 1 problem in containers, and what graceful shutdown requires from the OS's point of view.
- Explain namespaces and cgroups well enough to say what a container *is*, how CPU quota throttling works and interacts with `GOMAXPROCS`, and how memory limits interact with the Go GC.
- Use `/proc`, `top`, `vmstat`, `iostat`, `ss`, `strace`, `perf`, and an introductory `bpftrace` to answer "what is this process doing right now".

## Planned chapters

1. **Processes, threads, and the scheduler** — what a thread is to the kernel, context-switch cost measured, CFS/EEVDF in one page, CPU affinity, run queues; why an M:N runtime exists at all.
2. **Virtual memory** — paging, page faults (minor vs. major), TLB, RSS/VSZ/PSS, overcommit, the OOM killer, huge pages; reading a Go process's memory from `/proc/<pid>/smaps`.
3. **File descriptors and the VFS** — everything is a file, fd tables, limits, leaks; how sockets, pipes, timers, and event fds fit.
4. **Syscalls** — cost, vDSO, `strace` reading, how Go issues syscalls and what that does to the scheduler (bridge to Module 04).
5. **Sockets from the kernel side** — socket buffers, the accept backlog, `SO_REUSEPORT`, `TIME_WAIT`, ephemeral ports; what a "connection" costs in kernel memory (bridge to Module 03).
6. **I/O multiplexing** — blocking vs. non-blocking, `select`/`poll`/`epoll`, level vs. edge triggering, thundering herd, `io_uring` conceptually; how Go's netpoller is built on this.
7. **The page cache and the write path** — buffered vs. direct I/O, dirty pages, writeback, `fsync`/`fdatasync`, `O_DIRECT`, `mmap`; measuring the difference (bridge to Module 07).
8. **Filesystems** — ext4/xfs basics, inodes, directories, journaling, atomic rename, what durability the filesystem itself promises.
9. **Signals and process lifecycle** — `SIGTERM`/`SIGKILL`/`SIGINT`, signal delivery to a Go program, PID 1 in containers, zombie processes, the shutdown handshake between orchestrator and process.
10. **Namespaces, cgroups, and containers** — what a container is, CPU shares vs. quota, CFS bandwidth throttling and its latency signature, memory limits and the GC, `GOMAXPROCS` in containers.
11. **Observing the OS** — a tour of the tools and the questions each answers; `bpftrace` one-liners for backend engineers.
12. **Checkpoint.**

## Projects and experiments

No project; a series of experiments, each a claim plus a measurement:

- `strace -f` a Go HTTP server under load and account for every syscall.
- Run a CPU-bound Go program under a cgroup CPU quota and watch throttling appear in latency.
- Read a large file cold vs. warm and quantify the page cache; then with `O_DIRECT`.
- Exhaust file descriptors deliberately and watch how `net/http` and `database/sql` behave.
- Send `SIGTERM` to a Go server with in-flight requests, with and without a handler.

## Source expedition

Go's `runtime/netpoll_epoll.go` — small enough to read entirely; connects `epoll` to the scheduler.

## Interview perspective

Interviewers at systems-focused companies probe OS understanding indirectly: "why is your service slow at 70% CPU in Kubernetes?", "what happens when you run out of file descriptors?", "what does `fsync` actually guarantee?". Strong answers name the kernel mechanism; weak answers name a tool.

## Checkpoint

Theme: a containerized Go service that is being OOM-killed *and* throttled, with `/proc`, cgroup, and GC-trace evidence provided. Explain both mechanisms, propose fixes, and say which metrics would have shown the problem before the kill.
