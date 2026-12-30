---
title: "We pulled the plug a hundred times, and it wasn't the plug"
sidebar_label: "P4.3: Chaos and verification"
description: "Phase 7 of the capstone: real processes, real accidents, and a history that's compared in the end. Which accident finds which mistake, why kill -9 can't find the most expensive one, how many attempts chance needs, and what to write into a runbook."
---

# We pulled the plug a hundred times, and it wasn't the plug

*This story is constructed. Its numbers are measured below.*

"We've tested it properly," says the slide. A script kills the leader with `kill -9` under full load, waits, starts it again, and compares. 119 times in one night. Every confirmed record is there, and none is there twice. The team is proud of it, and rightly: most teams don't do that.

In March, a fuse blows in the data center. All three machines are off for four minutes. Afterwards, thousands of confirmed records are missing.

They look for the error for two days. Then somebody finds it in the configuration of the virtual machines: the disks were set to answer `Sync` immediately, "for performance". For two years, no record had been safe at the moment when it was confirmed. And the script hadn't noticed it, because it *can't* notice it: `kill -9` ends a program. It doesn't end the operating system. What the program has written is in the page cache, and the page cache doesn't die with it.

I repeated both nights with the finished broker. All disks lie: `Sync` says "done" and does nothing.

| All disks lie | Accidents | Confirmed records | … still there in the end |
|---|---:|---:|---:|
| `kill -9` | 119 in three runs | 169,982 | **169,982** |
| loss of power, one machine at a time | 37 in one run | 11,074 | **0** |

