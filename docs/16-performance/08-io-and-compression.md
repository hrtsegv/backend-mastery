---
title: "The logging middleware made every download seven times as expensive"
sidebar_label: I/O and compression
description: "Five ways to send a file, from 184 to 4,142 ms of CPU per gigabyte, and how a harmless wrapper loses the fast path. Then compression as a calculation: at which speed of the connection it pays off, which level, and why small answers shouldn't be compressed."
---

# The logging middleware made every download seven times as expensive

*This story is constructed. The numbers are measured below.*

A service delivers files. After an update, it needs seven times as much CPU for the same traffic. The handler hasn't changed: `io.Copy(w, file)`, three lines. What's new is a middleware that logs the status and the size of each answer. It wraps the `http.ResponseWriter`, as every tutorial does, and counts the bytes. Counting costs nothing.

A CPU profile shows 95% in system calls: `read` and `write`. Before, there had been neither of them.

:::tip[Predict first]
You send a gigabyte from a file to a socket. How many times are the bytes copied with `os.ReadFile` and `w.Write`? How often with `io.Copy(w, file)`? Second question: compressing 200 KB of JSON saves 160 KB and takes 3.3 ms, including decompression. From which speed of the connection on does it make the answer *slower*?
:::

## The path of a byte

[Module 02](../02-operating-systems/04-syscalls.md) measured what a system call costs, and that larger portions help. For files, there's one more step: the bytes don't need to come into your program at all. With `sendfile`, the kernel takes them from the page cache directly to the socket.

`copylab` sends a file of 32 MB, 160 times, to 16 clients at a time:

| | CPU per GB | Of it, in the kernel | Peak memory |
|---|---:|---:|---:|
| `os.ReadFile`, then `w.Write` | 4,142 ms | 3,569 ms | **1,197 MB** |
| **`io.Copy(w, file)`** | **184 ms** | 179 ms | 52 MB |
| The same, `w` wrapped by a middleware | **1,323 ms** | 1,249 ms | 61 MB |
| The wrapper passes on `ReadFrom` | 191 ms | 185 ms | 70 MB |
| `io.Copy(w, file)`, over TLS | 1,698 ms | 1,197 ms | 70 MB |

On a connection with 10 Gbit/s (1.16 GB per second), that's 0.2 cores for the second line, and 4.8 for the first.

**How does `io.Copy` know about it?** It asks the destination: "do you have a method `ReadFrom`?" `http.ResponseWriter` has one for HTTP/1.1, and passes the file on to the TCP connection, which calls `sendfile`. It's an agreement by means of an optional interface, and nobody tells you if it breaks.

**How does the wrapper break it?**

```go
type logged struct {
    http.ResponseWriter        // an interface with three methods
    status, bytes int
}
```

`logged` has `Header`, `Write` and `WriteHeader`. `ReadFrom` isn't part of the interface, so it's gone, although the value inside still has it. `io.Copy` finds nothing and falls back to a buffer: 32 KB in, 32 KB out.

The repair is a method:

```go
func (l *logged) ReadFrom(r io.Reader) (int64, error) {
    n, err := io.Copy(l.ResponseWriter, r)
    l.bytes += int(n)
    return n, err
}
```

An `Unwrap` method, as you need it for `http.ResponseController`, does *not* help here. `io.Copy` doesn't look for it (**[Implementation detail]**, Go 1.26). The same trap exists for `Flusher` ([Module 06](../06-go-production/06-http-services.md)), and with every other optional interface.

**With TLS, the fast path is gone in any case.** Go encrypts in the program, so the bytes have to go through it. That's the usual situation, and it explains why large files are delivered by a CDN or a proxy, or directly from an object store by means of a signed URL. The cheapest gigabyte is the one that doesn't come by your service.

**Why is `ReadFile` so expensive?** It takes 32 MB of new memory for each request. The kernel has to provide and clear each page of it. The 16 clients together have half a gigabyte in progress, and the collector lets as much again accumulate.

### Which copies do you have?

You rarely send files. But you'll find the same pattern in a proxy, an upload, an export:

| Instead of | Better |
|---|---|
| `io.ReadAll(r.Body)`, then parse | a decoder on the body, with a limit |
| `json.Marshal(list)`, then `w.Write` | `json.NewEncoder(w)`, for large lists |
| `os.ReadFile` and upload | pass on the `*os.File` as the body |
| Download completely, then forward | `io.Copy(w, resp.Body)` |
| `rows` into a slice, then into CSV | write each row at once |

