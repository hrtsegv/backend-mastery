---
title: "Grand checkpoint · Stage 2: eighty thousand goroutines"
sidebar_label: "Grand checkpoint: Stage 2"
description: "One incident across Modules 04 to 06, attempted cold: memory that grows until the pod is killed, a garbage collector that takes 40% of the CPU, and 80,000 goroutines on one channel receive. Diagnose it, explain what the runtime is doing, fix it, prove the fix, and review a pull request that brings back a similar bug."
---

# Grand checkpoint · Stage 2: eighty thousand goroutines

This checkpoint closes Stage 2. It needs the runtime (Module 04), ownership, cancellation and concurrent tests (Module 05), and the behaviour of `net/http` in a real service (Module 06). It is one incident in five parts, and the fourth part is a code review. Passing it is part of the evidence for [milestone M2](../00-orientation/04-milestones.md).

**Rules.** Attempt it cold: no chapters, no search. Write your answers in `notes/06-go-production/grand-checkpoint.md`, with numbers, before you open a solution. Work through the parts in order, because each solution gives away part of the next one.

| Part | Subject | Time |
|---|---|---|
| 1 | Diagnosis from the evidence | 40 min |
| 2 | What the runtime is doing | 40 min |
| 3 | The fix, and the proof | 50 min |
| 4 | Review of a pull request | 40 min |
| 5 | Predict and verify: removing the key by hand | 20 min |

**Where the evidence comes from.** The company is invented. The metrics, the profiles, the GC trace and the test results are all recorded from a real service under real HTTP load: Go 1.26.6 on Linux 6.8, Ryzen 7 5800U, on mains power, 4 Ps for the service. Only package names and addresses are changed. The recording ends before the kill, which is calculated. The lab is `projects/labs/06-go-production/grandlab`. **Its source gives the answer away, and holds the fix and the pull request as well, so leave it closed until Part 5.**

## Part 1 · Diagnosis

:::warning[Attempt first]
`catalog` serves product pages: `GET /products/{id}`. For each request it loads the user's session, fetches the product from a backend, and renders the page. The backend answers in 20 ms. To protect it, `catalog` merges concurrent fetches of the same product: while one is under way, other requests for that product wait for its result.

A sale begins. One product, `p-1`, is on the front page and gets 2,000 requests per second on each pod. The other 10,000 products together get 1,000. Clients give up after 2 s. A pod has 4 CPUs, a memory limit of 4 GiB, and `GOMEMLIMIT=3GiB`. Nothing was deployed.

Pods begin to die, one here and one there. Each is killed for using too much memory, restarts, and works normally: for hours, or for ten minutes. This is one of them, from its start:

| Second | Goroutines | Live heap | Stacks | RSS | CPUs used | GC's share of it | p50 / p99 of other products | Failed requests for `p-1` |
|---|---|---|---|---|---|---|---|---|
| 5 | 218 | 217 MiB | 2 MiB | 169 MiB | 0.4 | 2% | 21 / 21 ms | 0/s |
| 10 | 210 | 200 MiB | 2 MiB | 177 MiB | 0.3 | 0% | 21 / 21 ms | 0/s |
| 15 | 13,931 | 337 MiB | 67 MiB | 411 MiB | 0.4 | 3% | 21 / 31 ms | 1,193/s |
| 20 | 24,278 | 586 MiB | 121 MiB | 744 MiB | 0.5 | 4% | 21 / 25 ms | 2,007/s |
| 25 | 34,239 | 1,030 MiB | 171 MiB | 1,109 MiB | 0.5 | 5% | 21 / 24 ms | 2,030/s |
| 30 | 44,480 | 1,030 MiB | 224 MiB | 1,419 MiB | – | – | 21 / 24 ms | 2,011/s |
| 35 | 54,555 | 1,030 MiB | 276 MiB | 1,827 MiB | – | – | 21 / 24 ms | 2,012/s |
| 40 | 64,607 | 1,813 MiB | 328 MiB | 2,085 MiB | 0.5 | 5% | 21 / 23 ms | 2,025/s |
| 45 | 74,396 | 1,813 MiB | 380 MiB | 2,387 MiB | – | – | 21 / 22 ms | 2,027/s |
| 50 | 84,503 | 2,493 MiB | 433 MiB | 2,584 MiB | 0.8 | **41%** | 21 / **368** ms | 1,984/s |

(The runtime updates the live heap and its CPU metrics when a collection ends. A dash means that none ended in these five seconds.)

**The goroutine profile at second 50**, `/debug/pprof/goroutine?debug=1`, the two largest groups:

```
goroutine profile: total 84662
80497 @ 0x48a9ce 0x41a62e 0x41a152 0x7080cc 0x70a466 0x688049 0x689de7 0x6a4f0e 0x686430 0x492241
#	0x7080cb	catalog/flight.(*Group).Do+0xab			flight/flight.go:48
#	0x70a465	catalog.(*Server).product+0x2c5			server.go:127
#	0x688048	net/http.HandlerFunc.ServeHTTP+0x28		net/http/server.go:2284
#	0x689de6	net/http.(*ServeMux).ServeHTTP+0x1c6		net/http/server.go:2826
#	0x6a4f0d	net/http.serverHandler.ServeHTTP+0x8d		net/http/server.go:3309
#	0x68642f	net/http.(*conn).serve+0x68f			net/http/server.go:2067

4070 @ ...
#	0x489ba4	internal/poll.runtime_pollWait+0x84		runtime/netpoll.go:351
	...
#	0x680212	net/http.(*connReader).backgroundRead+0x32	net/http/server.go:702
```

