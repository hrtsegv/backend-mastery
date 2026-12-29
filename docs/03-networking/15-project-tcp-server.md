---
title: "Project P1.1 · TCP server"
sidebar_label: "Project: TCP server"
description: Build a TCP server on net.Conn with length-prefixed framing, deadlines, connection limits, half-close handling, and graceful shutdown — and break it on purpose with slow clients, half-open connections, and resets.
---

# Project P1.1 · TCP server

**Module:** 03 · Networking · **Level:** 1 · **Builds on:** — · **Code:** `projects/tcpserver/`

## Why are we building this?

`net/http` hides every mechanism in Chapters 3 through 5. It accepts for you, frames for you, sets deadlines for you, and closes connections for you — and because it does all of that correctly, you can operate Go services for years without ever handling a half-open connection, a partial read, or a client that connects and then says nothing. The first time you meet those is usually in production, in a protocol `net/http` does not speak (a database driver, a custom binary protocol, a proxy), and the failure is confusing because the machinery was never visible.

Building a TCP server directly on `net.Conn` makes it visible. The happy path is thirty lines; everything interesting is at the boundaries — where a read returns fewer bytes than you asked for, where a client disappears without a FIN, where a slow client holds a goroutine forever, where shutdown must decide between waiting and abandoning. Those boundaries are the chapter material turned into code you have to make correct.

## What concepts does it teach?

- **The accept loop** and what to do about `accept` errors (Module 02, Chapter 3: temporary errors, backoff, descriptor exhaustion).
- **Framing** — the same problem HTTP solves with `Content-Length`/chunked (Chapter 8), solved here with a length prefix, including why `io.ReadFull` exists and why a single `Read` never guarantees a full message.
- **Deadlines** as the only bound on a peer that stops talking (Chapters 3, 8), and the difference between a read deadline, a write deadline, and an idle timeout.
- **Half-close and connection lifecycle** — FIN vs. RST (Chapter 3), what `io.EOF` means on a `net.Conn`, and why a successful `Write` proves nothing.
- **Bounded concurrency** — a connection limit as backpressure (Module 01's queueing, Module 02's per-connection cost).
- **Graceful shutdown** — stop accepting, drain in flight, bound the drain (Module 02, Chapter 9).
- **Observation** — seeing your own server's connections in `ss` and its packets in `tcpdump`, so the chapters' captures become yours.

## What are we deliberately NOT implementing?

- **TLS.** Chapter 7's mechanics matter, but wrapping a listener in `tls.Listener` is a two-line change that teaches little at this stage. P1.2 and the capstone add it.
- **HTTP.** That is P1.2 (Chapter 16), deliberately built *on top of* this one.
- **A protocol with request IDs, multiplexing, or streaming.** One request-response at a time per connection; multiplexing is Chapter 9's subject and the capstone's problem.
- **Backpressure beyond a connection cap.** No per-connection rate limiting or flow control; [Module 10](../10-scalability/08-backpressure-and-flow-control.md) builds those properly.
- **Zero-copy or `io_uring`.** Module 02 named them; optimizing here would obscure the semantics.

## What assumptions are we making?

- **Messages are small** (bounded by a maximum size we enforce) and fit in memory. If they did not, the framing would need streaming, which changes the API.
- **One request-response at a time per connection**, so no request IDs are needed to match responses. If a client pipelines, our framing still works but responses must stay in order — and we do not detect the client doing something else.
- **Clients are not adversarial, but they are buggy**: they disconnect mid-message, send garbage lengths, stop reading, and vanish without a FIN. The tests inject all of these.
- **The network is loopback or a LAN in tests**; the deadline values assume milliseconds, not the cross-region latencies of Chapter 1.

## What would break at larger scale?

