---
title: "I/O multiplexing"
description: Why a thread per connection does not scale, how epoll lets one thread watch ten thousand sockets, level versus edge triggering, how Go's netpoller is built on it, and the one kind of descriptor it cannot help with — files.
---

# I/O multiplexing

A service holds 20,000 idle WebSocket connections on eleven threads and 100 MB. A different service, written in the thread-per-connection style, holds 2,000 and has reserved 26 GB of address space. A third service reads files from disk in 500 goroutines and has 500 threads, because files are the one kind of descriptor the machinery in this chapter cannot help with.

How does one process wait on ten thousand things at once? Not by having ten thousand threads — Chapter 1 priced those. The answer is a kernel facility that lets a thread ask "which of these descriptors is ready?" and sleep until one is: **I/O multiplexing**, and on Linux specifically `epoll`. Go's runtime builds its **netpoller** on it, which is the mechanism that makes goroutine-per-connection cheap and the reason a goroutine blocked on a socket costs no thread. This chapter is how it works, from the syscalls up to the runtime's source, and where it stops working.

:::tip[Predict first]
A Go process holds 5,000 idle TCP connections. Roughly how many OS threads does it have? A process written thread-per-connection holds 2,000: how much *virtual* address space does that reserve? And: in Chapter 4's trace, `read` failed about as often as it succeeded. Why would a correct program ask twice for every message?
:::

## The problem

A server must serve many connections at once, and at any moment most of them are idle — waiting for the client's next request. The naive design gives each connection a thread that blocks in `read`. It is simple, and it fails at scale for reasons measured in Chapter 1: each thread costs a kernel task, a stack, and a scheduler entry; switching among them costs microseconds each; and the number of runnable threads bears no relation to the number of CPUs. The **C10K problem** — ten thousand concurrent connections on one machine — was named in 1999 precisely because thread-per-connection could not do it. Today's numbers are C10M, and the mechanism that got there is the same.

The alternative is one thread (or a few) that never blocks on a single connection: it sets every descriptor to **non-blocking** mode, so that `read` on an empty socket returns `EAGAIN` immediately instead of waiting, and it asks the kernel to tell it *which* descriptors have something to do. That question is multiplexing.

## select, poll, epoll

**`select(2)`** takes bitmaps of descriptors and returns when any is ready. The bitmaps are fixed at `FD_SETSIZE` = 1,024 descriptors — the origin of the 1,024 descriptor limit in Chapter 3 — and every call is O(n): the kernel scans all n descriptors, and the caller rescans the bitmap. **`poll(2)`** removes the 1,024 limit with an array of structs but keeps the O(n) scan, on both sides, on every call. With 10,000 connections of which ten are active, each call does 10,000 units of work to find ten.

**`epoll`** (Linux 2.5.44, 2002) changes the shape. `epoll_create1(2)` makes a kernel object — an **interest list** — and returns a descriptor for it. `epoll_ctl(2)` adds, modifies, or removes descriptors from the interest list *once*, not per call. `epoll_wait(2)` sleeps until something on the list is ready and returns *only the ready ones*. The kernel maintains a **ready list** internally, updated by the network stack as data arrives, so `epoll_wait` is O(number ready), not O(number watched). Ten thousand idle connections cost nothing per call; the call's cost is proportional to the work there is to do.

That is the whole trick. Every high-concurrency server on Linux — nginx, HAProxy, Node.js, Go, Redis's event loop — is a loop around `epoll_wait`. (macOS and the BSDs have `kqueue`, Windows has I/O completion ports and the newer `IoRing`; Go's runtime has a poller implementation for each. The rest of this chapter is Linux.)

## Level and edge

`epoll` reports readiness in one of two modes, chosen per descriptor, and the difference matters for every program built on it.

**Level-triggered** (the default): as long as a descriptor is readable — there are unread bytes in its receive buffer — every `epoll_wait` reports it. Simple and forgiving: read some, come back later, it is still reported. The cost is that a descriptor you have not finished draining is reported on every call, and a server that is behind on a busy connection gets told about it repeatedly.

**Edge-triggered** (`EPOLLET`): the descriptor is reported when it *becomes* ready — when new data arrives — and not again until the next change. If you read only part of what is there and go back to `epoll_wait`, you will not be told about the rest; it is your job to **drain the descriptor until `EAGAIN`** before waiting again. Harder to get right, but each readiness event is delivered exactly once, which is the shape a scheduler wants: an event is a wake-up for the thing waiting on that descriptor, nothing more.

Go's poller uses edge-triggered mode (**[Implementation detail]**, below) and follows a simple rule: **a goroutine only waits after the kernel has answered `EAGAIN`.** Every `Read` tries the syscall first. If there are bytes, it returns them at once, even if more are waiting; the next `Read` will ask again. That is why Chapter 4's trace shows 2,300 `EAGAIN` "errors" out of 4,310 `read` calls: a server that has answered a request asks for the next one, finds nothing, and waits. One extra syscall per message is the price of being certain about the wake-up for the next byte.