With `?debug=2`, every goroutine of the first group says `[chan receive]`. (The dump adds a waiting time only from one minute on.)

**The error log of the pod** has one entry since the start, at second 10:

```
http: panic serving 10.4.0.11:36124: runtime error:
    slice bounds out of range [:2052] with capacity 1000
goroutine 269 [running]:
net/http.(*conn).serve.func1()                net/http/server.go:1897
panic(...)                                    runtime/panic.go:860
catalog.decode(...)                           server.go:96
catalog.(*Server).product.func1(...)          server.go:132
catalog/flight.(*Group).Do(...)               flight/flight.go:55
catalog.(*Server).product(...)                server.go:127
net/http.HandlerFunc.ServeHTTP(...)           net/http/server.go:2284
...
```

1. What are the 80,497 goroutines, whose requests are they, and are they slow or stuck? Give the number that decides it.
2. The second group has 4,070 goroutines. Explain this number from the figures in the story.
3. For 80,000 goroutines to wait on one channel, something has to be missing. Reconstruct what happened at second 10. Which two lines of `flight.go` do you know about, and what must be true of the code between and after them? Why is the process still alive?
4. Why are 10,000 other products unaffected? Why doesn't `p-1` recover?
5. Which of these would have reported the problem on this pod: the runtime's "all goroutines are asleep", `go vet`, the race detector, Go 1.26's goroutine leak profile? Give the reason for each.
:::

<details>
<summary>Solution</summary>

**Investigation order.** Memory is the symptom that kills the pod, but it is the wrong place to start. The goroutine count rises in step with it, and a goroutine profile names a line of code, which a memory graph never does. Then ask *when* it began, and look at the log for exactly that second. The one panic is easy to dismiss, because "the server handled it" and only one request failed.

**(1) They are stuck.** Every one is a handler goroutine for `p-1` that waits in `flight.Do` for another request's fetch. The deciding number is the slope: the group grows by 2,000 per second, which is the *total* arrival rate for this product. If the fetch were only slow, goroutines would leave as well, and the count would settle at rate × duration. For a normal fetch, that is 2,000 × 0.020 = 40. Here it is 2,000 × (time since second 10), so none has ever left: 80,497 / 2,000 = 40.2 s, which is the time since the panic. "Failed requests for `p-1`" says the same thing from outside: all of them.

**(2) It is Little's Law again.** While a handler runs, `net/http` keeps a second goroutine that reads the connection in the background, so that it can notice a client that leaves (**[Implementation detail]**). It ends when the client closes. Clients stay for 2 s and arrive at 2,000 per second: 2,000 × 2 = 4,000. The other products add about 1,000 × 0.021 = 21.

So the server *knows* that 76,000 of the clients have left. It has cancelled their requests' contexts (**[Guaranteed]** for incoming requests). Nobody is listening: a plain channel receive does not look at a context.

**(3) The panic at second 10.** Line 48 is where callers wait for the running fetch. Line 55 is where the first caller runs it, as the trace shows: `Do` → the fetch function → `decode`, which panicked on a malformed answer. The panic left `Do` at line 55 and ran up the stack. Whatever `Do` does after line 55 never happened: hand out the result, remove the key, wake the waiters. If the code had done that in a `defer`, it would have run. So the cleanup is ordinary code after the call.

The process is alive because `net/http` recovers a panic in a handler, logs it and closes that one connection (**[Guaranteed]** by the documentation of `http.Handler`). This is meant to isolate one request from the others. It assumes that the handler shares nothing with them that can be left in a broken state. Here it left behind an entry in a shared map that says "somebody is fetching `p-1`". Nobody is.

**(4)** Each product has its own entry and its own channel, so only `p-1` is damaged. It does not recover, because the entry can only be removed by the goroutine that created it, and that goroutine is gone. Every new request finds the entry and joins the queue.

The backend, meanwhile, sees *less* load than usual, and one product fails on a few pods. Which pods? Those whose malformed answer belonged to a popular product. An ordinary one gets a request every 10 s. There, the same bug costs 360 goroutines and about 12 MiB per hour, and one product that never loads. That can stay unnoticed for days.

**(5) None of them, on this pod.**

| Tool | Why not |
|---|---|
| "all goroutines are asleep" | Only fires when *no* goroutine can run. This process serves 1,000 other requests per second, and a program that waits on the network is not considered asleep |
| `go vet` | It has no check for a wait that nobody will end |
| `-race` | There is no data race. All access is correctly locked or ordered by the channel |
| Goroutine leak profile | It reports goroutines whose channel is unreachable from any goroutine that could still run ([Module 05, Chapter 1](../05-go-concurrency/01-goroutine-ownership.md)). This channel is in the map of the group, and every running handler can reach the group. Recorded on the same service: **0** reported, with 19,706 goroutines blocked |

**What a weak answer misses.** "A goroutine leak, add a timeout" without saying what is leaked and by whom. Looking for the cause in the memory profile, which shows page buffers and `bufio` readers, all of them innocent. Treating the panic as a separate, minor bug. And "the backend is slow": it answers in 20 ms the whole time, as the other products show.

**Follow-ups a strong interviewer would ask.** What would the profile look like if the first caller had been stuck in a fetch that never ends? (Almost the same. There would be one more goroutine at line 55, among the 20 or so that fetch other products at any time. The log decides between the two, which is one more reason to read it first.) How does the profile change if the pod has 50 popular products, and one of them breaks? (Not at all in shape. It names a line and not a key. `?debug=2` or a log line would be needed to find the product.)

