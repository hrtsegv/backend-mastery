---
title: "Two hundred tests, and a deleted customer came back"
sidebar_label: Properties and models
description: "Compare a store with a simple map while a generator invents thousands of calls. What decides whether errors are found isn't the number of runs: it's how few keys there are and how long a sequence is. Measured with five planted errors, and with sequences shortened from 53 steps to 2."
---

# Two hundred tests, and a deleted customer came back

*This story is constructed. The numbers are measured below.*

A small key-value store has 200 tests. Put, get, delete, merge, restart: every function has been tested, many in pairs. In production, a customer who had been deleted weeks before appears again.

The error needs this: a value is written, and its file is closed. Then the key is deleted, and the deletion is in a *newer* file. This newer file is merged, but the older one isn't. The merge sees a deletion, thinks "there's nothing left to delete" and throws it away. After the next restart, the old value is the newest.

Every single step is in the 200 tests. This *order* isn't, and nobody would have written it down, because whoever thinks of it has already found the error.

:::tip[Predict first]
A generator invents calls to the store (put, delete, get, merge, reopen) and compares each answer with a Go map. It should find five planted errors, among them the one from the story. (1) Does it find them faster with 3 or with 5,000 different keys, and by what factor? (2) What happens with only *one* key? (3) Can a sequence be too short to find an error, no matter how often you repeat it?
:::

## The idea: say what's true, and let a machine search

An example says: for *this* input, *this* comes out. A **property** says something about *all* inputs. Then a generator can invent the inputs.

The difficulty isn't the generator. It's finding a sentence that's always true. For a component with state, there's one that nearly always works: **it behaves like something much simpler.** A key-value store, with all its files, indexes and merges, should behave like a `map[string]string`. The map is the **model**.

```go
store, model := open(disk), map[string]string{}
for i := range steps {
	switch op := random(r); op.kind {
	case "put":
		store.Put(op.key, op.value)
		model[op.key] = op.value
	case "delete":
		store.Delete(op.key)
		delete(model, op.key)
	case "merge":  store.Merge(op.n)   // the model does nothing
	case "reopen": store = open(disk)  // the model does nothing
	}
	if got, want := store.Get(op.key), model[op.key]; got != want {
		t.Fatalf("seed %d, step %d: %q, not %q", seed, i, got, want)
	}
}
```

Look at the two lines with "the model does nothing". That's the whole specification of `Merge`: *you mustn't notice it.* No example expresses this as briefly.

## What decides whether it finds anything

`proplab` uses a store of about 300 lines in the style of Bitcask: every change is appended to a file, an index in memory says where the newest value is, and `Merge` throws away old ones. Five errors can be switched on:

| | The error |
|---|---|
| WrongPlace | after a change of file, the index points into the old one |
| EmptyIsGone | an empty value looks like a deletion |
| MergeStale | `Merge` brings back an old value although there's a newer one |
| MergeRevives | `Merge` forgets a deletion too early (the story) |
| TenBeforeTwo | the files are read in the order 1, 10, 11, 2 |

### How many keys?

Steps until the error is found, median of 31 searches, sequences of 100 steps:

| Different keys | 1 | 3 | 20 | 200 | 5,000 |
|---|---:|---:|---:|---:|---:|
| WrongPlace | 9 | 9 | 8 | 8 | 8 |
| EmptyIsGone | 304 | 97 | 34 | 34 | 34 |
| MergeStale | 23 | 23 | 38 | 245 | **4,229** |
| MergeRevives | **never** | 353 | 88 | 271 | **4,880** |
| TenBeforeTwo | 72 | 72 | 72 | 81 | 997 |

The intuition says: as many different keys as possible, so that many cases are covered. **It's the other way around.** Most errors of a store need the *same* key several times: written, overwritten, deleted, merged. With 5,000 keys, two calls hardly ever meet.

But one key is too few. `MergeRevives` can't be found with it at all. For a file to be closed, somebody has to go on writing, and with a single key, everything that's written replaces what was deleted.

So: **few keys, but more than one.** Between 3 and 20 is a good range, and it's worth mixing. The same is true for customers, accounts, nodes. If your generator uses `uuid.New()` for each call, it tests nothing but insertion.

### How long is a sequence?

With 3 keys, and *up to* 300,000 steps in total:

| Steps per sequence | 5 | 10 | 30 | 100 | 1,000 |
|---|---:|---:|---:|---:|---:|
| WrongPlace | 18 | 9 | 9 | 9 | 9 |
| EmptyIsGone | 214 | 189 | 101 | 97 | 97 |
| MergeStale | 1,430 | 58 | 23 | 23 | 23 |
| MergeRevives | **never** | **never** | 2,339 | 353 | 291 |
| TenBeforeTwo | **never** | **never** | **never** | 72 | 72 |