Two more flags to know: **`EPOLLONESHOT`** disables a descriptor after one event (the caller re-arms it), which lets several threads share an epoll instance without two of them being woken for the same descriptor; and **`EPOLLEXCLUSIVE`** (4.5+) wakes only one of several threads waiting on the same listening socket, addressing the **thundering herd** in which every waiting thread wakes for one new connection and all but one go back to sleep.

## Go's netpoller

The runtime keeps **one epoll instance per process**, created lazily on the first network operation or timer (Chapter 3 saw its descriptor appear only when the poller had been used). Every network descriptor Go creates is set non-blocking and registered with it on creation. Here is the registration, from `runtime/netpoll_epoll.go` in Go 1.26 — short enough to read whole:

```go
func netpollinit() {
	var errno uintptr
	epfd, errno = linux.EpollCreate1(linux.EPOLL_CLOEXEC)
	// ...
	efd, errno := linux.Eventfd(0, linux.EFD_CLOEXEC|linux.EFD_NONBLOCK)
	// ...
	ev := linux.EpollEvent{
		Events: linux.EPOLLIN,
	}
	*(**uintptr)(unsafe.Pointer(&ev.Data)) = &netpollEventFd
	errno = linux.EpollCtl(epfd, linux.EPOLL_CTL_ADD, efd, &ev)
	// ...
	netpollEventFd = uintptr(efd)
}

func netpollopen(fd uintptr, pd *pollDesc) uintptr {
	var ev linux.EpollEvent
	ev.Events = linux.EPOLLIN | linux.EPOLLOUT | linux.EPOLLRDHUP | linux.EPOLLET
	tp := taggedPointerPack(unsafe.Pointer(pd), pd.fdseq.Load())
	*(*taggedPointer)(unsafe.Pointer(&ev.Data)) = tp
	return linux.EpollCtl(epfd, linux.EPOLL_CTL_ADD, int32(fd), &ev)
}
```

Four things in twenty lines. The epoll instance and an **`eventfd`** are created together, and the eventfd is registered on the epoll: that is the runtime's way to interrupt a thread sleeping in `epoll_wait` when it needs to (a new timer earlier than the current wait, a `GOMAXPROCS` change, shutdown) — `netpollBreak` writes to the eventfd, the wait returns. Those are the two anonymous inodes in Chapter 3's descriptor listing. Every descriptor is registered for **read and write readiness at once, with `EPOLLRDHUP`** (peer closed) **and `EPOLLET`** — registered once with `epoll_ctl`, never modified, and removed when it is closed. And the event's data field carries a tagged pointer to the descriptor's `pollDesc` with a sequence number, so a stale event for a descriptor that has been closed and its number reused can be recognized and ignored.

The wait side, `netpoll`, is called from the scheduler when a P has nothing to run and from `sysmon` periodically. It calls `epoll_wait` with a timeout derived from the next timer, then for each event decides whether the descriptor is readable, writable, or both:

```go
		var mode int32
		if ev.Events&(linux.EPOLLIN|linux.EPOLLRDHUP|linux.EPOLLHUP|linux.EPOLLERR) != 0 {
			mode += 'r'
		}
		if ev.Events&(linux.EPOLLOUT|linux.EPOLLHUP|linux.EPOLLERR) != 0 {
			mode += 'w'
		}
		if mode != 0 {
			tp := *(*taggedPointer)(unsafe.Pointer(&ev.Data))
			pd := (*pollDesc)(tp.pointer())
			tag := tp.tag()
			if pd.fdseq.Load() == tag {
				pd.setEventErr(ev.Events == linux.EPOLLERR, tag)
				delta += netpollready(&toRun, pd, mode)
			}
		}
```

`netpollready` finds the goroutine parked on that descriptor for that mode and puts it on the list of goroutines to run. Note that a hang-up or error wakes both readers and writers: a parked goroutine must be woken to *see* the error.

Put together, the life of a `conn.Read` in a goroutine: the runtime calls `read(2)` on the non-blocking descriptor; if bytes are there, it returns them; if the kernel says `EAGAIN`, the goroutine **parks** — its state is saved, the thread moves on to other goroutines, and nothing in the kernel is waiting on its behalf except the epoll interest list entry that has existed since the socket was created. When data arrives, the kernel puts the descriptor on the ready list; the next `epoll_wait` returns it; `netpoll` marks the goroutine runnable; a P picks it up; `read` is retried and succeeds. **A goroutine blocked on the network costs its stack and a `pollDesc`, and no thread.** Deadlines work the same way: `SetReadDeadline` sets a runtime timer that, on expiry, wakes the goroutine with a timeout error; the kernel is not involved.

