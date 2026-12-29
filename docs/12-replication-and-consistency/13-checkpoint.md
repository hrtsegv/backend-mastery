---
title: "Checkpoint: the failover that kept its promise"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 12: name the strongest model for six histories, reconstruct a failover that lost 678 confirmed orders although replication was synchronous, explain four complaints about a quorum store, review a router for replicas, and decide for a streaming service."
---

# Checkpoint: the failover that kept its promise

Set aside 130 minutes. Part A is an exercise on paper, Part B an incident with data, Part C a set of complaints, Part D a code review, and Part E a set of short decisions. Write down your answers before you open a solution.

:::warning[Attempt first]
Two words are forbidden in your answers: "strong" and "consistent", unless a precise model follows. If you want to use them, say instead what somebody can or can't see.
:::

All systems, logs and numbers in parts B to E are constructed. The mechanisms are those of this module's labs.

## Part A: six histories (30 minutes)

For each history, name the strongest of these models that permits it: linearizable, sequential, causal, PRAM, none of them. Give an order as proof, or the contradiction. Then name a real setup from this module that can produce it.

```text
1   A  [w x=1                         ]
    B      [w x=2 ]
    C                  [r x=2 ]    [r x=1 ]

2   A  [w x=1 ]    [w y=1 ]
    B                          [r x=0 ]    [r y=0 ]    [r x=1 ]

3   A  [w x=1 ]
    B  [w y=1 ]
    C              [r x=1 ]    [r y=0 ]
    D              [r y=1 ]    [r x=0 ]

4   A  [w x=1 ]
    B              [r x=1 ]    [w x=2 ]
    C                                      [r x=2 ]    [r x=1 ]

5   A  [w x=1                         ?
    B              [r x=1 ]
    C                          [r x=0 ]

6   A  [w x=1                         ?
    B              [r x=1 ]    [r x=0 ]
```

<details>
<summary>Solution to Part A</summary>

Checked with `internal/history` from the labs:

| History | Strongest model | Reason | Possible source |
|---|---|---|---|
| 1 | **linearizable** | A's write is still running when C reads 1. The order w2, r2, w1, r1 respects real time | a single server. A slow request is overtaken |
| 2 | **sequential** | B reads old values after both writes have ended. The order r x=0, r y=0, w x, w y, r x=1 explains everything if you ignore the clock | a replica that is behind and catches up |
| 3 | **causal** | C says "x before y", and D says the opposite. A and B know nothing of each other | the primary and a replica of PostgreSQL ([Chapter 6](./06-isolation-vs-consistency.md)) |
| 4 | **PRAM** | B wrote 2 *because of* the 1. C sees the reaction and then the cause as the newer value | several leaders without causal order |
| 5 | **sequential** | B has seen the 1, and C later sees 0 again. As an order without a clock, r0, w1, r1 is fine | a quorum without writing back: a writer died |
| 6 | **none** | the same as 5, but by *one* client. Time runs backward for B, and even PRAM forbids that | the same store |

The pair 5 and 6 is important. Only the reader is different. A session guarantee such as monotonic reads protects against 6, not against 5.

**What a weak answer misses.** It calls 1 wrong, because "2 was written later". Nobody can know in which order two overlapping operations took effect.

</details>

## Part B: the failover that kept its promise (40 minutes)

An online shop runs PostgreSQL 18 on three servers in three zones. From the design document: *"Replication is synchronous. We can't lose confirmed orders."*

```text
synchronous_commit = on
synchronous_standby_names = 'ANY 1 (b, c)'
```

All `SELECT` statements outside of transactions go to b and c in turns. The failover is a script:

```bash
for host in b c; do
  if pg_isready -h "$host" -t 3; then
    ssh "$host" pg_ctl promote && update_dns "$host" && exit 0
  fi
done
```

What happened:

| Time | Event |
|---|---|
| 13:30 | c falls behind: the network in its zone is overloaded. Since then, complaints: "My order isn't in the list, but the money is gone" |
| 14:07:10 | The network between a and b fails. Commits begin to hang |
| 14:07:40 | On-call sees 100 waiting sessions and runs `pg_cancel_backend` for all of them. "The jam is gone." |
| 14:07:55 | The same again, for 60 sessions |
| 14:08:05 | Server a fails for good. At this moment, 31 commits are waiting |
| 14:08:20 | The script starts. b doesn't answer within 3 s. c is promoted |
| 14:20 | b can be reached again |

