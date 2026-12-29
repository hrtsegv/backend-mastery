---
title: "A list of the living, kept by the living"
sidebar_label: Failure detection and membership
description: "Phi accrual measured against plain timeouts, and the promise of its probability broken by a factor of a hundred thousand; SWIM with its suspicion and self-doubt, tested with a server that is only slow; and why a membership list isn't an agreement."
---

# A list of the living, kept by the living

A cluster has 100 servers. All are healthy, except for one that shares its machine with a hungry neighbor. It gets the CPU only for a few milliseconds every two seconds. In the next ten minutes, it will be declared dead 44 times. That was to be expected. But 27 times, a perfectly **healthy** server is declared dead. By whom?

[Chapter 2](./02-failure-models.md) showed that a timeout is a guess. This chapter builds a good one, for many servers at a time, and asks what the resulting list is worth.

:::tip[Predict first]
"Phi accrual" is a failure detector that calculates how *unlikely* the current silence is. A threshold of 8 means: the probability of a false alarm is one in 100 million. A server sends one heartbeat per second and pauses for some seconds every 17 minutes. How many false alarms per day does this detector raise? Then, for the cluster above: before a server is declared dead, three *other* servers must now try to reach it as well. How far do the 27 false death reports of healthy servers fall?
:::

## A timeout that sets itself

A fixed timeout has to be chosen for each interval, each network and each type of server. The idea of **phi accrual** is to learn it. Remember the last 1,000 intervals between heartbeats, and calculate from them how probable it is that a heartbeat arrives as late as this:

> φ = −log₁₀ (probability that the next heartbeat is still on its way)

φ = 1 means 10%, φ = 3 means 0.1%, φ = 8 means 0.000001%. So the detector doesn't answer "dead" or "alive", but gives a suspicion that grows continuously. Each application chooses its own threshold: a low one for the load balancer, a high one for moving data. That is a really good idea.

It needs an assumption about the distribution, and there are two common ones:

```go
// As in the paper: a normal distribution. The mean and the deviation count.
suspectAfter := mean + z(phi)*max(deviation, 0.1)

// As in Cassandra: an exponential distribution. Only the mean counts.
suspectAfter := phi * math.Ln10 * mean
```

`detectlab` compares them with fixed timeouts for 30 days, in four environments. Each cell shows false alarms per day, and the time until a real crash is found:

| Suspected after | Quiet network | Pauses of 1–4 s | 80 ms away, 5% lost | The same, one heartbeat every **5 s** |
|---|---:|---:|---:|---:|
| Timeout 3 s | 0 · 2.5 s | 55.5 · 2.5 s | 108.3 · 2.5 s | **16,382** · 0.9 s |
| Timeout 5 s | 0 · 4.5 s | 0.5 · 4.5 s | 0.2 · 4.5 s | **8,604** · 2.5 s |
| Timeout 10 s | 0 · 9.5 s | 0 · 9.5 s | 0 · 9.5 s | 430 · 7.5 s |
| φ 8, normal | 0 · 1.1 s | **92.3** · 1.1 s | **208.1** · 1.9 s | 40.7 · 9.4 s |
| φ 12, normal | 0 · 1.2 s | **91.5** · 1.3 s | **196.1** · 2.2 s | 39.8 · 11.0 s |
| φ 3, exponential | 0 · 6.4 s | 0 · 6.4 s | 0 · 6.8 s | 0 · 33.9 s |
| φ 8, exponential | 0 · 17.9 s | 0 · 18.0 s | 0 · 18.9 s | 0 · 94.5 s |

**The probability is not true.** At φ = 8, one heartbeat in 100 million should cause a false alarm: with one per second, that is once in three years. It was 92 times *per day*. And with φ = 12, ten thousand times stricter on paper, it is still 91.5. The reason is the assumption. Pauses don't follow a normal distribution. They are a second process, which appears a few times per hour and has nothing to do with the usual variation. The formula knows only the variation, and declares each pause a miracle.

The same mistake appears in every alarm of the form "three standard deviations". It is honest for noise and useless for events.

