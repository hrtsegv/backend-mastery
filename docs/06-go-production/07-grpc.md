---
title: "gRPC is HTTP/2 with a calling convention"
sidebar_label: gRPC
description: Protobuf decoded byte by byte, the HTTP/2 request a call becomes (path, content-type, grpc-timeout, trailers), deadline propagation measured at 748 of 750 ms, why a cancelled server sees Canceled even past its own deadline, streams at 84× unary, and the REST-or-gRPC decision.
---

# gRPC is HTTP/2 with a calling convention

A team moves an internal API from JSON over HTTP to gRPC and gets three surprises. Latency improves far less than expected, because the payloads were small and the old service already reused connections. A field is renamed in the `.proto` and nothing breaks, while reordering two field *numbers* corrupts data silently in a way no test catches. And a client that used to time out cleanly now holds a server goroutine for the full two seconds of a slow call, because the team set a `context.WithTimeout` on the HTTP client before and set nothing on the gRPC call.

The last of those is the one worth the chapter: gRPC's deadline is a header on the wire, which makes it the first transport in this curriculum where a client's timeout actually reaches the server. This chapter takes gRPC apart far enough to reason about it — the encoding, the HTTP/2 mapping, the deadline and cancellation semantics, streaming's real benefit — and then gives the decision procedure for choosing it or not.

:::tip[Predict first]
(1) A protobuf message with five set fields encodes to 17 bytes. The same data as JSON is how many? And what does a message with *every* field at its zero value encode to?

(2) A gRPC unary call is one HTTP/2 request. Write down what you expect for its `:method`, `:path`, `content-type`, and where the status code lives. Where does a client's deadline travel?

(3) A client sets a 200 ms deadline on a call the server takes 2 s to serve. The client gets `DeadlineExceeded`. What does the *server's* `ctx.Err()` say?

(4) 2,000 messages as unary calls versus one server stream, over one already-established connection. Predict the ratio.
:::

## Protobuf: a schema off the wire, and numbers that are permanent

`projects/labs/06-go-production/grpclab` marshals an order and walks the bytes with `protowire`:

```
  message: 17 bytes: 0a 02 41 37 10 03 18 cf 0f 20 01 2a 04 72 75 73 68
    field 1  wire type 2  3   bytes of value  bytes(2) "A7"
    field 2  wire type 0  1   bytes of value  varint 3
    field 3  wire type 0  2   bytes of value  varint 1999
    field 4  wire type 0  1   bytes of value  varint 1
    field 5  wire type 2  5   bytes of value  bytes(4) "rush"
```

That is the entire format: a tag (field number and wire type packed into a varint), then a value whose length the wire type implies — varint, 64-bit, length-delimited, or 32-bit. A decoder needs nothing else, which is why it is fast and why the `.proto` file is load-bearing: **there are no field names on the wire.**

Three consequences, measured:

```
  all fields zero:            0 bytes
  one string, rest zero:      4 bytes (the zero fields are absent, not zero-valued)
  one byte in field 5:        3 bytes
  one byte in field 16:       4 bytes (tags for fields >= 16 take two bytes)
  the same data as JSON:      71 bytes (4.2x)
```

- **Zero values cost nothing in proto3** — they are omitted, not encoded. This is why proto3 has no way to distinguish "absent" from "zero" without `optional` (back in proto3 since protobuf 3.15 of 2021, generating a pointer) and why `bool` fields that default to the wrong meaning are a recurring bug. Chapter 5's "zero means absent" problem, transplanted into your API's data model.
- **Field numbers 1–15 use a one-byte tag; 16 and above use two.** Put the fields written on every message in 1–15 and leave the range for growth. **[Guaranteed]** by the encoding — the tag is `(field_number << 3) | wire_type` as a varint, so 15 is the last number fitting in 7 bits.
- **Renaming a field is free; renumbering is a silent data corruption.** The number is the identity. This is the same hazard as Chapter 3's same-typed field swap, with the same property: it compiles, passes tests that round-trip through your own code, and means something different to the other side. Reserve retired numbers (`reserved 7;`) so nobody reuses them.
- **4.2× smaller than JSON here**, on a small message. Hold that number lightly: it is the best case (short field names would narrow it, compression narrows it further), and Chapter 8 measures encoding *time*, which matters more than size for most services.