The highest order number that each server has (there are no gaps before it):

| Server | Last order | |
|---|---:|---|
| a | 90,412 | read later from its disk |
| b | 90,221 | |
| c | 89,703 | at the moment of its promotion |

By 14:20, c has accepted 640 new orders, beginning with number 89,735. (Order numbers come from a sequence. After the promotion, it skipped 31 numbers.)

**Questions**

1. How many orders were confirmed to customers and are missing on the new primary? Divide them by cause. For how many is it unknown what the customers saw?
2. Which of these were protected by the synchronous replication, so that they were on two servers, and lost anyway? Which rule was broken?
3. What did the 160 customers get as an answer whose commits were canceled? What did the application log?
4. Would the result have been better if the script had tried c first? And if it had waited until 14:20?
5. Explain the complaints since 13:30. Why does "synchronous" not help here?
6. It is 14:25. c has 640 new orders, and b has orders with partly the same numbers. What do you do, in which order? What must *not* happen?
7. Rewrite the promise from the design document in five sentences ([Chapter 2](./02-topologies-and-failover.md)).

<details>
<summary>Solution to Part B</summary>

**1.** Everything after 89,703 is missing: 90,412 − 89,703 = **709** orders.

| Numbers | Orders | On | What the customers saw |
|---|---:|---|---|
| 89,704 to 90,221 | 518 | a and b | confirmed, correctly |
| 90,222 to 90,412 | 191 | only a | 160 "confirmed" after the cancellation, 31 no answer |

So **678 confirmed orders are missing** (518 + 160), and for **31** the outcome is unknown.

**2.** The 518. They were on two servers, exactly as promised. But the failover only asked *one* of the remaining servers: W + F = 2 + 1 = 3, and that isn't greater than N = 3. The replication kept its promise. The script broke it. With "any one of two", a failover needs the answers of *both* followers.

**3.** Success. PostgreSQL can't undo a commit that is waiting, so it ends the wait with a *warning* and reports the commit as successful. Most drivers discard warnings, so probably nothing was logged. On-call turned synchronous commits into asynchronous ones 160 times, without wanting to and without a trace.

**4.** Trying c first: the same, because c was chosen in the end. Waiting until 14:20: then b would have answered, and b has everything up to 90,221. **160 instead of 678** would have been lost, at the price of an outage of 12 minutes. The best solution compares *both* and then promotes the newest. If one of them can't be reached, a person has to decide, knowing that up to 518 orders are at stake.

**5.** The setting says that *one* of the two must have the data on disk. b always answered. c wasn't needed and was further and further behind. Every second read went to c. And even b guarantees only "on disk" and not "visible" ([Chapter 5](./05-linearizability.md)). What helps is a position for each customer, or reading from the primary after an order. In addition, an alarm for the lag of c was missing for more than half an hour. It would also have told the team that at that moment there was only *one* usable follower.

**6.**

1. Stop everything that could start b or a as a primary, or attach them to c. A follower that joins c *discards* its own branch, and with it the only copy of the 518 orders.
2. Save b completely, and the disk of a.
3. Extract the 709 orders from a (they include the 518 of b). Compare them with c by the customer and the idempotency key, not by the order number: from 89,735 on, numbers were given out twice. Some customers have ordered again.
4. Compare with the payment provider. It is an independent witness of who has paid.
5. Enter the missing orders with *new* numbers, with a reference to the old ones. Inform customers with a precise text. The 31 without an answer: check individually, they are on the disk of a.
6. Only then rebuild b and a as followers of c.

What must not happen: merging by order number, or `pg_rewind` before step 2.

**7.** For example:

1. An order is confirmed when it is on the disk of the primary and of one follower.
2. If no follower answers, orders wait. After 10 seconds there is an alarm. Waiting commits aren't canceled. Whoever wants to continue without a copy changes the setting, and this is recorded.
3. The failover needs the answers of both followers and chooses the one with the newest position.
4. If one of them is missing, a person decides, and sees how much may be missing.
5. The old primary is switched off first. Branches are saved before a server is attached again.

**What a weak answer misses.** It recommends `ANY 2`. Then nothing would be lost, but the network problem of c at 13:30 would already have stopped all orders.

</details>

