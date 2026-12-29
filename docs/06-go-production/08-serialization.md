---
title: "Serialization is rarely your bottleneck, and when it is, it is decoding"
sidebar_label: Serialization
description: JSON, protobuf and a hand-written encoder on identical data — decode is 5× apart where encode is 1.6×, how you call the encoder outweighs which encoder you call, what streaming actually buys, and the json/v2 engine that speeds up v1 code too.
---

# Serialization is rarely your bottleneck, and when it is, it is decoding

A team migrates an internal API from JSON to protobuf for performance and measures a 3% improvement in p99. A second team keeps JSON, changes one handler from `io.ReadAll` plus `json.Unmarshal` to a streaming decoder, and halves the service's memory under load. A third discovers that its gateway — which only reads a `kind` field to route — spends a third of its CPU fully parsing payloads it then re-encodes unchanged.

All three results are predictable from a few numbers, and none of them is about JSON being slow. This chapter measures serialization on identical data so you can tell in advance which of those three situations you are in, and establishes the one honest rule: profile before switching formats, because the common wins are in *how* you serialize rather than *what with*.

:::tip[Predict first]
The same order — four scalar fields and a two-element string slice — encoded as JSON and as protobuf. Predict: (1) the size ratio; (2) the ratio of encode times; (3) the ratio of *decode* times; (4) whether a hand-written encoder beats `encoding/json`, and by how much.

Then, for 1,000 of those orders: (5) does a streaming `json.Decoder` use less CPU than one `json.Unmarshal`? (6) Does protobuf still win if you marshal the thousand as a thousand separate length-framed messages rather than one message with a repeated field?
:::

## The numbers

`projects/labs/06-go-production/serlab`, eight rounds through `benchstat`, on the machine from Chapter 1. The protobuf messages are Chapter 7's, so both formats carry the same fields with the same values.

**Sizes**

```
one order:    json 80 bytes, protobuf 26 bytes (3.08x)
1000 orders:  json 86544 bytes, protobuf 30764 bytes as one batch (2.81x)
```

**One order**

| benchmark | sec/op | B/op | allocs/op |
|---|---|---|---|
| `JSONMarshalSmall` | 907.6n ± 60% | 144 | 2 |
| `ProtoMarshalSmall` | **155.2n** ± 1% | 32 | 1 |
| `ManualMarshalSmall` | **95.36n** ± 57% | 128 | 1 |
| `JSONUnmarshalSmall` | 1.544µ ± 3% | 296 | 10 |
| `ProtoUnmarshalSmall` | **248.6n** ± 1% | 64 | 5 |
| `JSONUnmarshalToMap` | 2.299µ ± 3% | 800 | 28 |

**One thousand orders**

| benchmark | sec/op | B/op | allocs/op |
|---|---|---|---|
| `JSONMarshalLarge` | 203.1µ ± 37% | 88.38Ki | 2 |
| `ProtoMarshalLargeBatch` | **129.3µ** ± 1% | 32.00Ki | 1 |
| `ProtoMarshalLargeFramed` | 243.1µ ± 15% | 182.0Ki | **1019** |
| `JSONUnmarshalLarge` | 1.418m ± 2% | 205.3Ki | 5017 |
| `ProtoUnmarshalLargeBatch` | **286.0µ** ± 2% | 204.6Ki | 6011 |
| `JSONDecoderLarge` (streaming) | 1.551m ± 2% | 270.0Ki | 6022 |
| `JSONReadAllThenUnmarshal` | 1.494m ± 4% | **404.3Ki** | 5035 |

Note the error bars on the sub-microsecond marshal benchmarks: ±60% and ±57%. Those two rows cannot support a precise ratio, and the ±37% on `JSONMarshalLarge` means the 1.6× encode gap below is approximate. The decode rows, at ±1–4%, are solid. Reporting it this way is the point — [Module 04, chapter 11](../04-go-runtime/11-measurement-toolkit.md)'s discipline applies to your own conclusions first.

## Four readings

**1. Decoding is where the formats actually differ.** Encoding a thousand orders: 203 µs JSON against 129 µs protobuf, about **1.6×**. Decoding them: 1.418 ms against 286 µs, **5×**. The same shape holds for one order (≈6× on decode). If a service is CPU-bound on serialization, it is almost always on the *receiving* side — which is also the side you control least, because the payloads arrive from elsewhere.

