---
title: "The answer is there, the question isn't"
sidebar_label: Lag and session guarantees
description: "What users notice when replicas are behind, in four precise promises instead of the word lag. Five ways to choose a replica, compared: a fixed replica repairs one symptom, the leader for a second repairs most, and a position that travels with the user repairs all of them at almost no cost."
---

# The answer is there, the question isn't

A user writes a comment, the page reloads, and the comment isn't there. They write it again. Now it is there twice. Another user refreshes a page: 14 comments. Again: 12. Again: 14. A third one reads "Yes, that's right", and there is no question above it.

All three have the same cause, a replica that is a few milliseconds behind. The support team calls all of them "replication lag" and asks for faster replicas. But a faster replica makes these cases rarer and not impossible. What helps is to say precisely what each user is entitled to.

:::tip[Predict first]
Reads go to one of three servers at random: the leader or one of two replicas. A replica is about 25 ms behind, and now and then it stands still for up to three seconds. Somebody proposes: "Give every user a fixed replica, then these problems are gone." Which of the three problems from above does that solve? Does one of them become more frequent?
:::

## Four promises

In 1994, a group around Douglas Terry gave these problems [names](https://www.cs.utexas.edu/users/dahlin/Classes/GradOS/papers/SessionGuaranteesPDIS.pdf). They are called **session guarantees**, because each is a promise to *one* user about their own sequence of actions:

| Guarantee | In words | If it is violated |
|---|---|---|
| **Read your writes** | I see what I have written | the comment is gone after reloading |
| **Monotonic reads** | what I have seen once doesn't disappear again | 14 comments, 12, 14 |
| **Writes follow reads** | if I react to something, everybody who sees my reaction can also see what it refers to | an answer without its question |
| **Monotonic writes** | my changes are applied in the order in which I made them | I set the password twice, and the first one wins |

The four are independent of each other. A system can have any combination of them. And note what they *don't* say: nothing about how fast others see my changes. "Eventually" remains "eventually" for them.

The last two sound as if they were automatic, and with *one* leader, they are. All changes stand in one log in one order, and every replica applies them in this order. The difficulties begin when there are several logs: two partitions, two databases, a database and a search index.

## Five ways to choose a replica

`sessionlab` simulates 200 users of a forum for 20 minutes. Questions are in one partition and answers in another, each with a leader and two replicas. A page shows the answers first and then the questions:

| Reads go to | Own write is missing | Time runs backward | Answer without question | Reads at the leader |
|---|---:|---:|---:|---:|
| any of the three | 1.06% | 1.44% | 0.74% | 33% |
| a fixed one per user | **1.09%** | **0** | **1.10%** | 32% |
| the leader, for 1 s after a write | 0.07% | 0.92% | 0.51% | 64% |
| any, but with a **position** | **0** | **0** | **0** | 36% |
| always the leader | 0 | 0 | 0 | 100% |

(Each problematic read is counted once, in the first column that applies.)

**A fixed replica** solves exactly one problem. If you always look at the same server, its state only moves forward. But your own write may be missing just as before, and the answers without a question become *more* frequent: a replica that is behind stays behind for all of your reads. There is also a hidden weakness. If the replica fails, the user moves to another one, and time can jump back at that moment.

**The leader after a write** is the most common solution, because it needs only a timestamp in the session. It is a bet that no replica is ever more than a second behind. 0.07% of the reads lose the bet, and they lose it during an incident, when replicas are far behind and support has enough to do. It also doubles the load on the leader, and it does nothing for people who only read.

**The position** solves all of it, and the leader has to answer only two percentage points more of the reads. Let's look at how it works.

## The position travels with the user

Every change has a number in the log of its leader: LSN in PostgreSQL, GTID in MySQL, offset in Kafka. The user carries the highest number that they have *written or seen*. A replica may answer only if it has got that far:

```go
// After a write: remember where it is in the log.
func (s *Session) Wrote(ctx context.Context, primary *pgx.Conn) error {
	var lsn string
	err := primary.QueryRow(ctx,
		"SELECT pg_current_wal_insert_lsn()::text").Scan(&lsn)
	if err != nil {
		return err
	}
	s.Advance(lsn)
	return nil
}

// Before a read: does this replica know everything that the user knows?
const ready = `SELECT pg_last_wal_replay_lsn() >= $1::pg_lsn`
```

If the replica isn't ready, there are three possibilities: ask another one, wait a few milliseconds, or go to the leader. In the simulation, the others are asked first and then the leader.

Three details decide whether it really works:

1. **Reads have to advance the position as well.** If only writes do, you get "read your writes", and time can still run backward. After each read, take over the position of the replica that answered.
2. **The position has to travel.** Between the browser and your 20 instances, it belongs in a cookie, a header, or a token. If a user has two devices, the phone doesn't know what the laptop wrote. If that matters, store the position on the server, under the user's ID.
3. **One number per log.** With two partitions, it takes two numbers. For "writes follow reads", a written answer must also store what its author had seen. When someone reads the answer, their own position moves forward to it, and the question must be there.

You have seen the third idea before. A list with one number per log is a [vector clock](../11-distributed-foundations/04-logical-time.md), and "the answer knows its question" is *happened before*. A system that keeps this promise for all users is called **causally consistent**. More about that in the [next chapter](./04-consistency-models.md).

Some databases do this for you. MongoDB calls it causally consistent sessions, Azure Cosmos DB calls it session consistency, and it is the default there. In both cases, a token has to be handed on when requests go to different instances. If you forget that, you have bought the guarantee and don't get it.

## The same problem without a replica

You don't need a replicated database for these symptoms. Any *second copy* with its own delay has them:

| Copy | Typical complaint |
|---|---|
| a [cache](../09-caching/04-invalidation.md) | "I changed my name, and it still shows the old one" |
| the search index | "I created the product, and I can't find it" |
| a global secondary index in DynamoDB | the same |
| the service that listens to events | "The invoice says that the customer doesn't exist" |
| the user's own browser | the old list after going back |

The last but one is "writes follow reads" between two services. The event arrives, the service asks for the details by ID, and it gets a 404 from a replica that isn't that far yet. The remedy is the same: put a version into the event, and wait or repeat until the source has reached it. Or put the details into the event itself.

A cheap trick for your own writes is to not read them at all. The page already *has* the new comment, since the user has just sent it. Show it from the answer to the write, and mark it until it is confirmed.

## Which promise for which page?

| Page | Needs | Doesn't need |
|---|---|---|
| Settings, own profile | read your writes | anything about others |
| News feed, comments | monotonic reads, writes follow reads | the newest comment at once |
| Order status | monotonic reads: "shipped" must not become "in progress" again | |
| Balance before a transfer | more than a session guarantee: the *newest* value | |
| Statistics from yesterday | nothing | |

In the fourth line, the promises end. They only concern what *this* user knows. If the other holder of the account has just withdrawn money, no session token knows about it. For that, you need the subject of [Chapter 5](./05-linearizability.md).

## What breaks this design?

- **The position is too strict.** A replica stands still for a minute. Everybody whose position is newer moves to the leader, and it wasn't built for that. Limit how many may do so, and show the rest an older page with a note ([Module 10](../10-scalability/10-admission-control.md)).
- **A failover makes positions invalid.** With asynchronous replication, the new leader is *behind* the old one. Some users have a position that will only be reached much later, or on the old branch of the history. Compare the timeline as well, and discard positions from the old one.
- **A cache in between.** The replica is current, and the cache is from before. The position has to be part of the check there too, or the page must bypass the cache after a write.
- **Background jobs** have no session. A job that is started right after a write is the classic victim: give it the position as a parameter.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/sessionlab      # 1 second, no server needed
```

First remove the pauses of the replicas, so that they are only 25 ms behind. Which columns become (nearly) zero, and which remain? Then show the questions first and the answers afterwards. Predict what happens to the third column, and explain why this is a well-known trick. Then look for the situation in which it doesn't help.

## Exercises

1. **Analysis.** Assign each case to a guarantee: (a) a deleted e-mail appears again after refreshing; (b) after changing the password, the login with the new one fails; (c) in a chat, "Thanks!" appears before the message it refers to.
2. **Design.** Your API has 20 instances, and mobile clients that you can't update quickly. Where do you put the position? What do old clients get?
3. **Code review.** Somebody writes the timestamp of the last write into the session and compares it with `pg_last_xact_replay_timestamp()` of the replica. When is this wrong? Think of a leader that hasn't had any writes for a while, and of two clocks.
4. **Production.** Find a page in your product that reads immediately after a write. Which server answers? Is it documented, or luck?

## Common misconceptions

- **"We need faster replicas."** Fast makes it rare. A position makes it impossible.
- **"Sticky sessions solve it."** They solve monotonic reads, until the server fails.
- **"Eventual consistency is a bug."** It is a missing promise. Say which one you need, and it can be added.
- **"Read your writes means that others see it as well."** It says nothing about others.

## Interview perspective

If you hear "reads go to replicas", ask or say what a user sees immediately after writing. Then name the guarantee, and compare the three solutions with their weaknesses: fixed replica, leader for a while, position. Good candidates mention that reads must also advance the position. Very good ones find the second device.

## Solution to the prediction

The fixed replica solves only the second problem, the **14, 12, 14**. The missing comment is just as frequent as before (1.09% instead of 1.06%), and the answers without a question become **more frequent**: 1.10% instead of 0.74%.

## Summary

"Replication lag" is a cause and not a requirement. The requirements are four promises to a single user: see your own writes, never go back in time, no reaction without its reason, and keep the order of your own changes. A fixed replica gives only the second one. The leader for one second is a bet on the lag. A position in the log that the user carries, and that both writes and reads move forward, gives all of them, at a cost of a few additional reads at the leader. What it can't do is tell you what others have done in the meantime.

## Further reading

- [Session Guarantees for Weakly Consistent Replicated Data](https://www.cs.utexas.edu/users/dahlin/Classes/GradOS/papers/SessionGuaranteesPDIS.pdf) — Terry et al., 1994 (type: paper). Ten pages, with everyday examples.
- [Replicated Data Consistency Explained Through Baseball](https://www.microsoft.com/en-us/research/wp-content/uploads/2011/10/ConsistencyAndBaseballReport.pdf) — Doug Terry, 2011 (type: report). Six promises, and which one the scorekeeper, the umpire and the radio reporter need.
