---
title: "The log collector hung, and so did the shop"
sidebar_label: Structured logging
description: "A log line is a write into a pipe, and a pipe can be full. What to put into a log line, how to throw most lines away and still count correctly, why IDs are the expensive part, and how a card number gets past a type that hides itself."
---

# The log collector hung, and so did the shop

*This story is constructed. The numbers are measured below.*

A shop with 1,000 requests per second. The database is fine, the CPU is at 20%, and suddenly nobody can buy anything any more. After two seconds, everything is back. It happens again an hour later, and then again.

The cause isn't in the shop. The program that collects the logs on this machine was overloaded and stopped reading for two seconds. All requests waited for the same thing: to be allowed to write "request complete".

:::tip[Predict first]
A Go service writes one JSON line per request to stdout, which is a pipe. The reader of the pipe hangs for two seconds. What does a request notice? Second question: a type `Card` has a method `LogValue()` that returns `[card]`. In which of these cases does the number still appear in the log: `"card", c` · `"order", order` with the card inside · `fmt.Sprintf("%+v", order)` · an error text that contains it?
:::

## Writing a line can block

In a container, stdout is usually a pipe, and at the other end somebody reads: the container runtime, then an agent, then the network. A pipe has a buffer of 64 KiB on Linux (**[Implementation detail]**). If the reader stops, the buffer fills up, and then **`write` blocks**. `slog`'s handlers write under a mutex, so a single blocked write stops all goroutines that want to log.

`sloglab` lets the reader hang for two seconds:

| | Slowest request | Requests over 100 ms | Lines lost |
|---|---:|---:|---:|
| Write directly | **1,755 ms** | **1,527** of 4,000 | 0 |
| A buffer of 1,000 lines, then drop | 1 ms | 0 | **554** |

With about 330 bytes per line, the pipe is full after 200 lines, so after 0.2 seconds. Then everything stands still until the reader is back.

You can't have both: no waiting *and* no loss. The decision depends on what the line is worth:

- **Diagnostic logs**: rather lose than block. Count what was lost, and export the counter. Without it, the gap in the log looks like silence.
- **An audit trail** (who has changed the permissions?): not a log at all, but data. It belongs into the database, in the same transaction ([Module 14](../14-messaging/10-outbox-and-cdc.md)). Whoever writes it into stdout has decided to lose it.

Docker offers the same choice from the outside: with `mode=non-blocking`, a ring buffer (1 MB by default) stands between container and driver, and when it's full, messages are dropped. The default is blocking. The [documentation](https://docs.docker.com/engine/logging/configure/) says itself: "Applications are likely to fail in unexpected ways when STDERR or STDOUT streams block."

One disadvantage of a buffer inside the program: if the process crashes, its last lines are in the buffer, and those are the ones you want most. So write what comes from a panic directly and synchronously.

## What belongs in a line

[Module 06](../06-go-production/11-observability-baseline.md) covers how `slog` is used without allocations, and [Chapter 1](./01-questions-nobody-prepared.md) why one wide event per request beats nine small ones. What's left is the agreement on names, the **schema**. Without it, structured logs are only unstructured text with quotation marks.

| Group | Fields | Why |
|---|---|---|
| Where from | `service`, `version`, `instance`, `region` | is it one instance? One version? |
| Which request | `trace_id`, `span_id`, `request_id` | follow it through all services |
| What | `route` (the template!), `method`, `outcome`, `status`, `ms` | count and compare |
| For whom | `customer_id`, `plan`, `client` | who's affected? |
| Under which circumstances | feature flags, `cache`, `retries`, `db_queries` | what do the failures have in common? |

The constant text `msg` should really be constant: `"charge failed"`, and not `"charge failed for order 4711 after 3 attempts"`. The order and the attempts are fields. A constant text can be counted. A variable one is different each time.

**Correlation** is the most important field. The ID has to travel with the request: in the HTTP header `traceparent`, in the message header, and in the `context`. [Chapter 5](./05-tracing.md) shows where it gets lost. Also give it to the customer in the error page. "Error 7f3a…" on the phone saves the search by time and name.

### Levels that mean something

A level is an instruction to a reader, not a mood:

