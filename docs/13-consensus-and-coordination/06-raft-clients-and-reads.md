---
title: "The leader answers from memory, and it isn't the leader any more"
sidebar_label: "Raft IV: clients and reads"
description: "Six ways to read from a Raft cluster, with their costs and the old values they return. How ReadIndex works, what a lease assumes about clocks, why the lease mode of a widely used library isn't safe even with perfect ones, and what a client must do with a missing answer."
---

# The leader answers from memory, and it isn't the leader any more

Writes go through the log. That costs a round trip and an `fsync`. But 95% of the requests are reads, and the leader has all the data in memory. Why should it ask anybody? It answers immediately, and the dashboard shows 0.0 ms.

Then the leader is cut off from the others. They elect a new one, and it confirms writes. The old one doesn't notice yet. For almost a second it answers questions with values that have been replaced for a long time, and says that they are current.

:::tip[Predict first]
A leader asks its followers "am I still the leader?" and may then answer reads for a while without asking again. For how long, if the followers wait at least one second before they elect somebody else? From which moment does this count: from sending the question, or from the answer? And what if its clock runs at half speed?
:::

## What a read has to know

A linearizable read ([Module 12](../12-replication-and-consistency/05-linearizability.md)) returns the newest value that was confirmed *before the read began*. The leader has two gaps in its knowledge:

1. **Am I still the leader?** There could be a new one that has confirmed something newer.
2. **Do I know what is committed?** Directly after its election, no. It has all committed entries, but doesn't know which ones they are ([Chapter 4](./04-raft-safety.md#the-trap-figure-8)).

The second one is solved with the empty entry: no reads before it is committed. The first one is the subject of this chapter.

## Six ways

| | How | Asks somebody? |
|---|---|---|
| **any server** | answer from memory | no |
| **leader, without asking** | answer if I believe that I lead | no |
| **as an entry in the log** | write "read x" into the log, and answer when it gets executed | a majority, with `fsync` |
| **ReadIndex** | remember the commit index, ask a majority once whether I still lead, then answer | a majority, without `fsync` |
| **a lease**, in two versions | the last answer of the majority is recent, so nobody else can lead yet | no, but it needs a clock |

ReadIndex works like this:

```mermaid
sequenceDiagram
    participant C as Client
    participant L as Leader
    participant F as Followers
    C->>L: get x
    Note over L: commitIndex is 41.<br/>Remember it: this read needs 41
    L->>F: heartbeat, term 8
    F-->>L: yes, term 8 (a majority)
    Note over L: So I was still the leader<br/>AFTER the read began
    Note over L: wait until 41 has been executed
    L-->>C: x = 5
```

It is correct because the confirmation comes *after* the read has begun. At this time, no other leader could have committed anything that is newer than index 41. One round confirms any number of waiting reads. And a *follower* can do it as well. It asks the leader for the index, waits until it has executed up to there, and answers itself. So the data comes from the follower, and only a small question goes to the leader. This is how etcd does it **[Implementation detail: etcd 3.7]**.

## What it costs

`readlab` uses etcd's Raft library in virtual time: three servers, 100 writes and 1,000 reads per second.

| | Same region (0.25 ms) p50 | p99 | Far apart (45 ms) p50 | Messages per read |
|---|---:|---:|---:|---:|
| any server / leader without asking | 0.0 ms | 0.0 ms | 0.0 ms | 0 |
| a lease that counts from sending | 0.0 ms | 0.0 ms | 0.0 ms | 0.1 |
| ReadIndex | **0.5 ms** | 3.2 ms | **90.0 ms** | 4.3 |
| as an entry in the log | 3.1 ms | 8.9 ms | 92.5 ms | 8.1 |

In one region, ReadIndex costs half a millisecond. Hardly any application notices that. Between continents, a lease saves 90 ms. That is the only case in which it is worth thinking about.

## What it returns when something is wrong

Now the leader gets into trouble for 5 seconds. Clients go on reading from it, 100 times per second, as long as it believes that it leads. Others write to whoever leads at the time. 100 runs:

| | Leader is cut off: old values | Leader stands still: old values | Cut off, clock at half speed: old values |
|---|---:|---:|---:|
| leader, without asking | 2,820 of 15,268 | 358 of 358 | 16,916 of 29,995 |
| the library's lease mode | **2,912** of 15,132 | 365 of 10,052 | 16,922 of 29,817 |
| a lease that counts from sending | **0** of 7,467 | **0** of 9,711 | **2,339** of 15,077 |
| ReadIndex | **0** of 0 | **0** of 9,690 | **0** of 0 |
| as an entry in the log | 0 of 0 | 0 of 9,704 | 0 of 0 |

