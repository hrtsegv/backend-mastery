---
title: "The gateway from the article fails at all eight levels"
sidebar_label: "P4.2: Forwarding"
description: "Milestone 2 of the API gateway. What Go's ReverseProxy and Transport do without telling you, why a connection can die in the moment in which you use it, which failed requests may be sent again, and why an honest gateway sometimes has to say: maybe."
---

# The gateway from the article fails at all eight levels

There's a gateway that nearly every article describes. It's written in an evening: `httputil.ReverseProxy`, a loop that finds the route, a call that checks the token, a line in the log. In a browser, it works perfectly.

The test bench contains one like that, in `gatetest/simple_test.go`. It isn't built badly on purpose. It even removes `X-Customer` and writes request IDs. Here's what the bench says, in the first run of each level:

| Level | The first complaint |
|---|---|
| `forward` | the service got `Accept-Encoding: gzip`, which the customer hasn't sent |
| `readers` | this has to be refused with 400. The answer is 200 |
| `identity` | the service got `Accept-Encoding: gzip` … |
| `faults` | the same |
| `limits` | a customer waits, and never gets an answer |
| `changes`, `stopping` | the same as `forward` |
| `everything` | `Shutdown` doesn't come back |

If you repair the first complaint, the next one appears behind it: a path that arrives differently, half of a query that's missing, an answer without its ID, a connection to a service that isn't in the table any more.

None of these are bugs in Go. They're decisions that a library makes for *most* programs. A gateway isn't most programs.

:::tip[Predict first]
A service answers a `POST` for an order by closing the connection, without a single byte. (a) Was the order carried out? (b) Your gateway has kept a connection open for a while, and nobody used it. Can the same thing happen although the service is healthy and nobody has restarted it? (c) The customer has sent `/caf%c3%a9?a;b`. What does a service behind `ReverseProxy` get?
:::

## What the library does without telling you

The bench finds the first four and the last one. The other two only show up in your logs and your graphs. **[Implementation detail, Go 1.26]**

| What happens | Because | What you do |
|---|---|---|
| `?a;b` disappears | parsers disagree about `;`, so `Rewrite` starts with a cleaned query | set `Out.URL.RawQuery` from `In` |
| `a%3Bb` arrives as `a;b` | you've cut the prefix off `Path`, and `RawPath` doesn't fit any more | cut both |
| answers arrive unpacked | `Transport` asks for gzip by itself, and unpacks | `DisableCompression: true` |
| your `X-Request-Id` is gone | the service has sent a `103` before its answer, and then all headers are cleared | set your headers in `ModifyResponse` |
| `User-Agent: Go-http-client` | `Transport` fills in an empty one | `ReverseProxy` prevents it. Without it, you have to |
| 48 of 50 connections are closed again | `MaxIdleConnsPerHost` is 2 | [Module 3](../03-networking/11-connection-management.md) |
| a dead address blocks for two minutes | there's no limit for connecting, unless you write one | a limit in `DialContext` |

And one that's dangerous. Older examples use the field `Director` instead of `Rewrite`. There, the headers that are named in `Connection` are removed *after* your function. So a customer sends `Connection: X-Customer`, and the proxy obediently deletes the header with which you tell the service who's asking. `Rewrite` does it in the right order, and `Director` is deprecated since Go 1.26.

