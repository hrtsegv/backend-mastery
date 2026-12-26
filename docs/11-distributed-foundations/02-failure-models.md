---
title: "Nobody can see that a server is dead"
sidebar_label: Failure models
description: "Five ways to fail and what each one costs, why silence is the only sign of death, timeouts measured as false alarms against detection time, FLP without the proof, and the rule that follows: a wrong timeout may make you slow, never wrong."
---

# Nobody can see that a server is dead

In November 2020, a switch in one of Cloudflare's data centers broke, but only partly. Some machines could reach each other, others couldn't. In a cluster of three etcd servers, one lost its connection to the leader but could still talk to the third. It concluded that the leader was dead and called an election, again and again, and the cluster accepted no writes. Two database clusters depended on it and promoted a new primary, although the old one was healthy. The API of the company was impaired for [six hours and 33 minutes](https://blog.cloudflare.com/a-byzantine-failure-in-the-real-world/).

No server was dead at any time. That was the problem. Software is usually prepared for machines that stop, and real machines have more imagination.

:::tip[Predict first]
A server sends one heartbeat per second. About every 17 minutes it stands still for 1 to 4 seconds, for example because of garbage collection or a busy hypervisor. You declare it dead after a certain silence. How many false alarms per day do you expect with a timeout of 3 seconds? With 5? How much later do you find a *real* crash with 5 instead of 3?
:::

## Five ways to fail

A **failure model** is the list of failures that a design is prepared for. For everything else, it promises nothing. So always ask of a system: which list?

| Model | What can happen | What it takes to survive | Who assumes this |
|---|---|---|---|
| **Crash-stop** | A server stops and never comes back | a second one | textbook algorithms, many homemade failovers |
| **Crash-recovery** | It stops, and comes back later with what is on its *disk* | write to the disk *before* you promise something | Raft, databases |
| **Omission** | Single messages get lost, in one direction or both | repeat, count, confirm | everything on a network |
| **Timing** | Everything arrives, but too late | no conclusion about correctness from time | everything with pauses and shared hardware |
| **Byzantine** | A server says wrong things, or different things to different people | signatures, and more than two thirds that are correct | blockchains, aircraft |

Two of these lines cause most of the damage in ordinary companies.

**Crash-recovery** is underestimated because the server *returns*. If it promised something ("I vote for you", "your data is safe") and only kept it in memory, it comes back without this memory and promises the opposite. A majority of servers with amnesia isn't a majority. That is why Raft writes a vote to the disk before it answers ([Module 13](../13-consensus-and-coordination/04-raft-safety.md)), and why [`fsync` belongs before the confirmation](../08-databases/08-wal-and-recovery.md).

**Byzantine** failures sound like attackers, but most of them are bugs and broken hardware: a bit that flips in memory, a wrong version that writes nonsense, a switch that tells each side a different story. Inside a company, nearly nobody pays the price for full protection. **[Common practice]** Instead, one turns wrong data into an omission: check it with a checksum, and throw away what doesn't match ([Chapter 10](./10-designing-for-partial-failure.md)).

The model also decides how many servers you need. To tolerate *f* failures:

| | Servers | For *f* = 1 | Reason |
|---|---:|---:|---|
| Only keep a copy of the data | *f* + 1 | 2 | one survives |
| Agree on something, crashes only | 2*f* + 1 | 3 | two majorities always share a server |
| Agree on something, with liars | 3*f* + 1 | 4 | the shared server might be the liar |

## Silence is the only sign

How do you find out that a server has crashed? It can't tell you. You notice that something *doesn't* arrive, and you conclude. A timeout is a guess about the reason for silence.

The guess can be wrong in two directions. Declare a server dead too early, and it is a false alarm. Too late, and requests go to a dead server. `detectlab` measures both for the server in the prediction, over 30 days:

| Dead after a silence of | False alarms per day | A crash is found after |
|---|---:|---:|
| 1.5 s | 92.4 | 1.0 s |
| 3 s | 55.5 | 2.5 s |
| 5 s | 0.5 | 4.5 s |
| 10 s | 0.0 | 9.5 s |

There is no right value in this table. There is only a price for each. Two more seconds of patience reduce the false alarms by a factor of 100, because no pause here lasts longer than 4 seconds, and the next heartbeat follows within one. What remains are the longest pauses, followed by a heartbeat that is a little late. So if you know your longest *normal* pause, you know the smallest reasonable timeout: this pause plus one interval.

Now multiply. 0.5 false alarms per day sounds good for one server. With 100 servers, it is one every half hour. And they don't come one by one: a busy network makes *all* heartbeats late at the same time.

## What does a false alarm cost?

That is the question that decides, and it isn't about networks:

| What you do after the alarm | If the server was alive | Reasonable patience |
|---|---|---|
| Send requests to the others | some load is distributed differently | about a second |
| Start its job somewhere else | the job runs twice | tens of seconds, and jobs that may run twice |
| Move its data to others | network and disks are busy for hours, for nothing | minutes |
| Promote a replica to primary | two primaries, lost data | only with agreement and fencing ([Chapter 8](./08-partitions-and-split-brain.md)) |

So one system needs **several timeouts for the same server**. Kubernetes works like this: when a node stops reporting, it first gets the state `Unknown`. By default, the node controller then [waits for five minutes](https://kubernetes.io/docs/concepts/architecture/nodes/) before it starts to evict the pods. The cheap reaction comes early and the expensive one late.

:::warning[The most expensive line of code]
`if time.Since(lastHeartbeat) > timeout { becomePrimary() }`. It turns a guess about the network into a fact about your data. Each time the guess is wrong, you have two primaries.
:::

## Alive, but useless

Some failures never produce silence. The server answers its health check in a millisecond, and every real request fails: a full disk, an exhausted pool, a broken network card that loses 5% of the packets, one of eight cores that is blocked. Researchers at Microsoft call this [**gray failure**](https://www.microsoft.com/en-us/research/publication/gray-failure-achilles-heel-cloud-scale-systems/), and define it by *who sees it*: the users see a failure, and the monitoring doesn't.

Three rules follow from this definition:

- **Measure where the users are.** The error rate of real requests at the caller is a better detector than any endpoint named `/healthz`.
- **Compare with the neighbors.** One instance with 5% errors, among others with 0.1%, is broken. If all have 5%, the problem is somewhere else, and removing them makes it worse ([Module 10](../10-scalability/07-load-balancing.md)).
- **Turn gray into black.** A process that notices that it is damaged should stop. A dead server is an easy case that everybody is prepared for. One that limps along is a hard case that nobody has tested.

## What FLP says, and what follows

In 1985, Fischer, Lynch and Paterson [proved](https://groups.csail.mit.edu/tds/papers/Lynch/jacm85.pdf) a result that is now known by their initials. In a system without any limit on delays, no deterministic protocol can guarantee that the servers agree on a value in finite time, if even *one* of them may crash.

The idea without the proof: at some moment, the decision depends on a single message. If you wait for it, and its sender is dead, you wait forever. If you don't wait, and its sender was only slow, you may decide something different from what it decided. Silence looks the same in both cases, and that is exactly the problem from above.

But etcd agrees on values all day long. How? It is a question of assumptions. FLP allows delays without any limit. Real networks are **partially synchronous**: they behave well most of the time, and nobody knows when the bad time ends. So all practical systems divide their promises into two groups:

| | Meaning | May it depend on timeouts? |
|---|---|---|
| **Safety** | nothing wrong ever happens: no two leaders in one term, no lost confirmed write | **never** |
| **Liveness** | something good happens eventually: there is a leader again, a request is answered | yes, it has to |

This gives you one sentence with which you can examine every design that contains a timeout:

> **If this timeout is wrong, may we become slow, or may we become wrong?**

Raft becomes slow: a wrong timeout causes an unnecessary election. The line in the warning above becomes wrong. This is the whole difference between a protocol and a script.

## Write down the model

A design document needs a paragraph of this kind. It takes five minutes, and it finds mistakes before the first line of code:

> *Servers can stop at any time and return with everything that they had written with `fsync`. Messages can get lost, arrive twice, arrive late, and arrive in a different order. A process can stand still for up to 60 seconds and continue as if nothing had happened. Clocks can differ by up to 500 ms; if they differ by more, we serve old data but don't lose any. We don't protect against servers that send wrong data on purpose. Damaged data is recognized by a checksum and thrown away.*

Each sentence is an assumption that somebody can check. The one on pauses is missing in most documents, and [Chapter 8](./08-partitions-and-split-brain.md) shows what it does to a leader.

## What breaks this design?

- **The detector itself is sick.** A monitoring server with a busy CPU reads all heartbeats too late and declares everybody else dead. Before you accuse a hundred servers at once, suspect yourself. Cassandra has a check for this: if its own process has [stood still](https://github.com/apache/cassandra/blob/cassandra-5.0/src/java/org/apache/cassandra/gms/FailureDetector.java), it doesn't declare others dead.
- **Heartbeats from the wrong thread.** A background goroutine sends "I'm alive" while all workers are blocked. Send the heartbeat from the place where the work is done, or let it report progress: "I have completed request 4711".
- **Reacting creates load.** Moving the work of a dead server makes the others slower, so they miss heartbeats, and more work is moved. Limit how many servers may be declared dead at a time.
- **The failure that wasn't on the list.** All replicas crash at the same moment because of the same bug and the same input. Copies protect against independent failures only.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/detectlab      # 3 seconds, no server needed
```

Look only at the four fixed timeouts for now. [Chapter 7](./07-failure-detection-and-membership.md) explains the rest. Compare environments 2 and 3: which timeout is good enough in both? In environment 4, heartbeats arrive every five seconds, and this timeout is useless. Which rule would have told you a good value for all of them?

## Exercises

1. **Design.** Choose timeouts for these reactions to a silent worker: show a yellow light, stop giving it new tasks, start its tasks elsewhere, delete its machine. Give the cost of a false alarm for each.
2. **Production.** Find the longest pause of a service that you operate: garbage collection, CPU throttling, disk, migration of the virtual machine. Is there a timeout anywhere that is shorter?
3. **Analysis.** A colleague's cache cluster has three nodes. A node that hasn't heard from another one for two seconds takes over its keys and accepts writes. Which failure model does this design assume? Describe a sequence that it can't survive.
4. **Code review.** Search your code for `time.Since(` in a condition. For each hit: slow or wrong?

## Common misconceptions

- **"The health check is green, so it works."** It shows that the health check works.
- **"We need a better failure detector."** You need reactions that survive a wrong one.
- **"FLP says that consensus is impossible."** It says that no protocol can *guarantee* an end under all delays. In practice, it takes milliseconds.
- **"Byzantine failures only concern blockchains."** A half-broken switch was enough for a six-hour incident.

## Interview perspective

"How do you know that a node is dead?" The strong answer begins with "I can't." Then comes the trade-off with numbers, then the better question: what happens if I'm wrong? Explain that safety must not depend on the timeout, and give an example of a cheap and an expensive reaction. If someone mentions FLP, one sentence on partial synchrony is enough: we never give up safety, and wait for better times.

## Solution to the prediction

About **55 false alarms per day** with 3 seconds, and **one every two days** with 5. A crash is found **two seconds later**, after 4.5 instead of 2.5 seconds. For most systems, that is an excellent deal.

## Summary

A failure model is the list of failures that a design survives. Write it down, and include servers that come back, messages in one direction, and long pauses. Death can't be observed, only silence, so each timeout is a guess with two kinds of errors. Choose it by the cost of the reaction, and use several for the same server. Correctness must never depend on it: a wrong timeout may cost time, but not data.

## Further reading

- [Impossibility of Distributed Consensus with One Faulty Process](https://groups.csail.mit.edu/tds/papers/Lynch/jacm85.pdf) — Fischer, Lynch, Paterson, 1985 (type: paper). Nine pages. The introduction is worth it even without the proof.
- [Gray Failure: The Achilles' Heel of Cloud-Scale Systems](https://www.microsoft.com/en-us/research/publication/gray-failure-achilles-heel-cloud-scale-systems/) — Huang et al., HotOS 2017 (type: paper). Short, with examples from Azure.
- [A Byzantine failure in the real world](https://blog.cloudflare.com/a-byzantine-failure-in-the-real-world/) — Cloudflare, 2020 (type: postmortem). Draw who can reach whom, and find the moment at which etcd was right and still harmful.