Without asking, the oldest answer was 0.9 s behind when the leader was cut off, and 3.1 s when it stood still. ReadIndex returns nothing old. If the leader is cut off, it answers *nothing at all*. That is the price, and it is the right one.

The middle two lines deserve a section of their own.

## Leases: borrowed time

The idea: a follower that has heard from its leader doesn't vote for anybody else for one election timeout. If a majority has heard from me at time *t*, then nobody else can become the leader before *t* + timeout. Until then, I may answer without asking.

Three things have to be right for this.

**1. From which moment?** The follower's waiting time begins when it *receives* the heartbeat. The leader doesn't know when that was. It only knows that it was after *sending*. So it must count from sending. If it counts from the arrival of the answer, its lease is too long by one way of the network, or by any pause in between.

**2. Whose clock?** Both measure durations, on two different clocks. This doesn't require that they show the same time. It requires that they **run at about the same speed**. If the leader's clock runs at half speed, its 0.8 seconds last 1.6 seconds, and 2,339 old values come out of it. Such a clock is rare. A virtual machine that is moved or a wrongly corrected clock can produce it. That is why leases have a margin, and why they are an assumption, not a proof.

**3. Who is allowed to break the rule?** If a leader hands over its office on purpose, the successor doesn't wait for the timeout. Then the old one must give up its lease *before* it does this.

### The library's lease mode

etcd-io/raft has a switch `ReadOnlyLeaseBased`. The comment says that it depends on clocks that don't drift without bounds. In the experiment, all clocks are *perfect*, and still 2,912 of 15,132 answers are old. It is hardly better than not asking.

The reason is in the way the leader checks its majority. It does it once per election timeout, and asks: has a majority answered *since the last check*? If they answered shortly after a check and then never again, it only notices at the check after the next one:

```text
0.0 s   check: fine. Directly afterwards, everybody answers
0.1 s   the leader is cut off
1.0 s   check: somebody has answered since 0.0. Fine
1.1 s   the first follower may elect somebody else
2.0 s   check: nobody has answered since 1.0. The leader resigns
```

Between 1.1 and 2.0 seconds, two servers may believe that they lead. The lease isn't "one timeout after the last contact". It is up to two.

This is known: [issue 166](https://github.com/etcd-io/raft/issues/166) has been open since February 2024, and a [paper from 2025](https://arxiv.org/html/2512.15659v2) on leases in Raft mentions it. It can be reproduced with three bare nodes of version 3.7.0 and perfect clocks. **etcd itself isn't affected.** Its server doesn't set this option and uses ReadIndex **[Implementation detail: etcd 3.7.5]**. But systems that use the library may have switched it on.

The lesson isn't "leases are bad". The one that counts from sending is correct with good clocks. The lesson is that you have to find out *what a lease is measured from*, also if somebody else has implemented it. Ongaro's dissertation recommends ReadIndex and leases only if performance demands it.

## Followers for reading

Reading from any server is fast, and the value can be old. How old? Normally a few milliseconds, and after a problem, any age. A follower that is cut off answers for hours if nobody stops it.

If that is acceptable, limit it: "at most 5 seconds old". The follower needs a sign of life from the leader for this, with the position and the time. Or you give the client a position ("at least up to index 41") and get the [session guarantees](../12-replication-and-consistency/03-lag-and-session-guarantees.md) of Module 12.

| Read | For |
|---|---|
| linearizable (ReadIndex) | locks, "does this name exist?", everything on which a decision depends |
| at least position X | the user's own changes |
| any server, limited age | lists, dashboards, configuration that changes rarely |

## What a client has to do

**Find the leader.** Ask any server. If it isn't the leader, it names the one it knows. Try the others after a refusal, with a pause. After an election, everybody arrives at the new leader at once.

**Repeat a write without an answer, but with the same number.** No answer means: maybe. The entry may be committed, may still be, or never. If the client sends the command again, it may be executed twice. So each client gets a session, and each command a number. The *state machine* remembers the last number and its answer. [Chapter 12](./12-exactly-once-effects.md) builds this.

**Know the end.** A client that asks forever is no better than a system that hangs. Give each operation a deadline ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md)), and pass on three results: yes, no, unknown.

