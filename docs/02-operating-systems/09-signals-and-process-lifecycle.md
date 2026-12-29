---
title: "Signals and the process lifecycle"
description: What a signal is, what the Go runtime does with each one, why a shell wrapper makes graceful shutdown impossible, what PID 1 changes, why zombies appear, and what SIGPIPE and SIGURG are doing in your traces.
---

# Signals and the process lifecycle

A team implements graceful shutdown carefully: on `SIGTERM`, stop accepting, drain in-flight requests, close the database pool, exit. In production, every deploy still drops requests. The container's command is `sh -c "/app --config=$CONFIG"`, the shell is PID 1, and the shell never passes `SIGTERM` on. The application is killed ten seconds later, mid-request, by `SIGKILL`, having never heard a thing.

Signals are the operating system's asynchronous notifications to a process: the orchestrator wants you to stop, a child exited, you wrote to a closed pipe, you touched memory you do not own. They are simple in the kernel and subtle at the edges — which thread receives them, what a runtime does with them, what changes when your process is the first one in its namespace. Since every deploy, every rollout, and every autoscaling event ends with a signal, those edges are where request loss lives. This chapter is the signal mechanism, the Go runtime's contract with each signal, and four experiments that reproduce the classic failures.

:::tip[Predict first]
A Go HTTP server handles `SIGTERM` properly. It is started in a container as `["/server"]`; `docker stop` is run during a 2-second request. How long does `docker stop` take, and what is the exit code? Same server started as `sh -c /server`: how long, and what code? A Go program with *no* signal handling at all, as PID 1: does `SIGTERM` stop it? And: a Go program writes to a TCP connection whose peer has just closed. Does the first write fail?
:::

## The mechanism