## The HTTP/2 mapping, as it goes out

A gRPC call is an ordinary HTTP/2 request. The lab proves it by pointing a real `grpc-go` client at a plain `h2c` server that prints what arrives:

```
  HTTP/2.0 POST /orderpb.Orders/Get
    content-type:      application/grpc
    grpc-timeout:      2497939u
    te:                trailers
    user-agent:        grpc-go/1.84.0
    body: 9 bytes = 1 compressed flag + 4 big-endian length (4) + message: 0a 02 41 37
    response: HTTP 200 + content-type application/grpc + trailer grpc-status: 0
```

Everything gRPC adds to HTTP/2 is visible there, and worth naming because it explains most of gRPC's operational behaviour:

- **The path is `/package.Service/Method`.** Routing is one string match; there is no path parsing, no query string, no verb semantics.
- **The body is a stream of length-prefixed frames**: one compressed flag, a four-byte big-endian length, the message. Several frames make a stream; one frame makes a unary call. Unary and streaming are the *same* mechanism.
- **The deadline travels as `grpc-timeout`** — here `2497939u`, microseconds. This is the single most important difference from HTTP: the client's remaining budget is on the wire, so the server knows it and can stop ([Module 03's](../03-networking/01-path-of-a-request.md) deadline propagation, finally supported by the transport).
- **The status is in trailers, not the HTTP status line.** The HTTP response is `200` even for a failed call; `grpc-status` arrives *after* the body. That is why `te: trailers` is mandatory, why a proxy that does not understand trailers breaks gRPC, and why a server that fails halfway through a streamed response can still report the failure — it has not sent the status yet.
- **HTTP `200` plus `grpc-status: 13` is a failed call**, so anything counting HTTP status codes in front of a gRPC service reports 100% success during an outage. A load balancer or dashboard must read `grpc-status` to be telling you anything (Chapter 11).

## Deadlines propagate; cancellation looks the same either way

```
  client deadline 750ms -> server sees 748 ms remaining
  client with no deadline -> server sees remaining = -1 (-1 means no deadline)
```

The deadline arrives essentially intact (2 ms of transit), and **a client with no deadline leaves the server with nothing to work from**. The server can still impose a maximum of its own (an interceptor with `context.WithTimeout`, and it should), but it cannot know what the caller had left. That makes "every outbound call carries a deadline" a stronger obligation here than over HTTP: an unset deadline is not merely unbounded for the caller, it also strips the server of the information it needs to shed the work.

Now the result worth knowing before you rely on it:

```
  client cancels after 200ms: client gets code=Canceled
    server observed: ctx.Err() = context canceled (no deadline)
  client deadline expires:    client gets code=DeadlineExceeded
    server observed: ctx.Err() = context canceled (deadline was set, 1ms past it)
```

The client distinguishes the two cases correctly. **The server does not**: in both, its `ctx.Err()` is `context.Canceled` — in the second case even though its own propagated deadline had passed 1 ms earlier. **[Implementation detail]** grpc-go 1.84: when the client's deadline fires, the client cancels the stream, and the `RST_STREAM` reaches the server's context before the server's own deadline timer does. So a server cannot reliably tell "the caller gave up" from "the caller's budget ran out" from `ctx.Err()` alone — both are cancellation. Two practical consequences: **account for cancellations separately** rather than as errors (Chapter 11, where this is the metric that otherwise lies), and if the distinction matters for a decision, compare `ctx.Deadline()` with the clock yourself rather than reading `ctx.Err()`.

For the server, the pattern is the same as everywhere else in this module: the deadline bounds nothing unless the handler selects on it, and gRPC's generated server interface hands you the context precisely so you can pass it down.

## Streaming saves per-call overhead, not connection setup

```
  2000 unary calls:   672ms total, 336µs per message
  1 stream, 2000 msgs: 8ms total, 4µs per message (84.2x)
```

