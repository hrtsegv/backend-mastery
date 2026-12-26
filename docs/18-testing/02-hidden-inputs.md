---
title: "The test fails every evening, but only for the colleague in Lima"
sidebar_label: Hidden inputs
description: "A function that gives different results for the same argument has inputs that aren't in its signature: clock, time zone, order of a map, order of goroutines, chance. How to find them, how to pass them in, and what it's worth to separate deciding from doing."
---

# The test fails every evening, but only for the colleague in Lima

*This story is constructed. The numbers are measured below.*

`TestDailyReport` has been green for two years. Since a new colleague works from Lima, it's red there every day from 19:00 on, and green again in the morning. On the CI server, it's always green. Someone suggests skipping the test in the evening.

The report function takes a list of sales. That's its only parameter. But it groups the sales by *day*, and which day it is depends on the computer: after 19:00 in Lima, it's already tomorrow in UTC. The time zone is an input of this function. It's just not written in the signature.

:::tip[Predict first]
A report is created from the same 60 sales, 1,000 times on the same computer. It uses the clock, the name of the computer, the time zone, the order of a map, numbers that are added up in parallel, and a random example. How many *different* texts come out for each of these six inputs alone? For which of them will you never notice by repeating the test?
:::

## Six inputs that nobody has declared

`hiddenlab` has such a report. Each hidden input can be switched on alone.

| Hidden input | Different results in 1,000 calls | … on 3 computers in 3 time zones |
|---|---:|---:|
| all six | 176 | |
| the clock | **1** | 3 |
| the name of the computer | **1** | |
| the time zone | **1** | 3 |
| the order of a map | 3 | |
| the order of an addition | 2 | |
| chance | 60 | |
| none | 1 | 1 |

There are two groups, and they behave in opposite ways:

- **Map, addition, chance** change from call to call. Whoever runs the test with `-count=100` sees them at once.
- **Clock, computer, time zone** are the same in every repetition. The test runs a thousand times on your computer and is always green. It will turn red on another computer or on another *day*: on December 31, on February 29, in the night of the clock change, in Lima.

The second group is the more expensive one, because every tool that looks for flaky tests by repeating them is blind to it.

Two of the rows deserve a second look.

**The order of a map** gives 3 results, because three cities have sold exactly the same amount. The code looks for the best city, and with `>`, the first one wins. Which one is first is chosen by Go's runtime, on purpose, differently in each loop. **[Guaranteed]** by the language specification is only that the order *isn't* specified. The mistake isn't the map. It's a rule that's missing: what should happen in a tie?

**The order of an addition** gives 2 results. Eight goroutines each add up a part, and their results are added in the order in which they finish. With `float64`, `(a+b)+c` isn't always the same as `a+(b+c)`. The difference is in the last digit, and that's enough for `==`, for a checksum, or for a comparison between two replicas ([Module 13](../13-consensus-and-coordination/index.md) needs state machines that calculate *exactly* the same thing).

## Declare the inputs

The remedy is the same each time: what influences the result becomes a parameter.

```go
// before: three parameters are missing, and nobody can see it
func Report(sales []Sale) string

// after
func Report(sales []Sale, now time.Time, loc *time.Location,
	rnd *rand.Rand) string
```

| Input | Pass in | And inside |
|---|---|---|
| Clock | `now time.Time` | one moment for the whole calculation |
| Time zone | `*time.Location` | never `time.Local`, never `.Local()` |
| Map | nothing | sort the keys, and have a rule for ties |
| Goroutines | nothing | collect results by position, then combine them in order |
| Money | nothing | integers in cents |
| Chance | `*rand.Rand` | the seed goes into the log |
| Computer, environment | a value from `main` | read `os.Getenv` in one place only |

**Pass the value, and not the source.** A function that needs *one* moment should get a `time.Time`, and not an interface `Clock` with a method `Now()`. With the value, the test needs no fake, and there's one error less: a function that calls `Now()` twice can get two different days at midnight. You only need a clock as an object where time *passes*, that is, for tickers, timeouts and leases.

## Deciding and doing

Hidden inputs are the smaller half. The larger one is code that *decides* and *acts* in the same breath. Here's a typical example: deliver a message, and try again if it fails. At most 6 attempts, the pause doubles, nothing more than 60 seconds after the beginning, and if the receiver says "come back in 30 seconds", wait at least that long.