*(Three brokers, four partitions, 400 batches of two records per second, 70 seconds per run. The second line is one of three runs. In another one, all 8,166 records were gone, and in the third, the cluster didn't come back at all.)*

**119 accidents, all green, and a broker that has never made sure that anything is on a disk.** It would have passed a thousand of them, too.

:::tip[Predict first]
There are 16 planted errors in a broker, for example "confirms before the `Sync`" or "elects somebody who isn't in sync". And there are nine kinds of accidents: `kill -9`, loss of power, a cut network, a slow disk, and so on. (a) Which of the nine finds the most errors? (b) Is there an error that none of the nine finds within a minute? (c) An error only shows when the accident falls into a window of 1 ms after a batch, and there are 50 batches per second. How many random accidents do you need to hit it with 95% certainty?
:::

## What the simulation can't know

Your broker has passed `everything`, thousands of runs with crashes. Why another test?

Because in the simulation, everything around the core is *mine*: the disk, the network, the clock, the loop that calls `Tick`. In production, it's *yours*, and nobody has tested it so far. The list of what can only go wrong in a real process is long:

- `Output` is called, but the messages leave before the files are synced, because two goroutines share the work
- a connection stands still without an error, and the one who sends waits forever
- a message arrives in two pieces
- the disk takes 300 ms for a `Sync`, and in this time, nobody calls `Tick`
- the program is stopped for three seconds (a full memory, a virtual machine that's being moved), and then goes on *as if nothing had happened*
- the port is taken, the directory belongs to somebody else, the disk is full

| | Simulation (phases 1 to 5) | Real processes (this chapter) |
|---|---|---|
| Runs | thousands of hours in minutes | one second per second |
| Repeatable | exactly, with the seed | no. The accidents are the same, the interleaving isn't |
| Finds | mistakes in the rules | mistakes in the loop, the sockets, the files, and the operation |
| When it's red | read the story | first ask whether the *test* is wrong |

The last line is meant seriously. In this phase, you'll find about as many mistakes in your test as in your broker. That's normal. [Module 18](../18-testing/index.md) says why you need to see each test red once.

## Milestone 7a: a history that remembers

A chaos test has three parts, and two of them are boring: a load, accidents, and a **comparison at the end**. The third one is what most people save on, and then they've tested that the program starts again.

The load writes down everything that anybody was *told*, at the moment when they were told:

| What happened | What's now known | What would be an error at the end |
|---|---|---|
| `confirmed, offset 512` | `P3/88` is at 512 | something else is there, or nothing |
| an error, or no answer | nothing at all | – |
| a reader saw `P3/88` at 512 | it was final | it isn't there, or a second reader sees something else |
| end | every producer has sent 0, 1, 2, … | one twice, one missing in the middle, wrong order |

**The second line is the most important one.** After a timeout, both are allowed: the record is there, or it isn't. If your test counts it as "failed, so it mustn't be there", it'll shout for no reason. If it counts it as "sent, so it has to be there", too. Three values, not two: yes, no, *unknown*.

And one thing that's easy to forget: **after the accidents, wait until the cluster is healthy, and then read everything from the beginning, from each partition.** Many losses are only visible to those who start at zero. The consumers who were there live have already seen the record.

`sluicereal` does all that. It starts your program as real processes, with a link between every two brokers that can be cut:

```go
sys := sluicereal.System{
    Command: func(s sluicereal.Start) *exec.Cmd { … }, // your sluiced
    Dial:    func(brokers map[int]string) (sluicereal.Client, error) { … },
}
c, err := sluicereal.New(dir, sys, sluicereal.Size{
    Brokers: 3, Partitions: 4, Copies: 3, MinInSync: 2})
report, err := sluicereal.Chaos{For: time.Minute, Seed: 1}.Make(c,
    sluicereal.Load{Producers: 8, Rate: 400, Records: 2, Readers: 1})
```

## Milestone 7b: take the power away

You can't really pull the plug a hundred times in one evening. So how do you test the most important promise, G1?

You remember what's safe. Each `Sync` that returns writes one line into a second file: "`00000042.log` is safe up to byte 81,920". For a power failure, kill the process, and then **cut every file back to what's in this list**. Files whose name was never synced with `SyncDir` disappear. Then start it again.

`sluicesim.Dir` does that if the variable `SLUICE_RECORD_SYNCS` is set, and `sluicereal` uses it for `Power`. If you've written your own `FS` for the files, build it in there. It's 40 lines, and they're the most valuable ones of this phase. [Jepsen](https://jepsen.io/analyses/nats-2.12.1) uses a complete file system for the same purpose, [LazyFS](https://github.com/dsrhaslab/lazyfs), because its programs can't be changed.

**[Approximation]** It's a friendly power failure. In a real one, a part of what wasn't synced may be there after all, in any order, also the later page without the earlier one. The simulation tests that with torn writes. Together, they're a good picture, and alone, none of them is.

## Milestone 7c: which accident finds which error?

This is the table that's missing in most projects with a chaos test. I planted 16 errors in the reference broker, one at a time, and exposed each one to nine kinds of accidents, three times, for 15 seconds each:

| Planted error | kill | power | all off | stop | cut | slow | bad disk | kill, power | bad disk, power |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| confirms before the `Sync` | · | 2 | **3** | · | · | · | · | · | · |
| forgets to sync the directory | · | 2 | **3** | · | · | · | · | · | · |
| confirms when only the leader has it | 3 | 2 | 2 | 3 | 3 | 3 | 1 | 1 | 3 |
| confirms with a majority, elects anybody on the list | 1 | · | 1 | · | 1 | 1 | · | · | · |
| cuts off everything after the high watermark | 3 | 3 | 3 | · | · | · | · | 1 | 1 |
| never cuts anything off | 2 | · | 2 | 3 | 2 | 3 | · | 1 | · |
| a follower reports before its `Sync` | · | 1 | **3** | · | · | · | · | · | · |
| shows readers everything that it has | 2 | 3 | 3 | 3 | 3 | 3 | · | 1 | 1 |
| doesn't recognize a repetition | 3 | 3 | 3 | 3 | 3 | 2 | 2 | 3 | 3 |
| **errors found, of 16** | **6** | **7** | **9** | **4** | **5** | **5** | **2** | **5** | **4** |
| the correct broker | · | · | · | · | · | · | · | · | · |

*(In how many of three runs the audit was red; "·" is none. "All off": all machines lose power at the same moment. "Kill, power": a `kill -9`, and right after the restart a power failure. Three brokers, 459 runs of 15 seconds, two sets of nine clusters at a time. With other seeds, single numbers change, for example a 1 into a 0.)*

Read it by columns first, because each column is a test that somebody could have, and be content with.

**`kill -9` finds six of the 16, and none of the three that forget a `Sync`** (lines 1, 2 and 7). That's the story from the beginning, as a column. Losing power one machine at a time finds all three, but not in every run, because the neighbours usually still have what one machine has forgotten. **All at once finds nine, in fact every error that was found by anything.** If you only have time for a single accident, take this one.

Now by lines. "Doesn't recognize a repetition" is found by everything, because each accident breaks a connection, and then somebody sends again. You'd notice this error on the first day. "A follower reports before its `Sync`" shows up in two of the nine columns, and it's the one that costs you the data center.

And now the lines that *aren't* in the table. **Seven of the 16 errors weren't found in any of their 27 runs:**

| Error | Who finds it |
|---|---|
| goes on after a failed `Sync` | the simulation. Here only with a *single* broker, in two of three runs |
| believes after a restart that what it reads is on the disk | the simulation |
| elects somebody who isn't in sync | the simulation |
| accepts a batch although one is missing before it | the simulation |
| still remembers what was cut off | the simulation |
| a leader believes what it knew in an earlier epoch | neither. Only `epochlab`, which tries all orders |
| goes on leading in the old epoch after a restart | neither. Only `epochlab` |

So a green chaos test of 15 seconds isn't a proof, and neither is one of an hour. The two test benches have different blind spots, and that's the reason to have both. The first line has a lesson of its own: three brokers *hide* this error, because the other two have the record and repair the damage silently. **A cluster is good at surviving mistakes, and that also means: at concealing them.**

### Chance, or a chosen moment?

Why isn't every error found in each run? Because many of them have a *window*. "Confirms before the `Sync`" only does harm if the power fails between the answer and the end of the `Sync`. Say that this takes 1 ms, and that there are 50 batches per second. Then one accident hits it with a chance of `50 × 0.001 = 5%`. To see it at least once with 95% certainty, you need `ln(0.05) / ln(0.95)` = **59 accidents**. With one accident every two seconds, that's two minutes. If the window is ten times smaller, it's 20 minutes, for *one* error of *one* kind.

So for windows of this kind, don't wait for chance. Three ways, in this order:

1. **Make the window larger.** A `Sync` that takes 300 ms instead of 1 is hit 300 times as often. That's what "slow disk" is good for: it doesn't test slowness, it tests *everything else* under slowness.
2. **Choose the moment.** A variable `SLUICE_DIE_AT=after-append-before-sync`, and the program ends itself there. Five such places, each one in its own test. It's ugly and works.
3. **Leave it to the simulation.** There, a crash can happen between any two lines, and a run costs milliseconds. That's what it's made for.

## My own list

I'd like to tell you what this phase has found *in my own code*, because the list is a more honest advertisement for the method than any table:

| What I saw | What it was | Could the simulation have found it? |
|---|---|---|
| records from strangers in a cluster | two clusters shared a port ([Chapter 21](./21-sluice-operation.md)) | no, there are no ports |
| "3,558 repetitions" without any accident | my *load generator* sent the batches of one producer in the wrong order | no, a mistake in the test |
| old version started, thousands of records gone | it took a new format for a torn write ([Chapter 22](./22-sluice-upgrades.md)) | only if somebody has the idea |
| even the *correct* broker is "not healthy after 20 s", in one of 27 runs | 44,000 connections in ten seconds, see below | no, there are no connections |
| the cluster doesn't get a leader any more | a `Sync` of 300 ms on *all* disks, longer than the timeouts of the controllers | yes, but nobody had asked |

**The line with the 44,000 connections** has cost me the most time. Some runs simply got stuck, in all kinds of accidents, with correct and with broken brokers. My explanation was "the computer is busy", and I nearly left it at that. Then I printed the logs of *all* brokers instead of one, and started 700 clusters. Those that got stuck did so in the same second, although they had nothing to do with each other. So it had to be something that they shared. The kernel had written it down long ago:

```text
nf_conntrack: table full, dropping packet
```

If a neighbour was dead, my broker connected again **without a pause**, thousands of times per second. Each attempt stays in a table of the kernel for up to two minutes, and this table has room for 262,144. When it's full, packets disappear, for *every* program on this computer. One line repaired it: wait for 50 ms before the next attempt. The same accident then took 484 connections instead of 43,920.

You've known the rule since [Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md): no repetition without a pause. It also applies to connections, and also to tests. And there's a second one: **"probably the load" isn't a result.** It's the place where you've stopped looking.

**The last line** is worth a closer look, too, because it *looked* like an error in the broker at first. In a new cluster, each `Sync` takes a little longer than usual. How long until all partitions have a leader?

| Each `Sync` takes longer by | A leader everywhere after |
|---:|---:|
| 0 ms | 0.3 s |
| 20 ms | 0.7 s |
| 50 ms | 1.1–1.2 s |
| 100 ms | 2.1 s |
| 150 ms | 4.3–5.7 s |
| 200 ms | 4.5–6.8 s |
| 300 ms | **never** (three attempts of 10 s) |

*(Three brokers, `TestRealSlowDisks`, three starts per line.)*

The controllers write to the same disk, in the same loop, as everybody else ([Chapter 16](./16-sluice-controllers.md)). To elect somebody, they need several `Sync`s, one after the other. If those take longer than the others are patient, the next one begins an election before the first one is finished. Nobody has a wrong rule, and nobody ever becomes the leader. Two of your numbers have to fit together: **the patience of the controllers must be many times longer than the slowest `Sync` that you want to survive.** That's in the design of Raft as an inequality, and here you can see it.

## From an accident to a runbook

Each accident that you can make at the push of a button is a page in the runbook, and the button is the exercise for it. Four lines are enough:

> **One broker is off the list for more than a minute.** *You see:* `partitions_out_of_sync > 0`, p99 normal. *That means:* no data is lost, but one more loss is one too many. *Look at:* is it running? Is its disk slow (`sync_seconds`)? Does it catch up (`behind_bytes` falling)? *Do:* wait if it's catching up. Restart it if its number of rounds stands still. **Don't restart another one.**

Write one for each of these classes. Then trigger it, give the page to somebody who doesn't know the system, and watch without helping:

| Class | Button | The mistake that people make under pressure |
|---|---|---|
| a broker is gone | `Kill` | restart the others as well, "to be safe" |
| a broker is slow | `Disk(id, "slow 300ms")` | wait. It hurts more than a dead one |
| the network is cut | `Isolate`, `Cut` | believe that the lonely one is right, because it says "I lead" |
| a disk reports an error | `Disk(id, "fail")` | try the `Sync` again ([Module 7](../07-storage-engines/02-durability-protocols.md)) |
| the disk is full | `Disk(id, "full")` | delete files by hand |
| no controllers | two brokers gone | force a leader before you know what's missing |

**[Common practice]** The last line needs a decision that belongs to people: "I'd rather lose the last few records than stand still." Kafka calls it an *unclean leader election*, and it's switched off by default. Give it a command of its own, with a sentence that has to be typed, and a line in the log that names who it was.

## Finished when

- your `sluiced` passes all nine kinds of accidents, for five minutes each, with five different seeds
- `Lie: true` with power failures is *red*. If it isn't, your test doesn't test what you think
- a `Sync` that reports an error ends the broker, and it starts again without having lost anything that was confirmed
- all three machines lose power at the same moment, 50 times. Nothing confirmed is missing
- you've planted at least five errors in your own broker, and know which accident finds each
- six runbooks, and one of them tried out by somebody else
- the list of your own findings exists, with the third column

## Experiment

```bash
cd projects/sluice
go test ./sluicesim -run TestRealChaos -real -v -secs 15         # all green
go test ./sluicesim -run TestRealChaos -real -v -secs 15 \
  -broken "confirms before the Sync"                             # who finds it?
```

1. Read the story of one kind that fails. Before you look at the name of the error: could you have found it from the story alone?
2. Add `-only kill -lie -secs 60`, and then `-only power -lie`.
3. Start it with `-brokers 1 -broken "goes on after a failed Sync"`, and with different seeds (`-seed 2`). Who finds it now? Why couldn't a cluster of three show it?

## Exercises

1. **Reasoning.** A chaos test runs every night for an hour and has been green for 90 days. Somebody asks: "So how large can the chance of an error per hour be at most?" Give a number for 95% certainty.
2. **Debugging.** The audit says: "partition 2, `P5/301` twice, at offsets 9,411 and 9,630". Which three explanations do you check, and in which order?
3. **Design.** You want to run chaos in production, once a week, on a real broker. What do you need before the first time?
4. **Decision.** The nightly test fails once in 40 nights, and always differently: "not healthy after 20 s". Repeat it automatically, up to three times?

<details>
<summary>Solutions</summary>

1. The rule of three: after n attempts without a hit, the chance is at
   most 3/n with 95% certainty. 3/90 per hour, so about 3%. That's
   *not* small: with 20 clusters running all year, it'd be thousands of
   times. "Green for 90 days" is a weak sentence, unless you know what
   the test can find at all.
2. First the test: did the producer really send it with the same
   number, or did it get a new identity after a restart? Then the
   memory: was there a change of leaders between the two, and does the
   new one rebuild its table of producers from the log? Then the age:
   had the broker forgotten the producer? A distance of 219 records
   under load is about a second, so I'd bet on the second one.
3. A way to stop it at once. Numbers that say "customers feel it", and
   that end it automatically. A time at which everybody's there. A
   hypothesis: "one broker dies, p99 stays below 500 ms". And the same
   accident passed in the test environment. If you're afraid of doing
   it, you know the first item for your list.
4. No. A test that may fail twice says nothing any more. But "not
   healthy after 20 s" may be the machine and not the broker: look at
   what all programs on it share. How long did a `Sync` take in these
   nights? What does the log of the kernel say? If the machine is the
   reason, repair *that*. If it isn't, you've found the hardest kind
   of error: it heals too slowly. This exercise isn't invented.

</details>

## Common misconceptions

- **"`kill -9` is the hardest test."** It's the hardest for the program, and the most harmless for the disk.
- **"Chaos testing means making a mess in production."** It means having a prediction and checking it. Without a prediction, it's just a mess.
- **"The test found nothing, so nothing's there."** Say what it *can* find first. The matrix is the answer to this question.
- **"After a timeout, the record wasn't written."** Unknown is a value of its own.

## What breaks this design?

- **Clocks.** None of my accidents turns a clock back. The core doesn't know any clocks, only `Tick`. But retention by time does, and the certificates do.
- **The slow kind of damage.** Bits that flip on a disk that nobody reads. Only somebody who reads and checks everything regularly finds that ([Module 7](../07-storage-engines/08-corruption-and-backups.md)).
- **Three brokers.** With five and two groups of failures at the same time, there are situations that don't exist here. The simulation has them, this bench could have them, and your laptop gets slow.

## Interview perspective

"How do you know that your system doesn't lose data?" The weak answer is "we have replication". The good one is a table with two columns: *what we do to it*, and *what that could find*. If you can add "and this error survives a hundred `kill -9`, that's why we also take the power away", nobody asks a second question. Then name the limit yourself: what your test can't find. That's not a weakness in the answer, it's the best part.

## Solution to the prediction

(a) The loss of power on all machines at once: nine of 16. `kill -9`, the one that everybody tests with, finds six, and none of those that forget a `Sync`. (b) Yes, seven, and each of them had 27 runs of 15 seconds, so nearly seven minutes. The simulation finds five of these, and two are only found by a program that tries all orders. (c) The chance per accident is `50 × 0.001 = 5%`, and `ln(0.05) / ln(0.95) = 58.4`, so **59**. With a window of 0.1 ms, it's 598.

## Summary

- The simulation tests your rules, chaos tests everything around them. You need both, and each finds something that the other can't.
- `kill -9` doesn't test durability. For that, you need to take away what was never synced.
- Load, accidents, and an exact comparison at the end, with "unknown" as a value of its own.
- A test is worth as much as the errors that you've seen it find.
- Every button for an accident is an exercise for a runbook.

## Further reading

- [Jepsen: NATS 2.12.1](https://jepsen.io/analyses/nats-2.12.1) (type: test report). Read section 3.5: one single power failure and a slow network are enough. And then read what the default setting was.
- [LazyFS](https://github.com/dsrhaslab/lazyfs) (type: tool). A file system that forgets what wasn't synced, for programs that you can't change.
- [Module 18: Every interleaving](../18-testing/07-every-interleaving.md) and [Module 17: Chaos experiments](../17-reliability/10-chaos-experiments.md) (type: chapters in this book).
