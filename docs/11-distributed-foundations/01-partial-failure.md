---
title: "The call failed, and the money is gone"
sidebar_label: Partial failure
description: "What changes when a call leaves the process: seven endings behind three error messages, a third result called unknown, a client library that repeats requests without asking, the fallacies as constraints, and why coordination follows from all this."
---

# The call failed, and the money is gone

A customer presses "Pay". After a few seconds, the page says: "Something went wrong, please try again." The customer tries again, and this time it works. On the bank statement, there are two payments.

Nobody wrote a wrong line of code here. The app called the payment service, got an error, and reported an error. The mistake is one level deeper: the code has two results, success and failure, and the world has three.

:::tip[Predict first]
A client calls a payment service over HTTP and waits for 300 ms. The call can break in seven places: nobody listens, the request is lost, the server dies before or after it has charged, the answer is lost, or the server is slow. How many *different* errors does the client see? Which of them prove that no money was moved? And if your Go code calls `client.Do` once, how often can the server execute the request?
:::

## Seven endings, three errors

`unknownlab` really breaks the connection in each of these places:

| What really happened | What the client sees | Charged by then | A second later |
|---|---|---:|---:|
| Everything works | `200 OK` | 1 | 1 |
| Nobody listens | `ECONNREFUSED` | 0 | 0 |
| The request is lost on the way | `DeadlineExceeded` | 0 | 0 |
| The server dies before it charges | `io.EOF` | **0** | 0 |
| The server dies after it has charged | `io.EOF` | **1** | 1 |
| It has charged, and the answer is lost | `DeadlineExceeded` | **1** | 1 |
| It is slow, and charges later | `DeadlineExceeded` | **0** | **1** |

Look at the two `io.EOF` lines. It is the same error, byte for byte, with opposite meanings. The three timeouts are worse. In the last one, even a careful check at the moment of the error ("has it been charged?") gives the answer no, and a second later the answer is yes.

