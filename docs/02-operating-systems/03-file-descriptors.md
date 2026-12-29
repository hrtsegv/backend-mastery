---
title: "File descriptors and the VFS"
description: What a descriptor is, what it points to, what shares it, what limits it, how a Go service leaks them, and what "too many open files" looks like from both sides of a socket.
---

# File descriptors and the VFS

A service logs `accept: too many open files` and stops taking connections. Its health check — served by the same process — still returns 200, because the health check's connection was accepted before the descriptors ran out and is being kept alive. The load balancer sees a healthy instance and keeps sending traffic, which the kernel dutifully queues, and clients wait until they time out. The cause is a response body that one code path forgot to close, three weeks ago.

A file descriptor is the handle through which a process touches almost everything outside its own memory: files, sockets, pipes, timers, event queues, the poller. Descriptors are cheap, finite, silently inherited, and easy to leak, and when they run out the failure mode is not a crash but a slow, confusing partial outage. This chapter is what a descriptor actually is, what a Go program holds and why, how the limit is hit, and what it looks like when it is.

:::tip[Predict first]
A freshly started Go program that does no I/O yet — how many descriptors does it hold, and to what? If it then starts an HTTP server, which additional ones appear? And: two descriptors obtained by `dup(2)` from one `open(2)` — if you read four bytes through the first, where does a read through the second start?
:::

## Three layers, not one

The word "file descriptor" hides a three-level structure, and most descriptor confusion comes from collapsing it:

1. A **descriptor** is a small integer, an index into the process's **descriptor table**. The table is per process (shared by its threads), and `0`, `1`, `2` are conventionally standard input, output, and error — **[Common practice]** enforced only by convention and by what the parent process arranged.
2. Each table entry points to an **open file description** (the kernel's `struct file`): the thing that holds the current *offset*, the *status flags* (`O_APPEND`, `O_NONBLOCK`, ...), and the *access mode*. `open(2)` creates one; `dup(2)`, `dup2(2)`, and `fork(2)` make *more descriptors pointing at the same description*.
3. Each description points to an **inode** (or a socket, a pipe, an anonymous inode): the object itself.

The consequence that surprises people: descriptors made by `dup` or inherited across `fork` **share the offset**, because the offset lives in the description, not the descriptor. Measured:

```
== dup shares the open file description (and its offset) ==
read 4 bytes via fd 4: "0123"
read 4 bytes via fd 7: "4567"   <- continues from the shared offset
```

Two opens of the same file give two descriptions with independent offsets; one open and a `dup` give one description and a shared offset. This is why a child process writing to an inherited log file appends after the parent's last write rather than overwriting it, and why `O_APPEND` on a shared description is what makes concurrent appends from several processes interleave whole writes rather than corrupt each other (Chapter 8).

## Everything is a descriptor

The design that makes descriptors central is that *the same handle abstraction covers everything the kernel can wait on or transfer data through*: regular files and directories, block and character devices, pipes and FIFOs, sockets of every family, and the anonymous-inode objects Linux added for things that are not files at all — `epoll` instances, `eventfd` counters, `timerfd` timers, `signalfd`, `inotify` watches, `memfd` memory. One `read`, one `write`, one `close`, one `poll`, one way to pass them between processes (over Unix sockets), one limit.

A Go program at rest holds these (from `ls -l /proc/<pid>/fd` in the lab container):

```
0 -> /dev/null
1 -> /dev/null
2 -> /dev/null
3 -> /sys/fs/cgroup/cpu.max
4 -> anon_inode:[eventpoll]
5 -> anon_inode:[eventfd]
```

Three inherited standard streams (pointing at `/dev/null` because the container ran without a terminal). Then one that surprised the author: **the runtime holds `/sys/fs/cgroup/cpu.max` open** — since Go 1.25 the runtime re-reads the container's CPU quota periodically to keep `GOMAXPROCS` in step with it, and it keeps the file open to do so (**[Implementation detail]**, Go 1.25+ on Linux; Chapter 10). Then the **netpoller**: an `epoll` instance and an `eventfd` used to wake it up. These two appear only once the poller has been initialized — by the first network operation *or the first timer*, since timers are integrated with the poller (**[Implementation detail]**); a program that uses neither, like the `fds` experiment's first listing, does not have them yet.

An HTTP server adds one descriptor for the listening socket and one per accepted connection; an HTTP client adds one per open connection in its transport's pool; a database client adds one per pooled connection; every open file, every pipe to a subprocess, every log file adds one. At steady state a busy service holds hundreds to thousands, and each is a small kernel object and a slot in a table.

## Limits

Three limits stack:

- **Per process:** `RLIMIT_NOFILE`, seen as `ulimit -n`, with a *soft* value the process can raise up to a *hard* value. Traditional defaults are 1,024 soft and 4,096 or higher hard — the 1,024 is a historical artifact of `select(2)`'s fixed bitmap size (Module 01's taxonomy), and it is far too low for any server. The Go runtime raises the soft limit to the hard limit at startup on Unix (**[Implementation detail]**, Go 1.19+), which is why the experiment reports `soft=1048576 hard=1048576` in a container where the hard limit is a million.
- **Per cgroup / container:** not a descriptor limit as such, but `pids.max` bounds threads (Chapter 10), and memory limits bound the kernel memory descriptors consume.
- **System-wide:** `/proc/sys/fs/file-max` (total open descriptions) and `/proc/sys/fs/file-nr` (current usage). Rarely hit on modern defaults, but a leak across a fleet of many processes on one host can.