A detail worth noticing: protobuf decoding makes **more** allocations than JSON (6,011 against 5,017) and is still 5× faster. Allocation count is not the cost model here; JSON's cost is scanning bytes, validating UTF-8, matching field names against struct tags, and converting numbers through strings. Protobuf reads a tag, learns the type and length, and copies.

**2. How you call the encoder outweighs which encoder you call.** The same protobuf data, marshalled as one message with a repeated field, costs **129 µs and 1 allocation**. Marshalled as a thousand messages framed by hand: **243 µs and 1,019 allocations** — *no faster than JSON*. The error bars on those two rows overlap, so a second run alternated the benchmarks on a warmed-up machine: JSON took 338 µs, hand-framed protobuf 346 µs and the single batch 210 µs. A team that migrated to protobuf and wrote the second loop would measure no gain at all and conclude the format makes no difference.

The generalization covers most real serialization wins: one pass and one buffer beat N passes and N buffers, in any format. `json.Encoder` writing straight to the `ResponseWriter` avoids materializing the whole response; `proto.MarshalOptions{}.MarshalAppend(buf, m)` reuses a buffer across calls; a `sync.Pool` of buffers removes the allocation entirely ([Module 04, chapter 7](../04-go-runtime/07-sync-internals.md) measured 22 ns with a `sync.Pool` against 1.5 µs for allocating a 4 KiB buffer).

**3. Streaming is a memory decision, not a CPU decision.** The streaming decoder is **9% slower** than `json.Unmarshal` (1.551 ms against 1.418 ms) and makes more allocations. What it buys is in the B/op column: `ReadAll` then `Unmarshal` costs **404 KiB** against the streamed **270 KiB**, because it holds the entire document *and* the parsed result simultaneously.

For an 86 KB document that difference is unremarkable. The reason it matters is that it scales with input: a 100 MB upload decoded with `io.ReadAll` costs 100 MB of heap *per concurrent request*, and 200 concurrent requests is 20 GB. This is Chapter 1's unbounded-in-flight problem wearing a different hat, and the fix is a `MaxBytesReader` bound plus a decoder that streams. For a body that is one JSON array:

```go
dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10<<20))
dec.DisallowUnknownFields()
if _, err := dec.Token(); err != nil { // consume the opening '['
    return err
}
for dec.More() {                       // process as they arrive; never hold the whole document
    var item Item
    if err := dec.Decode(&item); err != nil {
        return err
    }
    if err := process(item); err != nil {
        return err
    }
}
if _, err := dec.Token(); err != nil { // the closing ']': a truncated body fails here
    return err
}
```

The two `Token` calls matter. Without the first, `Decode` tries to put the whole array into one `Item` and fails. For newline-delimited JSON, where the body is a sequence of separate values, drop both.

**4. Parse only what you use.** A gateway that routes on one field and passes the rest through:

```
EnvelopeRawMessage    1.351µ   400 B    9 allocs
EnvelopeFullyParsed   2.022µ   448 B   14 allocs
```

`json.RawMessage` for the payload is **1.5× cheaper** and, more importantly, cannot be broken by a schema change it does not care about. And decoding into `map[string]any` costs **2.299 µs and 28 allocations** against a struct's 1.544 µs and 10 — a 1.5× time and 2.8× allocation penalty for not declaring the shape, plus the loss of every compile-time guarantee.

## `encoding/json/v2`, and the part that applies to code you already have

Go 1.26 ships a second JSON implementation behind `GOEXPERIMENT=jsonv2`. Re-running the same benchmarks with it enabled:

| benchmark | default | `GOEXPERIMENT=jsonv2` |
|---|---|---|
| `JSONMarshalSmall` (v1 API) | 907.6n ± 60% | **504.0n** ± 2% |
| `JSONUnmarshalSmall` (v1 API) | 1.544µ ± 3% | **838.0n** ± 48% |
| `JSONUnmarshalLarge` (v1 API) | 1.418m ± 2% | **761.7µ** ± 14% |
| `JSONv2UnmarshalSmall` (v2 API) | — | 655.4n ± 2% |
| `JSONv2UnmarshalLarge` (v2 API) | — | **651.3µ** ± 1% |
| `JSONv2MarshalLarge` (v2 API) | — | 310.7µ ± 1% |

The headline is not the v2 API. It is that **`encoding/json`'s own numbers improve by about 1.9× under the flag, with no code change** — 1.418 ms to 762 µs for the large decode. The reason is visible in the toolchain source: `encoding/json` ships two complete implementations selected by build tag, `decode.go` under `//go:build !goexperiment.jsonv2` and `v2_decode.go` under `//go:build goexperiment.jsonv2`, so enabling the experiment reimplements the v1 API on the v2 engine. **[Implementation detail]** Go 1.26.6, where it is an experiment.

