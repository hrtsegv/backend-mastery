---
title: "Two leaders, and both can prove it"
sidebar_label: Partitions and split brain
description: "Six ways in which a network breaks, three ways to choose a leader, and how long there are two of them: a timeout alone fails in four cases, a majority of heartbeats in two, votes with terms in none. And why the last old write still needs a check at the storage."
---

# Two leaders, and both can prove it

A failing piece of optical equipment is replaced. For 43 seconds, a network hub and a data center can't reach each other. That is all. In [October 2018](https://github.blog/news-insights/company-news/oct21-post-incident-analysis/), these 43 seconds cost GitHub more than 24 hours of repair, because afterwards there were two databases, each with writes that the other didn't have.

"Split brain" sounds like a rare disease. It is the normal result of a sentence that is found in many design documents: "If the leader doesn't answer, another one takes over."

:::tip[Predict first]
Five servers choose their leader by a rule: "the lowest number that I can hear". The network breaks for one minute. In which of these cases are there two leaders: (a) it splits into two groups, (b) server 0 can send but receives nothing, (c) only the cable between 0 and 1 is broken? Then somebody adds: "... but only if I hear a majority". Which of the three cases does that repair, and does it make one of them *worse*?
:::

## Networks don't break cleanly

In our heads, a partition is a line with servers to the left and right. Researchers looked at [136 real failures](https://www.usenix.org/conference/osdi18/presentation/alquraan) in 25 systems that were caused by partitions. 29% of them were **partial**: A and B can't reach each other, but C can reach both. 88% could be triggered by isolating a *single* server. And 104 of the 136 had catastrophic results, such as lost data or broken locks.

```mermaid
flowchart LR
    subgraph clean [Clean]
        A1((0)) --- B1((1))
        C1((2)) --- D1((3))
    end
    subgraph partial [Partial]
        A2((0)) -.-x B2((1))
        A2 --- C2((2))
        B2 --- C2
    end
    subgraph oneway [One direction]
        A3((0)) --> B3((1))
        B3 -.-x A3
    end
```

Where do such things come from? A firewall rule for one direction. A network card that receives and no longer sends. A full table for connections in a router. A wrong route after a deployment. And one case without any network failure: a process that **stands still** can't be distinguished from one that is isolated, except that it continues later as if nothing had happened.

## Three ways to choose a leader

`splitlab` breaks the network of five servers for 60 seconds, in six ways. A server counts as dead after one second of silence.

**Way 1: the lowest number that I hear.** Every server receives heartbeats from the others and calculates for itself who is the leader.

| Fault | Two leaders | No leader | Changes |
|---|---:|---:|---:|
| Clean split: {0, 1} and {2, 3, 4} | **59 s** | 0 | 0 |
| 0 can send, but receives nothing | 0 | 0 | 0 |
| 0 receives, but nobody hears it | **59 s** | 0 | 0 |
| Only the link between 0 and 1 is broken | **59 s** | 0 | 0 |
| 0 is cut off for 2 s, connected for 2 s, ... | **15 s** | 0 | 0 |
| No fault, but 0 stops for 5 s every 20 s | 0 | 3 s | 6 |

In four of six cases, there are two leaders, nearly the whole time. Each of them has followed the rule correctly and can prove it. The fourth case is remarkable: 1 can't hear 0, so it believes that it is now the lowest. All the other servers are fine and know better, but nobody asks them.

**Way 2: the same, if I hear a majority.** This is the usual repair, and it is half right:

| Fault | Two leaders | No leader | Changes |
|---|---:|---:|---:|
| Clean split | 0 | 0 | 2 |
| 0 can send, but receives nothing | 0 | **59 s** | 0 |
| 0 receives, but nobody hears it | **59 s** | 0 | 0 |
| Only the link between 0 and 1 is broken | **59 s** | 0 | 0 |
| 0 is cut off for 2 s, connected for 2 s, ... | 0 | 0 | **30** |
| No fault, but 0 stops | 0 | 3 s | 6 |

The clean split is solved, and it is the one that everybody tests. But look at the second line, which was harmless before. Server 0 hears nobody, so it resigns, correctly. The others still hear *it*, receive healthy heartbeats from number 0, and wait for it to lead. For 59 seconds, everybody sees a living leader, and there is none. And in the third and fourth, there are still two.

The mistake: **"I hear a majority" isn't the same as "a majority has chosen me."** Two servers can both hear the same three others.

**Way 3: votes.** A server becomes leader only if a majority has *voted* for it. Each vote belongs to a numbered **term**, and every server has only one vote per term. The leader stays in office only as long as a majority *answers* it:

| Fault | Two leaders | No leader | Changes |
|---|---:|---:|---:|
| Clean split | 0 | 0.7 s | 1 |
| 0 can send, but receives nothing | 0 | 1.7 s | 1 |
| 0 receives, but nobody hears it | 0 | 0.7 s | 1 |
| Only the link between 0 and 1 is broken | 0 | 0 | **0** |
| 0 is cut off for 2 s, connected for 2 s, ... | 0 | 0.7 s | **1** |
| No fault, but 0 stops | 0 | 1.7 s | 1 |

No case with two leaders, and never longer than two seconds without one. The reason is a small piece of arithmetic. **Two majorities of five servers always share at least one server**, and this one gives its vote only once per term. Hearing can be shared. A vote can't.

Two more details do quiet but important work here. *Answers* are required and not only heartbeats, so a connection that works in one direction doesn't count. And before a server starts an election, it asks whether it could win one at all (**pre-vote**). That is why the broken cable between 0 and 1 changes nothing. Remember [Cloudflare's etcd cluster](./02-failure-models.md): there, a server with exactly this fault called one election after the other. **[Implementation detail]** etcd has pre-vote switched on by default since version 3.5.