When the per-process limit is reached, every syscall that would create a descriptor fails with `EMFILE` — `too many open files`. Measured, with the limit lowered to 32:

```
limit before: soft=1048576 hard=1048576 (Go raises soft to hard at startup)
open #26 failed: open /dev/null: too many open files
held 25 new files before failing, on top of 7 already open = 32 of 32
```

A detail worth noticing in that experiment's source: counting descriptors by reading `/proc/self/fd` *needs a descriptor* to open the directory, so a program at its limit cannot even enumerate what it holds. Diagnose from outside the process — `ls /proc/<pid>/fd | wc -l`, `lsof -p <pid>` — not from inside it.

## What running out looks like

`EMFILE` is returned by `open`, `socket`, `accept`, `pipe`, `epoll_create`, `dup` — anything that mints a descriptor. Which call fails first depends on which one runs first after the limit is hit, and that determines the symptom. The experiment `fdleak` runs a server and a client in one process under a limit of 64; the client forgets to close every response body:

```
request  10 ok; open descriptors: 18
request  20 ok; open descriptors: 28
request  50 ok; open descriptors: 58
server: http: Accept error: accept tcp 127.0.0.1:41241: accept4: too many open files; retrying in 5ms
server: http: Accept error: accept tcp 127.0.0.1:41241: accept4: too many open files; retrying in 10ms
...
server: http: Accept error: accept tcp 127.0.0.1:41241: accept4: too many open files; retrying in 640ms
request 57 failed: Get "http://127.0.0.1:41241/": context deadline exceeded (Client.Timeout exceeded while awaiting headers)
open descriptors now: 8
```

Four things to read off this.

**The leak is one descriptor per request** — a connection the transport cannot return to its pool, because the body was never read to completion and never closed.

**`net/http.Server` does not die when `accept` fails.** It logs, sleeps, and retries with exponential backoff from 5 ms to a 1 s cap (**[Implementation detail]**, `net/http/server.go`, the `tempDelay` loop). The server stays up, looks alive, and accepts nothing. Meanwhile the *kernel* keeps completing TCP handshakes into the listen backlog (Chapter 5), so clients connect successfully and then wait for a response that will never come.

**The client hung until its timeout.** Request 57 failed after the 2-second `Client.Timeout` — not with a connection error but with a deadline. Without a client timeout it would have waited forever. This is the opening story's mechanism: the health check that was already connected keeps working; new connections queue; nothing crashes.

**The count dropped to 8 afterwards, and the garbage collector had no part in it.** The client's 2-second `Timeout` did that. `Client.Timeout` covers reading the body as well, so when it expired, the transport closed every connection whose body was still unread. The mode `fdleak -rescue` leaks 20 responses under three conditions and counts what stays open (Go 1.26.6, Linux 6.8):

```
                                        at once    after 5 GCs    2.5 s later
no timeout, context.Background()             20             20             20
Client.Timeout of 2 s                        20             20              0
the caller cancels its context                0              0              0
```