Go 1.27 ended the experiment: `encoding/json/v2` is a normal package there, the v1 API runs on the new engine by default, and `GOEXPERIMENT=nojsonv2` is the way back, for a limited time. So an upgrade from 1.26 to 1.27 brings this gain without a flag, together with the small differences in behaviour that the release notes list. This book stays on 1.26.6; the lab for v2 uses the API of the experiment, and part of that changed before the release.

Using the v2 API on top of that adds a further ~15% on the large decode (651 µs against 762 µs) — real but secondary. The reasons to reach for v2 are its *semantics*, which fix long-standing v1 behaviours: case-sensitive field matching by default, errors on duplicate object keys, `omitzero` distinguished from `omitempty`, and options passed as values rather than encoded in struct tags.

**[Trade-off]** Enabling an experiment fleet-wide to get 1.9× on JSON is a real option and a real risk: it changes behaviour in a package everything depends on (v1-on-v2 is intended to be compatible, but "intended" is doing work in that sentence). The defensible path is to benchmark your own payloads, run your full suite under the flag in CI, and treat the semantic differences as the thing to test for rather than the speed as the thing to celebrate.

## When serialization is actually the bottleneck

Serialization earns attention when it is a measurable share of CPU, and the arithmetic is usually quick. Take a service at 5,000 requests/s, each decoding a 1 KB JSON body. Scaling the measurements, a 1 KB body is roughly 15 µs to decode, so 5,000 × 15 µs = **75 ms of CPU per second — about 7.5% of one core**, on a 16-core machine. That is noise; a format migration would recover a rounding error.

Change the shape, and the answer changes: 500 requests/s each decoding a 1 MB document is 500 × 15 ms = **7.5 seconds of CPU per second, 7.5 cores** — now serialization *is* the service, and the choices in this chapter are the architecture. The order to try them in:

1. **Stop decoding what you do not read** (`RawMessage`, or a narrower struct). Free, and often the largest win.
2. **Stream instead of materializing.** Bounds memory; costs ~9% CPU.
3. **Reuse buffers** for encoding (`MarshalAppend`, a pooled `bytes.Buffer`). Removes allocations from the hot path.
4. **Turn on the faster engine** if your payloads benefit (measured, in CI, with your suite).
5. **Change format** — last, because it is a cross-service migration with a schema, a codegen step, and a compatibility policy (Chapter 7), for roughly 1.6× on encode and 5× on decode.
6. **Compress**, which trades CPU for bytes and belongs with the network measurement, not here: protobuf makes the thousand orders 2.81× smaller, and gzip makes their JSON 11.8× smaller (7,313 bytes; protobuf with gzip, 5,635). It costs more CPU than either codec: 0.88 ms per response, against 0.37 ms for `json.Marshal` (same machine as above, on battery). These orders are generated and very repetitive; real ones compress less, so measure your own.

Where other formats fit, briefly and honestly. **msgpack** and **CBOR** are self-describing like JSON and compact like protobuf, which makes them a reasonable choice when you want smaller payloads without a schema or codegen; they do not approach protobuf's decode speed because they still carry field names. **Avro** and **Parquet** are for data pipelines and columnar analytics, where the schema registry and column layout are the point. **`gob`** is Go-only and version-fragile; it is a convenience for a cache or a test fixture, not an interchange format. None of these is worth adopting on a size argument alone, which is the argument people usually make for them.

## What breaks this design?