```go
func deliver(ctx context.Context, send sendFunc) error {
	start := time.Now()
	pause := time.Second
	for attempt := 1; ; attempt++ {
		result, after := send(ctx)
		// … delivered or refused: return
		wait := max(pause+jitter(pause), after)
		pause *= 2
		if attempt == 6 || time.Since(start) > time.Minute {
			return errors.New("given up")
		}
		time.Sleep(wait)
	}
}
```

The code looks right, and it has five examples as tests. To test it like this, somebody has to wait: the five examples would take 70 seconds. So nobody writes a sixth.

Now the same rules as a function that doesn't wait, doesn't send, and has no clock:

```go
// what has happened so far, what has just happened → what now?
func decide(s state, result outcome, after, elapsed time.Duration,
	chance float64) (state, decision)
```

What's left around it is a loop without a single `if` about the rules: send, ask `decide`, wait, repeat. All the thinking is in one place, and there it can be tested without waiting for anything.

What do you get for it? Not just faster tests. **You can try everything.** There are five possible answers of the receiver and at most six attempts. That's 1,821 possible courses of events, so the test goes through all of them:

| | 5 examples | All 1,821 courses | Time |
|---|---:|---:|---:|
| First version | 0 wrong | **1,320 wrong** | 0.4 ms |
| Repaired | 0 wrong | 0 wrong | 0.1 ms |

Nearly three quarters of all courses violate a rule, and the five examples that everybody would write show none of it. The shortest one: the receiver says "busy" once, and then every attempt fails. With the largest jitter, the pauses are 30, 2.5, 5, 10 and 20 seconds, so the sixth attempt starts 67.5 seconds after the beginning. The code asks "is it *now* later than 60 seconds?" and then waits another 20. It should ask whether the *next* attempt would be too late.

```go
late := elapsed+wait > time.Minute // the next attempt counts, not now
```

This separation has names: *functional core, imperative shell*, or *sans I/O*. You've already used it. Your [Raft from Module 13](../13-consensus-and-coordination/13-project-raft.md#the-interface) has `Step`, `Tick` and `Output`, and touches neither network nor disk. That's the only reason why a simulator can run it a hundred thousand times.

### Or leave the code as it is

