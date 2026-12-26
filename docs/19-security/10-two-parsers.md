---
title: "One request went in, and two came out"
sidebar_label: Two parsers, one message
description: "If two programs read the same bytes differently, an attacker lives in between. Eight HTTP messages against real servers in Go, Node and Python, six JSON documents against five readers, seven paths against a rule in front: with the disagreements marked, and with what to do about them."
---

# One request went in, and two came out

*This story is constructed. The servers are real, and are measured below.*

In front, there's an old proxy. It lets nobody reach `/admin`. Behind it, there's a new service, which relies on that.

Somebody sends one request to `/search`. In its body is some text. The proxy counts: 40 bytes, as stated in the header, and sends everything on, over a connection that it shares among all its customers. The service behind it counts differently. For it, the body ended after five bytes. The rest, it thinks, is the beginning of the *next* request. It begins with `GET /admin HTTP/1.1`.

The proxy has seen one request, and the service two. No rule was broken. **The second request has never been seen by the one who checks.**

:::tip[Predict first]
An HTTP message contains both `Content-Length` and `Transfer-Encoding: chunked`, and they contradict each other. What do these servers do: Go's `net/http`, Node's `http`, a simple server in Python? And what do Go, Node and Python make of `{"role":"user","ROLE":"admin"}`, if the program reads the field `role`?
:::

## The gap between two readers

A check is only worth something if it sees the same thing as the one who acts later. In a distributed system, the two are usually different programs: a proxy and a service, a gateway in one language and a backend in another, a signature check and a JSON decoder.

Each program on its own can be right. The hole is in the *difference*. So there's no single line of code that you could repair, and no test of one part that finds it.

## HTTP: where does a request end?

In HTTP/1.1, requests follow one another on the same connection, without a separator. The receiver has to calculate where one ends: by `Content-Length`, or by *chunks* (`Transfer-Encoding: chunked`), whose end is a chunk with length 0. If two programs calculate differently, the rest becomes the next request. That's **request smuggling**.

`parselab` sends eight messages to `/a`, whose body contains the text of a second request to `/admin`. Which requests does each server see?

| Message | Go | Node | Python |
|---|---|---|---|
| `Content-Length` | `/a` | `/a` | `/a` |
| Chunked | `/a` **`/admin`** | `/a` **`/admin`** | `/a` |
| Both | `/a` **`/admin`** | 400 | `/a` |
| `Content-Length` twice, 0 and all | 400 | 400 | `/a` **`/admin`** |
| `Content-Length: +35` | 400 | 400 | `/a` |
| Length, and `xchunked` | 501 | 400 | `/a` |
| Length, and `chunked`, space before the colon | 400 | 400 | `/a` |
| Length, and `chunked` after a bare line feed | `/a` **`/admin`** | 400 | `/a` |