- **The benchmark is not your payload.** These numbers come from four scalars and two short strings. Deeply nested documents, large base64 blobs, `time.Time` fields (which go through `MarshalJSON` per value), `map[string]any`, and `interface{}` fields all shift the ratios substantially — the last three dominate real profiles far more often than the codec does.
- **Streaming changes error semantics.** A document that fails validation at item 900 of 1,000 has already had 899 items processed. Streaming forces you to decide between transactional buffering (which gives back the memory you saved) and partial application with a resumption contract.
- **`RawMessage` defers validation rather than removing it.** The bytes you pass through unparsed may be malformed, oversized, or hostile. A gateway that forwards unvalidated payloads is making a security decision ([Module 19](../19-security/10-two-parsers.md#json-which-value-counts)), not just a performance one.
- **A faster codec raises the bound on everything else.** Make decoding 5× faster and the next constraint appears immediately — usually allocation rate and therefore GC ([Module 04, chapter 4](../04-go-runtime/04-garbage-collector.md)), since decoding is one of the largest allocation sources in a typical service. Expect to re-measure, not to bank the win.
- **An experiment is not a dependency you can rely on.** `GOEXPERIMENT=jsonv2` did change before it became the default, and it affects every package that touches JSON, including ones you do not own.
- **Code generation is a build dependency with a lifetime.** `protoc` versions, plugin versions and generated files all have to be reproducible (Chapters 13 and 14), which is part of the cost of the 5× and is usually left out of the comparison.

## Experiment

The claims under test: *protobuf is ~3× smaller, ~1.6× faster to encode and ~5× faster to decode; a hand-written encoder beats `encoding/json`; framing a thousand messages by hand gives up protobuf's encoding advantage; streaming costs CPU and saves memory; `RawMessage` is 1.5× cheaper; and the jsonv2 experiment speeds up v1 code.*

```bash
cd projects
go test -bench . -benchmem -count 8 ./labs/06-go-production/serlab/ | tee /tmp/ser.txt
go run golang.org/x/perf/cmd/benchstat@latest /tmp/ser.txt
GOEXPERIMENT=jsonv2 go test -bench 'Small|Large' -benchmem -count 6 ./labs/06-go-production/serlab/
go test -run TestSizes -v ./labs/06-go-production/serlab/
```

Predict, then measure:

1. Add a `time.Time` field to both types. Predict the effect on each decode benchmark before running — this is the single most common reason a real profile disagrees with this table.
2. Replace `Tags []string` with `Attrs map[string]string` holding ten entries. Predict which format's advantage grows, and explain it from Chapter 7's wire format.
3. Change `ProtoMarshalLargeBatch` to reuse a buffer with `proto.MarshalOptions{}.MarshalAppend`. Predict the new allocation count, then measure. Do the same for JSON with a pooled `bytes.Buffer` and `json.Encoder`.
4. Gzip both encodings of the 1,000-order payload and compare sizes and total CPU. Does compressed JSON beat uncompressed protobuf on bytes? On bytes-plus-CPU?
5. Run the full suite under `GOEXPERIMENT=jsonv2` with `-count 10` and check whether the v1 improvement holds for *your* payload shapes. Then run your own project's tests under the flag and record what breaks.
6. Decode a deliberately malformed 1 MB document and measure the cost of the failure path. A service that is slower to reject bad input than to accept good input has a cheap denial-of-service vector.

## Exercises

1. **Estimation.** A service handles 8,000 requests/s; each decodes a 2 KB JSON request and encodes a 6 KB JSON response. Using this chapter's numbers, estimate the CPU cores spent on serialization. Then decide whether a protobuf migration is justified, and state the number that would change your answer.
2. **Code review.** Name the defect and its production symptom: `body, _ := io.ReadAll(r.Body); json.Unmarshal(body, &v)` on an upload endpoint; a gateway decoding into `map[string]any` and re-encoding; `json.Marshal` of a 50 MB report into a `[]byte` before writing; a struct with `json:"-"` on a field that a second encoder still emits.
3. **Design.** An endpoint accepts a newline-delimited stream of up to 10 million events. Specify the decode strategy, the memory bound, the error semantics at event 9,000,000, and how a client resumes.
4. **Debugging.** After a protobuf migration, p99 is unchanged but allocation rate and GC CPU have both risen. Give two hypotheses consistent with this chapter's measurements and the profile that distinguishes them.
5. **Implementation.** Take the `ProtoMarshalLargeFramed` benchmark and get it under the batch version's allocation count without changing the wire format it produces. Report what it took; that gap is this chapter's second reading.
6. **Reasoning.** Protobuf decoding makes *more* allocations than JSON here and is 5× faster. Explain how, and say what that implies about using `allocs/op` as a proxy for speed.

## Common misconceptions

- **"JSON is slow, so switch to protobuf."** Encoding is ~1.6× apart; decoding is ~5×. If serialization is under 10% of your CPU — the common case — a migration buys a rounding error for the cost of a schema, codegen and a cross-service rollout.
- **"Protobuf is always faster."** Measured: a thousand messages framed by hand took as long to encode as JSON (346 µs against 338 µs, interleaved) with 1,019 allocations against 2. How you call the encoder outweighs which encoder you call.
- **"Streaming is faster."** It is 9% *slower* in CPU. It exists to bound memory — 270 KiB against 404 KiB here, and the difference scales with document size.
- **"Fewer allocations means faster."** Protobuf decoding makes 20% more allocations than JSON and is 5× faster.
- **"`map[string]any` is a reasonable default when the schema is flexible."** 1.5× the time, 2.8× the allocations, and no compile-time checking. Prefer a narrow struct, or `RawMessage` if you truly do not care.
- **"`encoding/json` is as fast as Go can parse JSON."** 1.9× faster with a build flag and no code change, because the package ships two implementations.
- **"Protobuf makes payloads small enough that compression is unnecessary."** 2.81× here, against 11.8× for gzip on the JSON. These are different trade-offs (CPU for bytes), and they combine: protobuf with gzip is the smallest.

## Interview perspective

"How would you make this endpoint faster?" invites a format answer; the stronger move is to ask what fraction of CPU serialization is, and to do the arithmetic out loud — 5,000 requests/s at 15 µs is 7.5% of a core, so the answer is elsewhere. Knowing that decode is ~5× apart while encode is ~1.6× shows you have measured rather than read. The highest-value specific is the memory one: that `io.ReadAll` plus `Unmarshal` costs the document size per concurrent request, and that a bound plus a streaming decoder fixes it — that connects serialization to the capacity story from Chapter 1. Mentioning that `encoding/json` has a second implementation behind a build flag that roughly halves decode time is current and checkable. Weak answers propose a format migration with no measurement, or claim streaming is a performance optimization.

## Solution to the prediction

(1) **3.08×** smaller for one order (80 vs 26 bytes), 2.81× for a thousand. (2) Encode is close: **~1.6×** for the thousand (203 µs vs 129 µs), and the one-order comparison is too noisy (±60%) to quote a ratio. (3) Decode is the real gap: **5×** for the thousand (1.418 ms vs 286 µs), ~6× for one. (4) Yes — a hand-written encoder is **95 ns against `encoding/json`'s 908 ns**, which is how much of JSON's cost is reflection and name matching (the comparison is noisy at this scale, and the direction is not in doubt).

(5) **No** — the streaming decoder is **9% slower** (1.551 ms vs 1.418 ms) and allocates more. Its benefit is memory: 270 KiB against `ReadAll`'s 404 KiB. (6) **No** — a thousand hand-framed protobuf messages encode **no faster than JSON** (346 µs against 338 µs, interleaved) and make 1,019 allocations against 2.

## Summary

- Decoding is where formats differ (≈5×); encoding is close (≈1.6×). Serialization matters when it is a measurable share of CPU, and the arithmetic usually settles it in a minute.
- How you call the encoder outweighs which encoder you call: the same protobuf data was 129 µs and 1 allocation as one batch, 243 µs and 1,019 hand-framed — no faster than JSON.
- Streaming costs ~9% CPU and bounds memory; `ReadAll` plus `Unmarshal` holds the document *and* the parse, which is Chapter 1's unbounded-in-flight problem per concurrent request.
- Parse only what you read: `RawMessage` is 1.5× cheaper than full parsing, and `map[string]any` costs 1.5× the time and 2.8× the allocations of a struct.
- Allocation count is not a cost model: protobuf decoding allocates 20% more than JSON and is 5× faster.
- `GOEXPERIMENT=jsonv2` makes the existing `encoding/json` API ~1.9× faster with no code change, because the package ships two implementations selected by build tag. The v2 API adds ~15% more; its real attraction is the corrected semantics. Go 1.27 makes the new engine the default.
- Fix in this order: stop decoding unused data, stream, reuse buffers, try the faster engine, then change format, and treat compression as a separate measurement.

## Further reading

- [`encoding/json/v2` and `encoding/json/jsontext` design discussion](https://github.com/golang/go/issues/71497) — Joe Tsai et al., Go issue #71497 (docs). The rationale for a second implementation, the semantic corrections, and the compatibility strategy for v1.
- [Protocol Buffers Encoding](https://protobuf.dev/programming-guides/encoding/) — Google (docs). Why decoding is cheap: tag, type, length, copy, with no name matching.
- [`google.golang.org/protobuf/proto`: `MarshalOptions.MarshalAppend`](https://pkg.go.dev/google.golang.org/protobuf/proto#MarshalOptions.MarshalAppend) — the protobuf-go source (source). The buffer-reuse API behind this chapter's second reading.
- [The Tail at Scale](https://research.google/pubs/the-tail-at-scale/) — Dean & Barroso (paper). Context for why a 1.6× encode win rarely shows up in p99 while a memory bound does.