:::warning[What was read isn't what was sent]
`r.URL.Path` is decoded. `/a%2fb` and `/a/b` look the same there. Decide by `r.RequestURI` or `EscapedPath()`, and forward what you've decided about. A gateway that checks one text and sends another one has [two parsers](../19-security/10-two-parsers.md), and both are its own.
:::

## The last moment of a connection

Now (b). A connection that nobody uses doesn't stay open for ever. One of the two sides closes it. For a service with Node.js, that's [after 5 seconds](https://nodejs.org/docs/latest/api/http.html#serverkeepalivetimeout), plus a small reserve.

Suppose the service closes. Its message needs time to arrive. If the gateway sends a request in exactly this time, the request meets a closed door:

```mermaid
sequenceDiagram
  participant G as gateway
  participant S as service
  Note over G,S: nobody has used this connection for 5 s
  S->>G: I'm closing (on its way)
  G->>S: POST /orders (on its way)
  S--xG: this connection doesn't exist any more
  Note over G: was the order carried out?
```

[RFC 9112](https://www.rfc-editor.org/rfc/rfc9112#section-9.5) describes this case in a few words: for the server, the connection was idle. For the client, a request was in progress.

`oncelab` does it with real HTTP. The service closes after 200 ms, so that we don't have to wait for days, and the requests come at random times:

| The gateway closes | One way takes | | One error in |
|---|---:|---|---:|
| later than the service | 0.25 ms | `POST` | 300 requests |
| | 1 ms | `POST` | 200 |
| | 5 ms | `POST` | **50** |
| | 5 ms | `GET` | none |
| **earlier than the service** | 5 ms | `POST` | **none** |

*(Go 1.26.6, about 8,000 requests per line.)*

Everything was healthy the whole time. No restart, no overload, no bug. In a real system, these are the "one in 10,000 with 502, and we don't know why". They come more often at night, when connections rest for longer.

**Why does `GET` have no errors?** Because `Transport` repeats it, silently. It does that if the connection was used before *and* the request has no body and a harmless method. `GET`, `HEAD`, `OPTIONS` and `TRACE` are harmless. And so is everything with a header `Idempotency-Key`, a `POST` too. **[Implementation detail, Go 1.26]**

That's sensible, and still a problem for you. You have a rule, "at most two attempts", and somebody below you doesn't count. If you repeat as well, there are three. You switch it off by giving the `Transport` a body that it can't read twice, even an empty one.

**The repair costs one line.** Whoever *sends* requests has to close first. Then nobody can write into a connection that the other side has just given up:

> The gateway's limit for idle connections is smaller than the smallest one of all services, by more than one way takes.

With 195 ms instead of 150 ms, and 5 ms for the way, there's still one error in 100 requests. "Slightly smaller" isn't enough.

The same rule holds one level further out: the load balancer in front of the gateway is *its* customer. So your limit towards the outside has to be larger than the load balancer's.

## May I send it again?

Now (a): nobody knows. The connection can have died before the work or after it, and from the outside, both look exactly the same. That's [Module 11](../11-distributed-foundations/01-partial-failure.md), and no gateway can change it.

What it can choose is a rule. `oncelab` counts a million requests, 80% of which only read. 1% of all attempts find nobody at the other end, 0.5% die before the work, 0.5% after it:

| The gateway repeats | Errors | … of these done | Done twice |
|---|---:|---:|---:|
| never | 20,035 | 1,006 | 0 |
| if nothing was sent | 10,243 | 1,010 | 0 |
| **… and what only reads** | **2,338** | **993** | **0** |
| everything | 390 | 40 | **933** |
| everything, and the service knows the key | 390 | 40 | 0 |

*("Done" means that an order was carried out. "Errors … done": the customer hears "failed", and it's not true.)*

Line 3 is the specification. It removes nearly nine of ten errors and never makes anything worse. Line 4 looks better and has charged 933 customers twice. That's the reason for the sentence in [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110#section-9.2.2): a proxy *must not* repeat a method that isn't idempotent. **[Guaranteed]** for everybody who follows it, and [NGINX does](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_next_upstream) since 1.9.13.

Line 5 is the best one, but it isn't yours. It needs [a key and a service that remembers it](../11-distributed-foundations/06-retries-as-a-protocol.md#line-5-the-key). A gateway can't see whether the service does.

**Look at the second column.** With line 3, 2,338 customers get an error, and for 993 of them, the order exists. If the answer only says "502", all of them will click again.

So say what you know. If no byte has reached a service, `X-Gateway-Sent: no`, and the app may repeat it without asking. Otherwise `maybe`, and the app [asks for the result](../11-distributed-foundations/06-retries-as-a-protocol.md#line-6-the-third-answer) first. It's one header, and it turns 2,338 riddles into two clear cases.

### When was something sent?

`RoundTrip` returns an error, and doesn't tell you. `httptrace` does:

```go
trace := &httptrace.ClientTrace{
    GotConn: func(httptrace.GotConnInfo) { sent.Add(1) },
}
```

`GotConn` comes *before* the first byte. So you'll sometimes say `maybe` although nothing was sent. That's the right direction for a mistake: a wrong `maybe` costs a question, a wrong `no` costs money.

## When the answer breaks off in the middle

The service has sent `200` and half of the body. Then it's gone. The status is already with the customer, and you can't take it back. There are two ways to go on:

- End the answer normally. The customer gets half of an invoice, with a `200`, and everything looks complete.
- Break off *your* connection as well. The customer sees `unexpected EOF`.

It has to be the second one. `ReverseProxy` does it, with a `panic(http.ErrAbortHandler)` that `net/http` catches. **[Implementation detail]** You break it if you catch all panics yourself, or if you read the answer completely before you pass it on and "forget" the error. One of the 34 planted errors is exactly that.

Don't forget your log: this request needs its line too, even if a panic passes by. Use `defer`.

## Time limits have neighbours

Each limit is easy. Difficult is that each one has a neighbour:

| This | has to be | than this | Otherwise |
|---|---|---|---|
| gateway closes idle connections | earlier | service does | an error in 50 to 10,000 requests |
| load balancer in front closes | earlier | the gateway does | the same, one level further out |
| limit for connecting | much smaller | `Timeout` of the route | one dead instance uses up all the time |
| `Timeout` of the route | smaller | the patience of the app | the app is gone, and the service is still working |
| all attempts together | equal | `Timeout` | twice the time, exactly when everything is slow |
| `Shutdown` waits | longer | the largest `Timeout` | every deployment breaks off requests |

This is your page with the shared numbers. Write next to each line who owns the other number. For the first one, it's 40 teams.

## Milestone 2: `forward`, `readers`, `faults`

1. **Decide first, then act.** `decide(table, request) → (route, status)` is a function without network, clock and log. You'll need it again in [Chapter 10](./10-gateway-changes.md).
2. **`forward`.** Go through the table above. Then compare, byte for byte, what the service got.
3. **`readers`.** Most of the 29 messages are already refused by `net/http`. The paths aren't. Compare with `cleanPath` in `truth.go`.
4. **`faults`, first without repeating.** Every failure gets the right status and an honest `X-Gateway-Sent`. The bench will complain that a `GET` could have been saved. That's the moment to go on.
5. **Then the next instance, then the second attempt.** One trap: `RoundTrip` *closes* the body, even if it couldn't connect. If you want to use it for the next instance, wrap it so that `Close` does nothing.
6. **The customer leaves.** Use the context of the request for everything that you start. A `context.Background()` in the wrong place, and the service works for people who've gone home.

If a failure in `faults` puzzles you, look at the plan in the first line of the message. `done-leave/once` means: the service carries it out, closes without an answer, and behaves normally the next time.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/oncelab   # 25 s
```

1. In the last line of the first table, let the gateway close after 195 ms instead of 150 ms. Predict the number of errors: the service closes after 200 ms, one way takes 5 ms.
2. Give each request in `play` a header `Idempotency-Key`. Predict the first three lines. Who has done that, and does your service know about it?
3. In `rules`, allow three attempts instead of two. Predict the two numbers in the line "everything". Which one gets better, and which one worse?

## Exercises

1. **Calculation.** A service closes after 60 s. The gateway closes after 90 s. One way takes 0.5 ms. Requests come on 100 connections, with random pauses of 30 s on average. How many errors per day are there, roughly?
2. **Debugging.** A team says: "Since the gateway got a second attempt for `GET`, our reports are created twice." What do you ask first?
3. **Decision.** An app sends `POST /search` with a large body. It only reads. Do you add a field `Repeatable` to the route? Who may set it, and what does [check 3](../20-system-design/21-api-gateway.md#twelve-wrong-changes-and-four-checks) show if somebody sets it wrongly?
4. **Reasoning.** Why does the specification forbid a second attempt after the time is over, even for a `GET` and even with time to spare on the customer's side?

<details>
<summary>Solutions</summary>

1. An error needs a pause between 59.9995 s and 60.0005 s, a window
   of 1 ms (one way on each side). With random pauses of 30 s on
   average, a pause falls into it with a probability of
   e^(−60/30) × 1 ms / 30 s = 0.135 × 0.000033 = 4.5 in a million.
   100 connections make about 288,000 requests per day. That's
   **about 1.3 errors per day.** Nobody will ever find it by looking
   for it. (`POST` only: `GET`s are repeated silently.)
2. "Does your `GET` create something?" It does. The gateway was
   allowed to repeat it, and a browser that loads the page again
   does it too. The repair is a `POST`. Until then, a field for this
   route that forbids repeating is honest help, with an end date.
3. It's reasonable, and it's a promise by the *team*, so they set it
   and nobody else. Check 3 shows nothing: the decision for each
   request stays the same, only the behaviour after a failure
   changes. So `tablecheck` should list such fields separately, and
   a second person looks at them.
4. The service didn't fail, it's slow. It's probably still working on
   the first attempt. A second one doubles its load exactly when it
   has too much ([Module 6](../06-go-production/10-client-resilience.md)).

</details>

## What breaks this design?

- **A service that closes after 1 second.** Then the gateway would have to close after 0.9 s, and keeps hardly any connections. Better: a minimum in the contract with the teams, and a check that measures it.
- **HTTP/2 to the services.** All requests share one connection. If it breaks, 100 customers get a `maybe` at once.
- **Large bodies.** What you've passed on, you can't send again. Keeping it costs memory. So a 2 GB upload has one attempt.
- **Repeats at three levels.** The app three times, the gateway twice, the service three times: 18 ([Module 17](../17-reliability/04-timeouts-across-the-graph.md)).

## Common misconceptions

- **"No answer means that nothing happened."** In the model above, the work was done in half of the connections that broke. The table shows 993 of 2,338.
- **"502 means that the service is broken."** It may be a healthy service and a connection that has rested for too long.
- **"The library handles retries."** It handles some of them, without telling you, and only when it thinks that they're harmless.
- **"`PUT` is safe to repeat."** If nobody else writes in between. Otherwise the second attempt overwrites their change.

## Interview perspective

"What does a gateway do if the service closes the connection?" Weak answers say "retry". Good ones ask three things: which method, was something sent, how much time is left. Very good ones add the case with the idle connection, because it explains the 502s that everybody has seen and nobody has found: "Whoever sends has to close first." And then the honest rest: for a `POST`, I don't repeat, and I tell the customer that I don't know.

## Solution to the prediction

(a) **Nobody knows.** It could have died before or after the work. (b) **Yes**, if the service closes idle connections before the gateway does. With 5 ms for one way, it was one request in 50 in the lab. (c) With the usual settings, `/caf%c3%a9` without a question. `a;b` is thrown away.

## Summary

- `ReverseProxy` is a good start, and it makes seven decisions for you that a gateway has to make itself.
- Whoever sends requests has to close idle connections first, with a margin. It's one line, and it removes errors that nobody can explain.
- Repeat what never left, and what only reads. Everything else gets an honest `maybe`.
- `Transport` repeats too. Make sure that somebody counts.
- An answer that breaks off has to *look* broken.

## Further reading

- [RFC 9112, section 9: Connection Management](https://www.rfc-editor.org/rfc/rfc9112#section-9) (type: specification). Six pages about everything that this chapter had to do with. Section 9.3.1 says what a client may repeat.
- [`net/http/transport.go`](https://github.com/golang/go/blob/go1.26.6/src/net/http/transport.go) (type: source code). Search for `shouldRetryRequest`. 45 lines, half of them comments, and each one is an old problem.
- [NGINX: `proxy_next_upstream`](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_next_upstream) (type: documentation). The same decision as a line of configuration. Look at what `non_idempotent` allows.