**84×**, over the *same* already-established HTTP/2 connection, so none of it is connection or TLS setup. What a stream avoids is per-call cost: a new HTTP/2 stream, HPACK-encoded request headers, response headers, trailers, and a round trip per message because a unary client waits for each reply. The 336 µs is dominated by that round trip — the unary loop here is sequential, which is the honest comparison for code that needs each result before the next, and an unfair one for code that could pipeline.

So the decision rule is about *shape*, not speed: use a stream when there is genuinely a sequence — a feed, a large result set, a long-lived subscription, a batch upload — and leave unary calls alone when each request is independent, because streams cost you things that are easy to forget:

- **A stream is stateful**, so it pins a client to a server instance, which defeats per-request load balancing and makes rolling deploys visible to clients.
- **Flow control is per stream**, and a slow consumer blocks the producer rather than queueing ([Module 03, HTTP/2](../03-networking/09-http2.md)) — usually what you want, and a change in failure mode.
- **Errors arrive mid-stream.** A unary call either works or does not; a stream can fail after 900 of 1,000 messages, and the client needs resumption logic with a cursor, which is application design rather than transport configuration.

## The parts you must configure

Three settings that are wrong by default for a production service, each for a reason worth knowing:

**Keepalive.** An idle HTTP/2 connection through a NAT or a cloud load balancer is silently dropped after an idle timeout ([Module 03, NAT](../03-networking/02-ip-routing-mtu-nat.md)), and because nothing is flowing, neither side notices until the next call fails. `keepalive.ClientParameters{Time: 30s, Timeout: 10s, PermitWithoutStream: true}` makes the client send HTTP/2 PINGs. The server must agree. **[Implementation detail]** A grpc-go 1.84 server that is not configured accepts one ping per 5 minutes, counts every earlier one as a strike, and closes the connection with `GOAWAY ENHANCE_YOUR_CALM` at the third. So the client setting above, alone, breaks its own connection every few minutes. Set `keepalive.EnforcementPolicy{MinTime: 20 * time.Second, PermitWithoutStream: true}` on the server first.

**Message size limits.** The default maximum *receive* size is 4 MiB and the send size is unlimited **[Implementation detail]** (grpc-go), so a service can send a message its peer will refuse — a failure that appears only once data grows. Set both ends explicitly, and treat a limit that must be raised past a few MiB as a design signal: use a stream.

**Load balancing.** A gRPC connection is long-lived and multiplexed, so an L4 load balancer pins all of a client's traffic to one backend and new backends receive nothing ([Module 03's](../03-networking/12-proxies-and-load-balancers.md) gRPC balancing problem). The fixes are client-side balancing with a resolver (`round_robin` over the addresses a DNS or custom resolver returns), an L7 proxy that understands HTTP/2, or a service mesh. DNS has a catch: grpc-go looks the name up again only when a connection breaks, and at most every 30 seconds, so clients do not find *new* backends by themselves. `keepalive.ServerParameters{MaxConnectionAge: ...}` on the server closes connections gracefully from time to time and forces the lookup. This is the most common operational surprise when a team adopts gRPC, and it is not visible in a test environment with one backend.

## Error model

gRPC's 17 codes are a better-designed version of Chapter 4's taxonomy, and the mapping is nearly mechanical:

| Chapter 4 class | gRPC code | Note |
|---|---|---|
| `Invalid` | `InvalidArgument` | `FailedPrecondition` when the request is fine but the state is not |
| `NotFound` | `NotFound` | |
| `Conflict` | `AlreadyExists` / `Aborted` | `Aborted` for a lost optimistic-concurrency race |
| `Throttled` | `ResourceExhausted` | the retryable one callers must back off on |
| `Unavailable` | `Unavailable` | the usual entry in `retryableStatusCodes`. gRPC retries nothing on its own, except a call that never reached the server's application |
| `Timeout` | `DeadlineExceeded` | may mean the work completed — see below |
| `Internal` | `Internal` | `Unknown` is what a handler's plain `error` becomes if it is not a `status` |