</details>

## Part 2 · What the runtime is doing

:::warning[Attempt first]
The heap profile at second 50 (`go tool pprof -top -inuse_space`), with its largest entries. 1 MB is 2²⁰ bytes in this output:

```
      flat  flat%   sum%        cum   cum%
 1271.16MB 49.94% 49.94%  1280.16MB 50.29%  catalog.(*Server).product
  505.10MB 19.84% 69.78%   505.10MB 19.84%  bufio.NewWriterSize (inline)
  340.80MB 13.39% 83.17%   340.80MB 13.39%  bufio.NewReaderSize (inline)
  213.73MB  8.40% 91.56%   213.73MB  8.40%  catalog.main
```

Lines from the GC trace (`GODEBUG=gctrace=1`). The service started at `@0s`. Each entry is one line in the log and is broken here:

```
gc 12 @16.818s 0%: 0.036+22+0.003 ms clock, 0.14+0.59/22/59+0.012 ms cpu,
    680->682->586 MB, 685 MB goal, 25 MB stacks, 0 MB globals, 4 P
gc 13 @24.438s 0%: 0.044+46+0.003 ms clock, 0.17+1.3/46/124+0.014 ms cpu,
    1188->1191->1030 MB, 1198 MB goal, 53 MB stacks, 0 MB globals, 4 P
gc 14 @38.039s 0%: 3.1+83+0.003 ms clock, 12+10/83/214+0.013 ms cpu,
    2091->2097->1813 MB, 2113 MB goal, 101 MB stacks, 0 MB globals, 4 P
gc 15 @46.253s 0%: 0.10+122+0.003 ms clock, 0.43+5.6/122/321+0.015 ms cpu,
    2451->2460->2285 MB, 2490 MB goal, 129 MB stacks, 0 MB globals, 4 P
gc 16 @48.147s 0%: 0.091+132+0.015 ms clock, 0.36+4.6/132/357+0.063 ms cpu,
    2425->2434->2391 MB, 2462 MB goal, 136 MB stacks, 0 MB globals, 4 P
gc 17 @48.809s 0%: 0.055+126+0.003 ms clock, 0.22+24/126/315+0.012 ms cpu,
    2436->2447->2430 MB, 2454 MB goal, 138 MB stacks, 0 MB globals, 4 P
  ...
gc 21 @49.597s 1%: 47+144+0.003 ms clock, 189+77/144/257+0.014 ms cpu,
    2454->2487->2484 MB, 2454 MB goal, 140 MB stacks, 0 MB globals, 4 P
gc 22 @49.845s 1%: 0.031+142+0.028 ms clock, 0.12+18/142/348+0.11 ms cpu,
    2485->2500->2493 MB, 2484 MB goal, 142 MB stacks, 0 MB globals, 4 P
gc 23 @50.045s 1%: 0.055+187+0.025 ms clock, 0.22+42/186/290+0.10 ms cpu,
    2493->2531->2523 MB, 2493 MB goal, 142 MB stacks, 0 MB globals, 4 P
gc 24 @50.289s 1%: 0.032+195+0.021 ms clock, 0.13+33/194/301+0.084 ms cpu,
    2523->2568->2553 MB, 2523 MB goal, 143 MB stacks, 0 MB globals, 4 P
```

1. How much memory does one blocked request hold, in heap and in stack? What is it made of? Why can't the collector free it, although the client has left?
2. The dashboard says that the GC takes 41% of the CPU. The trace says `1%`. Which is right? Compute the GC's share for the last cycle from its own line.
3. Traffic and allocation rate are the same at second 20 and at second 50. Why does the GC cost 4% at one time and 41% at the other? Point to the cycle in which the rule changes, and say which goal the old rule would have given.
4. Predict seconds 55 and 60: the GC's share, and the live heap relative to `GOMEMLIMIT`. When will the pod be killed? Why doesn't `GOMEMLIMIT` prevent it?
5. p99 of the *other* products rises to 368 ms, and their p50 stays at 21 ms. Which part of the GC's work can do that to a request? Which part of the 41% is nearly free?
6. Four proposals: `GOGC=50`; `GOGC=400`; `GOMEMLIMIT=3.8GiB`; a container with 8 GiB. What does each one change for this pod?
:::

<details>
<summary>Solution</summary>

**(1) About 35 KiB each.** Heap: (2,493 − 200) MiB / 80,497 = **29 KiB**. Stack: 431 MiB / 80,497 = **5.5 KiB**. Together they are close to what RSS shows: (2,584 − 177) MiB / 80,497 = 31 KiB, because some of the memory was allocated and never touched.

The heap part, from the profile: the handler's page buffer, 1,271 MiB / 80,497 = 16 KiB. The connection's write buffers, 6 KiB (4 KiB for the connection and 2 KiB for the response). Its read buffer, 4 KiB. The rest is the parsed request, headers and contexts.

None of it is garbage. The stack of a blocked goroutine is a GC root, so everything that the handler will still use is live. The collector cannot know that the wait will never end, or that nobody will read the page. A client that leaves changes nothing about reachability.

**(2) Both. They measure different things.** The percentage in the trace is an average *since the start of the program* over all 4 Ps, and it leaves out marking on idle Ps (**[Implementation detail]**, Go 1.26). 50 s with 4 Ps are 200 CPU-seconds, and 1% is about 2 of them. For a problem that is three seconds old, this field is useless, and the longer a process has been running, the later it reacts.

