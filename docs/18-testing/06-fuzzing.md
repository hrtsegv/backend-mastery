---
title: "Two million attempts, and all of them failed at the checksum"
sidebar_label: Fuzzing
description: "A coverage-guided fuzzer finds nothing in a parser with four errors, because nearly every input is thrown away at the checksum. Two lines more in the target, and three errors are found in seconds; one more condition, and it's all four. Plus: corpus, CI, and a false alarm in Go's own fuzzer."
---

# Two million attempts, and all of them failed at the checksum

*This story is constructed. The numbers are measured below.*

A team has written a binary protocol and does everything right: a magic number, a version, a length, a checksum. A fuzz target runs every night on all cores. For half a year, it has found nothing, and everybody takes this as proof.

Then somebody sends four bytes that make the server ask for 100 GB of memory.

The fuzzer would have found it in 50 milliseconds. But it never got that far. It had changed bytes at random, and after each change, the checksum was wrong. It had tested the line `if crc != want { return ErrBad }` two million times in 20 seconds.

:::tip[Predict first]
A parser of 70 lines has four errors: an allocation without a limit, a length that's off by two, an integer overflow, and two different encodings for the same number. The ordinary tests are green with a coverage of 84.5%. Four fuzz targets get 20 seconds each on 4 processes: (1) any bytes, (2) any bytes plus three valid examples to start from, (3) the target itself puts the right header in front, (4) like 3, plus the condition "what's been read and is written again must be the same". Which errors does each of them find?
:::

## What a fuzzer does

[Module 6](../06-go-production/12-testing-in-go.md) introduced Go's fuzzer and showed its limit: it finds errors in the *shape* of an input, and hardly any that need one certain *value*. A reminder of how it works: take an input, change it a little, run the target, and look at whether *new code* was reached. If so, keep the input and continue from there.

So it climbs from step to step, and each `if` that it gets past is a step. A checksum is a wall without steps: whether 1 or 31 of 32 bits are wrong, the same code runs. There's nothing to climb on.

## Four targets

| Time until it's found | Memory | Length | Overflow | Two forms |
|---|---:|---:|---:|---:|
| 1. Any bytes | – | – | – | – |
| 2. … with valid examples | – | – | – | – |
| 3. **The target builds the header** | 50 ms | 160 ms | 1.6 s | – |
| 4. … and it must be the same again | 60 ms | 50 ms | 5.0 s | **50 ms** |

"–" means: not within 20 seconds and about 1.7 million attempts.

**The first two find nothing at all**, and the examples don't help. They get past the wall themselves, but every *change* to them fails there again.

**The third target** looks like this:

```go
func FuzzBody(f *testing.F) {
	for _, m := range examples() {
		f.Add(m.Kind, Encode(m)[headerSize:])
	}
	f.Fuzz(func(t *testing.T, kind byte, body []byte) {
		// Frame calculates the length and the CRC
		Decode(Frame(kind%4, body))
	})
}
```

The fuzzer only changes the body, and the target makes it valid. Three errors in under two seconds. Is that cheating, because an attacker would have to calculate a checksum? No. An attacker *can* do that. A CRC protects against broken cables, not against people.

**The general rule:** find out where your inputs die. Checksums, signatures, encryption, compression, a login: everything that rejects *without gradation* belongs in front of the fuzzed part, or it's switched off in the test. How do you notice? With the coverage of the fuzzing run, and even more easily with a counter: how many inputs came through?

### What counts as an error?

The fourth error doesn't crash. In a varint, `0x00` and `0x80 0x00` both mean zero. The parser accepts both. So two different messages have the same meaning, and whoever signs messages, looks for duplicates by their hash, or compares them, can be deceived by that.

A target without a condition only sees crashes. One more line finds it:

```go
b := Frame(kind%4, body)
m, err := Decode(b)
if err == nil && !bytes.Equal(Encode(m), b) {
	t.Fatalf("%x becomes %x", b, Encode(m))
}
```

It's the property "there and back" from the [last chapter](./05-properties-and-models.md#if-theres-no-model), here in the other direction. More conditions for parsers that have proven themselves:

- **Limits hold.** If the input has n bytes, then the result needs at most c × n bytes of memory. (That's also how the first error can be found without a crash.)
- **Two parsers agree.** Yours and the one from the standard library, the old one and the new one. Differences between two HTTP parsers are the root of request smuggling ([Module 3](../03-networking/index.md)).
- **Nothing hangs.** Go's fuzzer reports a target that runs for too long.

## The four errors are classics

It's worth recognizing them, because you'll meet them in each binary format:

| | In the code | Repair |
|---|---|---|
| Memory | `make([]T, 0, n)`, and `n` comes from outside | `n` can't be larger than the bytes that are left, divided by the smallest size |
| Length | checks `len(b) < size`, then reads `b[2:2+size]` | calculate the end once, check it, and use it |
| Overflow | `off+size > len` with `uint32` | calculate in 64 bits, or `size > len-off` after `off <= len` |
| Two forms | accepts more than it writes itself | reject everything that isn't the canonical form |

The [parser of your WAL (P2.2)](../07-storage-engines/11-project-wal.md), your HTTP server (P1.2) and the messages of your Raft are candidates for all four.

## The corpus

An input that failed is stored in `testdata/fuzz/<target>/`, and from then on, each ordinary `go test` runs it. So commit it. That's how a find becomes a regression test without any further work. **[Guaranteed]**

What the fuzzer considers interesting without it being an error is stored elsewhere: in `$GOCACHE/fuzz`. That's its memory. If it's empty, every run starts from zero. In CI, keep this directory between runs, or your nightly target looks at the same first minute each night.

Good starting examples are worth more than hours. Take one per kind of message, small, and add real messages (without personal data).

**[Common practice]** for CI:

| When | What | Why |
|---|---|---|
| every pull request | `go test`, which includes `testdata/fuzz` | nothing comes back |
| pull request that changes the parser | 30 to 60 s per target | errors in the shape are found in seconds, or not for a long time |
| every night | 10 to 60 min per target, with a stored cache | for deeper structures |

The table above shows why a minute is a sensible budget. What the good targets found, they found within five seconds. The bad targets wouldn't have found it in an hour. **If nothing is found, a better target is worth more than more time.**

`go test -fuzz` runs one target per call. If you have ten, you need a loop.

### The fuzzer can be wrong as well

During our measurements, one run ended like this:

```text
fuzz: elapsed: 20s, execs: 1776564 (88776/sec), new interesting: 12
--- FAIL: FuzzExamples (20.11s)
    context deadline exceeded
FAIL
```

No input, no file in `testdata`. The target had found nothing. It happened once in fewer than 30 runs that used up their time. **[Implementation detail]** of Go 1.26.6, and the source of [`internal/fuzz`](https://go.dev/src/internal/fuzz/fuzz.go) suggests a reason:

```go
// shortened
fuzzCtx, cancelWorkers := context.WithCancel(ctx) // child of ctx
stop := func(err error) {
	if err == fuzzCtx.Err() { err = nil } // time is up: not an error
	// …
}
case <-ctx.Done():
	stop(ctx.Err())
```

It waits for the *parent* and asks the *child*. When a context expires, first the parent is closed, and then its children are, one after the other. Whoever looks in the tiny gap between the two sees a parent that has ended and a child that hasn't. In a small program that does only this, we hit the gap once in 40,000 attempts.

This is a race without a data race. `-race` has nothing to say about it, because every access is protected. The next chapter is about exactly this kind. And for your pipeline, it means: a red fuzz job without an input isn't a find. Check for the file.

## Fuzzing or properties?

Both invent inputs. The difference is who's in charge:

| | Fuzzing | Properties |
|---|---|---|
| Input | bytes, strings, numbers | anything that you can generate |
| Search | led by coverage | random, shaped by you |
| Good at | parsers, decoders, everything that comes from outside | sequences of calls, business rules |
| Bad at | long sequences with state | formats where nobody knows the odd cases |
| Runs | minutes to forever | seconds, with each `go test` |

They can be combined: let the bytes from the fuzzer be the *random numbers* of your generator. Then the coverage leads the search through sequences of calls. `rapid.MakeFuzz` does this. It's worth trying when a property test has become quiet.

## What breaks this design?

- **The target isn't repeatable.** If the result depends on the clock, a map, or leftovers of the last input, then the fuzzer finds things that nobody can reproduce ([Chapter 2](./02-hidden-inputs.md)). The documentation asks for targets that are fast and deterministic.
- **The target rejects nearly everything.** `if len(b) < 20 || b[0] != 'B' { t.Skip() }`, and the fuzzer spends the night skipping.
- **The memory of the computer.** The first error in our parser asks for 100 GB. On Linux, that can succeed at first, and then the system kills some process or other. The lab limits itself with `ulimit -v`. Do this in CI too.
- **A target rusts.** After a change to the format, all examples are invalid, and everything's rejected at the first byte. The target is green and useless. A test that all examples can still be read costs three lines.

## Experiment

```bash
cd projects/labs
go run ./18-testing/fuzzlab      # one minute, on all processors

# or by hand, with all four errors switched on:
go test ./18-testing/fuzzlab/frame -run '^$' -fuzz FuzzSame -fuzztime 10s
```

The last command writes the input into `testdata/fuzz`. Delete it afterwards.

1. Before you start it: write down which error it finds *first* if all four are switched on. Why this one?
2. Write a fifth target with the condition "at most 100 bytes of memory per byte of input" (`testing.AllocsPerRun` isn't enough for this; use `runtime.MemStats` or count in the code). Does it find the first error without a limit on the memory?
3. Remove the checksum from target 1 by a switch in the parser. Is it now as good as target 3? What's left that's hard to guess?

## Exercises

1. **Practice.** Write a target for the record format of your WAL (P2.2), one that gets past the CRC. Conditions: no panic, memory limited, "read and written again is the same". Run it for a minute.
2. **Review.** What does this target find, and what not?
   ```go
   f.Fuzz(func(t *testing.T, s string) {
       var c Config
       if json.Unmarshal([]byte(s), &c) != nil {
           return
       }
       if err := c.Validate(); err != nil {
           return
       }
       Start(c)
   })
   ```
   Improve it so that most inputs get past both returns.
3. **Judgement.** A format has a signature (HMAC) over the message. Is an error in the body still dangerous if only signed messages are parsed? Name two cases in which it is.
4. **Calculation.** 90,000 attempts per second. How long would a fuzzer need on average to guess a 32-bit checksum by chance? And how long for a certain 8-byte magic number *without* and *with* being led by coverage, if each byte is compared on its own?

## Common misconceptions

- **"The fuzzer ran for a year without finding anything, so the parser is safe."** Or it never got to the parser. Ask how many inputs were accepted.
- **"Fuzzing is for C."** In Go, you don't find overwritten memory, but you do find panics, endless loops, memory that's used up, and wrong results.
- **"Two million attempts are a lot."** They're 20 seconds, and with the wrong target, they're nothing.
- **"A CRC protects against manipulated input."** It takes four bytes to calculate a new one.

## Interview perspective

Fuzzing comes up when somebody asks how you make sure that a parser for external data is robust. Nearly everybody says "fuzzing". Few say *what* the target checks and *where* the inputs die. Tell the story of the checksum, name the property besides "no panic", and explain what you commit and what you keep in the cache.

## Solution to the prediction

Targets 1 and 2 find **nothing** in 20 seconds. Target 3 finds three, each in under two seconds. The fourth error, two forms of the same number, doesn't crash and is only found by target 4, after 50 ms. The coverage of 84.5% said nothing about any of the four.

## Summary

A coverage-guided fuzzer climbs from branch to branch, and a checksum is a wall. Build the target so that inputs get past it, and count how many do. Add a condition that sees more than crashes, such as "there and back". Commit what was found, keep the cache, and invest in better targets rather than in longer nights. And check whether a red run has an input at all.

## Further reading

- [Go Fuzzing](https://go.dev/doc/security/fuzz/) (type: documentation). The reference: corpus, flags, requirements for a target.
- [Fuzzing in SQLite](https://www.sqlite.org/testing.html#fuzz_testing) (type: documentation). Section 4 describes how a serious project combines several fuzzers with a permanent corpus.
- [`internal/fuzz`](https://go.dev/src/internal/fuzz/fuzz.go) (type: source code). Read `CoordinateFuzzing`, and find the gap from this chapter by yourself.