| Level | Means | Example |
|---|---|---|
| ERROR | somebody has to look at it, not necessarily now | the order was charged, but not stored |
| WARN | was handled. If it becomes more frequent, look at it | second attempt succeeded |
| INFO | the record of normal work | one line per request |
| DEBUG | only while searching | can be switched on without a deployment |

The check: go through all lines with ERROR from yesterday. For each, ask what somebody did because of it. If the answer is "nothing", it wasn't an ERROR. "Card declined" is an answer of the bank, and not an error of the service. If it's logged as an ERROR, real errors drown in it.

In Go, the level can be changed while the program is running: `slog.LevelVar` is safe for concurrent use. Connect it with an internal endpoint, and make it fall back to INFO after ten minutes.

## Throwing away without lying

A database is down for a minute, and 60,000 requests report the same: `database: connection refused`. In between, five other messages occur one to five times. What do you keep?

| Method | Lines written | Rare messages seen | Estimate for the frequent one |
|---|---:|---:|---:|
| Everything | 60,015 | 5 of 5 | 60,000 |
| Each line with 1% | 594 | **0 of 5** | 59,400 |
| Per message and second: the first 5, then 1% | 902 | **5 of 5** | 59,000 |

Uniform sampling loses precisely what is rare, and so probably what's interesting. **Sampling per key** solves it: the first few of each kind always get through, and only the repetitions are thinned out. This only works with constant messages, because the message is the key.

For the number to be right afterwards, a line has to say *how many it stands for*: `"sample_weight": 100`. Then you add up the weights instead of counting the lines. Without this field, a dashboard of log lines shows an error rate that depends on the sampling.

What must not be sampled at all: a line that belongs to a kept trace. Decide by trace ID, the same in all services, and not by chance per line ([Chapter 6](./06-sampling.md)).

## What a line weighs

100,000 requests, each time the same event, written in four ways:

| | Raw | After gzip |
|---|---:|---:|
| Text, 4 fields | 105 bytes | 2 bytes |
| JSON, 4 fields | 131 bytes | 7 bytes |
| JSON, 4 fields and the two IDs | 206 bytes | **37 bytes** |
| JSON, one wide event with 20 fields | 478 bytes | 53 bytes |

The generated lines are more uniform than real ones, so don't take the first two rows too seriously. The comparison is what counts:

- **Field names cost almost nothing after compression.** They're the same in each line.
- **IDs are what's expensive.** A trace ID has 16 random bytes and a span ID 8. No algorithm can compress randomness, and these 24 bytes are most of the 37.
- **16 more fields cost 16 bytes more on the disk.** So the wide event is cheap where it's *stored*. Where you pay for *received* bytes, it isn't: there, the 478 count ([Chapter 10](./10-observability-at-scale.md)).

## What must never be in it

Logs are copied: to the collector, to the provider, into a ticket, into a chat. What's in there once can't be deleted any more. In the EU, a customer's request for deletion applies to logs too.

Never: passwords, tokens, session cookies, card numbers, whole request bodies. Only as an ID: names, email addresses, IP addresses if you don't need them.

In Go, a type can protect itself. `slog` calls `LogValue()` if a value has this method:

```go
type card string

func (card) LogValue() slog.Value { return slog.StringValue("[card]") }
```

It looks good and is full of holes. `sloglab` tries five ways:

| Call | Only `LogValue` | Also `MarshalJSON` and `Format` |
|---|---|---|
| `"card", c` | hidden | hidden |
| `"order", order` (the card is a field) | **visible** | hidden |
| `fmt.Sprintf("%+v", order)` | **visible** | hidden |
| `"err", fmt.Errorf("card %v declined", c)` | **visible** | hidden |
| `"err", err` from an `http.Get` with a token in the URL | **visible** | **visible** |

`slog` asks only the outermost value. For a struct, the JSON handler calls `encoding/json`, and that doesn't know `LogValue`. So a type with a secret needs all three methods:

```go
func (safeCard) LogValue() slog.Value         { return slog.StringValue("[card]") }
func (safeCard) MarshalJSON() ([]byte, error) { return json.Marshal("[card]") }
func (safeCard) Format(s fmt.State, _ rune)   { io.WriteString(s, "[card]") }
```

Be careful with `MarshalJSON`: now the type can't be sent to the bank as JSON either. Convert it there explicitly. That's good, because the one place where the number leaves the program is then visible in the code.