For small answers, it doesn't matter. The rule: **if the size depends on the data, let it flow.** The memory per request is then a buffer, and not the largest export of the largest customer.

## Compression is a calculation

An answer with 201 KB of JSON (1,200 customers with name, email and tags). How long does it take to compress it, send it and decompress it?

| | Size | Compress | Decompress | 5 Mbit/s | 50 Mbit/s | 1 Gbit/s | 10 Gbit/s | **Pays off below** |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Nothing | 201 KB | – | – | 329 ms | 33 ms | 1.6 ms | **0.2 ms** | – |
| gzip 1 | 52 KB | 1.0 ms | 0.7 ms | 87 ms | 10 ms | 2.1 ms | 1.7 ms | 726 Mbit/s |
| gzip 6 (default) | 41 KB | 2.8 ms | 0.5 ms | 70 ms | 10 ms | 3.6 ms | 3.3 ms | **402 Mbit/s** |
| gzip 9 | 39 KB | 5.9 ms | 0.5 ms | 70 ms | 13 ms | 6.7 ms | 6.4 ms | 209 Mbit/s |
| zstd fastest | 44 KB | 0.6 ms | 0.2 ms | 73 ms | 7.9 ms | **1.1 ms** | 0.8 ms | **1,691 Mbit/s** |
| zstd default | 41 KB | 0.7 ms | 0.1 ms | 68 ms | **7.6 ms** | 1.2 ms | 0.9 ms | 1,505 Mbit/s |
| zstd best | 38 KB | 2.8 ms | 0.1 ms | **65 ms** | 9.1 ms | 3.3 ms | 3.0 ms | 453 Mbit/s |