- **Goroutine-per-connection** is fine to ~100k connections (Module 02's `c10k` measured 5,000 on 11 threads, ~2.3 KB each); beyond that, the stacks and the scheduler become the constraint and the design would need a different model.
- **A global connection counter** with a mutex becomes contended at very high accept rates; an atomic or a semaphore with sharding is the next step (Module 04's contention material).
- **One accept loop on one listener** saturates around tens of thousands of accepts/second; `SO_REUSEPORT` with several listeners (Module 02, Chapter 5) is the scaling answer.
- **No read buffering per connection** means a syscall per message; Module 02's Chapter 4 measured the 27× cost of unbuffered I/O, and a high-message-rate server needs `bufio`.

## How could we evolve it?

- Wrap the listener in TLS (Chapter 7) and measure the handshake cost against Chapter 7's numbers.
- Add request IDs and allow concurrent in-flight requests per connection — and immediately meet Chapter 9's head-of-line and ordering questions.
- Add `SO_REUSEPORT` and multiple accept loops; measure the accept rate.
- This server's accept loop, deadline handling, and shutdown become the skeleton of P1.2's HTTP server and, eventually, of the capstone's broker.

---

## Specification

### Protocol

A trivial request-response protocol, deliberately: 4-byte big-endian length prefix, then that many bytes of payload. The server echoes the payload back in the same framing. That is enough to exercise every boundary and simple enough that the framing code is not the point.

```
request:  [uint32 length][length bytes payload]
response: [uint32 length][length bytes payload]
```

### Interface

```go
// Package tcpserver implements a length-prefixed request-response server.
package tcpserver

type Config struct {
    Addr            string        // listen address
    MaxConns        int           // refuse (or queue) beyond this many concurrent connections
    MaxMessageBytes uint32        // reject a length prefix larger than this
    ReadTimeout     time.Duration // per-message read deadline
    WriteTimeout    time.Duration // per-message write deadline
    IdleTimeout     time.Duration // how long a connection may sit between messages
}

type Handler func(ctx context.Context, req []byte) ([]byte, error)

type Server struct { /* ... */ }

func New(cfg Config, h Handler) *Server
func (s *Server) ListenAndServe() error          // blocks until Shutdown or a fatal error
func (s *Server) Shutdown(ctx context.Context) error  // stop accepting, drain, bound by ctx
func (s *Server) Addr() net.Addr                 // useful when Addr was ":0" in tests
```

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| A message is read completely or the connection is closed | any partial read, including a client that stops mid-message | `TestPartialMessage` |
| A connection idle longer than `IdleTimeout` is closed | no bytes in either direction | `TestIdleTimeout` |
| A client that stops reading cannot block the server indefinitely | server's write blocks past `WriteTimeout` | `TestSlowReader` |
| Concurrent connections never exceed `MaxConns` | any arrival pattern | `TestMaxConns` |
| A length prefix over `MaxMessageBytes` is rejected without allocating it | adversarial or corrupt input | `TestOversizedLength` |
| `Shutdown` returns after in-flight requests finish or ctx expires | requests in flight at shutdown | `TestGracefulShutdown` |
| No goroutine leaks after shutdown | all connections closed | `TestNoGoroutineLeak` (`goleak`) |

### Non-goals

TLS, HTTP, multiplexing, per-connection rate limiting, message streaming.

## Design

**Concurrency model.** One goroutine accepts; one goroutine per connection handles that connection's whole lifetime. A `sync.WaitGroup` tracks connection goroutines so `Shutdown` can wait for them. A buffered channel or `golang.org/x/sync/semaphore` bounds concurrent connections. (Module 05 will make you defend this model; for now, "who starts it, who stops it, who waits for it" — Module 01's question — must have an answer for every goroutine here.)

**The accept loop**, with the error handling Module 02's Chapter 3 showed `net/http` doing:

```go
for {
    conn, err := ln.Accept()
    if err != nil {
        if s.closing.Load() {
            return nil                  // Shutdown closed the listener: expected
        }
        if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
            // out of descriptors: back off rather than spin or die
            delay = min(max(delay*2, 5*time.Millisecond), time.Second)
            time.Sleep(delay)
            continue
        }
        return err
    }
    delay = 0
    // acquire a slot, start the connection goroutine
}
```

The three cases are the whole lesson: a *closing* listener is not an error, a *temporary* error must back off (or a descriptor-exhausted server spins at 100% CPU — Module 02's `fdleak` showed `net/http` doing exactly this backoff), and a real error stops the server. Don't write `ne.Timeout()` for the second case: `EMFILE` isn't a timeout, so the server would stop. `net/http` asks `ne.Temporary()`, which includes it but is deprecated.

**Framing**, and the single most common mistake in hand-written protocols:

```go
// WRONG — a Read may return fewer bytes than the buffer holds.
n, err := conn.Read(buf)        // FLAWED: do not copy

// RIGHT — read exactly len(buf) bytes or fail.
_, err := io.ReadFull(conn, buf)
```

`Read` on a `net.Conn` returns whatever has arrived, which for a 1 MB message over a network is almost never the whole thing (Chapter 4: it arrives in MSS-sized segments). `io.ReadFull` loops until the buffer is full or an error occurs. The length prefix must be read with `io.ReadFull` too — even 4 bytes can arrive split.

**Deadlines.** `net.Conn` has no context support; the only bound is `SetReadDeadline`/`SetWriteDeadline`, which are *absolute times* and must be re-set before each operation:

```go
conn.SetReadDeadline(time.Now().Add(cfg.IdleTimeout))   // waiting for the next message
// ... read the 4-byte length ...
conn.SetReadDeadline(time.Now().Add(cfg.ReadTimeout))   // now reading a message we know is coming
// ... read the payload ...
conn.SetWriteDeadline(time.Now().Add(cfg.WriteTimeout))
// ... write the response ...
```

Two different read deadlines — a long idle one between messages and a shorter one within a message — is the same distinction `net/http` makes with `IdleTimeout` versus `ReadTimeout` (Chapter 8), and implementing it is how that distinction stops being trivia.

**Shutdown.** Set a closing flag, close the listener (which makes `Accept` return), then wait for the connection `WaitGroup` with the caller's context as the bound. Connections that do not finish in time are closed forcibly. Module 02's Chapter 9 measured what happens when this ordering is wrong.

## Build guide

**Milestone 1 — echo, happy path.** Listen, accept, read a length-prefixed message with `io.ReadFull`, call the handler, write the response. No deadlines, no limits. Test with a Go client in the same process. *Test:* round-trip a message; round-trip a 1 MB message (this is where a naive `Read` breaks and `io.ReadFull` does not).

**Milestone 2 — deadlines.** Add idle, read, and write deadlines as above. *Test:* a client that connects and sends nothing is closed after `IdleTimeout`; a client that sends a length prefix and then stalls is closed after `ReadTimeout`; a client that stops reading while the server writes a large response is closed after `WriteTimeout` (make the response bigger than the socket buffers so the write actually blocks — Module 02's socket-buffer material tells you how big).

**Milestone 3 — limits and validation.** `MaxConns` with a semaphore; `MaxMessageBytes` checked *before* allocating the payload buffer. *Test:* the (N+1)th connection is refused or queued per your chosen policy; a prefix of `0xFFFFFFFF` does not allocate 4 GB.

**Milestone 4 — graceful shutdown.** Closing flag, listener close, `WaitGroup` with context bound. *Test:* shutdown with a request in flight returns after it completes; shutdown with a stuck request returns when the context expires, and the process can still exit.

**Milestone 5 — failure injection.** The tests that make this project worth doing (below).

**Milestone 6 — observe it.** Run the server, drive it with a client, and watch it with the module's tools: `ss -tan` for the connection states, `tcpdump` for the handshake and close (compare with Chapter 3's capture), `ss -tln` for the accept queue under a burst.

## Testing

Beyond the happy path, these are required — they are the chapters as tests:

- **Partial reads**: a client that writes a message one byte at a time with pauses. The server must reassemble it (`io.ReadFull`) and must time out if the client stalls past `ReadTimeout`.
- **Half-open**: the client sends a request and then closes its write side only (`(*net.TCPConn).CloseWrite()`). The server sees `io.EOF` after the complete message; it must finish that request and then close, not error.
- **Abrupt reset**: the client sets `SetLinger(0)` and closes (Chapter 3's RST). The server's read must return `connection reset by peer` and the connection goroutine must exit without leaking.
- **Slow reader**: the client connects, sends a request, and never reads. The server's write blocks; `WriteTimeout` must fire.
- **Connection-limit saturation**: `MaxConns+10` simultaneous clients; assert the limit held and that the excess were handled per policy.
- **Goroutine leaks**: `go.uber.org/goleak` in `TestMain`, and an explicit test that after N connections and shutdown, the goroutine count returns to baseline.
- **Race**: `go test -race ./...` (Module 01's lab chapter: this needs a C toolchain, so on Windows run it in WSL2 or the lab container).

## Measurement

Record in `projects/tcpserver/REPORT.md`:

1. **Throughput and latency** for small messages (round-trips/second, p50/p99) on loopback, with 1, 10, and 100 concurrent connections.
2. **Connections held**: memory (`VmRSS` from Module 02) at 1,000 and 10,000 idle connections, and threads (`/proc/self/status`). Compare with Module 02's `c10k` numbers — you should land in the same range, and if you do not, find out why.
3. **Syscalls per request** (`strace -c -f`, Module 02 Chapter 4). Compare buffered (`bufio`) and unbuffered versions — you should reproduce a version of the 27× effect.

State the machine, Go version, and command for each, per Module 01's result format.

## Definition of done

- [ ] Interface implemented; every row of the guarantees table verified by the named test
- [ ] All five failure-injection tests pass (partial, half-open, reset, slow reader, limit)
- [ ] `go test -race ./...` clean (in WSL2 or the lab container); `go vet ./...` clean; `goleak` clean
- [ ] `REPORT.md` with the three measurements above and their environment
- [ ] `DESIGN.md`: the concurrency model (who starts/stops/waits for each goroutine), the deadline strategy, the failure model
- [ ] One `ss` and one `tcpdump` capture of your own server, annotated

## Extensions

- Wrap in TLS and measure the handshake against Chapter 7's numbers.
- Add `SO_REUSEPORT` with N accept loops; measure accepts/second versus one loop.
- Add `bufio` on both directions and re-measure syscalls per request.
- Add a `MaxConnLifetime` that closes connections after N minutes and observe the churn it creates (Chapter 11's trade-off from the server's side).

## Interview perspective

This project is what lets you answer "how does a server handle a client that disappears?" with a mechanism instead of a guess. The questions it prepares you for: "why is `io.ReadFull` necessary?", "what are the three timeouts a connection needs and why?", "what does your server do when it runs out of file descriptors?", "how do you shut down without dropping in-flight work?". Every one of those is a milestone above, and having built it you can describe the *failure* you tested rather than the API you called.