The last row can't be solved with a type. `*url.Error` contains the whole URL, and it removes a password from it, but not a token in the query. So secrets don't belong in URLs, but in headers.

As a second line of defence, let the collector search for patterns (card numbers, `Bearer …`). It's an alarm, not a protection: it finds what somebody forgot, and tells you which service has to be repaired.

## What breaks this design?

- **The logger is asynchronous, and nobody counts the losses.** During an incident, lines are missing at the busiest moment, and everybody concludes that nothing happened.
- **A line is longer than expected.** Docker's drivers split lines above 16 KB (**[Implementation detail]**). Then the JSON is in two pieces, and neither can be read. Limit the length of each field.
- **A field changes its type.** `"status": 200` in one service and `"status": "ok"` in another. Many stores decide the type at the first line, and reject the others.
- **User input in the text.** With a line put together by hand (`log.Printf`), a line break in the user name can invent a whole log line. The handlers of `slog` escape it.
- **Clocks.** The lines of three machines, sorted by time, aren't in the right order ([Module 11](../11-distributed-foundations/03-time.md)). For the order of cause and effect, you need the trace.

## Experiment

```bash
cd projects/labs
go run ./15-observability/sloglab      # 10 seconds, no server needed
```

1. Predict what happens in the first part if the buffer has 3,000 lines instead of 1,000. Then what if the reader hangs for 20 seconds?
2. Write a sixth attempt that gets the number past `safeCard`. (There is one: think of what `[]byte` and `string(…)` do.)
3. Let 1% of all lines be 20 KB long. How does the first table change?

## Exercises

1. **Code review.** Name the problem of each line:
   - `log.Error("card declined", "order", id)`
   - `log.Info("user " + name + " logged in")`
   - `log.Info("request", "headers", r.Header)`
   - `log.Warn("retrying", "err", err)` in a loop with 10 attempts, on 200 instances, during an outage
2. **Design.** The marketing department wants to calculate the turnover from the logs. Give three reasons against it, and say where the number should come from.
3. **Calculation.** 3,000 requests per second, 4 services per request, one line of 500 bytes each. How much is it per day, raw? With 10:1 compression and 14 days, how much storage? How much remains if you keep all failures (0.5%) and 5% of the rest?
4. **Failure injection.** Run a service of yours with `docker run … | (sleep 5; cat)` and load it. How long until the first request waits?

## Common misconceptions

- **"Logging is asynchronous."** Not by default, neither in Go nor in Docker.
- **"The more we log, the more we know."** Nine lines without a common ID are nine riddles.
- **"JSON is too large."** After compression, the names cost almost nothing. The IDs do.
- **"We mask card numbers in the logger."** Only on the paths that you thought of.

## Interview perspective

"How would you design logging for a large system?" The weak answer names a product. A strong one starts with the record: one event per request and service, with an agreed schema and the trace ID, and says what doesn't belong in it. Then come the two decisions that show experience: what happens if the collector stops (drop and count, or block?), and what is thrown away (never errors, never the first of a kind, and with a weight, so that numbers remain correct). If you're asked about costs, calculate: requests × services × bytes. That's better than any opinion about formats.

## Solution to the prediction

For 0.2 seconds, a request notices nothing. Then the pipe is full, and all requests wait until the reader is back: up to 1.75 seconds. The number appears in the last three cases. `LogValue` only helps if the value is passed directly.

## Summary

A log line is a synchronous write into a pipe that somebody else has to empty. If they stop, your service stops as well, unless you decide to drop lines and to count them. Agree on a schema with constant messages and a trace ID in every line, and use ERROR only for what somebody will look at. Thin out per message, not uniformly, and write down how many lines each one stands for. After compression, names are cheap and IDs are expensive. And a type that hides itself from `slog` still shows itself to `fmt` and `encoding/json`: give it all three methods, and keep secrets out of URLs.

## Further reading

- [Structured logging with slog](https://go.dev/blog/slog) — Jonathan Amsterdam, Go team (type: blog). The design of the package and its performance.
- [Configure logging drivers](https://docs.docker.com/engine/logging/configure/) — Docker (type: documentation). The two delivery modes and their defaults.
- [`log/slog`](https://pkg.go.dev/log/slog) — Go (type: documentation). `LogValuer`, `LevelVar`, and how to write a handler.
