---
title: "The login got slower because somebody else had a good idea"
sidebar_label: "Case study: distributed cache"
description: "One cache for 200 teams. Five of them share 4 GB in a simulation: one team's new feature multiplies the login's queries by 20. Six ways to divide the memory, why 12 GB in one pot lose against 4 GB divided well, how many machines you need so that losing one is harmless, and why a machine that comes back is worse than one that's gone."
---

# The login got slower because somebody else had a good idea

*This story is constructed. The numbers come from the lab of this chapter.*

Five teams share one cache. On Monday at ten, the team for suggestions switches on something new. For every visitor, it prepares the pages that they'll probably open next and puts them into the cache. Only one in twenty is ever opened, but then it's there at once. The visitors love it.

At 10:05, the login's database gets 880 queries per second instead of 44. The login team looks for its mistake: no deployment, no new query, not even more logins. The dashboard of the cache has one line for everybody. Yesterday it said 95%, today it says 86%. Nothing's red.

It takes them two days to ask the right question: *whose memory is it?*

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). A company has 200 teams, 5,000 instances of their services, 2 TB of values worth caching, and 10 million reads per second at the peak. A platform team of six people runs the cache for all of them. [Module 9](../09-caching/index.md) has the algorithms, and [project P2.5](../09-caching/11-project-distributed-cache.md) has the client. Design the rest: who gets how much memory, who's thrown out, and what happens when a machine goes and when it comes back.

Predict as well: (a) Five teams share one pot, and what has been unused for the longest time goes. How large must this pot be to do as well as 4 GB that are divided cleverly: 5, 8, or more than 12 GB? (b) 99% of all reads are found in the cache. One of 50 machines dies. How much more work does the database get: 2%, 20% or 200%?
:::

## The hard part

*Memory is full all the time, so every new value throws out somebody else's. And the one who loses doesn't find out why.*

With a processor, it's different. If you use too much of it, *you* are slow. If you use too much of a shared cache, your neighbor is slow, and you have the best numbers of all.

## One number for everybody

`sharelab` plays the Monday. Five teams share 4 GB, and what has been unused for the longest time goes (LRU). Only the number of suggestions changes:

| Suggestions per second | An unused entry goes after | Login found | Products found | Search found | Database, busy processors |
|---:|---:|---:|---:|---:|---:|
| 50 | **543 s** | 98.9% | 86.1% | 46.3% | 10.8 |
| 600 | **150 s** | 78.0% | 75.8% | 33.8% | 16.9 |
| 1,800 | **61 s** | 50.7% | 68.9% | 27.2% | 22.9 |

The second column explains all the others. In one pot, every entry has the same lifetime, no matter whose it is. An account is read once in 100 seconds on average. With 543 seconds, it survives. With 150, the quiet ones don't. With 61, half of them are gone.

So whoever writes a lot shortens the life of *everything*. The suggestions now hold 2,701 of the 4,000 MB. What do they save with that? 30 reads per second are found, at 20 ms each: half a processor. Together, the others lost six.

And on their own dashboard, 91.6% of their reads are found. That's better than the login. By every number they can see, their feature is a success.

## Six ways to divide the same 4 GB

| | Login | Products | Search | Suggestions | Database | At 1,800/s |
|---|---:|---:|---:|---:|---:|---:|
| One pot, the longest unused goes | 78.0% | 75.8% | 33.8% | 91.6% | 16.9 | 22.9 |
| One pot, the rarest goes (LFU) | 76.5% | 75.5% | 33.5% | 89.1% | 17.2 | 21.8 |
| A pot for each, all the same size | 99.9% | 79.5% | 39.8% | 50.9% | 13.0 | 14.1 |
| Pots by number of requests | 99.9% | 80.0% | 25.9% | 12.7% | 15.4 | 16.6 |
| **Pots by what a megabyte saves** | 99.9% | 88.4% | 50.2% | **0.0%** | **10.3** | 11.5 |
| 200 MB guaranteed, the rest like that | 99.9% | 87.0% | 48.8% | 15.8% | 10.6 | 11.8 |