Five forced collections closed nothing. Each connection has two goroutines in the transport, one reading and one writing, and they keep it reachable for as long as nobody finishes with the body (**[Implementation detail]**, Go 1.26, `readLoop` in `net/http/transport.go`: it waits for the body to be read or closed, for the request's context to end, or for the connection to be closed from our side). Finalizers do exist on `net.Conn` and `os.File`, and a *bare* connection or file that nothing refers to is closed by some later collection. A leaked HTTP response is not that case.

So the fuse of this bug is the request's context and timeout, and that is why descriptor leaks are so often intermittent. The same missing `Close` is harmless in a handler that passes on `r.Context()`, because that context ends when the handler returns. With a client timeout it holds *leak rate × timeout* descriptors (Little's Law again): invisible at one leak per second, an outage at a thousand. With neither, for example in a background job, every leak is permanent.

## Inheritance and close-on-exec

A child process created by `fork` inherits every descriptor of its parent, sharing the descriptions. That is how a shell wires up pipes and redirections, and it is also how a subprocess ends up holding a database connection or a listening socket it should never have seen — and keeping the socket's port bound after the parent exits. The **`O_CLOEXEC`** flag on a description marks it to be closed automatically when the process calls `exec`. The Go runtime opens everything with `O_CLOEXEC` and creates sockets with `SOCK_CLOEXEC` (**[Implementation detail]**, consistently since Go 1.x), so that `os/exec` children start with only the descriptors you give them explicitly via `cmd.ExtraFiles`. If you obtain descriptors any other way — from cgo, from `syscall` directly — you own that flag.

## Finding leaks

The methodical route, from outside the process:

```bash
ls -l /proc/<pid>/fd | wc -l                 # how many
ls -l /proc/<pid>/fd | awk '{print $NF}' | sed 's/\[[0-9]*\]//' | sort | uniq -c | sort -rn | head
                                             # what kind: socket:, pipe:, /path, anon_inode:
lsof -p <pid> -nP | head                     # sockets resolved to addresses and states
ss -tanp | grep <pid> | awk '{print $1}' | sort | uniq -c
                                             # TCP states: a pile of CLOSE_WAIT means we never closed
```

`CLOSE_WAIT` deserves its own sentence: it is the state of a TCP connection the *peer* has closed and *we* have not. Thousands of them are the signature of the `resp.Body` leak, of an `rows.Close()` missing on an error path, of a connection pool whose returned connections are never actually returned. Chapter 5 has the state machine.