**The exponential form isn't more accurate, only more patient.** With φ = 8, it waits for 8 × 2.3 = 18.4 mean intervals. That is Cassandra's default ([`phi_convict_threshold: 8`](https://github.com/apache/cassandra/blob/cassandra-5.0/conf/cassandra.yaml)), and with about one heartbeat per second it means **18 seconds**. Someone who knows this number can explain many Cassandra incidents.

**What you really gain** is in the last column. The heartbeats come every 5 seconds, and nobody has told the detectors. The fixed timeouts are useless now. Those that learn have adapted. In a system with one interval and one network, a good timeout does the same job: compare 5 s with φ 3. In a product that is installed at a thousand customers, learning is worth it.

## Everybody checks everybody

With *n* servers, who watches whom? If everybody sends heartbeats to everybody, then *n* × (*n* − 1) messages per interval are needed: 9,900 per second for 100 servers, and 249,500 for 500. A central monitor needs only *n*, but it is a single point of failure, and its view is only *one* view.

**SWIM** solves this with three ideas:

1. **Each server checks one other per period**, chosen at random. It sends a ping and waits for the answer.
2. **If there is no answer, it asks for help.** It asks three others to ping the target. Perhaps only the direct way is broken.
3. **News travels as gossip.** Nobody sends a message to all. Each ping and each answer carries a few news items: "17 is dead", "42 has joined". After a few rounds, everybody has heard them, as with rumors.

```mermaid
sequenceDiagram
    participant A
    participant H as Three helpers
    participant T as Target
    A->>T: ping
    Note over A: no answer after 0.5 s
    A->>H: please ping T
    H->>T: ping
    T-->>H: yes
    H-->>A: T is alive
    Note over A,T: otherwise: "I suspect T", as gossip
    T-->>A: "I'm alive", with a higher life number
```

`swimlab` simulates it, and stops one server:

| Servers | All with all, messages/s | SWIM, per server | First "it is dead" | Everybody knows |
|---|---:|---:|---:|---:|
| 10 | 90 | 1.9 | 5.7 s | 6.6 s |
| 100 | 9,900 | 2.0 | 10.0 s | 12.8 s |
| 500 | **249,500** | **2.0** | 12.4 s | 16.1 s |

The load per server is constant, no matter how large the cluster is. The news needs a time that grows with the logarithm. Consul, Nomad and Serf are built on this, with HashiCorp's library [memberlist](https://github.com/hashicorp/memberlist).

## The sick observer

Now the starving server from the beginning. Nobody is dead for ten minutes:

| Protocol | Healthy servers declared dead | The slow one declared dead | A real crash is known after |
|---|---:|---:|---:|
| No answer: dead | **27.6** | 44.0 | 2.0 s |
| Ask three others first | **27.6** | 52.0 | 2.0 s |
| ... then only *suspect*, and wait for a contradiction | 0.4 | 3.6 | 10.0 s |
| ... and be careful if I miss answers myself | **0.0** | 3.1 | 10.0 s |

**Who accuses the healthy ones?** The slow one. It sends a ping and loses the CPU. When it wakes up two seconds later, the answer has been in its socket for a long time, but its timer has expired as well. It looks at the clock first and concludes: no answer, so the other one is dead. And then it tells everybody.

**Asking for help changes nothing here.** The answers of the helpers also arrive while the observer is asleep. Step 2 helps against a broken *link*, not against a broken *observer*. Here, the number doesn't change at all.

**Suspicion** is what helps. Nobody is declared dead immediately. The rumor "I suspect 42" travels through the cluster, 42 hears it and contradicts. For this, each server has a number of its own, its **incarnation**: "42 is alive, in life 8" beats "42 is suspected, in life 7". Only 42 itself may increase it, so nobody else can bring back the dead. The false reports fall from 27.6 to 0.4.

**Self-doubt** removes the rest. A server that often misses answers draws the conclusion "perhaps it's me", and becomes slower with its accusations. HashiCorp added this to memberlist under the name [Lifeguard](https://arxiv.org/abs/1707.00788), after customers had seen exactly this problem.

The price is in the last column: **2 seconds become 10.** It is the trade from Chapter 2 again. You can buy fewer false alarms with a better protocol, but in the end, you pay with time.

> **Before you declare someone else dead, check your own pulse.** It is a line that any homemade health check can have: "if the last round of my own loop took much longer than planned, I don't judge anybody in this round."

## What the list is not

After all this, each server has a list of the living. It is tempting to use it for decisions: "The server with the smallest name on the list is the leader." Then remember how the list was made:

- **Two servers can have different lists** at the same time, for seconds, and during a partition for as long as it lasts.
- **There is no moment** at which the list is "finished". Someone may be missing whose rumor is still on its way.
- **A server can be on the list and off the list** several times in a minute.

It is a **hint**, not a decision. Use it for everything in which an error only costs a little: where do I send this request, whom do I ask for a copy, whom do I show in the dashboard? For everything of which only *one* may exist, you need an **agreement**: a majority that decides on version 8 of the list, after which version 7 is no longer valid. [Chapter 8](./08-partitions-and-split-brain.md) shows what happens otherwise, and [Module 13](../13-consensus-and-coordination/05-raft-snapshots-and-membership.md) builds the agreement.

| | Gossip (SWIM) | Agreement (etcd, ZooKeeper, Consul's servers) |
|---|---|---|
| Size | thousands of servers | 3 to 7 that decide, many that read |
| During a partition | each side continues with its own list | the minority stops |
| Lists | become equal at some point | have a version, and everybody goes through the same ones |
| Right for | health, load balancing, distribution of news | leaders, ownership of partitions, locks |

Consul uses both side by side: gossip among all machines to find failures, and Raft among a few servers for what has to be decided.

## Leaving isn't dying

Most servers that disappear were not hit by a failure. You are deploying. If each deployment looks like a series of deaths, everybody gets used to alarms. So a server says goodbye: it reports "I'm leaving", waits until this has spread, finishes its requests, and stops ([Module 06](../06-go-production/06-http-services.md)). And it gets a **new identity** when it starts again. A name such as `10.0.3.7:8080` can be a different program five minutes later. With a random ID per start, an old rumor can't hit the new process.

## What breaks this design?

- **Many at once.** If a switch fails, 30 servers are suspected at the same time. Whoever then moves the data of 30 servers makes a small failure into a large one. Limit the reaction: "at most 10%, then ask a human".
- **Gossip has no memory.** A server that was away for a week returns with old news and spreads it. Therefore dead entries are kept for some time before they are deleted, and servers compare complete lists now and then.
- **Anyone can gossip.** One message "42 is dead, life 999999" from an attacker, or from a test cluster with the wrong configuration, is enough. Encrypt it, and give every cluster a name that is checked.
- **The check isn't the work.** SWIM answers from its own small loop. The rest of the process may be stuck ([gray failure](./02-failure-models.md#alive-but-useless)).

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/detectlab      # 3 seconds
go run ./11-distributed-foundations/swimlab        # 2 seconds
```

In `swimlab`, change the starving server so that it works for up to 200 ms instead of 20 between two pauses. Predict the first line of the second table before you run it. Then find out how long the suspicion must last (now 4 × log₁₀ n seconds) for the third line to reach zero without self-doubt, and what this does to the time for a real crash.

## Exercises

1. **Estimation.** Your heartbeats come every 2 seconds, and Cassandra's formula is used with φ = 8. After how many seconds is a crash found? Which φ would you choose for 10 seconds?
2. **Source.** Read [`probeNode`](https://github.com/hashicorp/memberlist/blob/v0.7.0/state.go) in memberlist. Where does it ask for help, where does it use TCP as an additional way, and where does it doubt itself?
3. **Design.** Your service has 12 instances and one table in PostgreSQL. Design a membership list with this table. What is the detection time, what is the load, and what happens if the database is slow? For what size do you need more than that?
4. **Failure injection.** Limit a container of a test cluster to 2% CPU. Who is declared dead by whom?

## Common misconceptions

- **"Phi accrual is more accurate than a timeout."** It is a timeout that sets itself. Its probability is only as good as the assumption behind it.
- **"If three others can't reach it either, it is dead."** Or the one who asked can't hear the answers.
- **"Gossip is unreliable."** It is very reliable, only not at a certain time.
- **"The membership list says who is in the cluster."** It says what *this* server currently believes.

## Interview perspective

If you design a cluster, the question about failure detection always comes. Start small: heartbeats into a table are completely sufficient for a dozen instances. Then grow: *n*² messages, therefore SWIM, constant load and logarithmic time. The strong part comes afterwards: false alarms often come from the observer, therefore suspicion and incarnation numbers. And the list is a hint, so nobody chooses a leader with it.

## Solution to the prediction

About **92 false alarms per day** instead of one in three years. The probability assumes a normal distribution, and pauses don't follow it.

The false reports **don't fall at all**: 27.6 with and without helpers. The starving server accuses the healthy ones because it reads its answers too late, and it reads those of the helpers too late as well.

## Summary

A learning detector adapts to the interval and the network, but its probabilities are only as true as its distribution. SWIM lets each server check one other per period and spreads the news as gossip: constant load, logarithmic time. The most dangerous source of false reports is a sick observer. Against it, helpers are useless, and suspicion, incarnation numbers and self-doubt work, for the price of slower detection. The resulting list is a hint. It is good for sending requests and wrong for choosing a leader.

## Further reading

- [SWIM: Scalable Weakly-consistent Infection-style Process Group Membership Protocol](https://www.cs.cornell.edu/projects/Quicksilver/public_pdfs/SWIM.pdf) — Das, Gupta, Motivala, 2002 (type: paper). Ten pages, easy to implement.
- [Lifeguard: Local Health Awareness for More Accurate Failure Detection](https://arxiv.org/abs/1707.00788) — Dadgar, Phillips, Currey, HashiCorp, 2017 (type: paper). The sick observer, measured in real clusters.
- [The φ Accrual Failure Detector](https://doi.org/10.1109/RELDIS.2004.1353004) — Hayashibara et al., 2004 (type: paper). Read the part on the separation of suspicion and reaction, which has aged better than the formula.