(gzip from Go's standard library, zstd from `klauspost/compress` 1.20. The time for sending is calculated from size and speed, without round trips.)

The last column is the most useful one:

> pays off below = bits saved / time for compressing and decompressing

- **To a phone or a browser**: always compress. 329 becomes 70 ms, and it hardly matters which method.
- **Within a data center**: gzip makes the answer slower. If two services are connected by 10 Gbit/s, sending 200 KB takes 0.2 ms, and with gzip 3.3.
- **zstd changed the limit.** It compresses almost four times as fast here as gzip 6, to the same size. If both sides are yours, there's little left that speaks for gzip.
- **gzip 9** saves another 2 KB for twice the time. It's for files that are compressed once and sent a million times.

### And what does it cost?

Time isn't the only thing you pay with. 1,000 such answers per second, with an *assumed* price of $0.05 per GB of traffic to the outside, and $30 per core and month:

| | Per month |
|---|---:|
| Saved with gzip 6: 160 KB × 1,000/s = 415 TB | **$20,700** of traffic |
| Costs 2.8 cores | $84 |
| zstd instead: 0.7 cores | $21 |

To the outside, compression isn't a question of performance at all, but of money, and the answer is clear by a factor of more than 200. **Within a zone**, where traffic is often free of charge, the calculation is reversed: you pay the cores and save nothing. Between zones, traffic often costs something. That's one reason why message brokers store and send compressed batches ([Module 14](../14-messaging/03-the-log.md)).

### Small answers

| Size before | After (gzip 6) | Time |
|---:|---:|---:|
| 167 bytes | 167 (100%) | 14 µs |
| 336 bytes | 232 (69%) | 16 µs |
| 853 bytes | 410 (48%) | 21 µs |
| 3,432 bytes | 1,106 (32%) | 40 µs |
| 17,165 bytes | 4,172 (24%) | 171 µs |

A packet carries about 1,400 bytes. Whoever makes 853 bytes into 410 still sends one packet, and has worked for nothing. **[Common practice]** Compress from about 1 to 2 KB on.

Keep the `gzip.Writer` in a pool: it needs a large working memory, and creating a new one each time costs 7 to 12 µs here, plus the garbage.

## Formats, briefly

[Module 06](../06-go-production/08-serialization.md) compared JSON and Protocol Buffers. Two remarks for this module:

- **Format and compression replace each other in part.** Much of what makes JSON large is repeated field names, and that's exactly what compression removes. Compare *compressed* sizes before you change the format because of the bandwidth.
- **For the CPU, they don't.** If decoding JSON is your problem, compression makes it worse, because both have to be done.

## What breaks this design?

- **Compressing what's compressed.** Images, videos, encrypted data: time without a result. Decide by the content type.
- **Compressing secrets together with foreign input.** If an answer contains a secret *and* text that an attacker can choose, the size reveals how well the two match. The attack is called BREACH. Don't compress such answers, or don't repeat foreign input in them.
- **Decompressing without a limit.** 10 KB can become 10 GB. Limit the size *after* decompression, not before.
- **Streams that get stuck.** A compressor collects data before it puts anything out. Server-sent events need a `Flush` after each event, through all the wrappers.
- **Compressing twice.** The service does it, and the proxy again. Decide on *one* place. At the edge it's usually the easiest.
- **An export that flows, and an error in the middle.** The status 200 has already been sent. You need a mark at the end, so that the reader can tell a complete file from an aborted one ([Module 03](../03-networking/08-http1.md)).

## Experiment

```bash
cd projects/labs
go run ./16-performance/copylab      # 15 seconds, no server needed. Linux only
```

1. Look at the system calls: build the lab, start it, and in a second terminal `strace -c -f -p` with the ID of the server's process. Which calls do you see with and without the wrapper?
2. Replace the 32 KB buffer in the wrapped version by one of 1 MB with `io.CopyBuffer`. Predict first: does this bring it closer to `sendfile`? Watch out for the methods that `io.CopyBuffer` looks for.
3. Compress a real answer from one of your services with all six settings. Where is the limit for it?
4. Compress 100 answers of 853 bytes each *together*. How large is each one now? What does that say about batches?

## Exercises

1. **Calculation.** A backup of 2 TB goes to another region with 1 Gbit/s. zstd compresses it to 30% with 400 MB per second and core. How long does it take without, with one core, and with four?
2. **Code review.** A middleware contains `rec := httptest.NewRecorder(); next.ServeHTTP(rec, r); log(len(rec.Body.Bytes())); w.Write(rec.Body.Bytes())`. List what this does to downloads, to streams, and to memory.
3. **Design.** An export with up to 5 million rows as CSV. Describe the path from the database to the browser. How much memory is needed per export? What happens if the browser reads slowly? (Think of [Module 15's checkpoint](../15-observability/12-checkpoint.md).)
4. **Debugging.** Since the last update of a library, uploads to the object store need twice as much memory as the file is large. Which type did the body have before, and which one does it have now?

## Common misconceptions

- **"A wrapper only adds something."** It takes away everything it doesn't know about.
- **"Compression saves time."** Below a certain speed. Above it, it costs time.
- **"The highest level is the best one."** 2 KB for 3 ms.
- **"`sendfile` is always used for files."** Not over TLS, not through a wrapper, and not if you've read the file into memory.

## Interview perspective

"How would you serve large files?" Say first: not through the service, if it can be avoided (CDN, signed URLs). Then streaming with constant memory, then `sendfile` and what disables it. With compression, interviewers like to hear a condition rather than a yes: "it depends on the bandwidth, and I can calculate the limit". The attack by means of the size is a good addition if the talk turns to security.

## Solution to the prediction

With `os.ReadFile` and `Write`: twice through the CPU, from the page cache into the program and from there into the kernel's buffer for the socket. With `io.Copy` to an unwrapped writer: not once through your program.

160 KB are 1.3 million bits, in 3.3 ms: about 400 Mbit/s. Every connection that's faster than that delivers the answer sooner without gzip 6.

## Summary

The cheapest bytes are those that your program never sees. `io.Copy` finds the fast path by itself, and a wrapper without `ReadFrom` closes it, without a message. If the size depends on the data, let it flow instead of collecting it. Compression is worth it below a speed that you can calculate. To the outside it almost always is, and it saves much more money than it costs. Within a data center it often isn't, unless you use a fast method. And small answers are best left alone.

## Further reading

- [Source of `io.Copy`](https://github.com/golang/go/blob/go1.26.6/src/io/io.go) and of [`(*response).ReadFrom`](https://github.com/golang/go/blob/go1.26.6/src/net/http/server.go) — Go (type: source). Find all the conditions under which the fast path isn't taken.
- [RFC 8878: Zstandard](https://www.rfc-editor.org/rfc/rfc8878) — IETF (type: specification). Read the introduction, and the part on dictionaries for many small messages.
- [BREACH](https://www.breachattack.com/) — Angelo Prado, Neal Harris and Yoel Gluck (type: paper and website). How the size of an answer gives away a secret.