Measured, from `c10k` — the same 5,000 connections, first with goroutines parked in the poller, then with each server-side connection pinned to an OS thread blocked in a raw `read(2)`, the thread-per-connection design:

```
=== goroutine mode, 5000 connections ===
start                        threads=6     VmRSS=4380 kB      VmSize=1598792 kB
idle connections held        threads=11    VmRSS=27800 kB     VmSize=1974852 kB

=== thread mode, 2000 connections ===
start                        threads=6     VmRSS=4456 kB      VmSize=1598792 kB
idle connections held        threads=2004  VmRSS=49396 kB     VmSize=26040928 kB
```

Five thousand connections: eleven threads, 28 MB resident. Two thousand connections thread-per-connection: **2,004 threads and 26 GB of virtual address space** — about 12 MB reserved per thread (its stack and per-thread runtime structures; only a few KiB of each are resident, which is why RSS grew only to 49 MB). The thread version ends at 10,000 connections, because Go's runtime refuses to create more than 10,000 threads. On another machine (Linux 6.8, 14 GB of memory), 9,990 connections worked, with 92 GB of address space, and 10,100 killed the process: `runtime: program exceeds 10000-thread limit`. A `pids` cgroup limit (Chapter 10) would end it much earlier. Resident memory is not the constraint; the number of threads is.

## What the poller cannot do: files

Regular files are always ready. A `read` on a file never returns `EAGAIN`; the kernel either finds the data in the page cache (Chapter 7) and copies it, or issues the disk I/O and *blocks the thread* until it completes. `epoll` refuses to watch regular files at all (`EPERM`). So `os.File` reads and writes in Go are ordinary blocking syscalls: the goroutine's thread is stuck for the duration, `sysmon` hands its P away, and a program reading files from many goroutines has many threads — the third opening story, and the mechanism from Chapter 1's `nanosleep` experiment.

This has three practical consequences. A file-heavy service should bound the number of goroutines doing file I/O at once (a semaphore), or it will have unbounded threads. File I/O latency does not show in the poller's view of the world — a slow disk stalls threads, not goroutines, and the symptom is thread count and `wchan` values in the block layer, not goroutine counts. And the fix for file I/O at scale is a different kernel facility: **`io_uring`**, which is *completion*-based rather than readiness-based — you submit a read, the kernel performs it asynchronously (from cache or disk), and tells you when it is done, with no thread blocked in between. Go's runtime does not use `io_uring` as of 1.26 (**[Implementation detail]**); Windows' I/O completion ports, which Go does use there, have always been completion-based. The distinction — *readiness* (tell me when I can do it without blocking) versus *completion* (do it and tell me when it is done) — is the axis along which every asynchronous I/O design sits, and readiness cannot express disk I/O.

## Timeouts and the scheduler

Because the poller is part of the scheduler, three things that look separate are one mechanism: network readiness, timers, and idle waiting. A P with nothing to run calls `netpoll` with the delay until the next timer, which becomes `epoll_wait`'s timeout; a timer firing, data arriving, or `netpollBreak` all return from the same call. This is why `time.Sleep` in 500 goroutines cost two threads in Chapter 1 and why a Go program with 100,000 idle connections and 100,000 pending timers sleeps in a single `epoll_wait` on one thread. It is also why `epoll_pwait` appears in every Go trace roughly once per scheduling idle point — 3.3 per request in Chapter 4's server, one per moment a P ran out of work.

## Experiment

The claim under test: *one epoll instance and a few threads serve thousands of connections; each descriptor is registered once with `EPOLLET`; a goroutine waits only after `EAGAIN`; thread-per-connection reserves gigabytes.*

```bash
go run ./02-operating-systems/c10k -n 5000 -mode goroutine
go run ./02-operating-systems/c10k -n 2000 -mode thread
go build -o /tmp/httpsrv ./02-operating-systems/httpsrv
strace -f -e trace=epoll_create1,epoll_ctl,epoll_pwait,read,accept4 -o /tmp/ep.txt /tmp/httpsrv -n 3
grep -E 'epoll_ctl|EAGAIN' /tmp/ep.txt | head -20
```

Predict, then change:

1. In the trace, find the `epoll_ctl(..., EPOLL_CTL_ADD, ...)` for the accepted connection and read its flags. Then find the sequence for one request: `read` returning data, `read` returning `EAGAIN`, `epoll_pwait`. Match each line to the code above.
2. Run `c10k -mode goroutine -n 20000` after raising the descriptor limit (`ulimit -n 100000`). Threads? RSS per connection? Time to establish?
3. Run `c10k -mode thread -n 10100` (it needs about 300 MB of memory). What stops it, and with what message? (Read `runtime/proc.go` for `checkmcount` before guessing.)
4. Write a program that reads a 1 GB file in 64 goroutines with `os.File.Read` while a goroutine prints `Threads:` every 100 ms. Then do the same with a `chan struct{}` semaphore of 8. Compare the thread counts and the total time.