## What breaks this design?

- **"The leader knows everything."** It knows everything that *it* has confirmed.
- **A lease measured with the wall clock.** NTP turns it back, and the lease lives longer. Use the monotonic clock: in Go, `time.Since` and no `Round(0)`.
- **A check before the work, and then a pause.** "Is my lease valid? Yes." GC for 2 seconds. "Here is your answer." Check *directly before* sending, too. A small gap always remains.
- **ReadIndex without the empty entry.** Directly after an election, the commit index is too low.
- **The driver's default.** Look up whether your client reads linearizably. etcd does. Consul's default mode relies on a lease of the leader, and its documentation describes the window in which an old leader returns old values. ZooKeeper reads from the server that you happen to be connected to.
- **Read, think, write.** Both reads and writes are linearizable, and still a change gets lost, because somebody else was in between. You need a condition: "only if it's still revision 41".

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/readlab      # 13 seconds, no server needed
```

In `renew`, the lease lasts 0.8 s. Set it to 1.2 s and predict in which of the three scenarios old values appear. Then let it count from the *answer* (`s.Clock()` inside the function) with 0.8 s. Is this visible in the results? Why does it need a certain kind of pause to show?

## Exercises

1. **By hand.** The leader has commit index 41. At 10:00:00.000, a read arrives, and at .001 a write (index 42). At .003, the majority confirms the write, at .004 also the heartbeat for the read. May the read return the value *with* 42? The one without? Must it be one of the two?
2. **Calculation.** Election timeout 1 s, clocks differ in speed by up to 200 ppm. How large must the margin of a lease be? What about a virtual machine that stands still for 800 ms while it is moved: does its monotonic clock continue?
3. **Code review.** `if time.Now().Before(r.leaseUntil) { return r.data[key], nil }`. Name two gaps. Which of them can you close, and which only make smaller?
4. **Design.** 200,000 reads per second for feature flags, 5 writes per hour, three regions. Which kind of reading do you choose? What do users see when a region is cut off?

## Common misconceptions

- **"Reading from the leader is linearizable."** Only if it has asked, or has a correct lease.
- **"Leases need synchronized clocks."** They need the same *speed*, not the same time.
- **"ReadIndex is slow."** 0.5 ms in one region, and one round serves many reads.
- **"A library with a proof does everything right."** The proof belongs to the protocol. The switch in the library is code.

## Interview perspective

"How do you read linearizably from Raft?" Begin with why the obvious way is wrong: the leader could have been replaced. Then three solutions, by price: through the log, ReadIndex, a lease. For ReadIndex, say *when* the confirmation must come: after the read has begun. For a lease, name the assumption (the clocks' speed) and the starting point (when the question was sent). If you then add that you'd take ReadIndex in one region because it costs half a millisecond, you have shown judgment.

## Solution to the prediction

At most one second, minus a margin, and counted **from sending** the question. If it counts from the answer, the followers' second may already have begun earlier.

With a clock at half speed, the lease lasts twice as long in reality, and it returns old values: 2,339 of 15,077 in the experiment. ReadIndex returns none, because it uses no clock.

## Summary

A leader can't know on its own whether it still is one. It may only answer linearizably if a majority has confirmed this after the read began (ReadIndex, a round trip without `fsync`), or if the confirmation is so recent that nobody else can lead yet (a lease). The lease counts from sending, needs a margin, and depends on the speed of the clocks. The lease mode of etcd's library counts too generously and returns old values, while etcd itself uses ReadIndex. A follower may answer too, if it gets the index from the leader or if the reader accepts a limited age. Clients repeat writes with a number, and know that no answer means "maybe".

## Further reading

- [Consensus: Bridging Theory and Practice](https://web.stanford.edu/~ouster/cgi-bin/papers/OngaroPhD.pdf) — Diego Ongaro, 2014 (type: dissertation). Chapter 6: sessions, ReadIndex (6.4) and the warning about leases.
- [LeaseGuard: Raft Leases Done Right](https://arxiv.org/html/2512.15659v2) — 2025, accepted at SIGMOD 2026 (type: paper). How to make leases safe and quickly available again, and which implementations aren't.
- [etcd API guarantees](https://etcd.io/docs/v3.7/learning/api_guarantees/) — etcd documentation (type: documentation). What etcd promises for reads and writes, and what not for leases.