`TenBeforeTwo` needs ten files. A sequence of 30 steps never produces ten files, so you can run it for a year. **A generator that can't create a state is a test that's always green for it**, and it doesn't tell you.

Therefore measure your generator: how often was there a merge with two files or more? How many files were there at most? How often did a `Get` find something at all? Three counters at the end of the test are enough. Without them, "a million cases" isn't a statement.

## Shortening

The generator finds `EmptyIsGone` after a median of 53 steps. Nobody wants to read 53 steps. So the test leaves steps out, and looks whether it still fails: first half, then smaller pieces, then single steps, then shorter values. This is called *shrinking*, and in its general form [delta debugging](https://courses.cs.washington.edu/courses/cse503/10wi/readings/zeller-tse2002.pdf). In the original paper, 95 user actions that crashed a browser became 3.

| | Found after | Shortened to | Repetitions |
|---|---:|---:|---:|
| WrongPlace | 9 | 4 | 24 |
| EmptyIsGone | 53 | **2** | 16 |
| MergeStale | 23 | 5 | 28 |
| MergeRevives | 60 | 14 | 91 |
| TenBeforeTwo | 64 | 30 | 172 |

What's left is nearly an explanation:

```text
Put(k1, "qqqqqqqqqq")
Put(k0, "lllllllllll")
Put(k1, "kkkkkkkk")
Merge(1)
→ k1: the store says "qqqqqqqqqq". The map says "kkkkkkkk"
```

The first file with the old `k1` is merged, and the copy wins against the newer value. If you've read the code of `Merge`, you know the line.

Shortening has a condition that isn't obvious: **the sequence must be data.** If the test calls `rand` in between, or decides "delete a key that exists right now", then leaving out step 7 changes everything that comes after it. Generate the whole list first, and make every step valid in every state. `TenBeforeTwo` also shows the limit: ten files need about 30 writes, and no trick makes fewer of them.

### With a library

[`rapid`](https://pkg.go.dev/pgregory.net/rapid) does both for you, inventing and shortening. The methods of a type become the possible steps, and `Check` runs after each of them:

```go
var keys = rapid.SampledFrom([]string{"a", "b", "c"}) // few!

func (m *machine) Put(t *rapid.T) {
	k := keys.Draw(t, "key")
	v := rapid.StringMatching(`[a-z]{0,11}`).Draw(t, "value")
	must(t, m.store.Put(k, v))
	m.model[k] = v
}

func TestStoreLikeAMap(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := newMachine(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}
```

It finds `EmptyIsGone` in the first attempts and shortens it to `Put(a, "")`, `Reopen`. `MergeRevives` takes 50 test cases, `TenBeforeTwo` 37. If a test fails, `rapid` writes the case to a file, and the next run starts with it.

**[Common practice]** Take the library for ordinary tests, and write a loop of your own if you want to control *how* the world is built (crashes, time, several nodes). The loop has 30 lines, and you'll need it in [Chapter 8](./08-crash-at-every-write.md).

## If there's no model

Not everything behaves like a map. Other sentences that are always true:

| Kind | Example |
|---|---|
| There and back | `Decode(Encode(x)) == x` |
| Something that never changes | the sum of all accounts stays the same |
| Nothing gets lost | input and output of a sort contain the same elements |
| Twice is like once | `Apply(event)` twice, same state ([idempotency](../11-distributed-foundations/index.md)) |
| Another way, same goal | one batch of 100 = 100 batches of 1 |
| Order doesn't matter | two events for different customers |
| Old and new agree | the rewritten function and the one that it replaces |

The last one is the most useful for everyday work and the least known. When you replace a calculation, you already *have* the model: the old one. Let both run against random inputs, or against last month's data.

How do they compare? In an [experiment by John Hughes](https://research.chalmers.se/publication/517894/file/517894_Fulltext.pdf) with a search tree and planted errors, properties with a model needed 5.8 test cases on average, those of the "another way" kind 56, and conditions on single results 77. His advice: if time is short, take the model. **[Approximation]** The factor depends on the example. The reason doesn't: the model checks the *whole* result.

## What it doesn't prove

Without a planted error, the lab ran 2,000,000 steps and found no difference. Is the store correct?

It's correct *for what this generator does*. It has one goroutine, no crash, no full disk, values of up to 11 characters and files of 64 bytes. Everything outside of that hasn't been examined. In [Chapter 8](./08-crash-at-every-write.md), the same store with six other errors passes this test without any trouble, and loses data at the first power failure.

There's a second gap: **the model can be wrong in the same way.** If you believe that an empty value is a deletion, you'll write that into both. A model is most useful if it's so simple that you can see that it's right. If it has 300 lines, then you have two implementations and no truth.

## What breaks this design?

- **The model has no opinion about errors.** What should happen after `ErrDiskFull`? A map doesn't know. You have to allow several states then ([Chapter 8](./08-crash-at-every-write.md) does that).
- **Red once, never seen again.** The seed has to be in the message, and has to be sufficient: no clock, no map order, no goroutines ([Chapter 2](./02-hidden-inputs.md)).
- **Random in CI.** Each run looks somewhere else, so a pull request can turn red for an error that has existed for years. That's good news with bad timing. Many teams use a fixed seed for pull requests and new ones every night.
- **Found cases get lost.** Each one that was found becomes an ordinary test with a name. The generator won't necessarily find it again.
- **The small file size.** 64 bytes per file make rare things frequent. If the constant isn't adjustable, the generator needs millions of steps for its tenth file. Make limits a parameter: buffers, page sizes, timeouts, batch sizes.

## Experiment

```bash
cd projects/labs
go run ./18-testing/proplab                          # 17 seconds
go test ./18-testing/proplab                         # rapid, no error
go test ./18-testing/proplab -bug MergeRevives   # rapid finds the story
```

1. Raise the file size from 64 to 4,096 bytes. Predict which errors are found later, and which won't be found any more.
2. Change the generator so that it mixes: 80% of the calls use 3 keys, 20% use 200. Compare with both columns.
3. Read `MergeRevives` in its shortened form, and explain in two sentences why the first `Put` is needed.

## Exercises

1. **Practice.** Write a model test for one of your projects: the LRU cache (P1.6) against a slow list, the pool (P1.3) against two counters, or [`minikv`](../07-storage-engines/12-project-minikv.md) (P2.3) against a map with snapshots. Measure with three counters what your generator really does.
2. **Thinking.** The model for a cache with an upper limit: what may `Get` return if the entry was evicted? Write the property so that it's right without knowing the eviction.
3. **Debugging.** A property test has been green for a year. The generator creates orders with `customer: uuid.New()`. The error in production: the *second* order of a customer gets the wrong discount. What do you change?
4. **Design.** What's the property of a rate limiter? Of a job queue? Of a function that splits an amount into installments?

## Common misconceptions

- **"More runs are better."** With 30 steps per sequence, `TenBeforeTwo` isn't found in any number of runs. First the shape, then the amount.
- **"Random keys cover more."** They *meet* less often, and errors are made of meetings.
- **"Property-based testing is for mathematicians."** "It behaves like a map" isn't mathematics.
- **"Then I don't need examples any more."** Examples explain what's meant. The found cases become examples, too.

## Interview perspective

"How would you test a storage engine?" is a gift if you know this chapter. Say in one sentence what the model is, which operations are allowed to be invisible (merge, restart), and why your generator uses only a few keys. Then name the limit by yourself: this test knows no crashes. That leads straight to the next question, and you've chosen it.

## Solution to the prediction

(1) With **3** keys. For the two merge errors, it's about 180 and 14 times faster than with 5,000. For errors where one call is enough, the number doesn't matter. (2) With one key, `MergeRevives` can't be found **at all**. (3) Yes. With 30 steps, `TenBeforeTwo` is never found, because ten files can't come into being.

## Summary

Instead of examples, write down a sentence that's always true, and let a generator look for a counterexample. For components with state, the best sentence is usually "it behaves like this simple model". Whether that finds anything depends on the generator: few keys, sequences that are long enough, small limits. Count what it really creates. Shorten what it finds, for which the sequence has to be data. And remember that it says nothing about what it can't create, such as crashes.

## Further reading

- [How to Specify It!](https://research.chalmers.se/publication/517894/file/517894_Fulltext.pdf) — John Hughes, 2019 (type: paper). Five ways to find properties, compared by the errors that they find. The best introduction there is.
- [`pgregory.net/rapid`](https://pkg.go.dev/pgregory.net/rapid) (type: documentation). Begin with `Check` and `StateMachineActions`.
- [Simplifying and Isolating Failure-Inducing Input](https://courses.cs.washington.edu/courses/cse503/10wi/readings/zeller-tse2002.pdf) — Zeller, Hildebrandt, 2002 (type: paper). The algorithm behind shortening. Read the first six pages.