This is a part of Raft, and [Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md) builds all of it. For now, the shape is enough: *a majority, a number that only grows, one vote per number.*

## The write that was already on its way

Is everything safe now? One column was missing. In the last case, server 0 stops for five seconds, for example because of a pause of its virtual machine. In the meantime, the others elect a new leader. Then 0 wakes up *in the middle of a line of code*, namely between the check "am I the leader?" and the write:

```go
if lease.Valid() {           // true
	// ← the process stands still for five seconds. A new leader is elected
	storage.Write(balance)   // an old leader writes
}
```

In the simulation, this happens once in that minute: **one write by a leader that has been replaced**. No check in the program can prevent it, because the pause can always come *after* the check. A shorter timeout doesn't help, a second check doesn't help, and a better clock doesn't, either.

Only the receiver can help. The leader sends its term with each write, and the storage remembers the highest one that it has seen:

```sql
UPDATE accounts
   SET balance = $1, term = $2
 WHERE id = $3 AND term <= $2;      -- 0 rows: a newer leader has already written
```

This is called a **fencing token**. You know it from [Module 01](../01-engineering-foundations/06-failure-first.md), where it was called generation. With this check, the simulation has **0** old writes.

One subtlety is in the word "seen". The old write is only refused after the new leader has written *something* to this row. If the token is stored per row, an old leader can still change rows that the new one hasn't touched. Therefore a new leader begins by writing its term to a place that all writes check, or the storage keeps one term for everything.

The full protection thus has two parts, and neither replaces the other:

| Part | Protects against | Without it |
|---|---|---|
| Election with majority and terms | two servers that are elected for the same term | two leaders for a long time |
| Check of the term at the storage | a leader that doesn't know that it has been replaced | a few old writes at the worst moment |

What if the receiver can't check anything, such as a mail server or an old API? Then you can only reduce the risk. Let the new leader wait for longer than any pause that you consider possible, or switch the old one off for certain, by cutting its power or its network. In databases, this is called STONITH, "shoot the other node in the head". And write down the remaining gap.

## Leases: leaders with an expiry date

A **lease** is leadership for a limited time. Whoever holds it renews it, and whoever can't renew it stops. It is the most common form in practice, because an existing database or etcd is enough.

The holder has to stop *before* the others may start. So the two sides need different limits:

- The one who grants it uses its own clock: 10 seconds from now.
- The holder counts from the moment **before** it *sent* its request, and stops early, for example after 8 seconds.

Clocks that run at different speeds are hardly a problem here. With 200 ppm, they differ by 2 ms after 10 seconds. The danger is the pause, and against that, no margin is large enough. A lease *without* a fencing token is an optimization: it usually prevents double work. It never protects data by itself.

## What does the minority do?

If a majority decides, a minority is left over. For it, somebody has to write down an answer in advance:

| The minority ... | Good for | Price |
|---|---|---|
| refuses everything | balances, locks, unique names | an outage for its users |
| still reads, and says how old the data is | product pages, profiles, configuration | old values |
| accepts writes and merges later | shopping carts, notes, counters | conflicts ([Chapter 4](./04-logical-time.md)) |

That is the choice behind the famous three letters, and [Chapter 9](./09-cap-and-pacelc.md) is about it.

A practical detail: with **two** data centers, there is no majority if the connection between them breaks. Each has half. No configuration changes that. You need a third place, even if it is tiny and only votes. That is why cloud regions have at least three zones, and why "two sites, automatic failover" is a warning sign in an offer.

## What breaks this design?

- **An even number.** Four servers need three for a majority and tolerate one failure, just like three servers do. The fourth adds cost and no safety.
- **The majority in one place.** Three of five servers in one zone: if the zone fails, nobody can decide.
- **The clients have a different view.** The leader is legitimate, and half of the clients can't reach it. For them, there is an outage, and no election will fix it.
- **Different systems, different leaders.** The database fails over to site B, the message broker stays at A. Each decision is correct, and together they don't work. Decide in *one* place, and let the others follow.
- **It was never tested.** One command can break one direction of a connection: `iptables -A INPUT -s 10.0.0.3 -j DROP`. Do it in a test environment before your network does.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/splitlab      # 1 second, no server needed
```

First cover the results of way 2 and derive them yourself, line by line, from the rule. Then add a seventh fault: server 0 reaches only server 1, and all the others reach each other. Predict all three ways. Finally, reduce the number of servers to four and split them two and two.

## Exercises

1. **Analysis.** Explain to a colleague, without the word "Raft", why "I hear a majority" allows two leaders and "a majority has voted for me" doesn't. A sheet of paper with five circles is enough.
2. **Code review.** Your service uses a lock in Redis with an expiry time of 30 seconds for a job that writes to PostgreSQL. Write the sequence of events in which two instances write. Then repair it with one additional column.
3. **Design.** Two offices, one database each, one line between them. Management wants "automatic failover without data loss". What do you say, and what do you propose?
4. **Production.** Find out for one of your clusters: how many servers, in how many zones, what is the majority? What happens if the zone with most of them fails?

## Common misconceptions

- **"Partitions don't happen in our cloud."** A pause of the virtual machine is one, and so is a wrong firewall rule.
- **"We have a majority check, so we're safe."** Ask what is counted: heartbeats or votes.
- **"The old leader notices that it was replaced."** Later. Its last write doesn't wait for that.
- **"Fencing means switching the machine off."** That is one way. A number and a `WHERE` clause are often enough.

## Interview perspective

"How do you prevent two leaders?" separates candidates quickly. "With ZooKeeper" is a product, not an answer. Say that you *can't* prevent someone from still believing to be the leader. You can only ensure that at most one is elected per term, and that the storage refuses the old ones. Draw the pause between the check and the write. If the interviewer then asks for the lease, explain why the holder must stop before it expires, and why that alone isn't enough.

## Solution to the prediction

With "the lowest number that I hear", there are two leaders in cases **(a) and (c)**. In case (b), there is exactly one, by luck.

The majority repairs only **(a)**. In (c), there are still two. And **(b) gets worse**: server 0 resigns because it hears nobody, and the others wait for it because they hear it. There is no leader for 59 seconds.

## Summary

Networks often break partly, in one direction, or repeatedly, and a paused process looks the same as an isolated one. Any rule in which each server decides for itself from heartbeats produces two leaders, or none. A majority of *votes*, numbered terms and a leader that needs answers prevent that. What remains is the replaced leader that hasn't noticed it yet. Its last write can only be refused by the storage, by comparing the term. And decide in advance what the minority may still do.

## Further reading

- [An Analysis of Network-Partitioning Failures in Cloud Systems](https://www.usenix.org/conference/osdi18/presentation/alquraan) — Alquraan et al., OSDI 2018 (type: paper). 136 failures. The tables are a checklist for your own tests.
- [How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) — Martin Kleppmann, 2016 (type: article). The pause, the lease and the fencing token.
- [October 21 post-incident analysis](https://github.blog/news-insights/company-news/oct21-post-incident-analysis/) — GitHub, 2018 (type: postmortem). Look for the moment at which the failover worked exactly as configured.