Go has a second way. In a `testing/synctest` bubble, the clock is simulated, and `time.Sleep` returns as soon as nobody has anything else to do ([Module 5](../05-go-concurrency/12-testing-concurrent-code.md#waiting-for-the-event-synctest)). So the *first* version can be tested as it is:

```text
[busy delivered]                 2 attempts, the last one after 30.0 s
[busy silent busy delivered]     4 attempts, the last one after 72.4 s
                                 ^ after the deadline
real time: 100µs
```

It finds the same error, and no line of the program was changed. When do you take which?

| | `synctest` | `decide` as a function |
|---|---|---|
| Existing code | works at once | has to be rebuilt |
| Timers, goroutines, contexts included | yes, the real ones | no, the shell remains |
| All courses, thousands per millisecond | slower, but possible | yes |
| Rules readable in one place | no | yes |
| Real network, real disk | no | no |

**[Common practice]** `synctest` for code whose difficulty is *time and goroutines*. A function that decides, for code whose difficulty is *the rules*: state machines, retry policies, leases, elections, prices.

One trap can cost you an hour. In a bubble, time only moves when all goroutines are *durably blocked*. Waiting for a channel of the bubble counts, waiting for a `sync.Mutex` **[doesn't](https://pkg.go.dev/testing/synctest#hdr-Blocking)**. So if one goroutine sleeps while it holds a mutex and another one waits for it, the clock stands still, and the test hangs without a message. That happened to us while writing the lab for the [checkpoint](./14-checkpoint.md). If it happens to you, send `SIGQUIT` to the test, and look for `sync.Mutex.Lock` next to `sleep (durable)`. By the way, sleeping under a lock is worth a second look in production code as well.

## Where should the seams be?

Everything can be made replaceable, and then nobody finds their way around any more. An interface for each struct, with exactly one implementation and one mock, isn't testability. It's a detour.

Put a seam where one of these is true:

- **You don't control what's behind it**: the payment provider, the mail server, another team.
- **It isn't repeatable**: clock, chance, network, disk.
- **You want to break it**: a disk that fails, a connection that's silent ([Chapter 8](./08-crash-at-every-write.md)).

Between two packages of your own that always work together, you don't need one. Test them together. And what stands behind the seam in the test should be a small working implementation, and not a list of expected calls ([Module 6](../06-go-production/12-testing-in-go.md#fakes-not-mocks) explains why). Whether it behaves like the original is the topic of the [next chapter](./03-the-fake-that-lies.md).

## What breaks this design?

- **The shell becomes thick again.** "Just one `if` in the loop" is how rules move back to where nobody can test them. If the shell needs its own tests for rules, the border is in the wrong place.
- **`decide` gets a wrong picture of the world.** It's told `elapsed`, and who measures it? If the shell passes the wall clock instead of a monotonic one, all 1,821 courses are right and production is wrong.
- **Enumerating stops working.** Five answers and six attempts are few. With 10 answers and 10 attempts, it's 10 billion. Then you choose at random, with a seed ([Chapter 5](./05-properties-and-models.md)).
- **Dependencies have hidden inputs as well.** A library that asks for `time.Now()` itself undermines everything. Read what you include in your core.

## Experiment

```bash
cd projects/labs
go run ./18-testing/hiddenlab       # under a second
go test -v ./18-testing/hiddenlab   # the same component with synctest
```

1. The lab doesn't have the hidden input "environment variable" yet. Add `REPORT_CURRENCY`. In which of the two groups is it?
2. Add a rule: after two answers "silent" in a row, give up. First as a rule in `play`, then in `decide`. How long do all courses take now?
3. Run the tests of a project of yours with `TZ=Pacific/Kiritimati` (UTC+14) and with `TZ=Etc/GMT+12`. What turns red?

## Exercises

1. **Review.** What are the hidden inputs here, and which of them will a repetition show?
   ```go
   func cacheKey(params map[string]string) string {
       s := os.Getenv("REGION")
       for k, v := range params {
           s += k + "=" + v + "&"
       }
       return s + time.Now().Format("2006-01-02")
   }
   ```
   What does this function do to the hit rate of the cache?
2. **Design.** The job queue (P2.7) decides after each failure whether a job is repeated, when, or whether it goes to the dead-letter queue. Write the signature of `decide`. What's in the state? How many courses are there with three results and five attempts?
3. **Debugging.** A test compares `json.Marshal(result)` with a file. It's red about once in 300 runs. `encoding/json` sorts the keys of maps. Where else could the order come from? Name three places.
4. **Decision.** A colleague passes a `Clock` interface through 40 functions. Which of them really need one?

## Common misconceptions

- **"I've run it 1,000 times, so it's deterministic."** For clock, computer and time zone, you've run the same experiment 1,000 times.
- **"Random tests aren't reproducible."** They are, if the seed is an input and is printed when the test fails.
- **"Testable code needs interfaces everywhere."** It needs *values*. A function from values to values needs no interface at all.
- **"Dependency injection is a framework."** It's a parameter.

## Interview perspective

"How do you make this testable?" is often answered with "I'd mock the database". A better answer first asks what the code decides. Take the retry example: draw the border between *deciding* and *doing*, say what the state contains, and mention that you can then go through all courses of events instead of five examples. Candidates who come up with the time zone and the tie by themselves have usually paid for it before.

## Solution to the prediction

Clock, computer and time zone: **1** result each, so repeating shows nothing. Map: **3** (a tie between three cities). Addition: **2**. Chance: **60**, one for each sale. All together, 176 different texts from the same argument.

## Summary

A function that gives different answers to the same question has inputs that nobody has declared. Some of them show up when you repeat the test, and others only on another day or in another place. Make them parameters, and pass values rather than sources. Then separate deciding from doing: a decision without a clock and a network can be tested in *all* courses of events, and that finds errors that no example shows. Where rebuilding is too expensive, `synctest` gives you a simulated clock for free.

## Further reading

- [Testing Time (and other asynchronicities)](https://go.dev/blog/testing-time) — Damien Neil, Go blog (type: article). Why `synctest` exists, what "durably blocked" means, and why a mutex doesn't count.
- [Boundaries](https://www.destroyallsoftware.com/talks/boundaries) — Gary Bernhardt (type: talk, 45 min). The origin of "functional core, imperative shell".
- [Go specification: For statements with range clause](https://go.dev/ref/spec#For_range) (type: specification). One sentence about maps that explains a whole class of flaky tests.