(Go 1.26.6; Node 24.21; Python's `http.server` with a handler that reads `Content-Length`, as nearly everybody writes it.)

The second row is no attack: the body ends with the chunk of length 0, and what follows *is* a second request. Python doesn't know about chunks here. That alone is a difference.

Now read the third row as a pair. If a program that counts like the Python server stands in front, and Go behind it, you have the story. Go does something here that's allowed, only not completely: RFC 9112 lets a server process such a message by the chunks, but says that it **must close the connection afterwards**, exactly because of this attack. In the experiment, Go kept it open **[Implementation detail: Go 1.26.6]**.

What helps?

- **Refuse everything that's ambiguous**, in front. Node does it: 400. Many proxies have a switch for it. RFC 9112 says that a proxy has to remove `Content-Length` if both are present.
- **HTTP/2 to the back as well.** There, each piece has its length in front, and there's only one way to count. Careful with proxies that speak HTTP/2 in front and *translate* to HTTP/1.1 behind: then the length that was only a remark in HTTP/2 suddenly decides again.
- **Few different programs in a row.** Each additional one is a new pair.
- **The back mustn't rely on the front.** `/admin` checks for itself who's asking. Then a smuggled request is only a request.

## JSON: which value counts?

The gateway reads the JSON and checks the role. It passes on *the same bytes*. The service behind it reads them again, with another library:

| Document | Go | Go, json/v2 | Node | Python |
|---|---|---|---|---|
| `{"role":"user","role":"admin"}` | admin | **error** | admin | admin |
| `{"role":"user","ROLE":"admin"}` | **admin** | user | user | user |
| `"amount":9007199254740993` | …993 | …993 | **…992** | …993 |
| `"amount":1.0` into an integer | error | error | 1 | 1.0 |
| `{"role":"user"}{"role":"admin"}` | error | error | error | error |
| … the same with `json.Decoder` | **user** | | | |

**The second row is a surprise from Go.** `encoding/json` ignores upper and lower case when it assigns fields **[Guaranteed, as documented]**. A check in Node says "user", and the service in Go makes an admin of it. The new `encoding/json/v2`, still an experiment in Go 1.26 (`GOEXPERIMENT=jsonv2`), is strict in both: exact names, and duplicates are an error.

For duplicate names, the standard (RFC 8259) only says that the behavior is unpredictable. Many take the last one, some the first. The third row is an amount that becomes a different one, because JavaScript only has floating-point numbers. The last one: a `Decoder` reads *one* document and leaves the rest. If your handler ignores the rest, then it hasn't seen something that somebody else will see.

**Three rules cover nearly all of it:**

1. **Don't pass on what came in. Pass on what you've checked.** The gateway writes the message again, from its own struct. Then the next one can only read what this one has read.
2. **Whoever checks a signature checks bytes, and then reads exactly these bytes.** Not a version that was read and written again in between.
3. **Be strict at the border:** `DisallowUnknownFields`, then check that nothing follows. Amounts as text or in cents, and not above 2⁵³.

```go
d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
d.DisallowUnknownFields()
if err := d.Decode(&in); err != nil { /* 400 */ }
if _, err := d.Token(); err != io.EOF { /* 400: something follows */ }
```

## Paths: which page is meant?

A rule in front says: "nobody from outside to `/admin`". Behind it is a service. Which paths reach the admin page anyway? The rule is written in four ways, from left to right with more thought:

| Path | Raw text | Decoded | + cleaned | + small letters |
|---|:-:|:-:|:-:|:-:|
| `/admin/users` | · | · | · | · |
| `/%61dmin/users` | **IN** | · | · | · |
| `//admin/users` | **IN** | **IN** | · | · |
| `/shop/../admin/users` | **IN** | **IN** | · | · |
| `/shop/%2e%2e/admin/users` | **IN** | **IN** | · | · |
| `/shop/..%2fadmin/users` | **IN** | **IN** | · | · |
| `/ADMIN/users` | **IN** | **IN** | **IN** | · |

That's for a service that decodes the path, cleans it, and ignores upper and lower case, as some frameworks and file systems do. If Go's `ServeMux` is behind the rule, only *one* of the fields in the whole table is an "IN": `/%61dmin` against the raw text. The mux answers an unclean path with a redirect to the clean one, and this one is seen by the rule again.

So the same rule is safe or full of holes, **depending on what's behind it.** You can't judge it by looking at it. Therefore:

- Say what's *allowed*, not what's forbidden. A path that the front doesn't know doesn't get through.
- Have the front normalize and pass on *the normalized path*. That's rule 1 again.
- In Go, attach the check to the *route*, not to a prefix of the text: `mux.Handle("/admin/", onlyAdmins(adminMux))`. Then the one who decides where the request goes is also the one who checks.

## Whose address is this?

`X-Forwarded-For` is a list. Each proxy adds the address from which it got the request. The client can send something along, and then it's at the front:

| The client sends | Arrives | The first | From the right |
|---|---|---|---|
| nothing | `198.51.100.7, 10.0.0.1` | 198.51.100.7 | 198.51.100.7 |
| `127.0.0.1` | `127.0.0.1, 198.51.100.7, 10.0.0.1` | **127.0.0.1** | 198.51.100.7 |

Many examples on the internet take the first. **The first is what the client claims.** Only what your own proxies have added is true, so go from the right and skip your own ones. It's the same for `X-Forwarded-Host` (links in mails for a new password!), `X-Forwarded-Proto`, and everything else a proxy sets: it has to *overwrite* it, not add to it.

And if a limit per address uses the first entry, then everybody can choose a new one for each request ([Chapter 11](./11-replay-and-abuse.md)).

## Why is this everywhere?

"Be conservative in what you send, liberal in what you accept" is an old rule of the internet. It has helped connect many programs. It's also the reason for this chapter: everyone who's liberal is so *in their own way*. RFC 9413 explains why it's no longer good advice for maintained protocols. An error at the border is friendlier than a guess that somebody else guesses differently.

Other pairs in which this has happened: names in certificates with a zero byte, archives with two files of the same name (one is checked, the other is installed), XML signatures where the signed part and the part that's read were two different ones, mail addresses with comments in them.

You find them with a question: **who reads this, and who reads it after that?**

## What breaks this design?

- **The rule in front is the only one.** Everything in this chapter becomes harmless if the service checks for itself.
- **Everybody is strict, and an old client can't write.** Being strict breaks somebody. First log what you *would* refuse, for two weeks, then refuse.
- **The cache in between.** It has its own opinion on what "the same address" is. If it ignores `;x=1` and the service doesn't, then one user's page is stored for everybody ([Module 9](../09-caching/04-invalidation.md)).
- **An update.** The new version of the proxy reads a little differently. A test with twenty odd messages, through the *whole chain*, notices it.

## Experiment

```bash
cd projects/labs
go run ./19-security/parselab     # 12 seconds; node, python3 optional
```

1. Put a proxy of your own in front of Go: `httputil.ReverseProxy`. Which of the eight messages arrive behind it, and in which form? What does this say about rule 1?
2. Add a ninth message: a chunk length with something after it (`5;x=y`), and one with a bare line feed as its end. Where do they differ?
3. Find a sixth document for which Go and Python give different results. (Ideas: `NaN`, a zero byte in the text, `\ud800`, 10,000 brackets.)

## Exercises

1. **Review.** A gateway checks `amount <= limit` with a Node service and passes the body on *unchanged* to a Go service. Write three bodies with which more than the limit is paid.
2. **Design.** Webhooks with a signature: the receiver's framework only gives you the parsed JSON. What goes wrong if you write it again and check this text? How do you get the original?
3. **Debugging.** Once a day, a customer gets the answer to *another* customer's question. There's a proxy with shared connections to the back. What do you suspect, what do you look for in the logs of both, and what do you do first?
4. **Test.** Write a list of ten odd messages for your own chain, with the expected result for each. Who runs it, and when?

## Common misconceptions

- **"JSON is JSON."** Five readers, and there isn't one row above on which all of them agree.
- **"The proxy filters that out."** It filters out what *it* understands by it.
- **"Request smuggling is a mistake of the proxy."** It's a mistake of the *pair*.
- **"HTTP/2 solves it."** From end to end, yes. Not with a translation in the middle.

## Interview perspective

This topic rarely comes up by its name. It comes up as "where do you validate?". A good answer: "at the border, and the border passes on what it has understood, not what came in. And the service behind it still checks whether this user may do this." If you can then explain in two sentences why two programs can count a request differently, you're far ahead.

## Solution to the prediction

Go takes the chunks and sees a second request; Node answers 400; the Python server takes the length and sees one. For the JSON document: Go's `encoding/json` reads **admin**, Node, Python and Go's json/v2 read **user**.

## Summary

Where two programs read the same message, the difference between them is an attack surface: the end of a request, the second field with the same name, a path with dots, the first address in a list. Refuse what's ambiguous, pass on what you've checked rather than what came in, sign and read the same bytes, and attach checks to the place that also decides. And never let a service rely on somebody in front of it having seen everything.

## Further reading

- [HTTP Desync Attacks: Request Smuggling Reborn](https://portswigger.net/research/http-desync-attacks-request-smuggling-reborn) — James Kettle (type: article). How it was found in real chains.
- [RFC 9112, sections 6.1 and 11.2](https://www.rfc-editor.org/rfc/rfc9112#section-6.1) (type: standard). What has to happen if both lengths are present.
- [An Exploration of JSON Interoperability Vulnerabilities](https://bishopfox.com/blog/json-interoperability-vulnerabilities) — Jake Miller (type: article). 49 readers, compared.
- [RFC 9413: Maintaining Robust Protocols](https://www.rfc-editor.org/rfc/rfc9413) (type: standard, for information). Against being liberal.