For cycle 24, add up the CPU group: 0.13 + 33 + 194 + 301 + 0.08 = **528 ms**. The previous cycle started 244 ms earlier, and 244 ms × 4 Ps = 976 ms. So 528 / 976 = **54%** of the four Ps, or 23% without the idle part. The dashboard divides all GC work by the CPU that was *used*, and its last row covers the time between the last collection before second 45 and the last one before second 50: cycles 15 to 22, or 12 s. Most of that time was still quiet, so 41% is already too low when it appears.

**(3) The goal has hit the memory limit.** Until cycle 14, the ordinary rule holds: with `GOGC=100`, the next goal is twice the live heap, plus the stacks. Cycle 13 found 1,030 MB live and 53 MB of stacks, and cycle 14 has a goal of 2 × 1,030 + 53 = 2,113 MB. Between them, 13.6 s passed without any collection, and so few collections are cheap.

Cycle 14 leaves 1,813 MB live and 101 MB of stacks, so the same rule would give 3,727 MB. Cycle 15 has a goal of **2,490 MB**. That is what `GOMEMLIMIT` leaves for the heap after stacks and the runtime's own memory. From here on, the room between live heap and goal shrinks with every blocked request: 677 MB, then 177, then 63, then nothing. Each cycle now starts about 50 ms after the last one has ended. From cycle 21 on, the goal is simply the heap at the start.

The cost per cycle has grown too, because marking has to visit the live heap: 22 ms at 586 MB, 195 ms at 2,553 MB. **GC cost is (cost per cycle) × (cycles per second). The live heap raises the first, and the limit raises the second.** The allocation rate, the usual suspect of [Module 04](../04-go-runtime/04-garbage-collector.md), has not moved.

**(4) What happened next**, from a longer run of the same program:

| Second | Goroutines | Live heap | RSS | CPUs used | GC's share | p99 of others |
|---|---|---|---|---|---|---|
| 55 | 93,767 | 2,749 MiB | 2,857 MiB | 3.9 | 65% | 89 ms |
| 60 | 103,465 | 3,025 MiB | 3,160 MiB | 3.9 | 66% | 98 ms |

RSS grows by about 60 MiB per second (2,000 requests × 31 KiB), so the 4 GiB are reached about 25 s after second 50: at second 75, about a minute after the panic. In a container it happens slightly earlier, because the kernel's memory for 80,000 sockets counts as well.

`GOMEMLIMIT` is a *soft* limit (**[Guaranteed]**: the documentation says so). It can only make the collector work harder, and the collector only frees garbage. When the live heap itself passes the limit, the runtime goes over it and keeps running, because the alternative would be to stop the program. The runtime also caps the GC's compulsory work at about half of the CPU, so that the program can still make progress (**[Implementation detail]**). The limit turned a memory problem into a memory *and* CPU problem.

**(5) Assists, and the start of the crunch.** Of the 528 ms in cycle 24:

| Part | CPU | Whose time is it? |
|---|---|---|
| Dedicated workers | 194 ms | One of the 4 Ps for the whole cycle: the fixed 25% |
| Idle workers | 301 ms | Ps with nothing else to do. They stop when a goroutine wants to run, so this part is nearly free |
| Assist | 33 ms | **Charged to requests.** A goroutine that allocates while the collector is behind has to mark first |

So a good half of the alarming number is spare capacity. This service used 0.5 CPUs before, and it still gets them, which is why p50 does not move. The tail does, because a new request allocates a 16 KiB page, and some requests pay for it with marking. In the five seconds around the change of rule, assists were 30% of the GC's time, and p99 was 368 ms. In the longer run, assists were down to 5% five seconds later, and p99 to 89 ms, although the GC's share was *higher*. The numbers point to assists. An execution trace would prove it, because it shows them on the goroutines that pay. On a pod that is already busy at 70%, there would be little idle time to use, and everybody would pay.

**(6) The four proposals.**

| Proposal | Effect |
|---|---|
| `GOGC=50` | More collections early on, none later: the limit already dominates. Not one byte is saved, because nothing is garbage |
| `GOGC=400` | Fewer collections early on. Then the limit sets the goal, as before. Same end, same time |
| `GOMEMLIMIT=3.8GiB` | The crunch starts about 14 s later (0.8 GiB at 60 MiB/s), and it is closer to the kill. Less GC pain, same death |
| 8 GiB | 4 GiB more at 60 MiB/s: **68 s more** |

No memory setting solves a problem whose memory is live. That sentence is the main result of this part.

**What a weak answer misses.** "The GC is the problem", followed by tuning. Reading `1%` in the trace and excluding the GC. Explaining the p99 with "stop-the-world pauses": they add up to less than 0.2 ms in most of these cycles. Cycle 21 is an exception, with 47 ms before marking starts. That is worth noting and still not the answer: it happened once, 47 ms are not 368, and two other recordings have a slow tail as well (246 and 147 ms), without any pause above 1 ms.

</details>

## Part 3 · The fix, and the proof

:::warning[Attempt first]
This is the package.

```go
type Fetch func(ctx context.Context) ([]byte, error)

type call struct {
	done chan struct{} // closed when val and err are final
	val  []byte
	err  error
}

type Group struct {
	mu    sync.Mutex
	calls map[string]*call
}

// FLAWED: do not copy
func (g *Group) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done // someone is already fetching this key
		return c.val, c.err
	}
	c := &call{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	c.val, c.err = fetch(ctx)

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
	close(c.done)
	return c.val, c.err
}
```