A signal is a small integer with a name (`SIGTERM` = 15, `SIGKILL` = 9, `SIGINT` = 2 …) sent to a process by the kernel (a fault, a child's exit, a timer) or by another process (`kill(2)`, which is misnamed: it sends any signal). Each process has a **pending** set; each thread has a **mask** of blocked signals and the process has a table of **dispositions**: the default action, ignore, or a handler function. Delivery happens when a thread that does not block the signal next returns to user mode; the kernel picks any such thread for process-directed signals, or the specific thread for thread-directed ones (`tgkill`). The handler runs on that thread's stack — or an alternate **signal stack** if one was registered, which the Go runtime does for every thread so that a handler can run even when a goroutine's small stack is nearly exhausted.

The default actions are what matter operationally:

| Signal | Default | Typical source | Catchable |
|---|---|---|---|
| `SIGTERM` | terminate | `kill`, `docker stop`, Kubernetes, systemd | yes |
| `SIGINT` | terminate | Ctrl-C in a terminal | yes |
| `SIGHUP` | terminate | terminal hang-up; by convention, "reload configuration" | yes |
| `SIGQUIT` | core dump | Ctrl-\; by Go convention, a goroutine dump | yes |
| `SIGKILL` | terminate | `kill -9`, the OOM killer, the grace-period expiry | **no** |
| `SIGSTOP` / `SIGCONT` | stop / continue | job control, debuggers, `kill -STOP` | **no** / yes |
| `SIGCHLD` | ignore | a child exited or stopped | yes |
| `SIGPIPE` | terminate | write to a pipe or socket with no reader | yes |
| `SIGSEGV`, `SIGBUS`, `SIGFPE` | core dump | a fault in the process | yes (barely) |
| `SIGUSR1`, `SIGUSR2` | terminate | application-defined | yes |
| `SIGURG` | ignore | out-of-band socket data; **the Go runtime's preemption signal** | yes |

`SIGKILL` and `SIGSTOP` cannot be caught, blocked, or ignored (**[Guaranteed]** by POSIX): they are how a supervisor ends a process that will not cooperate. Everything else can be handled, and the Go runtime handles most of it for you before you write a line.

## What the Go runtime does with signals

The runtime installs handlers for nearly every signal at startup and implements a documented contract (`os/signal` package documentation — **[Guaranteed]** as documented behavior, with the mechanism an implementation detail):

- **`SIGHUP`, `SIGINT`, `SIGTERM`** cause the program to **exit** — unless the program has asked for them with `signal.Notify`, in which case they are delivered on the channel and the program decides. The exit is implemented by the runtime restoring the default disposition and re-raising the signal, so the process dies *by* the signal and the parent sees "killed by SIGTERM" — exit code 143 in a shell (128 + 15).
- **`SIGQUIT`, `SIGILL`, `SIGTRAP`, `SIGABRT`, `SIGSTKFLT`, `SIGEMT`, `SIGSYS`** cause the program to exit **with a stack dump of every goroutine** (exit code 2). `kill -QUIT <pid>` is therefore the fastest way to see what a hung Go process is doing; `GOTRACEBACK=crash` makes it produce a core dump as well.
- **`SIGSEGV`, `SIGBUS`, `SIGFPE`** from Go code become **runtime panics** (a nil dereference is `SIGSEGV`, converted); from C code via cgo, they crash the program with a dump.
- **`SIGPIPE`**: if the write was to standard output or standard error (descriptors 1 and 2), the program **exits by `SIGPIPE`**; for any other descriptor, the write returns `EPIPE` as an error and the program continues. Measured below.
- **`SIGURG`** is used by the runtime for **asynchronous preemption** (Go 1.14+): to stop a goroutine that has been running too long without a scheduling point, `sysmon` sends `SIGURG` to its thread with `tgkill`, and the handler arranges the goroutine's suspension. Measured below; it is why `SIGURG` floods every `strace` of a Go program and why you must not use `SIGURG` for your own purposes.
- **`SIGCHLD`** and the rest are ignored or left at their defaults unless you `Notify`.

`signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)` claims those signals for your channel; `signal.NotifyContext` wraps that in a context that is cancelled on the first one, which is the idiom for shutdown. `signal.Ignore` discards a signal; `signal.Reset` returns it to the runtime's default.

## Stop, gracefully

The protocol every long-running service should implement, and the one `gracefulsrv` implements:

1. Register for `SIGTERM` and `SIGINT` (`signal.NotifyContext`).
2. On the first signal: **stop accepting** new work (close listeners; `http.Server.Shutdown` does this and stops keep-alive connections from being reused), **drain** in-flight work with a deadline, then stop background workers in dependency order, flush buffers, close pools, exit 0. Module 05 covers ordering; [Module 21](../21-production-engineering/06-graceful-shutdown.md) covers how the load balancer's draining fits in: in Kubernetes, the signal and the end of the traffic start at the same moment, so the process has to wait.
3. Bound the whole thing to less than the supervisor's grace period. `docker stop` gives 10 seconds by default (`-t`); Kubernetes gives `terminationGracePeriodSeconds`, 30 by default, and a `preStop` hook uses up a part of it: the period begins *before* the hook runs. When it expires, `SIGKILL`.
4. If a second `SIGTERM` or `SIGINT` arrives, exit immediately — an operator pressing Ctrl-C twice means it.

Measured: the server started in **exec form** (`["/out/gracefulsrv"]`, so it is PID 1), a 2-second request in flight, then `docker stop -t 10`:

```
docker stop took 2.3 s; exit code 0
pid 1 starting
signal received; draining
request served in 2.001s
drained in 1.569s; exiting
```

`docker stop` returned as soon as the process exited — 2.3 s, when the in-flight request completed. Exit code 0: a clean shutdown, and the orchestrator will not treat it as a crash.

## The shell wrapper

Now the opening story. The same binary started as `sh -c '/out/gracefulsrv'`:

```
docker stop took 10.7 s; exit code 137
pid 7 starting
```

The Go server was PID 7; the shell was PID 1. `docker stop` sent `SIGTERM` to PID 1 — the shell — which was waiting for its child and, like most shells in that state, did not forward the signal (**[Implementation detail]** of `dash` and `bash`: a shell waiting on a foreground child defers signal handling until the child exits). The server never logged "signal received". Ten seconds later Docker sent `SIGKILL` to the whole container: exit code **137** (128 + 9), no drain, every in-flight request lost. The dashboards afterwards show a 10-second latency spike and a burst of errors on every deploy, and the shutdown code — which is correct — never ran.

Three fixes, any one sufficient: use the **exec form** in the Dockerfile (`CMD ["/app", "--config=..."]`, a JSON array, so the binary is PID 1); if you need a shell for environment expansion, end the script with **`exec /app ...`** so the shell *replaces itself* with the binary; or run an init that forwards signals (`docker run --init`, or `tini` as the entrypoint). Kubernetes has the same problem with the same fixes; the symptom there is pods that always take exactly `terminationGracePeriodSeconds` to terminate.

## PID 1

A process with PID 1 in its namespace — the container's first process — is treated specially by the kernel in two ways.

**Signals with default dispositions are not delivered to PID 1.** The kernel refuses to apply a *default* action to init, so a `SIGTERM` to a PID 1 that has no handler is silently discarded (**[Guaranteed]**, kernel semantics; `kill(2)` documents it). A C program, a shell script, or any runtime without handlers therefore ignores `docker stop` entirely and is `SIGKILL`ed after the grace period. A Go program is fine, because the runtime installs a handler — measured, a Go program with no signal code at all, as PID 1:

```
docker stop took 0.7 s; exit code 2
```

It stopped promptly — and with exit code **2**, not 143. That is the mechanism showing through: the runtime's exit path restores the default disposition and re-raises `SIGTERM` to die by it, but as PID 1 the re-raised signal is discarded, so the runtime falls back to `exit(2)` (**[Implementation detail]**, `runtime/signal_unix.go`, `dieFromSignal`). The same program under `docker run --init`, where `tini` is PID 1 and the Go process is a child, exits with **143**. If your monitoring distinguishes "killed by signal" from "exited with 2", PID 1 changes what it sees.

**PID 1 is the parent of every orphan.** When a process exits, its children are re-parented to PID 1 (or the nearest *subreaper*). When *they* exit, someone must `wait(2)` for them, or they remain **zombies**: exited, holding only a process-table entry, listed as `Z` / `<defunct>`, and uncollected until their parent reaps them. A real init reaps continuously. A Go program does not, unless written to. Measured — a Go PID 1 whose child shells each start a background `sleep` and exit:

```
=== without --init ===
    PID    PPID STAT CMD
      1       0 Ssl  /out/zombies
     13       1 Z    [sleep] <defunct>
     15       1 Z    [sleep] <defunct>
     ...

=== with --init ===
      1       0 Ss   /sbin/docker-init -- /out/zombies
      7       1 Sl   /out/zombies
```

Five zombies re-parented to the Go process and never reaped; with `--init`, none. Zombies cost only a PID each — until the container's `pids` limit (Chapter 10) or the system's PID space fills, at which point nothing can start a process. If your service spawns subprocesses that spawn subprocesses (a shell that backgrounds something, a tool that daemonizes), either run an init or reap yourself: `signal.Notify` on `SIGCHLD` and a loop of `syscall.Wait4(-1, &status, syscall.WNOHANG, nil)` until it returns no child.

## SIGPIPE, from both sides

Measured: a TCP peer closes its end; the program writes three times:

```
socket write 1: err=<nil>
socket write 2: err=write tcp 127.0.0.1:51842->127.0.0.1:36995: write: broken pipe
socket write 3: err=write tcp 127.0.0.1:51842->127.0.0.1:36995: write: broken pipe
```

**The first write succeeded.** The kernel had received the peer's `FIN` — the peer said "I will send no more" — but nothing forbids sending *to* it; the bytes went out and the peer's kernel answered with `RST`, and only after that `RST` arrived did the local socket know the connection was dead. The second write got `EPIPE`, which Go reports as `broken pipe` rather than delivering `SIGPIPE`. **A successful `write` on a socket means the kernel accepted the bytes into its send buffer; it says nothing about the peer having received or read them.** Acknowledgement of delivery is the application protocol's job, and Module 03 and Module 11 both return to this.

And the other face — the same program with its standard output piped to `head -1`:

```
line 0
exit statuses (sigpipe, head): 141 0   (141 = 128 + SIGPIPE 13)
```

`head` read one line and exited; the program's next write to standard output was to a pipe with no reader; the runtime let `SIGPIPE` terminate the process. This is deliberate: it makes Go programs behave like Unix filters in pipelines. It also means a service whose stdout is a pipe to a log collector that dies will itself die on its next log line. Log to a file or a socket you handle errors on, or `signal.Ignore(syscall.SIGPIPE)` and treat `EPIPE` on stdout as an error — and know that you have chosen.

## SIGURG in your traces

Four goroutines spinning on two Ps with no function calls or allocations — nothing the runtime could use as a cooperative scheduling point — while a fifth wants to print every 100 ms, traced with `strace -f -e trace=tgkill`:

```
tick 8 at 1.001s
tick 9 at 1.11s
tgkill(..., SIGURG) calls during the run: 204
12    tgkill(11, 11, SIGURG <unfinished ...>
11    --- SIGURG {si_signo=SIGURG, si_code=SI_TKILL, si_pid=11, si_uid=0} ---
```

The ticks arrived on time because every ~10 ms `sysmon` (thread 12) sent `SIGURG` to a thread running a spinner (thread 11), whose handler suspended the goroutine at whatever instruction it was on and let the scheduler run something else. Two hundred preemptions in a second of spinning. Before Go 1.14, that loop would have starved the printing goroutine forever. When you see `tgkill`/`SIGURG` dominating a trace, it is the runtime keeping your goroutines fair, and its cost is a few microseconds per preemption; a program that triggers it constantly has tight loops with no scheduling points, which is a performance question for Module 04, not a bug.

## Exit codes

A supervisor sees an integer. **0** is success; **1** and **2** are conventional generic and Go-panic/dump exits; **128 + n** means "killed by signal n" — **137** is `SIGKILL` (the OOM killer, or a grace period expiring), **143** is `SIGTERM` accepted by a runtime that re-raises, **139** is `SIGSEGV`, **141** is `SIGPIPE`. Read `docker inspect --format '{{.State.ExitCode}} {{.State.OOMKilled}}'` or the pod's `lastState.terminated.reason` before guessing why something died; the number usually says.

## Experiment

The claim under test: *exec-form servers drain and exit 0; shell wrappers swallow `SIGTERM` and die by `SIGKILL`; PID 1 changes exit codes and creates zombies; the first write to a closed socket succeeds; the runtime preempts with `SIGURG`.*

```bash
# build the binaries into a volume, then:
docker run -d --name g -v bem-bin:/out bem-lab /out/gracefulsrv
docker exec -d g sh -c 'curl -s localhost:8080/'; sleep 0.3; time docker stop g; docker logs g
docker run -d --name s -v bem-bin:/out bem-lab sh -c /out/gracefulsrv; time docker stop s; docker inspect -f '{{.State.ExitCode}}' s
docker run --rm -v bem-bin:/out bem-lab /out/zombies; docker run --rm --init -v bem-bin:/out bem-lab /out/zombies
docker run --rm -v bem-bin:/out bem-lab bash -c '/out/sigpipe | head -1; echo ${PIPESTATUS[0]}'
docker run --rm -v bem-bin:/out bem-lab bash -c 'strace -f -e trace=tgkill -o /tmp/s.txt /out/spin; grep -c SIGURG /tmp/s.txt'
```

Predict, then change:

1. Change the shell wrapper to `sh -c 'exec /out/gracefulsrv'`. Time `docker stop` again.
2. Set `docker stop -t 1` against the exec-form server with a request in flight. What is the exit code, and what did the client see? Now make the server's drain deadline 500 ms.
3. Send `kill -QUIT` to the running server and read the output. Find the goroutine handling the in-flight request in the dump.
4. In `spin`, insert a function call into the spinning loop (any non-inlined call). Count `SIGURG` again and explain the difference with cooperative scheduling points.

## Exercises

1. **Debugging.** Every deploy of a service produces a 30-second window of failed requests and pods that take exactly 30 seconds to terminate. The service has a correct `SIGTERM` handler. List the three most likely causes in order, with the one-line check for each.
2. **Design.** Write the shutdown sequence for a service with an HTTP listener, a Kafka consumer, a worker pool feeding a database, and an outbound HTTP client with a connection pool. Order the steps, assign each a share of a 25-second budget, and say what happens if a step overruns.
3. **Reasoning.** Explain why "the write returned nil" cannot mean "the peer received it", using the `FIN`/`RST` sequence, and describe what an application-level acknowledgement must include to be meaningful under retries (Module 01's failure table applies).
4. **Implementation.** Write a Go PID 1 that reaps orphans: handle `SIGCHLD`, loop on `Wait4` with `WNOHANG`, and forward `SIGTERM` to a child it spawned. Test it with `zombies` as the child.
5. **Reading.** In `runtime/signal_unix.go`, find `sighandler` and trace what happens for `SIGTERM` when no `Notify` channel is registered, through `dieFromSignal`. Then find the `SIGPIPE` special case for descriptors 1 and 2 (`sigpipe` in `os/file_unix.go` and `runtime/os_linux.go` or nearby).

## Common misconceptions

- **"My service handles `SIGTERM`, so deploys are graceful."** Only if the signal reaches it. Shell wrappers, missing `exec`, and PID 1 semantics all stop it before your code.
- **"`docker stop` waits for the process to finish."** It waits up to the grace period, then `SIGKILL`s. Your drain must fit inside it.
- **"Exit code 2 means my program called `os.Exit(2)`."** For a Go program it also means a fatal signal dump — or, as PID 1, a `SIGTERM` the runtime could not die by.
- **"A successful write means the data arrived."** It means the kernel buffered it. The peer may already be gone.
- **"`SIGURG` in my trace is a problem."** It is the runtime preempting long-running goroutines; a feature since Go 1.14.

## Interview perspective

"How does graceful shutdown work in a container?" is asked by anyone who has been burned by it; strong answers cover the signal, the grace period, the shell-wrapper trap, `exec` form, and the drain ordering, and mention that the load balancer must stop sending traffic *before* the process stops accepting ([Module 21](../21-production-engineering/06-graceful-shutdown.md)). "What's PID 1 and why does it matter?" wants both the signal rule and reaping. Weak answers implement a handler and assume the rest.

## Solution to the prediction

Exec form: `docker stop` returns in **~2.3 s** (when the request finishes), **exit 0**. Shell wrapper: **~10.7 s** (the grace period plus overhead), **exit 137**, and the handler never ran. A Go program with no handlers as PID 1: **yes, it stops** — the runtime installs a handler — but with **exit code 2** instead of 143. The first write to a closed connection: **succeeds**; the second fails with `EPIPE`.

## Summary

- Signals are asynchronous notifications with per-process dispositions; `SIGKILL` and `SIGSTOP` cannot be caught; handlers run on a thread returning to user mode, on Go's alternate signal stacks.
- The Go runtime exits on `SIGHUP`/`SIGINT`/`SIGTERM` unless notified, dumps goroutines on `SIGQUIT`, converts faults to panics, returns `EPIPE` except on stdout/stderr, and uses `SIGURG` for preemption.
- Graceful shutdown: notify, stop accepting, drain within the grace period, exit 0; `docker stop` and Kubernetes give 10 and 30 seconds by default, then `SIGKILL` (137).
- A shell wrapper as PID 1 swallows `SIGTERM`; use exec form or `exec`. PID 1 ignores unhandled signals, changes Go's exit code to 2, and must reap orphans or zombies accumulate; `--init` or `tini` fixes both.
- A successful socket write is not delivery; the first write after the peer's close succeeds, the second gets `EPIPE`.

## Further reading

- [Package `os/signal`](https://pkg.go.dev/os/signal) — Go documentation (docs). The complete contract for every signal, including the stdout `SIGPIPE` rule and the `SIGURG` note; read it once, entirely.
- [`signal(7)`](https://man7.org/linux/man-pages/man7/signal.7.html), [`kill(2)`](https://man7.org/linux/man-pages/man2/kill.2.html), [`wait(2)`](https://man7.org/linux/man-pages/man2/wait.2.html) — Linux manual pages (docs). Dispositions, the PID 1 rule, and reaping.
- [Docker and the PID 1 zombie reaping problem](https://web.archive.org/web/20251106202928/https://blog.phusion.nl/2015/01/20/docker-and-the-pid-1-zombie-reaping-problem/) — Phusion (blog, 2015) and the `tini` README (source). The zombie and signal-forwarding problems as first widely described, and the small program that fixes both.
