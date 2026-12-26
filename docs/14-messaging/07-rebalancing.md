---
title: "The deployment that stopped everything for four minutes"
sidebar_label: Rebalancing
description: "When a consumer comes or goes, partitions are distributed anew, and in the meantime they stand still. Three protocols and static members, measured during a rolling deployment and a sudden death. And how a slow handler sets off a chain reaction."
---

# The deployment that stopped everything for four minutes

*This story is constructed. The mechanism is measured below.*

A service has 30 consumers. A new version is deployed, one instance after the other. That should go unnoticed. But with every instance that goes and every one that comes, *all 30* stop, give back their partitions, and get new ones. 60 interruptions of four seconds each: four minutes, spread over a quarter of an hour.

During this time, work has piled up. After the deployment, every poll is full, and a batch takes longer than usual. So long that the first consumer misses its deadline and is thrown out. Rebalance. Its work goes to the others. Now they have even more to do. The next one misses its deadline.

Two hours later, the group is still busy with distributing partitions. Nobody is processing anything.

:::tip[Predict first]
Four consumers share 12 partitions. All four are replaced one after the other. How often does a partition change its owner in total, with a method that always distributes everything anew, and with one that only moves what is necessary? Second question: one consumer dies without a word. What determines how long its partitions stand still: the protocol, or something else?
:::

## Why it has to stop

A partition must have exactly one owner. If it's to go from A to B, there's a moment at which A has to be finished:

1. A stops reading and finishes what it has started.
2. A commits its position.
3. A lets go.
4. B takes over, asks for the position, loads state if necessary, and starts reading.

Between 1 and 4, the partition **stands still**. That's the handover from [Module 13](../13-consensus-and-coordination/11-coordinators-and-single-writers.md#the-handover-step-by-step), and it can't be avoided. What can be avoided is that partitions stand still which don't have to move at all.

## Three protocols

**Eager** is the oldest one. Every change makes *all* members give back *everything*. Then the partitions are distributed anew. It's simple and always right, since nobody has anything when the distribution starts. Everybody pays for one.

**Cooperative.** The members say what they have and *keep* it. The new distribution is compared with the old one, and only those partitions that have to move are given back. Then follows a second round in which they're assigned. Two rounds instead of one, but most partitions go on.

