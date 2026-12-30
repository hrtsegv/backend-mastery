---
title: "26% in the profile, 59% of the bill"
sidebar_label: CPU profiling
description: "What a CPU profile measures, and what it doesn't: how many samples a share of 5% needs, why the cost of garbage doesn't stand next to the function that makes it, how to read and compare profiles, and what profile-guided optimization brought here (once 7%, once nothing)."
---

# 26% in the profile, 59% of the bill

*This story is constructed. The numbers are measured below.*

A service has two expensive functions. In the CPU profile, `search` has 40% and `export` 26%. The team has one week, and so it takes the larger one. Someone else rewrites `export` in an afternoon, so that it no longer creates any objects. That should save 26% at most.

The service then needs **59% less CPU**.

The profile wasn't wrong. It answered a different question from the one the team had asked.

:::tip[Predict first]
You record a profile for 30 seconds. The service uses 3% of a core. One function really has a share of 5%. Between which values will the profile show it, if you repeat this several times? Second question: where in the profile are the other 33% that `export` was responsible for?
:::

[Module 04](../04-go-runtime/11-measurement-toolkit.md#the-profiles-and-what-each-one-answers) introduced the kinds of profiles and the commands. This chapter is about how far you can trust them.

## What's being counted

A CPU profile is a survey. **[Implementation detail]** (Go 1.26 on Linux) Each thread has a timer that only runs while the thread is *using the processor*. After every 10 ms of CPU time, the kernel interrupts the thread, and Go writes down the stack: who called whom, at this moment. At the end, the stacks are counted.

Three things follow.

**1. The number of samples depends on the CPU used, and not on the duration.** 100 samples per second *of CPU time*. A service that uses 3% of a core delivers 90 samples in 30 seconds.

**2. Waiting is invisible.** A goroutine that waits for the database, for a lock or for a free processor has no thread, so no timer runs. If your p99 is 900 ms and the profile looks harmless, that's normal ([Module 15](../15-observability/09-debugging-distributed-systems.md#looking-inside-the-process)).

**3. Waiting for memory is *not* invisible, but it looks like work.** To the kernel, a processor that waits for a cache line is busy ([Chapter 7](./07-cache-locality.md)).

### How exact is 5%?

`proflab` runs a function that takes exactly 5% of the CPU, and records 12 profiles:

| | Samples | Measured share | Expected by statistics |
|---|---:|---:|---:|
| 30 s of a service that uses 3% | 90 | **3.3% to 6.7%** | 0.4% to 9.6% |
| 10 s of a fully used core | 1,000 | 3.5% to 5.6% | 3.6% to 6.4% |

It's the statistics of every survey. For a share *p* and *n* samples:

> uncertainty (two standard deviations) ≈ 2 × √(p × (1 − p) / n)

With 90 samples, you can't tell 3% from 7%. If you compare two such profiles and find that "`discount` has doubled", you've found nothing. For 5% ± 0.5%, you need 7,600 samples, which is 76 seconds of CPU.

So **look at the number of samples first**. It's in the second line of the output (`Total samples = 2.31s` means 231 samples). If it's small, record for longer, or from several instances, and add the profiles together:

```bash
go tool pprof -proto a.pprof b.pprof c.pprof > all.pprof
```

## Who pays for garbage?

Back to the story. Here is the profile, and what really happened:

| In the profile | Share |
|---|---:|
| `search` | 40% |
| `export`, with everything it calls | 26% |
| … of it `mallocgc` | 20% |
| `gcBgMarkWorker` | **32%** |

| | CPU for 120,000 requests | Of it, the collector |
|---|---:|---:|
| As it was | 21.7 s | 7.0 s |
| `export` without garbage | 9.0 s | 0.2 s |

The answer to the second prediction is in the last line of the first table. The garbage collector runs in goroutines of its own. Their stack begins at `gcBgMarkWorker`, and the name of the function that made the garbage isn't on it. So nobody is charged for it. `export` creates practically all the garbage here, and therefore 26% + 32% = 58% belong to it. That's almost exactly the 59% that were saved.

**The rule:** if `gcBgMarkWorker` and `gcAssistAlloc` together have more than about 10%, don't look for the culprit in the CPU profile. Record an *allocation profile* and sort it by bytes ([Chapter 5](./05-memory-and-allocations.md#bytes-not-only-pieces)):

```bash
go tool pprof -sample_index=alloc_space -top \
  http://localhost:6060/debug/pprof/allocs
```

Whoever has 80% of the bytes there also has about 80% of the collector's bill.

And one more thing: afterwards, `search` has **94%** of the profile. Nobody touched it, and it takes exactly as long as before. **Shares can't be compared between two profiles, only absolute times for the same amount of work.**

## Reading one

```bash
go tool pprof -http=: http://localhost:6060/debug/pprof/profile?seconds=30
```

**[Implementation detail]** Since Go 1.26, the page opens with the flame graph. The width is the share. The order from left to right means nothing, and neither do the colors. Look for these things, in this order:

1. **Wide and without children:** the function itself is calculating. `flat` is high.
2. **A wide roof over many small ones:** the sum is large, but there's no single culprit. Often it's a loop higher up that does everything too often. The repair is there, and not at the bottom.
3. **The same function in many places.** `mallocgc`, `memmove`, `mapaccess`. Every single place is narrow, and together they're wide. Turn the question around: *who calls them?*

```bash
# callers above, called functions below:
go tool pprof -peek 'runtime.mallocgc$' cpu.pprof
# only what belongs to this label:
go tool pprof -tagfocus customer=nordwind cpu.pprof
```

### Names to recognize

| In the profile | It usually means |
|---|---|
| `mallocgc`, `gcBgMarkWorker`, `gcAssistAlloc` | garbage: [Chapter 5](./05-memory-and-allocations.md) |
| `memmove`, `growslice` | growing slices, large values that are copied |
| `Syscall6` below `net.(*conn).Write` | many small messages, or simply the network |
| `encoding/json`, `reflect` | encoding: often right, sometimes the answer is too large |
| `mapaccess…`, `aeshash` | many searches in maps, often with long keys |
| `futex`, `lock2`, `findRunnable` | goroutines that constantly fall asleep and wake up: [Chapter 6](./06-contention-and-scheduling.md) |
| `regexp.(*Regexp)…`, `regexp.Compile` | an expression that's compiled for each request |
| `duffcopy`, `typedmemmove` | large structs passed by value |

### Comparing two

```bash
go tool pprof -http=: -diff_base before.pprof after.pprof
```

This subtracts the absolute numbers. It's only valid if both have seen the **same load for the same time**. If they haven't, `-normalize` scales the old profile to the size of the new one, and then you only see shifted shares, with the trap from above.

Better than either: divide the CPU time by the number of requests, and compare *CPU per request*. It's the only number on this page that you can write in a report ([Chapter 1](./01-where-the-time-goes.md)).

## Let the compiler read the profile

Go can use a profile when building (**PGO**, profile-guided optimization). If a file `default.pgo` lies next to the `main` package, `go build` uses it by itself. The compiler then knows which calls are hot, and does two things with that:

- **It inlines larger functions there.** **[Implementation detail]** In a hot place, the limit rises from a cost of 80 to 2,000.
- **It replaces calls through interfaces.** If the profile says that `n.Eval` is almost always `(*Compare).Eval`, the compiler writes: *if it's a `*Compare`, do it directly, otherwise as before*. You can watch it: `go build -pgo=cpu.pprof -gcflags=-m ./... 2>&1 | grep PGO`

The Go documentation speaks of 2 to 14% better performance for a representative set of programs (as of Go 1.22). `pgolab` measures two:

| | Without | With PGO | |
|---|---:|---:|---|
| A handler that decodes JSON and checks rules | 75.96 µs | 70.94 µs | **−6.6%** (p = 0.000) |
| Only the rules, a tree of interfaces | 53.6 µs | 55.1 µs | no difference (p = 0.13) |

The second one was built *for* PGO: lots of small calls through an interface, each of which the compiler can replace. It did replace them, and nothing came of it. One possible reason is that a modern processor already guesses the target of such a call well by itself. But that's an explanation after the fact, and nobody has measured it here. What counts: the hypothesis was well-founded, and it was wrong. That's why the measurement comes last.

**When is it worth it?** If you have many instances and already collect profiles, 5% for one file in the repository is a very good deal. Take the profile from *production* and not from a benchmark, renew it with each release, and expect longer build times. If you have two instances, leave it.

## What breaks this design?

- **The profile from the wrong moment.** Thirty seconds of calm don't explain an incident at 2 pm. That's what continuous profiling is for ([Module 15](../15-observability/09-debugging-distributed-systems.md#who-is-using-the-processor)).
- **The profile from the wrong instance.** If one customer's load goes to one instance, nine of ten profiles look healthy.
- **The rare, expensive request.** A few requests can take up 1% of the CPU and still be the whole p99. A profile only shows *sums*. For single requests, use a trace.
- **Debug address open to the internet.** `/debug/pprof` tells strangers the names of your functions, and lets them start 30-second recordings. Bind it to an internal address of its own.
- **C code.** With cgo, a sample ends at the border. You see that time is spent there, but not on what.

## Experiment

```bash
cd projects/labs
go run ./16-performance/proflab                                        # 35 seconds
go test ./16-performance/pgolab -run '^$' -bench Handler \
  -cpuprofile /tmp/h.pprof -o /tmp/pgolab.test
go test ./16-performance/pgolab -run '^$' -bench Handler \
  -count 8 > /tmp/without.txt
go test ./16-performance/pgolab -run '^$' -bench Handler \
  -count 8 -pgo /tmp/h.pprof > /tmp/with.txt
benchstat /tmp/without.txt /tmp/with.txt
```

1. How many samples does the profile need so that 5% is measured to within ± 1%? Calculate, and set the duration in `precision` accordingly. Is it right?
2. In `proflab`, reduce the cache to 100,000 objects. Predict: what happens to the 32%, and what to the 26%?
3. Build `pgolab` with the profile of the *other* benchmark. What's worse, no profile or the wrong one?
4. Record a profile of a service of yours. Before opening it, write down the three functions that you expect at the top, with percentages.

## Exercises

1. **Calculation.** A profile has 400 samples. `validate` has 12 of them, and in yesterday's profile it had 7 of 400. Did it become slower?
2. **Reading.** Top of a profile: `gcBgMarkWorker` 24%, `mallocgc` 18%, `json.Marshal` cum 31%, `handleList` cum 55%, `handleGet` cum 12%. Name the next command, and what you expect from it.
3. **Debugging.** CPU at 20%, p99 at 2 s, and the profile shows nothing remarkable. Name three explanations and one tool for each.
4. **Decision.** Your colleague wants to put a profile from the nightly load test into the repository as `default.pgo`. What do you ask?

## Common misconceptions

- **"The function at the top is the problem."** Perhaps the one that calls it 10,000 times is.
- **"26% in the profile means that I can save 26% at most."** With garbage, it can be more than twice as much. With waiting, it can be nothing.
- **"The function got worse: from 40 to 94%."** The *rest* became smaller.
- **"PGO always brings something."** Measured: once 7%, once nothing.

## Interview perspective

"A service uses too much CPU. How do you proceed?" Everybody says "pprof". You stand out with the second sentence: how many samples, from which instance, under which load, and that you check the collector's share before you accuse a function. A good follow-up question is "what *can't* a CPU profile show?" Have three things ready: waiting, single requests, and who made the garbage.

## Solution to the prediction

90 samples, so 5% are between 4 and 5 of them. In 12 repetitions, the profile showed values from 3.3 to 6.7%, and another time from 2.2 to 7.8%.

The other part is in `gcBgMarkWorker`, 32% of the profile. The collector works in goroutines of its own, and the function that caused the work isn't on their stack.

## Summary

A CPU profile counts stacks, 100 times per second of CPU time. So check the number of samples before you believe a percentage. It doesn't see waiting, and it doesn't assign the collector's work to anybody. For garbage, you need the allocation profile, sorted by bytes. Shares aren't comparable between two profiles, but CPU per request is. PGO is a cheap gain for large installations, and must be measured like everything else.

## Further reading

- [Profile-guided optimization](https://go.dev/doc/pgo) — Go (type: documentation). Read the part about where the profile should come from, and what happens when the source code changes.
- [The Busy Developer's Guide to Go Profiling](https://github.com/DataDog/go-profiler-notes/blob/main/guide/README.md) — Felix Geisendörfer (type: guide). The most precise description of what each Go profile measures and where it's wrong.
- [Source of `setThreadCPUProfiler`](https://github.com/golang/go/blob/go1.26.6/src/runtime/os_linux.go) — Go (type: source). The comment explains why the first interruption comes at a random time.
- [Flame Graphs](https://www.brendangregg.com/flamegraphs.html) — Brendan Gregg (type: article). By their inventor, with typical patterns.