Only `ECONNREFUSED` proves something. There was never a connection, so there was never a request. (That holds for a single attempt. [Below](#your-library-repeats-too), you'll see a case in which even this one is worthless.) All others mean the same: **you don't know**.

```mermaid
sequenceDiagram
    participant C as Client
    participant S as Payment service
    Note over C,S: Lost request
    C--xS: charge 100
    Note over C: timeout
    Note over C,S: Lost answer
    C->>S: charge 100
    Note over S: 100 are charged
    S--xC: 200 OK
    Note over C: timeout
```

For the client, the two halves of this picture are identical. No longer timeout, better error handling or smarter library can separate them, because the missing information never arrived.

## A third result

This is called **partial failure**: one part of the system fails, and the rest continues without knowing it. Inside one process, this doesn't exist. If the process dies, caller and callee die together, and nobody is left to draw a wrong conclusion.

| | Call in the process | Call to another machine |
|---|---|---|
| Possible results | returned, or everything is dead | done, not done, **unknown** |
| Time | nanoseconds | half a millisecond nearby, and no upper limit |
| Repeat it? | never necessary | necessary, and it may execute twice |
| Shared clock, shared memory | yes | no |
| Who notices a crash? | nobody has to | the others, after a while, perhaps wrongly |

So write the third result into your code. This function is from the lab, and it is careful in one direction: whatever it can't prove is unknown.

```go
// outcomeOf says what a caller may conclude about the effect of a request.
// sent is true as soon as any attempt has left this process.
func outcomeOf(resp *http.Response, err error, sent bool) outcome {
	if err != nil {
		if !sent {
			return notDone // no server can have seen the request
		}
		return unknown
	}
	switch {
	case resp.StatusCode < 300:
		return done
	case resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout:
		return notDone // refused. The server has to promise that: read its docs
	}
	return unknown // 500, 502, 504: somebody on the way has failed, at any point
}
```

A `502` or `504` from a gateway is only the gateway's own `EOF` or timeout, translated into HTTP. A `500` can come from a line *after* the charge. Therefore they are unknown as well.

What do you do with an unknown result? There are only three honest options:

1. **Repeat**, if the operation can be executed twice without harm. [Chapter 5](./05-delivery-semantics.md) makes operations like that.
2. **Ask** what became of it. That requires a name for the operation, which the client chose *before* the first attempt ([Chapter 6](./06-retries-as-a-protocol.md)).
3. **Tell the truth**: "We are checking your payment." This is a state in your data model, not a text on a page.

"Something went wrong, please try again" is a lie about a fact that you don't know, and it asks a human to do a dangerous retry.

## Your library repeats, too

The second part of the lab calls `client.Do` exactly **once**, on a connection that was used before. The server does its work and hangs up without an answer:

| Request | What the client sees | Executed |
|---|---|---:|
| `GET` | `io.EOF` | **2** |
| `POST` | `io.EOF` | 1 |
| `POST` with an `Idempotency-Key` header | `io.EOF` | **2** |
| `DELETE` | `io.EOF` | 1 |

**[Guaranteed]** The documentation of `net/http.Transport` says so: after a network error on a connection that has already been used, it repeats `GET`, `HEAD`, `OPTIONS` and `TRACE`, and also every request with an `Idempotency-Key` header, if the body can be sent again. There is a good reason for it. A server closes an idle connection at the same moment in which the client sends, and the client can't know whether the request was seen ([Module 03](../03-networking/11-connection-management.md)).

Two consequences are easy to miss. A `GET` that changes something is executed twice sooner or later. And whoever sends the header `Idempotency-Key` to a server that *ignores* it has switched on automatic duplicates.

It gets worse if the server doesn't come back. In the third part of the lab, it does its work, and then the whole process dies. The repetition meets a port on which nobody listens any more:

| Request | What the client sees | Executed |
|---|---|---:|
| `GET` | `ECONNREFUSED` | **1** |
| `POST` | `io.EOF` | 1 |
| `POST` with an `Idempotency-Key` header | `ECONNREFUSED` | **1** |

The money has been moved, and the error says that nobody was there. That's true, but only for the *second* attempt, and `client.Do` doesn't mention the first. So as soon as somebody repeats, the type of an error proves nothing. That is why `outcomeOf` doesn't look at it and asks something else: has *any* attempt left this process? In Go, [`net/http/httptrace`](https://pkg.go.dev/net/http/httptrace) can tell you (`WroteHeaders`).

Look at the whole way between your user and your database: browser, mobile library, CDN, gateway, service mesh, your client, the database driver. Each of them may repeat, and each was configured by someone else.

## It is rare, and it happens every second

Suppose that one call in 10,000 ends without an answer. A system with 2,000 requests per second and 12 internal calls per request has

> 2,000 × 12 / 10,000 = **2.4 unknown results per second**, or 207,360 per day.

If only one in a hundred of these causes a visible error, then customers see about 2,000 of them per day. Nobody will ever reproduce one in a debugger. That is the difference between a bug and a property: you don't fix it, you design with it.

## The fallacies are constraints

In the 1990s, engineers at Sun wrote down eight wrong assumptions that everybody makes. They are usually quoted as a joke. Read them as a list of constraints:

| The assumption | What the design needs instead |
|---|---|
| The network is reliable | a third result, repeatable operations |
| Latency is zero | few round trips, deadlines |
| Bandwidth is infinite | limits for sizes, compression where it pays off |
| The network is secure | encryption and identity between your own services, too |
| Topology doesn't change | discovery, and connections with a limited lifetime |
| There is one administrator | versions that work together, because you can't update everything at once |
| Transport cost is zero | attention to traffic between zones and regions, which is billed |
| The network is homogeneous | tests with the slowest client, not with your laptop |

This module adds a ninth and a tenth: **there is one clock** ([Chapter 3](./03-time.md)), and **everybody sees the same failure** ([Chapter 8](./08-partitions-and-split-brain.md)).

## From there to coordination

In [Module 01](../01-engineering-foundations/06-failure-first.md), twenty instances all wanted to run the same job. Look at this problem again, now as a list of questions that a single process never asks:

| Question | Why it is hard now | Chapter |
|---|---|---|
| Is the current owner still alive? | silence has many causes | [2](./02-failure-models.md), [7](./07-failure-detection-and-membership.md) |
| Has its time expired? | whose time? | [3](./03-time.md) |
| Which of two events was first? | perhaps neither | [4](./04-logical-time.md) |
| Has this already been done? | the one who did it may be dead | [5](./05-delivery-semantics.md), [6](./06-retries-as-a-protocol.md) |
| Do we all agree on the owner? | some of us can't be reached | [8](./08-partitions-and-split-brain.md) |
| What do we answer in the meantime? | right or fast, not always both | [9](./09-cap-and-pacelc.md) |

Coordination is the attempt to answer these questions together. It costs round trips in normal operation and availability in trouble. So the first question is always whether you can *avoid* it: with an operation that may run twice, with one owner per piece of data, or by putting everything into one database transaction. The cheapest distributed system is the one that you didn't build.

## What breaks this design?

- **The third result is lost on the way.** Service A classifies correctly, and service B translates everything into `500`. An unknown result has to stay unknown across all layers.
- **The dependency lies.** Some APIs answer `400` after a part of the work has been done. Only the provider's documentation, or a test, can tell you.
- **Asking costs load exactly when there is trouble.** Limit how often a client may ask.
- **"Unknown" without an end.** Each unknown result needs somebody who resolves it: a job that asks later, and after a day a human. Otherwise the table with the state "being checked" only grows.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/unknownlab      # 10 seconds, real connections
```

Read the first table, cover the first column with your hand, and try to conclude from the error what happened. Then change `slow` to 200 ms: which line changes, and which one doesn't? Finally, give the server its answer *before* it charges. Which line is now wrong in a new way?

## Exercises

1. **Code review.** Take a client from your own code. What does it do after `context.DeadlineExceeded`? After a `502`? Who decides whether to try again?
2. **Estimation.** 300 requests per second, 8 calls each, one in 50,000 without an answer. How many unknown results per day? How many of them concern calls that change something, if that is every fifth one?
3. **Failure injection.** Put a proxy in front of one of your services that throws away one answer in a hundred *after* the work was done. What do you find in the database after an hour?
4. **Design.** Add the state "unknown" to an order. Which transitions are there, who triggers each, and what does the user see?

## Common misconceptions

- **"An error means that it didn't happen."** An error means that nobody confirmed it.
- **"TCP is reliable, so this can't happen."** TCP repeats packets. It can't tell you whether the application on the other side has processed them.
- **"We only have a few services."** One client and one server are enough for every line of the first table.
- **"A longer timeout helps."** It changes how often the result is unknown, not what it means.

## Interview perspective

"What happens if this call times out?" is a question about this chapter. Weak answers say "we retry". Good ones first ask whether the operation may run twice. Strong ones draw the lost request and the lost answer next to each other, say that the client can't distinguish them, and then name the three options: repeat safely, ask, or tell the user the truth. Mention that proxies and libraries repeat as well.

## Solution to the prediction

There are **three** different errors for six failures: `ECONNREFUSED`, `io.EOF` and `DeadlineExceeded`. **Only the first** proves that nothing was charged, and only if there was a single attempt: if the library repeats the request and the server is gone by then, you see `ECONNREFUSED` *after* a charge.

One `client.Do` can execute the request **twice** if the connection was used before and the request is a `GET` or carries an `Idempotency-Key`. Proxies on the way can add more.

## Summary

As soon as a call leaves the process, it has three results: done, not done, unknown. Timeouts, broken connections and errors from gateways are all unknown, and no client can improve on that. Put this state into your code and your data model. Then repeat what may be repeated, ask about the rest, and never tell the user something that you don't know. Everything else in this module follows from here.

## Further reading

- [A Note on Distributed Computing](https://www.cc.gatech.edu/classes/AY2010/cs4210_fall/papers/smli_tr-94-29.pdf) — Waldo et al., Sun, 1994 (type: paper). Why a remote call must not look like a local one. Thirty years old, and still correct.
- [`net/http.Transport`](https://pkg.go.dev/net/http#Transport) — Go documentation (type: docs). Read the paragraph on automatic retries.
- [Challenges with distributed systems](https://aws.amazon.com/builders-library/challenges-with-distributed-systems/) — Jacob Gabrielson, Amazon Builders' Library (type: article). The endings of one request, counted, and what this does to testing.