**A better eviction doesn't help.** LFU knows what's rarely used. It doesn't know that one miss costs 1 ms and another one 40, or that one value is 60 times as large as another. [Module 9](../09-caching/05-eviction-and-admission.md) compared policies for one owner. Here the owners are the problem.

**Even the simplest division beats the pot.** Five equal parts are nobody's idea of clever, and they save four processors. A neighbor can't take what isn't his.

**The number of requests is the wrong measure.** The prices are requested most, so they get 1,690 MB. All prices together need 10.

**What a megabyte saves** is the right one. [Module 9](../09-caching/01-why-caching-works.md) showed that one pass over the accesses gives the misses for *every* size of a cache. Do this for each team, multiply by what a miss costs, and give the next 10 MB to whoever saves the most with them. In production, you don't record everything. Take one key in 1,000, chosen by its hash, and [multiply](https://www.usenix.org/conference/fast15/technical-sessions/presentation/waldspurger).

This gives the suggestions nothing at all. For the database, that's correct. For a platform, it isn't: a team that gets nothing builds its own cache. So everybody has a guaranteed part, and only the rest is divided by savings. The guarantee costs 0.3 processors here. That's cheap for peace.

Now look at the last column, where the suggestions triple once more and nobody adjusts anything. In one pot, the login falls to 50.7%. With separate pots, it stays at 99.9%, and the additional work comes only from the team that causes it. That's what the platform sells. It isn't speed, it's that **your number depends only on you**.

### Or simply buy more?

| Memory | One pot: database | Together per month | Divided by savings: database | Together per month |
|---:|---:|---:|---:|---:|
| 2 GB | 21.7 | $7,616 | 13.3 | $4,695 |
| **4 GB** | 16.9 | $5,980 | **10.3** | $3,679 |
| **8 GB** | 12.8 | $4,621 | 8.9 | **$3,262** |
| 12 GB | **11.0** | $4,068 | 8.8 | $3,308 |

**[Approximation]** These are AWS list prices from December 2026, with two copies of everything and a database that's half busy.

Two things at once. First, one pot of 12 GB does *worse* than 4 GB divided well. Whoever writes the most fills any size. Second, memory is the cheap part. The step from 4 to 8 GB costs $78 and saves $495. So don't let two teams argue about megabytes. Show each of them what the next gigabyte would save, and stop where the curve is flat.

## One machine less