1. The panic is one way to break it. Find two more defects that have nothing to do with a panic, and describe the user-visible failure that each causes.
2. Write the corrected `Do`. Decide what a waiting caller gets when the fetch panics, and who owns the fetch.
3. Write one deterministic test for each of the three defects. No test may sleep in real time or depend on the load of the machine.
4. Prove the fix with measurements. What do you measure, and what must the result be? A colleague benchmarks the healthy path and finds that the new `Do` takes 11 times as long as the old one. Do you ship it?
5. Would `golang.org/x/sync/singleflight` have prevented the incident? What must you still get right when you use it?
:::

<details>
<summary>Solution</summary>

**(1) Two more defects.**

- **A caller can't stop waiting.** `<-c.done` ignores `ctx`. Even without a panic, one slow fetch holds every request for that key until it ends, long after the clients have left. With a backend that hangs for 30 s, that is 60,000 goroutines and the same picture.
- **The first caller owns everybody's fetch.** It runs with the first caller's context. If that one client closes the connection after 5 ms, the fetch is cancelled, and *all* the others receive `context.Canceled`, although their clients are still waiting. `p-1` starts about 50 fetches per second, so sooner or later the first caller is one who leaves. It shows up as short bursts of errors on the most popular products only.

**(2) The corrected version.** The fetch gets a goroutine of its own, and nobody owns it except its deadline:

```go
func (g *Group) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		c = &call{done: make(chan struct{})}
		g.calls[key] = c
		// The fetch belongs to every caller that waits for it, so no single
		// caller's cancellation may end it. Its own timeout does.
		go g.run(context.WithoutCancel(ctx), key, c, fetch)
	}
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *Group) run(ctx context.Context, key string, c *call, fetch Fetch) {
	// First statement, so that it runs whatever happens below: every waiter is
	// released and the key is free again after a value, an error or a panic.
	defer func() {
		if p := recover(); p != nil {
			slog.Error("flight: fetch panicked", "key", key, "panic", p,
				"stack", string(debug.Stack()))
			c.val = nil
			c.err = fmt.Errorf("flight: fetch of %q panicked: %v", key, p)
		}
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	c.val, c.err = fetch(ctx)
}
```