Two things to get right. `status.Error(codes.X, msg)` with `status.FromError` on the client is the whole API, and `status.WithDetails` carries structured payloads (typed messages) rather than parsed strings — the typed-error idea from Chapter 4 with transport support. And **`DeadlineExceeded` is ambiguous about effects**: the call may have completed on the server after the client gave up. That is [Module 01's](../01-engineering-foundations/06-failure-first.md) timeout ambiguity, and it is why retrying a non-idempotent gRPC call needs an idempotency key (Chapter 10), exactly as over HTTP.

## Interceptors

Interceptors are gRPC's middleware, with the shape difference that matters: there are four kinds (unary/stream × client/server), so cross-cutting concerns must be written twice unless you only use one call style.

```go
func LoggingUnary(log *slog.Logger) grpc.UnaryServerInterceptor {
    return func(ctx context.Context, req any, info *grpc.UnaryServerInfo,
        handler grpc.UnaryHandler) (any, error) {
        start := time.Now()
        resp, err := handler(ctx, req)
        log.InfoContext(ctx, "rpc",
            "method", info.FullMethod,
            "code", status.Code(err),            // not err != nil: the code is the outcome
            "ms", time.Since(start).Milliseconds())
        return resp, err
    }
}
```

`status.Code(err)` rather than `err != nil` is the whole point: `Canceled` is not a server error, and counting it as one is how a gRPC service appears to have a 4% error rate that nobody can explain. A recovery interceptor is also mandatory rather than optional — unlike `net/http`, **grpc-go does not recover handler panics by default, so one panic takes down the process** and every in-flight call on every stream with it.

## REST or gRPC

The honest decision procedure, given that both work:

**gRPC when**: the callers are services you control; you want deadline propagation and cancellation without inventing a header convention; the interface is a set of operations rather than resources; you need streaming; code generation across several languages is worth a build-step dependency; or payloads are large enough that encoding cost shows up in profiles (Chapter 8 will tell you whether it does).

**HTTP/JSON when**: browsers or third parties call it (gRPC-Web needs a proxy); you want to debug with `curl` and cache with standard infrastructure; the operations are genuinely resource-shaped; or the organization's proxies, gateways and dashboards understand HTTP and not trailers — that last one is a real constraint and not a failure of nerve.

The thing to resist is adopting gRPC for performance without a measurement. The team in the opening story got little, because their payloads were small and their old client already pooled connections. **[Trade-off]** gRPC's durable advantages are the schema, the generated clients, the deadline on the wire, and streaming — not bytes per message.

## What breaks this design?

- **Field numbers are forever, and `protoc` does not enforce it.** A renumbered or reused field is silent corruption across a deploy boundary. The compiler sees one version of the file at a time and cannot notice. Reserve retired numbers, and let CI compare each `.proto` change with the released version (`buf breaking` does this).
- **Trailers break middleboxes.** Any proxy, WAF, or observability sidecar that buffers responses or does not implement trailers will break gRPC in ways that look like random `Unknown` errors.
- **One connection concentrates failure.** All of a client's calls share a connection, so `GOAWAY`, a keepalive mismatch, or a flow-control stall affects everything at once rather than one request.
- **Deadline propagation is only as good as the weakest hop.** A service that receives a 100 ms deadline and calls a dependency with `context.Background()` discards it, and gRPC cannot detect that. The defence is a lint rule or an interceptor that refuses outbound calls on a context with no deadline.
- **A server cannot distinguish cancellation from deadline expiry** — measured. Any logic branching on *why* the caller left needs its own comparison against `ctx.Deadline()`.
- **gRPC assumes you can regenerate everything.** A client you cannot redeploy pins your `.proto` permanently, and the compatibility rules then bind exactly as Chapter 3 described, with a worse failure mode, because the wire carries only numbers and an old client reads the wrong field without an error.

## Experiment

The claims under test: *protobuf omits zero values entirely and charges two tag bytes from field 16; a gRPC call is an HTTP/2 POST with the deadline in a header and the status in trailers; a 750 ms deadline arrives as 748 ms; a server sees `Canceled` even past its own deadline; a stream is 84× cheaper per message than sequential unary calls.*

```bash
cd projects
go run ./labs/06-go-production/grpclab
```

Predict, then measure:

1. Add a `repeated int32` field with 1,000 values, marshal it, and compare against the same data in JSON. Predict the ratio before and after adding `[packed = true]` (the proto3 default for scalars) — then find the packed encoding in the `protowire` dump.
2. Move `id` from field 1 to field 20 and re-measure the message size. Then marshal with the old numbering and unmarshal with the new one, and describe exactly what the receiver sees.
3. Remove the deadline from the `Get` call in section 3 and have the server loop for 5 s. Then add a server-side interceptor that rejects any call arriving without a deadline. Which is the better policy, and what does it break?
4. Make the 2,000 unary calls concurrently with 16 goroutines. Predict the new per-message figure, and say what that does to the 84× claim — this is the comparison the lab deliberately does not make.
5. Kill the server mid-stream in section 4. What does the client's `Recv` return, how many messages did it get, and what would resumption require?
6. Set `grpc.MaxCallRecvMsgSize` to 1 KiB on the client and send a larger message. Record the code and message; that error text is what you will see in production when data grows.

## Exercises

1. **Design.** Specify a gRPC API for an order service with: create, get, list (potentially 100k results), and a live status feed. Say which are unary and which stream, where deadlines come from, what happens on a mid-stream failure, and what field numbers you reserve for growth.
2. **Code review.** Name the defects: a server handler that calls a database with `context.Background()`; a client created per request with `grpc.NewClient`; an interceptor logging `err != nil` as the error rate; no keepalive on either side; `MaxCallSendMsgSize` unset; a `.proto` diff that renumbers two fields while renaming three.
3. **Debugging.** After a deploy, 2% of calls fail with `Unavailable` and the rate rises through the day. The service is behind an L4 load balancer and was recently scaled from 3 to 9 pods. Give the mechanism, the measurement that confirms it, and two fixes with their costs.
4. **Estimation.** A service makes 5,000 calls/s, each a 400-byte protobuf message (JSON equivalent 1.7 KB). Estimate the bandwidth saved per day, then the CPU saved assuming protobuf marshals 3× faster. Decide whether either number justifies a migration, and say which number you would want measured first.
5. **Implementation.** Write the four interceptors a production gRPC service needs — recovery, logging with `status.Code`, metrics per code, and deadline enforcement — for both unary and stream, and a test asserting that a panicking handler returns `Internal` rather than killing the process.
6. **Reasoning.** gRPC returns HTTP `200` for a failed call. Explain why, what it costs operationally, and what you must configure in a load balancer and a dashboard to compensate.

## Common misconceptions

- **"gRPC is faster than REST."** The measured size win here is 4.2× on a small message; the durable wins are the schema, generated clients, the deadline on the wire, and streaming. Teams that migrate for speed with small payloads and pooled connections get very little.
- **"proto3 encodes default values."** It omits them: an all-zero message is **0 bytes**. "Absent" and "zero" are indistinguishable without `optional`.
- **"Field names matter on the wire."** Only numbers do. Renaming is free; renumbering is silent corruption.
- **"A gRPC call's status is its HTTP status."** The HTTP response is `200` even for failures; `grpc-status` arrives in trailers. Anything counting HTTP codes will report success during an outage.
- **"The server knows why the client left."** Measured: `ctx.Err()` is `context.Canceled` for both a cancellation and a deadline expiry, even when the propagated deadline had already passed.
- **"Streaming is for performance."** It is for sequences. It also pins a client to one backend, moves errors into the middle of a response, and makes flow control your problem.
- **"grpc-go recovers panics like `net/http` does."** It does not. One unrecovered panic takes the process and every in-flight stream with it.
- **"An L4 load balancer works for gRPC."** It pins each client to one backend for the connection's life; new backends get no traffic until clients reconnect.

## Interview perspective

gRPC questions separate people who have configured it from people who have called it. The highest-signal things to volunteer: that the deadline travels as a header and is therefore the one timeout that actually reaches the server; that the status is in trailers, which is why `200`-counting dashboards lie; and that a long-lived multiplexed connection breaks L4 load balancing, with client-side balancing or an L7 proxy as the fix. Field numbers being the identity — and renumbering being a silent corruption — is a good, checkable detail. Expect "when would you *not* use gRPC", where a strong answer names browsers, third-party callers, debuggability and existing HTTP infrastructure without being defensive, and "how do you handle a retry on `DeadlineExceeded`", where the answer is that the effect may have happened, so idempotency keys rather than optimism.

## Solution to the prediction

(1) The same data as JSON is **71 bytes against 17 — 4.2×**. A message with every field at its zero value encodes to **0 bytes**, because proto3 omits zero values rather than encoding them.

(2) `POST /orderpb.Orders/Get`, `content-type: application/grpc`, plus `te: trailers`; the HTTP status is **always 200** and the real status arrives in a **trailer** (`grpc-status`). The deadline travels as the **`grpc-timeout` header**, in microseconds (`2497939u` for a 2.5 s budget).

(3) The server's `ctx.Err()` is **`context.Canceled`**, not `DeadlineExceeded`, even though its propagated deadline had passed 1 ms earlier — the client's `RST_STREAM` wins the race. The client, correctly, sees `DeadlineExceeded`.

(4) **84×** — 336 µs per sequential unary call against 4 µs per streamed message, over the same connection. All of it is per-call stream setup, headers, trailers and round trips.

## Summary

- A gRPC call is an HTTP/2 `POST` to `/package.Service/Method`, with length-prefixed message frames, `content-type: application/grpc`, the deadline in `grpc-timeout`, and the status in **trailers** — so HTTP `200` says nothing about success.
- Protobuf carries no field names: numbers are the identity, 1–15 cost one tag byte and 16+ cost two, and zero values are omitted entirely (all-zero message = 0 bytes). Renaming is free; renumbering is silent corruption.
- Deadlines propagate (750 ms arrived as 748 ms), and a client without one leaves the server unable to bound anything. But the server sees `Canceled` for both cancellation and deadline expiry, so account for cancellations separately and compare `ctx.Deadline()` yourself if the distinction matters.
- Streams are 84× cheaper per message than sequential unary calls on the same connection — all per-call overhead. Use them for sequences, and accept that they pin clients to a backend and move errors mid-response.
- Configure what is wrong by default: keepalive on both ends (agreeing), explicit send and receive size limits, and client-side or L7 load balancing because L4 pins a multiplexed connection.
- grpc-go does not recover panics: a recovery interceptor is mandatory. Log `status.Code(err)`, not `err != nil`, or cancellations inflate your error rate.
- Choose gRPC for the schema, generated clients, deadline propagation and streaming. Choose HTTP/JSON for browsers, third parties, debuggability and existing infrastructure. Do not choose either for performance without a measurement.

## Further reading

- [Protocol Buffers Encoding](https://protobuf.dev/programming-guides/encoding/) — Google (docs). The wire format in full, including packed repeated fields and why field numbers 1–15 are special; short enough to read in one sitting.
- [gRPC over HTTP/2](https://github.com/grpc/grpc/blob/master/doc/PROTOCOL-HTTP2.md) (`doc/PROTOCOL-HTTP2.md`) — gRPC (docs). The exact mapping this chapter measured: path, headers, framing, trailers, and `grpc-timeout`'s encoding.
- [`grpc-go`: `internal/transport/http2_client.go`](https://github.com/grpc/grpc-go/blob/v1.84.0/internal/transport/http2_client.go) — the gRPC source (source). Where the deadline becomes a header and where cancellation becomes `RST_STREAM`, which is the mechanism behind the server seeing `Canceled`.
- [gRPC Load Balancing](https://grpc.io/blog/grpc-load-balancing/) — gRPC blog (blog). Why L4 balancing fails for long-lived multiplexed connections, and what the resolver and balancer plug-in points actually do.