**The new protocol**, called `consumer` ([KIP-848](https://cwiki.apache.org/confluence/display/KAFKA/KIP-848%3A+The+Next+Generation+of+the+Consumer+Rebalance+Protocol)). With the first two, the members agree among themselves, and everybody waits for the slowest. Now the *broker* decides. It knows the target and tells each member in its next heartbeat what it should give back or may take. A partition is only given out when its old owner has confirmed. There's no common round any more in which everybody waits for everybody.

**[Implementation detail]** The new protocol has been production-ready since Kafka 4.0, and a new cluster with 4.4 offers it without further configuration. But the *client* has to switch it on: `group.protocol=consumer`. The default is still `classic`, with an eager method first in the list. So whoever changes nothing gets the oldest behaviour. In `franz-go`, the default is cooperative, and `kgo.ServerSideBalancer()` switches to the new one.

## A rolling deployment

`rebalancelab` replaces four consumers one after the other, each is back after a second. 12 partitions, 20 events per second in each, and a consumer needs 0.3 s to load the state of new partitions:

| | Partitions handed out | Standstill per partition, median | Longest | All together |
|---|---:|---:|---:|---:|
| Eager | **96** | 0.5 s | 0.6 s | **34.7 s** |
| Cooperative | 24 | 0.8 s | 0.9 s | 28.3 s |
| New protocol | 24 | 0.6 s | 0.9 s | 25.8 s |
| Cooperative, static members | **12** | 1.3 s | 1.4 s | **16.0 s** |

("Median" and "longest" are the longest pause of each partition. "All together" adds up all pauses of all partitions.)

**Eager** hands out 96 partitions: 8 changes × 12. Each partition stands still eight times, briefly.

**Cooperative** and the **new protocol** move 24. Each change concerns only three partitions. The other nine don't notice anything. A single move takes longer than with eager, because it needs an additional step.

The differences look small here. It's a lab with four consumers, 0.3 seconds of loading, and all of them answer immediately. With eager, the cost is *members × partitions × duration*. In the story, it's 30 members and 4 seconds. If a consumer loads a gigabyte of state, it becomes the difference between "unnoticed" and "outage".

### Static members

In a deployment, the same consumer comes back after a few seconds. Why distribute anything at all?

A **static member** has a fixed name, `group.instance.id`, for example the name of its Kubernetes pod in a StatefulSet. When it goes, the coordinator doesn't distribute anything, but waits. When it comes back within the session timeout, it gets its old partitions back. No other consumer learns anything about it.

That's the last line of the table: 12 partitions handed out, each to the one that had it before. Each stands still once, for exactly the time of the restart. If the state is on a local disk, nothing has to be loaded either.

The price: if it *doesn't* come back, nobody notices for the whole session timeout. And two instances with the same name throw each other out, again and again.

## A death without a word

In a deployment, the consumer says goodbye. In a crash, it doesn't. The second part, session timeout 6 seconds:

| | Handed out | Standstill, median | Longest | Read twice |
|---|---:|---:|---:|---:|
| Eager | 12 | 0.3 s | 5.9 s | 30 |
| Cooperative | 3 | 0.3 s | 6.5 s | 21 |
| New protocol | 3 | 0.3 s | 5.9 s | 27 |
| Cooperative, static members | 3 | 0.3 s | 6.0 s | 30 |

The longest standstill is the same for all: about six seconds. **It is the session timeout, and not the protocol.** With the default of 45 seconds, it would be 45 seconds.

So why not one second? Because then a pause of the garbage collector, a slow disk or an overloaded network looks like a death ([Module 11](../11-distributed-foundations/07-failure-detection-and-membership.md)). Each false alarm costs two rebalances. A time that is too short *produces* interruptions.

**The best answer isn't a shorter timeout but a goodbye.** When the process gets `SIGTERM`: stop polling, finish the work, commit, leave the group ([Module 5](../05-go-concurrency/10-graceful-shutdown.md)). Then it takes milliseconds. Kubernetes gives you 30 seconds for this. The timeout is only for the cases in which this isn't possible any more.

## The two clocks

There are two different ways to be considered dead, and mixing them up costs many a night:

| | `session.timeout.ms` (45 s) | `max.poll.interval.ms` (5 min) |
|---|---|---|
| Asks | is the *process* alive? | is it *working*? |
| Sign of life | heartbeats in the background | calls to `poll()` |
| Recognizes | crash, network | a hanging or slow handler |

In the Java client, the heartbeats come from their own thread. So a process whose handler has been hanging for an hour still looks alive. That's what the second clock is for: whoever hasn't called `poll` for five minutes is thrown out.

**[Implementation detail]** `franz-go` 1.22 has no counterpart to this second clock. It sends its heartbeats regardless of what your code does. If a handler hangs, the consumer keeps its partitions forever, and nobody else gets them. So give every event a deadline of your own (`context.WithTimeout`), and let the health check of the process fail if nothing has progressed.

## The chain reaction

The second half of the story uses this second clock:

1. There's a backlog. Every poll returns the maximum, 500 events by default.
2. The database is slow today. An event takes 700 ms instead of 50. 500 × 0.7 s = 350 s.
3. That's more than five minutes. The consumer is thrown out, **although it's working**.
4. Its commit is refused. The 500 events go to somebody else and are started from the beginning.
5. The other one has more partitions now, and needs just as long.
6. The first one comes back and joins: rebalance.

It's a metastable failure ([Module 10](../10-scalability/11-metastable-failures.md)): the trigger was a slow database, but the group keeps itself in this state, even when the database is fast again. Each round throws away the work of the previous one.

You recognize it by three things at once: many rebalances, a lot of CPU and database load, and **a committed position that doesn't move**.

Ways out, from quick to thorough:

1. **Fewer events per poll**: `max.poll.records=50`. Then 35 seconds are enough, and every round makes progress.
2. **Commit more often**, within the batch. Then less is thrown away.
3. **A deadline per event**, and after that treat it as a failure ([Chapter 8](./08-retries-and-dead-letters.md)).
4. **Separate polling from working**: pause the partition, keep polling, resume when there's room.

What *doesn't* help: starting more consumers. Each new one is another rebalance.

## With state, everything is more expensive

A consumer without state can start immediately. One that has counted the last hour for its partitions must load this state first ([Chapter 13](./13-stream-processing.md)). With 2 GB at 100 MB/s, that's 20 seconds for every partition that moves. Then the points above become a duty: a cooperative or the new protocol, static members, state on a local disk, and a second consumer that keeps a copy of the state ready (*standby*).

## What breaks this design?

- **Autoscaling by lag.** Lag rises, new consumers come, rebalance, standstill, lag rises. Scale slowly, and never more often than every few minutes.
- **All of them restart at the same time**, because a common configuration was changed. Each one that joins causes a rebalance. Kafka waits for 3 seconds at first (`group.initial.rebalance.delay.ms`) in order to collect several.
- **A mixture of protocols during the change.** From eager to cooperative, *two* deployments are needed: first support both, then remove the old one. The documentation describes the order.
- **The callback takes too long.** When partitions are taken away, the program finishes its work. If that takes longer than allowed, it loses them anyway, without a commit.
- **After the loss, the program goes on writing.** Its goroutines don't know that the partition is gone. Cancel their context in the callback, and wait for them.
- **One group for ten topics.** Any change for one topic affects all of them.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
go run ./14-messaging/rebalancelab      # 50 seconds
```

Change `loading` to 3 seconds, as if there were a lot of state. Predict the column "all together" for all four lines before you run it. Then start *two* consumers with the same `InstanceID`. What do you see?

## Exercises

1. **By hand.** 3 consumers A, B, C and 6 partitions, two each. D joins. Write down which partitions move, with eager (range) and with cooperative. Which ones stand still, and how often?
2. **Debugging.** A log contains, every five minutes: "member consumer-7 was removed: poll interval exceeded", followed by "rebalance", then "commit failed: unknown member". Which clock, which cause, which two numbers do you ask for next?
3. **Calculation.** `max.poll.records=500`, `max.poll.interval.ms=300000`. From what duration per event on does the chain reaction start? The p99 of your handler is 200 ms, the median is 20 ms. Is 500 safe?
4. **Production.** Count the rebalances of a group during the last deployment. How long did each partition stand still? Is there a metric for it, or do you have to search in the log?

## Common misconceptions

- **"A rebalance is an error."** It's normal with every change. It becomes a problem when it takes long, or doesn't end.
- **"The new protocol solves the standstill after a crash."** That's decided by the timeout, for all protocols.
- **"A short session timeout makes us more available."** It makes real deaths shorter, and invents false ones.
- **"The process is running, so it has its partitions."** It could have lost them ten seconds ago without knowing.

## Interview perspective

"A Kafka consumer group rebalances permanently. Where do you look?" First distinguish the two clocks: is the process dying, or is it too slow for `poll`? Then calculate: events per poll × time per event compared with the limit. The quick measure is fewer events per poll, not more consumers. Those who explain why more consumers make it worse have understood the mechanism. If you can also say that a crash costs the session timeout with *every* protocol, you've drawn the line at the right place.

## Solution to the prediction

With eager, 96: each of the 8 changes (four go, four come) distributes all 12 partitions. With the other two, 24, three per change. With static members 12, each back to its old owner.

The session timeout. In the experiment, the longest standstill was about six seconds for all protocols, and six seconds was the timeout. The protocol only decides how many *other* partitions have to stop as well.

## Summary

When a partition changes its owner, it stands still: finish, commit, let go, take over, load. Eager protocols stop everything for this, cooperative ones and the new server-side protocol only what moves. Static members avoid the move completely if an instance comes back soon, and that's the best for deployments. After a sudden death, the session timeout decides about the duration, so it's better to say goodbye than to shorten the timeout. A second clock recognizes consumers that are alive but don't get on. If a full batch takes longer than this clock allows, the group throws out one worker after the other and keeps itself in this state. Fewer events per poll end it, more consumers make it worse.

## Further reading

- [Consumer rebalance protocol](https://kafka.apache.org/44/operations/consumer-rebalance-protocol/) — Apache Kafka (type: documentation). How to switch over, and the limits of the new protocol.
- [KIP-848: The next generation of the consumer rebalance protocol](https://cwiki.apache.org/confluence/display/KAFKA/KIP-848%3A+The+Next+Generation+of+the+Consumer+Rebalance+Protocol) — Apache Kafka (type: design document). The section "Motivation" lists what is wrong with the old ones.
- [KIP-345: Static membership](https://cwiki.apache.org/confluence/display/KAFKA/KIP-345%3A+Introduce+static+membership+protocol+to+reduce+consumer+rebalances) — Apache Kafka (type: design document). Short, with the reasons.