(The lab's version also limits the number of running fetches. Part 4 is about that.)

The four ownership questions of Module 05 have answers now. `Do` starts the goroutine. Its timeout ends it, if `fetch` respects its context. Nobody has to wait for it, because it holds nothing but its own entry. And it always gives that entry back.

The `recover` is not optional here. The fetch no longer runs in the handler's goroutine, so `net/http` cannot catch its panic, and an unrecovered panic in any goroutine ends the process. Turning it into an error is right only because it is logged with its stack. And the trigger needs its own fix: `decode` has to check the length and return an error.

**(3) The tests.** `testing/synctest` gives a fake clock that only advances when every goroutine is blocked. A deadline of one minute costs nothing, and a slow machine changes nothing. For the panic:

```go
synctest.Test(t, func(t *testing.T) {
	g := newGroup()
	// try recovers, like net/http
	go try(g, t.Context(), "k", func(context.Context) ([]byte, error) {
		time.Sleep(time.Millisecond)
		panic("index out of range")
	})
	synctest.Wait() // the fetch is running
	mustReturn(t, time.Minute, "a caller that was waiting", func() {
		if _, err := try(g, t.Context(), "k", ok); err == nil {
			t.Error("a waiter got no error from a fetch that panicked")
		}
	})
	mustReturn(t, time.Minute, "a caller that came later", func() { /* must get the value */ })
})
```

For the wait: a fetch that takes 1 s, and a second caller with a deadline of 100 ms. It must return after *exactly* 100 ms of fake time. For the ownership: the first caller leaves after 100 ms, and the second one must still get the value. The tests are in `flight/flight_test.go` and run against any version. On the old one:

```
$ go test ./06-go-production/grandlab/flight -impl flawed
--- FAIL: TestKeySurvivesPanic (0.00s)
    flight_test.go:110: a caller that was waiting: still blocked after 1m0s
    flight_test.go:115: a caller that came later: still blocked after 1m0s
    flight_test.go:70: goroutines left behind: deadlock: main bubble
        goroutine has exited but blocked goroutines remain
--- FAIL: TestCallerStopsWaiting (0.00s)
    flight_test.go:136: returned after 1s with <nil>; want 100ms and the caller's deadline
--- FAIL: TestLeaderLeaves (0.00s)
    flight_test.go:160: a second caller got "", context canceled
        after the first one left
```

The three tests take a few milliseconds together, although they wait for more than two minutes of fake time. The third line is a present from `synctest`: a goroutine that is still blocked at the end of the bubble is a failure, so every test is also a leak test. On the corrected version, 300 runs under `-race` pass.

**(4) The proof is the incident itself.** Repeat the same load with the same malformed answer, and compare the quantities that killed the pod:

| After 40 s, with one malformed answer at second 10 | Old | New |
|---|---|---|
| Goroutines | 64,607, growing by 2,000 per second | 216 to 279, flat |
| Live heap / RSS | 1,813 / 2,085 MiB, growing | 200 / 225 MiB, flat |
| GC's share of the CPU used | 5%, 41% ten seconds later | 0 to 2% |
| p99 of other products | 23 ms, 368 ms ten seconds later | 21 to 23 ms |
| Failed requests for `p-1` | All since second 10 | **About 35**, once |

(`go run ./06-go-production/grandlab` and `-impl fixed`.) These are the requests that were waiting for that one fetch: at most 2,000/s × 20 ms = 40. The bug has become a blip that nobody would call an incident.

The microbenchmark of the healthy path, without any waiting callers, median of six runs:

```
BenchmarkDo/flawed-16    126 ns/op    165 B/op     3 allocs/op
BenchmarkDo/fixed-16    1427 ns/op    629 B/op    10 allocs/op
```

11 times slower is correct, and it is the wrong question. The goroutine, the timer and the context cost 1.3 µs per *fetch*, and a fetch takes 20 ms: 0.007%. Even at 3,000 per second, they are 4 ms of CPU per second out of 4,000. **Ship it.** A benchmark answers "what does it cost", and you have to supply "compared with what". The same 1.3 µs would matter in a function that is called ten million times per second.

**(5) Yes, but not for free.** `singleflight` handles a panic: nobody hangs, and the key is released. What it does instead has to be known before you use it (**[Implementation detail]**, `x/sync` v0.25.0). With `Do`, the panic is raised again in *every* waiting caller, and `net/http` turns each into one failed request. With `DoChan`, it is raised in a new goroutine that nobody can recover, so it **ends the process**, on purpose.

You need `DoChan` for callers that can stop waiting. So you still have to: recover inside your function and return an error; detach the context with `context.WithoutCancel` and add a timeout; and `select` on each caller's own context. The library prevents the hang. The two other defects of question 1 stay your job.

**What a weak answer misses.** Adding `defer` around the cleanup and stopping there: it fixes this incident, and leaves the next two. Fixing only `decode`. Giving every waiter a fixed timeout, without asking why nobody closes the channel. Proving the fix with a test that starts 100 goroutines, sleeps for a second and compares `runtime.NumGoroutine()`.

**Follow-ups a strong interviewer would ask.** The malformed answer was 1,000 bytes long, and `b[4:2052]` panicked. What if the answer had been read into a reused 4 KiB buffer? (No panic. A slice expression may reach past the length, up to the *capacity*. `decode` would have returned 1,000 good bytes followed by leftovers of another product, and the page would have been wrong and not missing. The panic was the lucky case. This happened while the lab was being written.)

</details>

## Part 4 · Review of a pull request

:::warning[Attempt first]
Before your fix is merged, a colleague opens this pull request. You are the reviewer.

> **flight: never hang again**
>
> - The fetch runs in its own goroutine with a `recover`, so a panic can no longer leave a key behind.
> - Callers wait for at most 5 seconds.
> - New: at most 64 fetches run at once, so that a sale can't overload the backend.
>
> `TestKeySurvivesPanic` reproduces the incident and passes now. Both tests pass 1,000 times under `-race`. Coverage of `run` is 86%.

```go
type Group struct {
	mu    sync.Mutex
	calls map[string]*call
	slots chan struct{} // one element per running fetch; capacity 64
}

func (g *Group) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		c = &call{done: make(chan struct{})}
		g.calls[key] = c
		go g.run(ctx, key, c, fetch)
	}
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-time.After(5 * time.Second):
		return nil, ErrBusy
	}
}

func (g *Group) run(ctx context.Context, key string, c *call, fetch Fetch) {
	defer func() {
		if p := recover(); p != nil {
			c.err = errors.New("flight: fetch failed")
		}
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	g.slots <- struct{}{} // at most cap(g.slots) fetches at once
	val, err := fetch(ctx)
	if err != nil {
		c.err = err
		return
	}
	<-g.slots
	c.val = val
}
```

Everything in the description is true.

1. List the defects, most severe first. Severity is what breaks, and for whom.
2. Your top finding is *similar* to the original bug. In what way is it the same, and why is it worse?
3. The backend returns an error for 1 call in 500, which is normal for it. With the traffic of Part 1, how long does a pod survive this version? What do the goroutine count and the memory look like afterwards?
4. All the claims in the description are true, and the service would still have failed. What did the tests, `-race`, 1,000 repetitions and 86% coverage each fail to tell the author? Write the missing test in three sentences.
5. A second reviewer objects to two things: "`time.After` in a `select` leaks a timer for five seconds per call", and "`c.err` is written without the lock, that is a data race". Are they right?
6. Write the review comment for your top finding, as you would post it.
:::

<details>
<summary>Solution</summary>

**(1) The defects, by severity.**

| # | Defect | What breaks |
|---|---|---|
| 1 | The slot is released only on success. An error or a panic keeps it forever | After 64 failures, **no product can be fetched any more**, until the pod restarts |
| 2 | `g.slots <-` waits without a context and without an end | Once the slots are gone, every new fetch waits forever and keeps its key occupied. This is what makes the damage permanent |
| 3 | The fetch still uses the first caller's context | One client that leaves fails everybody else's request (Part 3). Together with defect 1, it also costs a slot, so even a perfect backend can't save the service |
| 4 | Callers ignore their own context | A request whose client left after 2 s waits for 5. The caller gets `ErrBusy`, whatever really happened |
| 5 | The panic is swallowed: no key, no stack, no log | The incident was solved with *one log line*. This version removes it |
| 6 | Nothing reports how many slots are in use | The limit is a new way to fail, and it is invisible |
| 7 | A repair and a new feature are in one pull request | The repair is urgent and simple. The limit needs a discussion about its size and what happens when it is reached |

**(2) The same disease in another organ.** Both versions take something that is shared, do work that can fail, and give it back in a line that a failure skips. Before, it was the *key*, and it could only be blocked by a panic. Now it is a *slot* as well. An ordinary error is enough to lose it, errors are far more frequent than panics, and the slots are shared by all products. The old bug needed one rare event to lose one product. The new one needs 64 ordinary events to lose all of them.

The rule that prevents both: **the release is a `defer`, on the line after the acquisition.** The incident of [Stage 1](../03-networking/19-grand-checkpoint-stage-1.md) has the same shape a third time, with a connection.

**(3) About half a minute.** The other products cause about 1,000 fetches per second, because two requests for the same rare product seldom meet. `p-1` adds about 50, one after the other. 1,050 / 500 = 2.1 errors per second, so 64 slots are gone after about **30 s**. Trouble starts earlier: 1,050 × 0.020 = 21 slots are needed, so requests begin to queue after 43 losses, at about 20 s. Recorded, with one malformed answer at second 10 (`-impl pr -fail 0.002`):

| Second | Goroutines | RSS | GC's share | p50 / p99 of others | Failed, others | Failed, `p-1` |
|---|---|---|---|---|---|---|
| 20 | 350 | 225 MiB | 0% | 21 / 34 ms | 1/s | 0/s |
| 25 | 3,168 | 249 MiB | 1% | 207 / 490 ms | 1/s | 0/s |
| 30 | 10,299 | 325 MiB | 3% | 922 / 2,001 ms | 22/s | 0/s |
| 35 | 26,075 | 613 MiB | 7% | 2,000 / 2,001 ms | **996/s** | 1,420/s |
| 40 | 27,948 | 948 MiB | – | 2,000 / 2,001 ms | **1,003/s** | 1,996/s |
| 50 | 29,611 | 1,153 MiB | – | 2,000 / 2,001 ms | **1,015/s** | 2,006/s |

Every request fails, and the pod looks *healthier* than in the original incident. Goroutines level off near 30,000: 14,828 callers (3,000/s × 5 s), 8,893 fetches waiting for a slot (at most one per product), and 5,866 background readers (3,000/s × 2 s). None of the three can grow much further, so memory is bounded as well, far below the limit, and the pod is **not** killed. The kill was the only thing that repaired the old version. An alert on memory stays silent, and so does one that waits for a goroutine count that never stops growing. The error rate shows it, and so does the number of requests in progress: 15,000 where 63 are normal.

**(4) What each claim really said.**

- *The regression test passes.* It proves that the last incident will not happen again in the same way. It says nothing about new code, and the slots are new.
- *`-race` is clean.* There is no data race. This is a lost resource, not unsynchronized memory.
- *1,000 repetitions.* They repeat the same two scenarios. Repetition helps against rare interleavings. This bug happens on *every* failure, and no test has 64 of them, or a smaller limit.
- *86% coverage.* The report marks the lines that no test reaches: `c.err = err` and `return`, exactly the lines at which the slot is lost. The percentage hid it, and the list would have shown it. The panic path loses a slot too, and it *is* covered: executed, and not checked.

The missing test: create a group with 2 slots. Let 2 fetches with different keys fail, with an error in one case and with a panic in the other. Then fetch a healthy key, which must succeed. (`TestSlotsComeBack`: it fails on this version in both cases, with `flight: timed out waiting for another caller` and with goroutines left behind.)

**(5) No, twice.** Since Go 1.23, a timer that nothing refers to can be collected before it fires (**[Guaranteed]** by the documentation of `time.After`). The remark was correct advice for years, and it is out of date. The real objection to this line is a different one: it is the wrong clock. The caller already has one, `ctx`.

And there is no race. `c.err` is written before `close(c.done)`, and callers read it after they have received from `c.done`. The memory model orders a close before a receive that returns because of it (**[Guaranteed]**). The callers that time out don't read the field.

A reviewer who raises false alarms costs the author the time that the true finding needs. Say what you have verified, and mark what you suspect.

**(6) A comment that helps.** For example:

> **Blocking.** `run` only gives its slot back on success. When `fetch` returns an error, or panics, the slot is lost for the life of the process. After 64 failures nothing can be fetched any more, for any key. At our usual error rate of 1 in 500 and the traffic of a sale, I get about 30 seconds, and the lab confirms it.
>
> Could you release it with a `defer` directly after acquiring it, and make the acquisition a `select` with the context? This test fails now and should pass then: 2 slots, 2 failing fetches, then a healthy one.
>
> The separate goroutine with `recover` is the right idea and fixes the incident. Could we merge that part today on its own, with the panic logged, and give the limit its own pull request?

It names the consequence before the line, gives a number, offers a way out and a test, and says what is good. It also makes the urgent part mergeable today.

**What a weak answer misses.** Style remarks, or the two false alarms, in place of defect 1. "Looks good, the incident's test passes." Finding the lost slot on the error path and overlooking it on the panic path. Not noticing that the pod now stays alive, which turns a crash that repaired itself into a permanent outage.

</details>

## Part 5 · Predict and verify: removing the key by hand

:::warning[Attempt first]
Go back to the *original* code. The sale is still on, and a corrected version is an hour away. An operator finds an admin endpoint that removes one key from the group's map, and calls it for `p-1` at second 25, when about 30,000 requests are blocked.

1. Predict, for the 20 s after the call: failed requests for `p-1`; goroutines; live heap; RSS.
2. In Part 1, the goroutine leak profile reported 0 of 19,706 blocked goroutines. What does it report after the call? Why?
3. Is this a good mitigation? Compare it with restarting the pod, and with a switch that turns merging off for `p-1`.
4. Choose one alert that finds this incident within ten seconds, on any pod and for any product. Give its threshold, and derive it.

Then run it (45 s, with at least 3 GiB of free memory):

```bash
cd projects/labs
GOEXPERIMENT=goroutineleakprofile go run ./06-go-production/grandlab -forget 25s -seconds 45
```
:::

<details>
<summary>Solution</summary>

**(1) The service recovers, and the memory does not.**

| Second | Goroutines | Live heap | RSS | Failed requests for `p-1` |
|---|---|---|---|---|
| 20 | 23,991 | 753 MiB | 711 MiB | 2,036/s |
| 25 | 34,166 | 753 MiB | 1,111 MiB | 1,962/s |
| 30 | 30,273 | 753 MiB | 1,391 MiB | 805/s (from the first two seconds) |
| 35 | 30,302 | 1,060 MiB | 1,411 MiB | 0 |
| 45 | 30,305 | 1,060 MiB | 1,792 MiB | 0 |

The next request for `p-1` finds no entry and starts a new fetch, so the product is back immediately. The failures that are still counted are clients that were already waiting and gave up in the following 2 s.

The 30,000 blocked goroutines stay. Removing the entry doesn't close their channel. They hold their pages and buffers until the pod is restarted: about 860 MiB of live heap that will never be used again. The count falls by about 4,000, the background readers whose clients leave. RSS still rises, although nothing leaks any more: the live heap is five times the usual size, so the heap goal is as well, and ordinary garbage now fills that room before a collection starts.

**(2) It reports 30,073.** Before the call, the channel was reachable: group → map → call → channel. Any running handler could, as far as the runtime knows, still close it. After the call, only the blocked goroutines themselves refer to it, and that is the definition of a provable leak. The goroutine profile shows 30,105 at the same line at that moment. The 32 that make the difference are ordinary callers, waiting for a fetch that is really running (2,000/s × 20 ms = 40).

The situation is the same before and after, and the detector's answer changes from "nothing" to "all of them". It is a tool that proves leaks. It never proves their absence.

**(3) A good first aid.** It takes a second and stops the damage, and it can be repeated when the next malformed answer comes. A restart does the same and also frees the memory, but it drops all requests of the pod and starts with an empty pool. Best: remove the key, *then* restart the pod at a quiet moment.

A switch that turns merging off protects against repetition, because without merging there is nothing to get stuck. It has a price that must be asked for first: the backend gets 2,000 calls per second for `p-1` from each pod, where it had about 50. During a sale, that can be the next incident.

**(4) Requests in progress, compared with Little's Law.** Normally 3,000/s × 0.021 s = **63**. An alert at 1,000, about 15 times as many, cannot be reached by ordinary variation: the backend would have to take 330 ms. In this incident it is passed 0.5 s after the panic. The number is a gauge that a middleware increments and decrements. It needs no knowledge of products, channels or goroutines, and it would also have found the pull request's bug and the incident of Stage 1.

The goroutine count works as well. Memory does not: it takes until second 25 to look unusual, and the pod has 50 s left to live then.

**What a weak answer misses.** Predicting that the memory comes back. Taking the leak profile's 0 in Part 1 as "no leak". Choosing the GC's share of the CPU as the alert: at second 40, half a minute after the panic, it was still 5%.

</details>

## Rubric

Compare your *written* answers with this table.

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| Diagnosis | "A goroutine leak" | Connects the panic with the blocked receive | Proves *stuck* with the slope, explains the 4,070, and why no tool reported it |
| Runtime | "The GC is slow, tune it" | The live heap reaches the memory limit | Finds the cycle where the rule changes, computes the 54%, separates idle marking from assists |
| Fix | Adds a timeout | Cleans up in a `defer`, waits with a context | Detaches the fetch from its first caller, and knows what `singleflight` does with a panic |
| Proof | A test that sleeps | A deterministic test for the panic | Tests all three defects, repeats the incident as the benchmark, and defends the 11-fold slower call |
| Review | Style, or false alarms | Finds the lost slot | Ranks by who is affected, calculates the 30 s, and explains why the tests and the memory alert stay silent |
| Operations | Raises the memory limit | Restarts, or removes the key | Knows what stays behind, and derives an alert from Little's Law |

**Passed:** at least adequate everywhere, and strong in *diagnosis or runtime*, and in *review*. The review counts for more than its length suggests. Most of the bugs of this kind that you will stop in your career, you will stop by reading somebody's code.

## After the checkpoint

- Record the result and every weak area in the [knowledge map](../00-orientation/08-knowledge-map.md). The other evidence for M2 is the Go Runtime Lab report, projects P1.4, P1.5 and P2.1, and a clean shutdown that is proven by a test.
- Add the questions that you had to be told to ask to the [engineering checklist](../00-orientation/09-engineering-checklist.md).
- Search a code base that you know for a release that isn't in a `defer`: `Unlock`, `<-sem`, `Done()`, `Close()`, `delete(inFlight, …)`. For each one, ask what happens if the line before it panics or returns early.
- In [P1.4](../05-go-concurrency/13-project-worker-pool.md) and [P2.1](./15-project-config-service.md), write the test that counts the *resources* after a failure, before you write the feature.

Stage 3 starts with [Module 07 · Storage Engines](../07-storage-engines/index.md).