## Exercises

1. **Estimation.** A push-notification gateway holds 500,000 idle connections per instance. Estimate threads, resident memory, and kernel socket memory; then estimate the same for a thread-per-connection design and say which resource fails first.
2. **Debugging.** A Go service shows 300 threads at idle and its `wchan` distribution is mostly `io_schedule`/`folio_wait_bit` (waiting on page I/O). What is it doing, why does the poller not help, and what design change bounds the threads?
3. **Design.** You are writing a TCP proxy in Go that copies bytes between two connections. Describe what the runtime does when both directions are idle, when one side is a slow reader, and when the upstream closes. Where does `EPOLLRDHUP` matter?
4. **Reading.** In `runtime/netpoll.go`, find `netpollblock` and `netpollunblock`. How does a goroutine park on a `pollDesc`, and how does the poller know which goroutine to wake for a read versus a write? Then find where deadlines are implemented (`netpollDeadlineImpl`).
5. **Reasoning.** Suppose the runtime saved the extra call: after a `read` that filled only a part of the buffer, the next `Read` would wait for the poller at once, without asking the kernel first. Construct the sequence of events that loses a wake-up under `EPOLLET`. Then explain why the same shortcut would be safe with level-triggered registration.

## Common misconceptions

- **"Goroutines are asynchronous I/O."** Goroutines are synchronous *code* over an asynchronous *runtime*: the goroutine blocks; the thread does not. That is the trick, and it holds only for descriptors the poller can watch.
- **"epoll is faster than poll because it is newer."** It is faster because its cost is proportional to ready descriptors, not watched ones. With ten watched descriptors it is no faster at all.
- **"Edge-triggered is an optimization; level-triggered would work too."** For a scheduler, edge-triggered gives one wake-up per event, which is what parking and unparking a goroutine needs. Level-triggered would wake repeatedly for a descriptor whose goroutine has not yet run.
- **"File I/O in Go is non-blocking like network I/O."** It is not, and cannot be with a readiness-based poller. File reads block threads.
- **"More threads would make the network server faster."** Threads beyond `GOMAXPROCS` are for blocking syscalls. Network-bound work is served by the poller and a few threads; adding more adds context switches.

## Interview perspective

"How does Go handle ten thousand connections without ten thousand threads?" wants: non-blocking descriptors, one epoll instance, goroutines parked on `pollDesc`s, `netpoll` in the scheduler, edge-triggered with waiting only after `EAGAIN`, and the caveat about files. "What's the difference between readiness and completion?" separates candidates who understand `io_uring` and IOCP from those who have heard the names. Weak answers say "green threads" or "async I/O" without a mechanism.

## Solution to the prediction

Five thousand idle connections: **about 11 threads** — the poller parks every goroutine and a handful of threads serve the process. Two thousand thread-per-connection threads: **~26 GB of virtual address space** (~12 MB each; almost none resident). And the doubled `read` count is **the rule for edge-triggered waiting**: a goroutine may only wait after the kernel has said `EAGAIN`, so every wait for the next message costs one `read` that finds nothing.

## Summary

- Thread-per-connection fails on threads and address space, not on resident memory; the answer is non-blocking descriptors plus a kernel facility that reports which are ready.
- `select`/`poll` cost O(watched) per call; `epoll` costs O(ready) because the interest list is registered once and the kernel keeps a ready list.
- Level-triggered reports while ready; edge-triggered reports on change and requires asking until `EAGAIN` before waiting; Go uses `EPOLLET` with read, write, and `EPOLLRDHUP` registered once per descriptor, plus an `eventfd` to break waits.
- A goroutine blocked on the network costs a stack and a `pollDesc`, no thread; timers, readiness, and idle waiting share one `epoll_wait`.
- Regular files are always ready and block the thread; bound file-I/O concurrency; `io_uring` is the completion-based alternative Go does not yet use.

## Further reading

- [`epoll(7)`](https://man7.org/linux/man-pages/man7/epoll.7.html) — Linux manual page (docs). Level vs. edge semantics, the possible pitfalls section, and `EPOLLONESHOT`/`EPOLLEXCLUSIVE`; short and precise.
- [The C10K problem](http://www.kegel.com/c10k.html) — Dan Kegel (web page, 1999, updated through the 2000s). The document that framed the problem and catalogued every approach; historically essential.
- [`runtime/netpoll.go` and `runtime/netpoll_epoll.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/netpoll_epoll.go) — the Go source (source). Together under a thousand lines; the expedition in this chapter covered the second, and the first — `pollDesc`, parking, deadlines — is the natural next read before Module 04.
