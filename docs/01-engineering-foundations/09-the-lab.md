---
title: "The lab"
description: Setting up the environment every later module uses — Go toolchain, Linux tracing tools, Docker, load generators — and the experiment hygiene that keeps you from fooling yourself.
---

# The lab

A benchmark proved the new serializer was three times faster. It was not: the compiler had noticed the result was unused and deleted the work, and the benchmark was timing an empty loop. A load test proved the service handled 50,000 requests per second at a 20 ms p99. It did not: the tool used ten workers that each waited for a response before sending the next, so the server was never asked to do more than it could, and the p99 measured how fast the *tool* was. Both results were presented in design reviews. Both were believed.

The lab is where you stop fooling yourself. This chapter sets up the tools the rest of the curriculum uses and, more importantly, the *discipline* of measurement: what a trustworthy number requires, what the common traps are, and what to write down so that a result can be believed by someone who was not there — including you, six months later.

:::tip[Predict first]
Write a Go benchmark, from memory, for a function `Format(id int64) string`. Then list every way its result could be wrong by more than 20% without the function itself being at fault. Aim for five.
:::

## What you need

The curriculum assumes the following. The commands are for Linux (Ubuntu 24.04). What is different on Windows and macOS is in [a section of its own](#on-windows-and-macos).

### Go

Go 1.26 or later. Confirm:

```bash
go version
go env GOROOT GOPATH GOMODCACHE
```

`GOROOT` is where the standard library source lives; `GOMODCACHE` is where every dependency's source lives after `go get`. You will read from both constantly (Chapter 8).

Tools installed with `go install` land in `$(go env GOPATH)/bin`; make sure it is on your `PATH`:

```bash
go install golang.org/x/perf/cmd/benchstat@latest
go install honnef.co/go/tools/cmd/staticcheck@latest
go install golang.org/x/vuln/cmd/govulncheck@latest
go install github.com/go-delve/delve/cmd/dlv@latest
```

`benchstat` compares benchmark runs with statistics; `staticcheck` is the linter the projects use; `govulncheck` reports known vulnerabilities in your dependency graph; `dlv` is the debugger. `pprof` and the tracer are built into the toolchain (`go tool pprof`, `go tool trace`).

### A Linux environment

Several experiments need Linux: `strace`, `perf`, `ss`, `tcpdump`, cgroups and `epoll` behavior. The race detector needs a C compiler, which `build-essential` brings:

```bash
sudo apt update
sudo apt install -y build-essential strace ltrace tcpdump iproute2 \
  sysstat procps bpftrace linux-tools-common linux-tools-generic
```

Ubuntu doesn't let normal users read performance counters (`kernel.perf_event_paranoid` is 4), so `perf` needs `sudo` there. You won't need it before [Module 16](../16-performance/07-cache-locality.md#experiment), which runs it inside the lab container; until then, `pprof` and `strace` cover everything.

If you would rather not install these tools, use the **lab container**: `projects/labs/linux/Dockerfile` contains Go and all of them, and [Module 02's guide](https://github.com/hrtsegv/backend-mastery/blob/main/projects/labs/README.md#module-02-linux-only) has the command.

### Docker

Docker Engine, used for PostgreSQL, Redis, Kafka, and the observability stack in later modules, and for the lab container. Confirm that the daemon is running and that you may use it without `sudo`:

```bash
docker info --format '{{.ServerVersion}} {{.OSType}}'
```

PostgreSQL, when a chapter needs it:

```bash
docker run --name pg -e POSTGRES_PASSWORD=postgres -p 5432:5432 -d postgres:18
docker exec -it pg psql -U postgres
```

`18` is the version that this curriculum measures from Module 08 on, where a `compose.yaml` brings it with everything else that the chapters need. Data written inside the container is lost when the container is removed, which is what you want for experiments.

### Load generators

What you want is an **open-loop** generator: it sends at a fixed rate regardless of how the server responds (Chapter 4 explained why that matters). `vegeta` is one:

```bash
go install github.com/tsenart/vegeta/v12@latest
```

`vegeta attack -rate=1000/s -duration=30s` generates a fixed arrival rate and reports percentiles. `oha` (a Rust binary; download a release or `cargo install oha`) is comfortable for quick checks, but be careful: `oha -q 1000 -z 30s` limits the rate of a fixed number of connections that wait for their answers, so it is closed-loop, and you need `--latency-correction` for honest percentiles. `ab` is closed-loop without any correction. `wrk` is closed-loop too, and adds an estimate of the missing slow requests afterwards. [Module 16](../16-performance/02-load-testing.md#what-the-usual-tools-do) measures these differences against a server with a known fault.

`k6` is worth installing when a test needs scripting (multi-step user flows); it supports open-loop "arrival rate" executors.

### On Windows and macOS

**Windows:** use WSL2 with a real distribution. Docker Desktop brings a `docker-desktop` distribution, but that one is not a shell environment. Install Ubuntu next to it with `wsl --install -d Ubuntu`, and follow the steps above *inside* it, including its own Go (the official tarball; the distribution's package lags behind). Three things to know:

- Keep a clone of this repository inside the Linux filesystem, for example `~/backend-mastery`. Files under `/mnt/c/` go through a bridge that is slow and has different `fsync` semantics, which would spoil every storage measurement in Module 07.
- `perf` from `linux-tools-generic` is built for Ubuntu's kernel and not for the one of WSL2, so it may refuse to run or misreport (**[Implementation detail]** of WSL2). Use the lab container, or leave it.
- `bpftrace` needs a kernel with BTF. Recent WSL2 kernels have it, older ones don't.

**macOS:** there is no `strace` and no `perf`; `dtrace` and Instruments are the local equivalents. Docker runs a Linux VM, so the lab container is the simplest way to run the Linux experiments.

## Experiment hygiene

A measurement is trustworthy when someone who doubts it could reproduce it and get the same answer. That requires the following, and every one of them has burned a real team.

**1. Change one variable.** If the new version is faster and also runs on a different machine with a different Go version, you have learned nothing. Same binary flags, same machine, same data, one difference.

**2. Warm up, then measure.** The first run pays for page faults, cold caches, connection setup, and a GC state that does not represent steady state. `testing.B` handles this for micro-benchmarks by running the loop until the time stabilizes; for load tests, discard the first thirty seconds.

**3. Repeat, and report the spread.** One run is an anecdote. Run micro-benchmarks with `-count=6` or more and compare with `benchstat`, which reports the variation and whether a difference is statistically significant. A 5% improvement with ±10% noise is not an improvement; it is noise.

**4. Control the machine.** Laptops throttle thermally and change clock speed on battery: plug in, and expect long benchmarks to get slower as the machine heats up. Close the browser. Do not run two benchmarks at once. Pin `GOMAXPROCS` when the experiment is about concurrency. Cloud VMs have noisy neighbours; run at different times and see whether the numbers move.

**5. Never benchmark with the race detector on.** `-race` slows code by 2–20× and changes its memory behavior. It is for correctness runs, not measurement.

**6. Record the environment.** CPU model, core count, memory, OS, Go version, `GOMAXPROCS`, `GOGC`/`GOMEMLIMIT` if set, the exact command, and the git commit. `go test -bench` prints the first four for you; write down the rest. A number without its environment cannot be compared to anything.

**7. Keep the raw output.** The `benchstat` summary is derived; the per-run lines are the data. Put them in the report, or in a file the report points to.

**8. Make sure the work actually happens.** Compilers remove work whose result is unused, and fold constant inputs at compile time. In Go 1.24 and later, write benchmark loops as `for b.Loop() { ... }`: the testing package documents that function calls inside the loop have their arguments and results kept alive, so the compiler cannot elide them, and setup code before the loop is excluded from the timing (**[Guaranteed]** by the `testing` package documentation for `B.Loop`). With the older `for i := 0; i < b.N; i++` form, you must assign results to a package-level sink and call `b.ResetTimer()` after setup, and it is easy to get wrong — the ladder program in Chapter 2 uses a sink for exactly this reason.

**9. Measure the thing, not the harness.** Allocations in your benchmark's setup count against the code under test unless they happen before the loop. `-benchmem` reports allocations per operation; if the number is surprising, the surprise is often in the harness.

**10. Sanity-check against the ladder.** A "5 ns database query" or a "50 ns HTTP request" is a broken benchmark, not a fast system. Chapter 2's table is the first thing to compare any result against.

## Verifying the lab

Do these now, in order. Each produces an artifact you should be able to reproduce at will; together they confirm the toolchain is working and show what each tool's output looks like.

### 1. A benchmark, compared properly

The package `projects/labs/01-foundations/labcheck` contains two implementations of a trivial function and a benchmark for each:

```go
// FormatSprintf formats an ID the obvious way.
func FormatSprintf(id int64) string {
	return fmt.Sprintf("order-%d", id)
}

// FormatConcat formats an ID without fmt's reflection-based machinery.
func FormatConcat(id int64) string {
	return "order-" + strconv.FormatInt(id, 10)
}
```

```go
func BenchmarkFormatSprintf(b *testing.B) {
	for b.Loop() {
		FormatSprintf(123456789)
	}
}

func BenchmarkFormatConcat(b *testing.B) {
	for b.Loop() {
		FormatConcat(123456789)
	}
}
```

Run six repetitions and summarize:

```bash
cd projects/labs
go test ./01-foundations/labcheck -run '^$' -bench . -benchmem -count 6 | tee bench.txt
benchstat bench.txt
```

`-run '^$'` skips the unit tests so only benchmarks run. Output from a laptop with Windows 11 and an i7-11850H (yours will differ in the first lines and in the numbers):

```
goos: windows
goarch: amd64
pkg: backend-mastery/labs/01-foundations/labcheck
cpu: 11th Gen Intel(R) Core(TM) i7-11850H @ 2.50GHz
                 │  bench.txt   │
                 │    sec/op    │
FormatSprintf-16   353.1n ±  5%
FormatConcat-16    160.2n ± 10%
geomean            237.8n

                 │ bench.txt  │
                 │    B/op    │
FormatSprintf-16   16.00 ± 0%
FormatConcat-16    16.00 ± 0%
```

Read the `±`: it is the spread across the six runs. Ten percent on a laptop is normal; it is also why a single run proves nothing. Both functions allocate exactly once (the result string); the difference is CPU, and it is in `fmt`'s machinery.

To compare *versions* rather than functions — the common case: did my change help? — save the benchmark output before the change as `old.txt` and after as `new.txt`, with the same benchmark names, and run `benchstat old.txt new.txt`:

```
          │   old.txt   │               new.txt               │
          │   sec/op    │    sec/op     vs base               │
Format-16   353.1n ± 5%   160.2n ± 10%  -54.63% (p=0.002 n=6)
```

`p=0.002` says the difference is statistically significant at six samples; `benchstat` prints `~` instead of a percentage when it is not. **A change without a `benchstat` comparison showing a significant difference is a change whose performance effect is unknown**, and that is how the projects in this curriculum will treat it.

### 2. A CPU profile

```bash
cd projects/labs/01-foundations/labcheck
go test -run '^$' -bench FormatSprintf -cpuprofile cpu.out
go tool pprof -top -nodecount=12 labcheck.test cpu.out     # labcheck.test.exe on Windows
```

```
Duration: 1.17s, Total samples = 1190ms (101.89%)
Showing nodes accounting for 850ms, 71.43% of 1190ms total
Showing top 12 nodes out of 86
      flat  flat%   sum%        cum   cum%
     310ms 26.05% 26.05%      360ms 30.25%  fmt.(*fmt).fmtInteger
      90ms  7.56% 33.61%      560ms 47.06%  fmt.(*pp).doPrintf
      70ms  5.88% 39.50%      440ms 36.97%  fmt.(*pp).printArg
      70ms  5.88% 45.38%      160ms 13.45%  runtime.mallocgcTiny
      60ms  5.04% 50.42%      100ms  8.40%  fmt.(*pp).free
      60ms  5.04% 55.46%       60ms  5.04%  runtime.memmove
      ...
      30ms  2.52% 63.87%     1020ms 85.71%  fmt.Sprintf
```

`flat` is time in the function itself; `cum` is time in the function plus everything it called. `fmt.Sprintf` is 86% cumulative, and a quarter of all time is in `fmtInteger` — the formatting itself, not the allocation. The profile answers "where does the time go?" with a precision no amount of reading the code could match. `go tool pprof -http=:8080 labcheck.test cpu.out` opens a browser with a flame graph, which is the view you will use most. Module 04 covers what the profiler samples and what it misses.

### 3. The race detector

`projects/labs/01-foundations/racy` increments a shared counter from eight goroutines without synchronization:

```go
	var wg sync.WaitGroup
	hits := 0 // FLAWED: do not copy — shared without synchronization
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				hits++
			}
		})
	}
	wg.Wait()
	fmt.Println("hits:", hits)
```

(`WaitGroup.Go` is Go 1.25+ — **[Implementation detail]** of the version, not the pattern.) Run it plainly and it prints a number less than 8,000 — 7,638 on one run here, 6,212 on another — with no error. Then:

```bash
go run -race ./01-foundations/racy
```

Without a C compiler, that fails immediately with `-race requires cgo`. With one, it prints a report of the shape:

```
==================
WARNING: DATA RACE
Read at 0x00c000012345 by goroutine 8:
  main.main.func1()
      .../racy/main.go:15 +0x...

Previous write at 0x00c000012345 by goroutine 7:
  main.main.func1()
      .../racy/main.go:15 +0x...
...
==================
hits: 7912
Found 1 data race(s)
exit status 66
```

Confirm you can produce this report in your Linux environment. The race detector is the single most important correctness tool in the Go toolchain and every project's tests will run under it. Its limits — it detects races that *happen* during the run, not races that *could* happen — are covered in Module 05.

### 4. A system-call trace (Linux)

On Linux, in WSL2, or in the lab container:

```bash
cd projects/labs
strace -f -c -o strace.txt go run ./01-foundations/ladder
sort -k4 -n -r strace.txt | head
```

`-f` follows threads, `-c` counts calls instead of printing each one. The output is a table of system calls by count and time. Expect `futex` (the runtime's thread parking), `write`, `read`, `mmap`, `epoll_pwait`, `nanosleep`, and — during the `fsync` measurement — `fdatasync` or `fsync`. Module 02 teaches you to read the full trace; for now, confirm the tool works and that a Go program's syscall profile looks nothing like a C program's.

### 5. A packet capture (Linux)

```bash
sudo tcpdump -i lo -n 'tcp port 8080' &
python3 -m http.server 8080 &
curl -s localhost:8080/ > /dev/null
```

Expect the three-way handshake (`[S]`, `[S.]`, `[.]`), the request and response segments, and the teardown (`[F.]`). Module 03 spends a chapter on what each line means. If you see it, the capture path works.

### 6. A database round trip

With PostgreSQL running in Docker, time a `SELECT 1` from Go using `pgx`, one query at a time, a thousand times, and compute the mean. It should land on the 100 µs–1 ms rung — the loopback TCP cost from the ladder plus PostgreSQL's per-query work plus the Docker network path. Record it; you will compare against it in Module 08.

## Recording results

Every project in this curriculum has a `REPORT.md`, and every checkpoint answer with a measurement follows the same shape. A result is recorded as:

- **Claim.** One sentence: what the measurement is supposed to show.
- **Setup.** Machine, OS, Go version, relevant environment variables, the exact command, the git commit.
- **Procedure.** What was run, how many times, what was varied.
- **Data.** The raw output, or a pointer to the file.
- **Result.** The number, with its spread, and the `benchstat` comparison if there is one.
- **Interpretation.** What it means, in one paragraph, and what it does *not* show.

The last line is the one that separates engineering from advocacy. A benchmark of `FormatConcat` shows it is faster than `fmt.Sprintf` for one integer on one machine; it does not show that replacing `Sprintf` across a codebase is worth doing, because it does not measure how much of the codebase's time is in `Sprintf` (the profile does that), and it does not measure readability. Say what was not measured.

Keep these in `notes/` for experiments and in the project directory for projects. The format is short on purpose; the habit is the point.

## Exercises

1. **Implementation.** Run all six verification steps and record the artifacts in `notes/01-engineering-foundations/lab.md` using the result format above. Where a step could not be completed on your machine, record why and what you would need.
2. **Debugging.** Write a benchmark using the old `for i := 0; i < b.N; i++` form for a pure function whose result you discard, and compare its ns/op to the `b.Loop()` version. Then look at the compiled code with `go test -c` and `go tool objdump -s BenchmarkName` to find out whether the work was eliminated.
3. **Code review.** Find a benchmark in a codebase you use — an open-source dependency is fine — and check it against the ten hygiene rules. Report which rules it violates and whether the violation could change its conclusion.
4. **Implementation.** Fix the race in `racy` three ways: a mutex, an atomic, and per-goroutine counters summed at the end. Benchmark all three at 8 goroutines and at 64. Predict the ordering before measuring; explain the result with Chapter 2's numbers.
5. **Measurement.** Run the ladder from Chapter 2 twice, with the laptop plugged in and on battery, or at idle and with a browser playing video. Report the difference per line. This is the noise floor you are living with.

## Common misconceptions

- **"The benchmark says 3× faster, so it is 3× faster."** It is 3× faster *at what the benchmark measures*, which may be an empty loop, a warm cache, or a constant input. Check the work happened, check the spread, then check the profile to see whether the thing measured matters.
- **"One run with a clear winner is enough."** Laptop noise alone is ±10%. Six runs and `benchstat`, or nothing.
- **"Load testing is running `wrk` against the endpoint."** Closed-loop tools measure the tool. Open-loop, fixed-rate, with a warm-up, and percentiles from a histogram — [Module 16](../16-performance/02-load-testing.md).
- **"The race detector found nothing, so there are no races."** It found none *in the interleavings that occurred*. A test with more goroutines, more iterations, and `GOMAXPROCS` varied finds more; a test with one goroutine finds none.
- **"Measuring on my laptop is meaningless for production."** For *ratios* between two implementations on the same machine, it is usually fine. For *absolute* numbers — how many instances — it is meaningless, and you must measure on production-like hardware.

## Interview perspective

"How did you know it was faster?" is a question interviewers ask about any performance claim on a résumé, and the strong answer is this chapter: what was measured, how many times, with what spread, compared with what, and what the profile showed about whether it mattered. A weak answer is a single number. Strong candidates volunteer the limitations of their measurement; that is what makes the rest of the claim credible.

## Solution to the prediction

Ways a benchmark's result can be wrong without the function being at fault: the compiler eliminated the work because the result was unused; the input was a constant and part of the work was folded at compile time; setup allocations inside the loop were charged to the function; one run was taken, on a laptop, on battery, with a browser open; the race detector was on; the number was compared to a baseline measured on a different machine or Go version; the warm-up was included in the timing; `GOMAXPROCS` differed between runs of a concurrent benchmark. If your benchmark used `b.Loop()`, you avoided the first three by default — which is why it is now the recommended form.

## Summary

- The lab: Go 1.26 with `benchstat`, `staticcheck`, `govulncheck`, `dlv`; a Linux environment (your own, WSL2, or the lab container) with `strace`, `tcpdump`, `ss`, `perf`, `bpftrace`; Docker for databases and queues; open-loop load generators.
- Hygiene: one variable, warm-up, repetition with `benchstat`, a controlled machine, no `-race` while measuring, a recorded environment, raw data kept, work verified to happen (`b.Loop()`), the harness excluded, a sanity check against the ladder.
- Verified here: benchmarks and `benchstat`, CPU profiles, the race detector's requirements (cgo, so a C compiler), the shape of `strace` and `tcpdump` output, a database round trip.
- Record every result as claim, setup, procedure, data, result, interpretation — including what was not shown.

## Further reading

- [Package testing](https://pkg.go.dev/testing) — Go documentation (docs). The sections on benchmarks and on `B.Loop` state exactly what the harness guarantees; read them once so you never write the old form again.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (book). Chapter 12, "Benchmarking", is the definitive catalogue of ways benchmarks lie, with the "active benchmarking" method that this chapter's hygiene rules summarize.
- [benchstat](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat) — golang.org/x/perf (docs, in the module's README). What the `±` and `p` values mean and how to structure comparisons; two pages, and required reading before you cite one.