## Part C: four complaints about one store (25 minutes)

A logistics company uses a store without a leader, in two regions with three copies each. From the configuration:

```text
replication:        3 copies in eu, 3 copies in us
consistency:        LOCAL_QUORUM for reads and writes
read_repair:        NONE            # "saves 5% latency"
timestamps:         set by the application servers
gc_grace_seconds:   864000          # 10 days
last full repair:   5 weeks ago
```

The support team has four complaints:

1. The status of parcel 7 changes with every refresh between "in transit" and "delivered". The driver had seen an error message when delivering.
2. An address that was changed in Hamburg is still the old one in Boston after 30 seconds. Afterwards, it is right.
3. An employee corrected a weight. The app said "saved". The old weight is still there. A second attempt an hour later worked.
4. A customer who was deleted a month ago is back.

**Questions**

1. Explain each complaint with a mechanism, and draw or describe the shortest sequence of events.
2. Name the smallest change for each.
3. A colleague says: "We simply set everything to `QUORUM`. Then we have W + R > N over both regions, and all four are solved." How many copies are a quorum here? Which complaints does it solve, and what does it cost? (The regions are 94 ms apart.)

<details>
<summary>Solution to Part C</summary>

| | Mechanism | Smallest change |
|---|---|---|
| 1 | The driver's write reached only *one* copy and failed. Each read asks two of three, so it sees the value sometimes | `read_repair: BLOCKING`. The first read that sees the value spreads it. And the driver's app has to repeat the write, with the same content |
| 2 | `LOCAL_QUORUM` is a quorum within *one* region. Between them, everything is asynchronous | probably none: say how old the value may be. If necessary, send the version with the message to Boston |
| 3 | The old value has a timestamp from a server whose clock was ahead. The correction is "older" and loses, although it was confirmed. An hour later, real time had passed the wrong timestamp | timestamps from the store's coordinators with monitored clocks. For corrections: a conditional write that checks the version |
| 4 | One copy had missed the deletion. After 10 days, the tombstones were removed from the others, and no repair had run before that. The old copy spreads the customer again | a full repair more often than every 10 days, with an alarm if it fails |

**3.** Six copies, so a quorum is **4**. No region can reach it alone.

- Complaint 2 is solved: a read meets every confirmed write, also from the other region.
- Complaint 1 **is not**: the driver's write wasn't confirmed. It can still flicker without the read repair.
- Complaint 3 **is not**: the quorum compares timestamps, and they are wrong.
- Complaint 4 **is not**, not reliably: with a deletion that has disappeared everywhere, there is nothing left to compare with.

The price: every read and write waits for the other region, so at least 94 ms instead of about 1. And if the connection breaks, *both* regions stop, because each has only three copies.

**What a weak answer misses.** It treats all four as "eventual consistency". They have four different causes, and one setting solves only one of them.

</details>

## Part D: review of a router (20 minutes)

After reading Chapter 3, a colleague has built positions. There are two shards, each with a primary and two replicas. `replicas` contains connection pools.

```go
// FLAWED: do not copy
type Session struct{ Position string } // in the memory of this instance, by user ID

func (r *Router) Write(ctx context.Context, s *Session, shard int,
	sql string, args ...any) error {
	if _, err := r.primary[shard].Exec(ctx, sql, args...); err != nil {
		return err
	}
	return r.primary[shard].QueryRow(ctx,
		"SELECT pg_current_wal_insert_lsn()::text").Scan(&s.Position)
}

func (r *Router) Read(ctx context.Context, s *Session, shard int,
	sql string, args ...any) (pgx.Rows, error) {
	for _, replica := range r.replicas[shard] {
		var pos string
		replica.QueryRow(ctx, "SELECT pg_last_wal_replay_lsn()::text").Scan(&pos)
		if pos >= s.Position {
			return replica.Query(ctx, sql, args...)
		}
	}
	return r.replicas[shard][0].Query(ctx, sql, args...)
}
```

1. Find at least six errors. For each, name the guarantee that is violated, or the damage.
2. Which one would you find last with tests, and why?
3. Which of the four session guarantees would be fulfilled if all errors were repaired? Which additional information does the last one need?

<details>
<summary>Solution to Part D</summary>

**1.**