If one of *n* machines dies, 1/*n* of the hits become misses. The database gets 1 + *h* ÷ (*n* × (1 − *h*)) times its normal load, where *h* is the share that's found:

| Found | 5 machines | 10 | 50 | 200 |
|---|---:|---:|---:|---:|
| 90% | 2.8 | 1.9 | 1.2 | 1.0 |
| 95% | 4.8 | 2.9 | 1.4 | 1.1 |
| 99% | 20.8 | 10.9 | **3.0** | 1.5 |
| 99.9% | 200.8 | 100.9 | 21.0 | 6.0 |

The rule to remember: **if losing one machine may at most double the load, you need as many machines as you have hits per miss.** 99% found means 99 hits per miss, so 99 machines. The better a cache works, the more dangerous each of its machines becomes.

That's an argument for many small machines instead of a few large ones. It's also why a small team with an excellent hit ratio needs a second copy of its pot. Its ten processes can't dilute anything.

## One machine more

Now the accident that most designs forget. A machine loses its network for five minutes. The others take over its keys. Then the network is back, the machine answers, and all checks are green.

But for five minutes, every message "this value has changed" went to somebody else. The lab counts one hour after the return, for 2,000 reads per second:

| The machine… | Wrong answers | Additional queries |
|---|---:|---:|
| just comes back | **187,627** | 0 |
| comes back empty | 0 | 39,364 |
| reads what has changed in the meantime | 0 | 3,589 |

2.6% of all answers are old, for up to an hour, and nobody sees an error. A dead machine costs you time. A machine that comes back costs you the truth. So a cache never simply returns: either it's emptied first, or there's a log of all changes, and the machine reads it before it answers anybody.

## The architecture

```mermaid
flowchart LR
  A["Service"] --> P["Proxy on<br/>the same host"]
  P --> N["100 machines,<br/>each with a part<br/>of every pot"]
  A -->|on a miss| D[("Database<br/>of the team")]
  P <-.->|changes| D
  N -.->|"1 key in 1,000"| M["Who saves<br/>what? The<br/>table of pots"]
  M -.-> P
```

**How many machines?** 10 million reads per second, and one core did 40,300 in [Chapter 2](./02-building-blocks.md). That's 250 cores at full load, or 500 at half. 100 machines with 8 processors and 32 GB have enough of both, and lots of hits per miss.

**What's a pot, technically?** Redis has one memory limit for each process, and none for a user or a prefix **[Implementation detail: Redis 8.12]**. So a pot is a group of small processes, spread over several machines. That has two pleasant effects. A larger pot is one command (`CONFIG SET maxmemory`) that moves no key. And if somebody runs `KEYS *`, only their own process stops.

**Why a proxy?** 5,000 instances that talk to 100 machines have half a million connections, and with a pool of ten each, five million. With one proxy for the ten instances on each host, 500 proxies need one connection to each. A proxy also packs many keys into one packet: Facebook's web servers asked for [24 keys at once](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) on average. And the table of machines has to be right in 500 places instead of 5,000.

What a team signs is a few lines:

```yaml
pot: login-accounts
owner: team-login
guaranteed: 12 GB
at_most: 40 GB
miss_costs: 3 ms            # measured by the proxy, not claimed
copies: 2                   # a lost machine must not reach the database
if_unavailable: ask the database, at most 2000 per second
deleted_by: log of changes of the table accounts
```

| Rejected | Because | What would change our mind |
|---|---|---|
| One pot for everybody | a stranger decides about your hit ratio | five teams in one room, or small values only (try the first experiment) |
| One cluster for each team | 200 half-empty reserves, and 200 clusters to operate | a platform that creates them by itself. Twitter had [close to 200 in each data center](https://www.usenix.org/conference/osdi20/presentation/yang) in 2020, in small containers |
| Only a cache in each instance | 5,000 copies, and 5,000 different truths | a few thousand values that everybody needs |
| The cache loads missing values by itself | the platform would have to know 200 databases | one database, one kind of question |

**Promises.** The guaranteed memory is always there. A neighbor can only take what's above it. Within one zone, 99% of the reads take less than a millisecond. *Every value can be gone at any moment.* To keep people from forgetting the last one, the platform empties a machine on purpose once a month, at eleven in the morning.

**Five failures.**

1. *A machine dies.* Its keys go to a few [spare machines](../09-caching/07-load-bearing-caches.md#losing-only-a-part), not to the neighbors. Pots with two copies don't notice.
2. *It comes back.* Empty, or after reading the changes. Never directly.
3. *A proxy has an old table.* It asks a process that doesn't own the key any more. The process knows that, and answers "not me" with the number of its version.
4. *One key gets very popular.* The proxy keeps it for a second. [Module 9](../09-caching/06-stampedes-and-hot-keys.md#hot-keys-more-shards-do-not-help) measured why more machines don't help.
5. *Everything's empty.* The limit in `if_unavailable` is now the only thing between 10 million reads and the databases. Without it, [they don't recover](../09-caching/07-load-bearing-caches.md).

**Attackers.** Someone asks for a million products that don't exist, and each "not found" is stored. With pots, they only fill the pot of the products. And a shared cache is a shared secret: without a login for each team that's limited to its own keys (`~login:*` in [Redis](https://redis.io/docs/latest/operate/oss_and_stack/management/security/acl/)), 200 teams can read each other's sessions.

**What we watch.** For each pot, the misses per second times their price. The delay of the log of changes. And above all the *age of what's thrown out*. When the suggestions went from 50 to 100 per second, the login's hit ratio went from 98.9 to 97.5%, which nobody notices. The age fell from 543 to 428 seconds. It's the first number that moves, and it says who needs memory: whoever loses the youngest entries.

## Ten times, a hundred times

At **10×**, 1,000 machines, every proxy knows every one of them, and one wrong table hurts all 200 teams at once. So there are ten groups with 100 machines each, and a team lives in one or two. A new version of the table goes to one group first.

At **100×**, memory isn't cheap any more. 200 TB in two copies cost 3.9 million dollars per month by the prices above, so one percent of unused memory is $39,000. Large values move to SSDs, which are slower and much cheaper. The next cost is the traffic between zones, so each zone gets its own copy, and every change has to reach all of them.

## What breaks this design?

- **The curves are from yesterday.** A team that starts tomorrow has none. The guaranteed part has to be enough for the first day.
- **The price of a miss isn't constant.** Close to its limit, a database needs 50 ms for what took 3. The division is right for a quiet afternoon.
- **A new key format is an empty pot.** One deployment changes `user:7` to `v2:user:7`, and this team starts from zero at peak time. The platform can't prevent that. It can only make sure that nobody else notices.
- **The cache becomes a database.** Somebody stores something that exists nowhere else, and it works for a year. That's why the monthly emptying is worth the trouble.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/sharelab     # 14 s, 2 GB of memory
```

1. The suggestions store only the numbers of the pages, not the finished pages: 3 KB instead of 30. (Change the size in `teams`.) Predict which of the six ways is best then, and how good the simple pot becomes.
2. A miss of the login costs 30 ms instead of 3. Who gets how much memory now "by what a megabyte saves"? Be careful before you answer.
3. Half of the suggestions are opened, not one in twenty (`opened`). Do they deserve memory now? How much?

## Exercises

1. **Calculation.** 40 machines, 98% found. One dies. How many times its normal load does the database get? How many machines would you need so that it's at most 1.3 times?
2. **Decision.** Which pots need `copies: 2`: (a) prices, 100% found, 1 ms per miss; (b) search results, 50% found, 40 ms; (c) accounts, 99.9% found, 3 ms, on 12 processes?
3. **Debugging.** At 14:00, a team's hit ratio falls from 97 to 60%. Its pot has the same size, there are no more requests than usual, and what's thrown out has been unused for four hours. What do you suspect, and what do you rule out?
4. **Design.** The team with the suggestions asks for 50 GB. Write the answer in six sentences. It contains one number, one offer, and no "no".

## Common misconceptions

- **"A high hit ratio proves that the cache is worth it."** The suggestions had 91.6%. With two thirds of the memory, they saved half a processor.
- **"We need a better eviction algorithm."** It decides *which* value goes. The question here is *whose*.
- **"Consistent hashing takes care of a lost machine."** It takes care that the other keys stay where they are. The lost ones are lost, and the database pays.
- **"It's green again, so it's over."** It came back with the truth of five minutes ago.

## Interview perspective

"Design a distributed cache" usually turns into a ring of machines and LRU. Do that quickly. Then ask: "Who shares it, and what happens to them when one team grows?" This moves the conversation from data structures to a service with customers. Know the rule about hits per miss by heart, because it answers "how many machines?" with a reason. If you want to surprise somebody, ask what happens when a lost machine *returns*.

## Solution to the prediction

(a) **More than 12 GB.** At 12 GB, the one pot still leaves 11.0 processors of work to the database, and 4 GB divided by savings leave 10.3. (b) **200%.** With 99 hits per miss, one of 50 machines turns two hits per miss into misses. Three times the load, because of 2% of the machines.

## Summary

- In one pot, all entries have the same lifetime, and whoever writes the most decides how long it is.
- Divide by what a megabyte saves: misses avoided times their price. Then guarantee everybody a small part.
- Losing one machine at most doubles the load if you have as many machines as hits per miss.
- A machine that comes back is empty or has read all changes. Otherwise it lies, quickly and politely.
- Watch the age of what's thrown out. It moves before the hit ratio does.

## Further reading

- Rajesh Nishtala et al., [*Scaling Memcache at Facebook*](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala), NSDI 2013 (type: paper). Section 3.2.2 is this chapter's story in half a page: valuable entries that change rarely are pushed out by others that nobody reads any more.
- Asaf Cidon et al., [*Memshare*](https://www.usenix.org/conference/atc17/technical-sessions/presentation/cidon), USENIX ATC 2017 (type: paper). Guaranteed memory plus a shared rest, tried with a week of real traffic from many customers.
- Redis, [*ACL*](https://redis.io/docs/latest/operate/oss_and_stack/management/security/acl/) (type: documentation). How to limit a user to a prefix, and which commands no team should have.