Then from inside, over time: the number of open descriptors (`process_open_fds` in the Prometheus client's process collector; the Go runtime has no metric for it) plotted against the limit (`process_max_fds`), with an alert at 80%. A leak is a line with a positive slope; the slope's units are "descriptors per request" and tell you what to grep for.

## Experiment

The claim under test: *descriptors are a shared, limited table; a leak surfaces as EMFILE on whichever call comes next; the server survives, the clients hang.*

```bash
go run ./02-operating-systems/fds
go run ./02-operating-systems/fdleak
ls -l /proc/$(pgrep -f fdleak | head -1)/fd     # in another shell, while it runs
```

Predict, then change:

1. In `fdleak`, fix the leak with `io.Copy(io.Discard, resp.Body); resp.Body.Close()`. Confirm the descriptor count is flat. Then close without draining (`resp.Body.Close()` alone): what does the transport do with the connection, and how many descriptors does that cost per request? (Read the `Body` documentation in `net/http` for the answer before running.)
2. Remove the `Timeout` from the client and run it again. How long does it hang? Add `strace -p` to the server's process: what is it doing while it waits?
3. Run the original leak with `GOGC=off`, so that no collection ever happens. Does the count still drop at the end? Predict first, then check your explanation with `fdleak -rescue`.
4. In a shell inside the container, run `ulimit -n 20` then start a Go HTTP server. What does the runtime raise the soft limit to, and what does `ulimit -Hn` say? Now `ulimit -Hn 20` first.

## Exercises

1. **Debugging.** A service's `ss -tanp` shows 3,000 connections in `CLOSE_WAIT` to a single upstream. Its code uses `http.Get` in a helper that returns early on non-200 status. Identify the bug, explain why the connections are in that state and not `ESTABLISHED` or `TIME_WAIT`, and say what the upstream sees.
2. **Estimation.** A service has 40 instances; each holds a database pool of 30, an HTTP transport with `MaxIdleConnsPerHost=100` to 8 upstreams, serves 2,000 concurrent inbound connections at peak, and opens 20 log and config files. Estimate descriptors per instance at peak and choose a limit with reasoning.
3. **Design.** A process must hand an accepted TCP connection to a child process it spawns (a privilege-separation design). Which mechanisms could pass the descriptor, what does `O_CLOEXEC` have to do with it, and what does the child need to know about the description it receives?
4. **Reading.** In `net/http/server.go`, find the `Serve` loop's handling of temporary accept errors. What errors count as temporary, and what is the maximum delay? Then find where `net/http/transport.go` decides whether a connection whose body was not fully read can be reused.
5. **Reflection.** Run `ls -l /proc/<pid>/fd` on a service you operate. For every kind of entry, say what created it and what would close it. Any you cannot explain is worth an hour.

## Common misconceptions

- **"A descriptor is a file."** It is an index to a description of an object that may be a file, a socket, a pipe, or a kernel object with no name at all.
- **"Two descriptors, two positions."** Only if they came from two opens. `dup`, `fork`, and passing over a Unix socket share one description and one offset.
- **"When descriptors run out, the process crashes."** It keeps running with whatever it already holds and fails everything new — the worst kind of failure, because health checks often survive it.
- **"The GC will close it."** It will close a bare `net.Conn` or `os.File` that nothing refers to, at some later collection. It never closes the connection of a leaked HTTP response, because the transport's goroutines keep it reachable. `Close` is not optional.
- **"1,024 is the limit."** 1,024 is a historical default from `select`'s bitmap. Go raises the soft limit to the hard limit at startup; check what the hard limit actually is in your environment.

## Interview perspective

"What does `too many open files` mean and how do you debug it?" separates engineers who have operated services from those who have written them. Strong answers name the three-layer model, the per-process limit and where it comes from, the `CLOSE_WAIT` signature, the fact that the server keeps running, and what decides whether a leak is permanent (a timeout or a cancelled context closes the connection, the garbage collector does not). Follow-ups: "why does the health check still pass?", "why does it only happen under load?", "how does `net/http` react?" — all answered above.

## Solution to the prediction

At rest, with no I/O and no timers yet: **three** — stdin, stdout, stderr — plus, on Go 1.25+ in a cgroup, the open `cpu.max` file. Starting an HTTP server adds the **epoll instance, the eventfd** (poller initialization), and **the listening socket**; each accepted connection adds one more. A read through the second `dup`ed descriptor starts **where the first left off**: byte 4.

## Summary

- Descriptor → open file description (offset, flags) → inode; `dup` and `fork` share descriptions, so they share offsets.
- Files, sockets, pipes, and anonymous kernel objects (epoll, eventfd, timerfd) are all descriptors; a Go program at rest holds the standard streams, the cgroup quota file (1.25+), and the poller's epoll and eventfd once initialized.
- Limits: per-process `RLIMIT_NOFILE` (Go raises soft to hard), system-wide `file-max`; the 1,024 default is a `select` artifact.
- Running out yields `EMFILE` on the next minting call; `net/http` retries `accept` with backoff and stays alive; clients queue in the backlog and hang. A leaked response is closed by its timeout or its context and never by the garbage collector, which is what makes these leaks intermittent.
- Diagnose from outside with `/proc/<pid>/fd`, `lsof`, `ss -tanp` (watch `CLOSE_WAIT`); export the open-descriptor count against the limit.

## Further reading

- [The Linux Programming Interface](https://man7.org/tlpi/) — Michael Kerrisk (book). Chapters 4–5 on file I/O and the descriptor/description/inode model; the definitive text, with the diagram every engineer should have seen once.
- [`open(2)`](https://man7.org/linux/man-pages/man2/open.2.html), [`dup(2)`](https://man7.org/linux/man-pages/man2/dup.2.html), [`proc(5)`](https://man7.org/linux/man-pages/man5/proc.5.html), [`getrlimit(2)`](https://man7.org/linux/man-pages/man2/getrlimit.2.html) — Linux manual pages (docs). `O_CLOEXEC`, the semantics of shared descriptions, and the `/proc/[pid]/fd` and `/proc/[pid]/limits` files.
- [Package `net/http`](https://pkg.go.dev/net/http#Response) — Go documentation (docs), the `Response.Body` contract: "The client must close the response body when finished with it" and the note that reading to EOF is what allows connection reuse. Two sentences that explain most descriptor leaks in Go services.