| Error | Consequence |
|---|---|
| Positions are compared as text | `0/9000000` is "greater" than `0/10000000`. A replica that is far behind counts as current. Compare as `pg_lsn` in SQL, or as a number |
| One position for two logs | after a write in shard 1, the position for shard 0 is meaningless: it is either too strict or worthless. One per shard |
| Reads don't advance the position | read your writes, but no monotonic reads: with the next replica, time runs backward |
| If no replica is ready, the *first replica* answers | exactly the case for which all of this was built. The primary has to answer |
| The session is in the memory of one instance | the next request goes to another instance, and there the position is empty |
| The error of `Scan` is ignored | `pos` is empty. For a user without a position, `"" >= ""` is true, and the query goes to a replica that has just failed |
| After an error in `Exec`, the position isn't advanced | after a timeout, the write may have happened. The user then sees it or doesn't, in turns |
| After a failover, old positions remain | the new primary may be behind them, or on another timeline. All reads go to the primary, or a position on the old branch is considered reached |
| The first replica that is ready always gets everything | no consistency error, but the second replica is idle |
| If a pool contains several servers behind one name | the check and the query can go to *different* servers. Both must use one connection |

**2.** The comparison as text. As long as both positions have the same number of digits, it is right. It becomes wrong when the log passes a boundary such as `0/10000000`, which is 256 MB. In a test with a fresh database, this never happens. In production, it happens after some hours, and then for *some* users.

**3.** Read your writes, monotonic reads and monotonic writes. For **writes follow reads**, a written entry must also carry the position that its author had seen in *all* shards, and the reader has to take it over. Otherwise, the answer is visible in shard 1 before the question in shard 0.

</details>

## Part E: decisions for a streaming service (15 minutes)

A streaming service for films works in three regions. A household has several devices, and people travel. For each operation, decide: what may be old, what may happen at the same time, and which mechanism do you choose?

1. The position in the film, sent every 10 seconds. Someone continues on another device.
2. "At most four devices at the same time" per household.
3. The watch list: add and remove films, also offline.
4. Redeem a gift code. Each code is valid once, worldwide.
5. A parent blocks a film for a child's profile. After that, the child opens the film.

<details>
<summary>Solution to Part E</summary>

| | Decision | Reason |
|---|---|---|
| 1 | **The last one wins**, per film and profile. Write locally, copy asynchronously | the values replace each other. In the worst case, somebody searches for 10 seconds. Don't take the maximum: people rewind |
| 2 | **Accept up to a limit.** Each device has a lease of a minute in the household's home region. If the region can't be reached, playing is allowed | a rule over several changes, but an error is cheap: a fifth device for a few minutes. A refusal costs a customer who has paid |
| 3 | **An OR-Set** with the devices or, better, the servers as places | both changes should stay. A removal must not hit additions that it hasn't seen |
| 4 | **One place decides**: `UPDATE codes SET used_by = $1 WHERE code = $2 AND used_by IS NULL`, in the region to which the code belongs. If it can't be reached: "please try again later" | uniqueness can't be merged, and the error costs money. 200 ms are fine for an operation that somebody does once a year |
| 5 | **Writes follow reads**: the check has to know at least the version of the block list that the parent has seen as confirmed. For example, the home region decides, or the profile carries the version | an old value would be *serious* here, although it is a rare operation and nobody writes at the same time |

Compare operations 2 and 5. Both look like "permissions". For one, a wrong yes is nearly free. For the other, it is a headline.

**What a weak answer misses.** It chooses one database setting for all five.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least five of six right, with reasons | Explains the difference between 5 and 6, and names a real source for each |
| B | Finds 678, and blames the script | Recognizes both ways to lose data, saves the branches first, and compares by keys and with the provider |
| C | Four different mechanisms | Shows why `QUORUM` solves only one, and calculates 4 of 6 |
| D | Six errors | Finds the comparison as text, and explains why tests miss it |
| E | Decides per operation | Gives the price of an error, and separates limit, uniqueness and order |

**Ready to go on:** solid in all parts, and strong in B plus two others. If Part A was hard, add your own histories to `modellab`. If it was Part B, run `failoverlab` and `forklab` again and explain each line to somebody.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then build [P3.1](./12-project-replicated-kv.md), before you begin with Module 13: the test bench is half of what you need for Raft.

One question has remained open everywhere in this module: *who decides*, if the one who decides can fail? [Module 13](../13-consensus-and-coordination/index.md) answers it.
