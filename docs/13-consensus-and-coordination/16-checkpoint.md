---
title: "Checkpoint: two owners and a missing month"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 13: judge nine states of a Raft cluster, reconstruct how two clients held one lock and 1,310 payouts disappeared, clean up five stuck transactions and three sagas, review 70 lines of Raft, and decide for a car-sharing company."
---

# Checkpoint: two owners and a missing month

Set aside 130 minutes. Part A is about traces of a Raft cluster, Part B is an incident with a lock service, Part C is a cleanup, Part D a code review, and Part E a set of short decisions. Write down your answers before you open a solution.

:::warning[Attempt first]
One sentence is forbidden in your answers: "Raft handles that." Name the rule, the message or the write to disk that does it.
:::

All logs and numbers in parts A to C and E are constructed. The states in Part A were checked with the model from this module's labs. The errors in Part D were built into a real program and measured.

## Part A: nine states (30 minutes)

You see the state of a cluster at one moment. The log is written as the terms of its entries, beginning at index 1. `commit` is the commit index that the server itself reports.

For each: is it **normal**, or does it prove an **error in the implementation**? If it's normal, how did it come about? If it's an error, which rule was broken, and what could happen next?

```text
1   S1  follower  term 3  commit 2   1 1 2
    S2  follower  term 3  commit 2   1 1
    S3  LEADER    term 3  commit 2   1 1 3

2   S1  LEADER    term 3  commit 1   1
    S2  follower  term 2  commit 1   1 2 2
    S3  follower  term 3  commit 1   1 2

3   S1  follower  term 3  commit 2   1 2
    S2  LEADER    term 3  commit 0   1 2 3
    S3  follower  term 3  commit 0   1 2

4   S1  LEADER    term 3  commit 1   1 1 3
    S2  follower  term 3  commit 1   1 2 3
    S3  follower  term 3  commit 1   1 1 3

5   S1  LEADER    term 4  commit 2   1 2
    S2  follower  term 4  commit 1   1 2
    S3  follower  term 4  commit 1   1 2
    S4  follower  term 4  commit 1   1
    S5  follower  term 3  commit 1   1 3

6   S1  LEADER    term 2  commit 1   1 2 2
    S2  follower  term 3  commit 1   1 3
    S3  LEADER    term 3  commit 2   1 3

7   S2 at 12:00:01  follower  term 5  voted for S3   1 1 4
    S2 at 12:00:09  follower  term 4  voted for S1   1 1 4
       (restarted at 12:00:05)

8   S1  LEADER    term 3  commit 3   1 3 3
    S2  follower  term 3  commit 3   1 3 3
    S3  follower  term 3  commit 3   1 2 2

9   S2 at 12:00:01  follower  term 2  commit 1   1 2 2
    S2 at 12:00:09  follower  term 3  commit 1   1 3
```

Then two more questions:

- In state 3, the leader S2 gets a read. What must it do before it answers? What would a client see otherwise?
- In state 6, a client is connected to S1 and writes. What happens to this write? What does the client get as an answer?

<details>
<summary>Solution to Part A</summary>

| State | Verdict | Reason |
|---|---|---|
| 1 | **normal** | S1 led in term 2 and didn't get to send its last entry. S3 will overwrite it |
| 2 | **error**: the vote | S1 needed a second vote. S2 and S3 both have a log that ends with term 2, so it is newer than S1's. Somebody voted without comparing the logs. S1 will now overwrite entries that may be committed |
| 3 | **normal** | S1 was the leader in term 2, committed index 2 and hadn't told anybody. S2 *has* the entry. It just doesn't know yet that it is committed |
| 4 | **error**: log matching | Index 3 is equal (term 3), index 2 isn't. S2 accepted an entry without comparing the one before. The state machines will differ, and no later message will repair it |
| 5 | **error**: Figure 8 | Entry 2 is of term 2, and S1 leads in term 4. It counted copies of an old entry. *Nothing is lost yet.* But S5 can get the votes of S3 and S4 in term 5, because its log ends with term 3, and it will overwrite index 2 |
| 6 | **normal** | S1 is cut off and doesn't know that it was replaced. Different terms, so no contradiction |
| 7 | **error**: the disk | The server has forgotten a term and a vote. It can vote a second time in term 5, and then there are two leaders in one term |
| 8 | **error**: the commit index | S3's entries 2 and 3 are left over from term 2. The leader said "committed up to 3", and S3 applied that to the end of its *own* log instead of to what it had compared. It has executed wrong commands |
| 9 | **normal** | A log may become shorter. Entries 2 and 3 of term 2 were never committed, and the leader of term 3 has replaced them |

In state 5, could index 2 have been committed earlier, in term 2? No. Then a majority would have had it before term 3, and S5, with a log that ended with term 1, wouldn't have got a majority for term 3.

**The read in state 3.** S2 reports `commit 0`. Index 2 is committed, and a client has perhaps already seen its effect. If S2 answered with its own commit index, the client would travel back in time. S2 must first commit an entry of its *own* term (index 3). Then it knows that everything before it is committed. Then it confirms its leadership, and answers.

**The write in state 6.** S1 appends it to its log and sends it. Nobody accepts it. S1 can never commit it, and it will be overwritten when the network is back. The client gets *no answer*, or an error that says "unknown". It must repeat the write with the same ID. A "no" would be wrong: in a slightly different situation, the entry could still survive.

**What a weak answer misses.** It calls 3, 6 and 9 errors because they look bad, and 5 normal because nothing is lost.

</details>

## Part B: two owners (40 minutes)

A payment company collects the payouts of a month in one file, `payouts.csv`, in an object store. Several exporters add to it: read the file, append lines, write the whole file. A lock from the company's own lock service protects it. From the design document:

> The service is built on Raft, so only one client can have the lock. In addition, the store checks the fencing token on every write. Lost updates are impossible.

At the beginning of the next month, 1,310 payouts are missing in the file.

**Lock service.** Three servers, TTL 10 s. If a session ends, the next waiting client gets its locks, and the token is the index of the log entry that caused this.

```text
S1 10:00:00.0  term 7  index 4711: Lock session=A name=payouts → owner A, token 4711
S1 10:00:21.0  term 7  KeepAlive session=A
S1 10:00:27.0  term 7  no answer from S2, S3
S2 10:00:28.4  term 8  leader
S2 10:00:28.5  term 8  session A overdue, last sign of life 10:00:00.0
S2 10:00:28.5  term 8  index 4790: Expire session=A → payouts: owner B, token 4790
```

**Exporter A**

```text
10:00:01.8  lock payouts, token 4711
10:00:22.8  KeepAlive sent
10:00:26.7  KeepAlive ok, lease until 10:00:36.7
10:00:29.3  GET payouts.csv → version 17, 40000 lines
10:00:29.7  KeepAlive sent
10:00:32.0  lease until 10:00:36.7: ok. PUT token 4711, 41310 lines
            → 200, version 18
10:00:35.8  lease until 10:00:36.7: ok. PUT token 4711, 42210 lines
            → 412 token too old
10:00:35.9  lock lost, stopping
```

**Exporter B**

```text
10:00:28.1  lock payouts, token 4790
10:00:28.5  GET payouts.csv → version 17, 40000 lines
10:00:33.2  PUT token 4790, 42204 lines → 200, version 19
```

**The store**

```text
10:00:27.5  GET                      → version 17
10:00:28.9  GET                      → version 17
10:00:30.2  PUT token 4711 (highest 4711) → 200, version 18
10:00:33.6  PUT token 4790 (highest 4711) → 200, version 19
10:00:34.0  PUT token 4711 (highest 4790) → 412
```

The clocks of the lock servers and of the store agree within 10 ms. Those of the exporters don't.

**Questions**

1. How far are the clocks of A and B off? Use only the logs. Write one timeline in the time of the store.
2. From when to when did both exporters believe that they had the lock? Divide this time by cause. There are *two* errors.
3. Was there ever a moment in the log of the lock service with two owners? What did the service do wrong all the same?
4. Which change was lost? Why didn't the token prevent it? The team says: "The 412 proves that fencing works." What does it prove?
5. Judge these proposals. Which would have prevented *this* loss, alone? Which would you accept as a solution?
   - (a) TTL of 60 seconds
   - (b) synchronize the clocks of the exporters
   - (c) A counts its lease from the moment when it *sends* the renewal
   - (d) a new leader gives every session a complete TTL
   - (e) the store compares the token when *reading*, too, and remembers it
   - (f) `PUT` with the condition "only if it is still version 17"
6. Everything is repaired, and A really is dead at 10:00:27. When does B get the lock at the earliest?
7. Version 18 is still stored. How do you repair the file? And how do you find out whether this has happened before, in earlier months?

<details>
<summary>Solution to Part B</summary>

**1.** Compare events that two parties have seen. A's `PUT` is at 10:00:32.0 in its own log and at 10:00:30.2 in the store: A is **1.8 s ahead**. B's `GET` is at 28.5 in its log and at 28.9 in the store: B is **0.4 s behind**. (This assumes that a request is fast. The other pairs of events confirm it.)

| Store time | Event |
|---|---|
| 00.0 | A gets the lock, token 4711 |
| 21.0 | A sends a renewal, S1 receives it |
| 24.9 | A receives the answer, 3.9 s later. It believes: valid until **34.9** |
| 27.0 | S1 is cut off |
| 27.5 | A reads version 17 |
| 27.9 | A's next renewal. No answer |
| 28.4 | S2 leads |
| 28.5 | S2 ends A's session. B gets the lock, token 4790 |
| 28.9 | **B reads version 17** |
| 30.2 | **A writes version 18**, with 1,310 more lines |
| 33.6 | **B writes version 19**, based on version 17 |
| 34.0 | A's second write is refused. A gives up |

If you compare the logs without correcting the clocks, B seems to read *before* A (28.5 and 29.3). In truth it was the other way around.

**2.** From 28.5 to 34.0, that is **5.5 seconds**.

- **28.5 to 31.0 (2.5 s): only the service's fault.** A had sent a renewal at 21.0, and S1 had accepted it. Even by the strictest calculation, A could rely on 31.0.
- **31.0 to 34.0 (3.0 s): A's fault as well.** It counted from the arrival of the answer (24.9) instead of from sending (21.0). Without the 412, it would have believed in its lock until 34.9.

**3.** No. Up to index 4789 the owner is A, and from 4790 on it is B. Raft did what it promises. But S2 broke the promise about *time*. Renewals don't go through the log, so S2 only knew the opening of the session, 28.5 s ago, and considered it overdue. A new leader knows nothing about the renewals and therefore has to assume that everybody has just renewed.

**4.** Version 18 with its **1,310 lines**. When A wrote at 30.2, the highest token that the store knew was 4711, A's own. B had only *read* with its new token, and reads were not checked. For the store, everything was in order. B then wrote on the basis of 17.

The 412 proves that an old token is refused after the new owner has *written*. The loss had already happened before that. The 900 lines of the second attempt aren't lost: A knows that they were refused.

**5.**

| Proposal | This loss | As a solution |
|---|---|---|
| (a) TTL 60 s | prevented, **by accident**: the session was 28.5 s old | no. A session that is older than a minute dies at every change of leader |
| (b) clocks | no | no. Nobody compares absolute times here. It only makes logs easier to read |
| (c) counting from sending | **no**: the write at 30.2 was before 31.0 | necessary, but not enough |
| (d) complete TTL | prevented: B wouldn't have got the lock before 38.4 | necessary, but not enough. A pause of 15 s in A leads to the same loss |
| (e) token when reading | **prevented**: the store knows 4790 from 28.9 on, and refuses A's write | **yes** |
| (f) condition on the version | **prevented**: B's write at 33.6 fails, because it's now version 18. B reads again | **yes**, and correct even without a lock |

(f) is the best one if the store can do it, and many object stores can. The lock then only prevents unnecessary work. Do (c) and (d) as well, because an unreliable lock costs time.

**6.** S2 leads from 28.4 and gives A a complete TTL. So at **10:00:38.4** at the earliest, plus the time until the leader notices and commits the entry.

**7.** The lines that are in 18 but not in 17 are A's 1,310. Append them to the newest version, compare by payout ID, and write with a condition. The result, based on version 19, has 43,514 lines. If A repeated its 900 lines meanwhile, they are in the newest version already.

For earlier cases, search the store's log for this pattern: a `GET` by an owner *before* the last `PUT` of the previous owner, and then a `PUT` by the new one. Or, without logs: for each version n, check whether all lines of version n−1 are still there. A file to which lines are only added must never lose one. That is also the alarm that was missing.

**What a weak answer misses.** It finds one error of the two, or it calls the loss a consequence of A's wrong calculation. At 30.2, A was right.

</details>

## Part C: cleaning up (20 minutes)

### Five orders

A shop uses two databases. The protocol, for each order:

1. `PREPARE TRANSACTION` in `payments`.
2. In `orders`, one transaction: mark the order as paid **and** insert `(id, 'commit')` into `decisions`. The ID is the primary key.
3. `COMMIT PREPARED` in `payments`.

At 09:12, the coordinator disappears. It may be dead, or only very slow. You find:

| Order | prepared in `payments` | `decisions` | order is |
|---|---|---|---|
| 501 | yes, since 09:11:58 | commit | paid |
| 502 | yes, since 09:11:59 | — | open |
| 503 | yes, since 09:12:00 | rollback | open |
| 504 | yes, since 09:12:01 | — | **paid** |
| 505 | no | commit | paid |

There is also an order 117, prepared 11 days ago, without a decision. It is open.

What do you do with each one, with which statements, and in which order? What has the 117 done to the database in 11 days?

### Three sagas

Each of these bookings (hotel, then flight, then payment) has ended wrongly. For each, name the missing protection from [Chapter 9](./09-sagas.md#six-protections).

```text
X   hotel: reserve → timeout
    hotel: cancel → "unknown, nothing to do"
    saga: undone
    ... 40 s later, the hotel has a reservation for this booking

Y   hotel: reserve → ok
    flight: reserve → timeout
    hotel: cancel → ok
    saga: undone
    ... the flight is booked, and nobody pays for it

Z   hotel: reserve → ok
    flight: reserve → timeout
    flight: reserve again, same ID → "no seats"
    hotel: cancel → ok
    saga: undone
    ... the flight is booked
```

<details>
<summary>Solution to Part C</summary>

**The orders.** Find the decision. If there is none, *make* one that the slow coordinator can't get past.

| Order | Action |
|---|---|
| 501 | `COMMIT PREPARED`. The decision exists, only step 3 is missing |
| 502 | First `INSERT INTO decisions VALUES ('502', 'rollback')`. If it succeeds, `ROLLBACK PREPARED`. If it fails because of the primary key, the coordinator was faster: read the row, and do what it says |
| 503 | `ROLLBACK PREPARED`. Somebody has already decided |
| 504 | **Nothing yet.** This state can't occur with the protocol: "paid" and the decision are written in *one* transaction. So somebody has changed the order by hand, or there is code that uses two transactions. Find out before you do anything. Until then, it stays prepared |
| 505 | Nothing. The transaction has been completed. It is worth checking that the payment exists. If not, somebody has used `ROLLBACK PREPARED` by hand |
| 117 | like 502 |

If you roll back 502 *without* writing first, the coordinator can wake up, commit step 2, and then find that there is nothing left to commit. The order is paid, and nobody has paid.

The 117 has held its locks for 11 days. And `VACUUM` could no longer remove any row version, in *any* table of this database, that was deleted or updated since then. An alarm for the age of the oldest entry in `pg_prepared_xacts` belongs in every system that uses it.

**The sagas.**

- **X**: services remember what was **canceled**. The first request was only slow and arrived after the cancellation. The hotel has to remember "this ID is canceled" for something that it doesn't know.
- **Y**: a step without an answer is undone **as well**. No answer isn't a no.
- **Z**: services remember what they have **refused**. The repeated request got "no seats", then a seat became free, and the first request arrived. With this, the airline would have refused it, because its ID had already been answered with "no". (If the saga cancels the flight in spite of the refusal, that helps as well.)

**What a weak answer misses.** It rolls back 502 at once, "because there's no decision".

</details>

## Part D: review 70 lines of Raft (25 minutes)

A colleague has written P3.2. Three servers elect a leader, copy entries, and survive the tests that the colleague has written. `n.save...` writes records that are on disk before any message leaves. `becomeFollower(term)` adopts a higher term, deletes the vote in that case, and saves both. With an equal term, it keeps the vote.

Find the errors that can lose data or return old data. For each, write down a sequence of events.

```go
// FLAWED: do not copy
func (n *Node) onVote(from int, m voteRequest) {
	if m.Term > n.term {
		n.becomeFollower(m.Term)
	}
	ok := m.Term == n.term &&
		(n.vote == 0 || n.vote == from) &&
		m.LastIndex >= n.last()
	if ok {
		n.vote = from
	}
	n.send(from, voteReply{Term: n.term, OK: ok})
}

func (n *Node) onAppend(from int, m appendRequest) {
	if m.Term < n.term {
		n.send(from, appendReply{Term: n.term})
		return
	}
	n.becomeFollower(m.Term)
	if m.Prev > n.last() || n.termAt(m.Prev) != m.PrevTerm {
		match := min(n.last(), m.Prev-1)
		n.send(from, appendReply{Term: n.term, Match: match})
		return
	}
	n.log = append(n.log[:m.Prev], m.Entries...)
	n.saveEntries(m.Prev+1, m.Entries)
	n.commit = max(n.commit, min(m.Commit, n.last()))
	n.send(from, appendReply{Term: n.term, OK: true, Match: n.last()})
}

func (n *Node) onAppendReply(from int, m appendReply) {
	if m.Term > n.term {
		n.becomeFollower(m.Term)
	}
	if n.role != leader {
		return
	}
	if !m.OK {
		n.next[from] = max(n.match[from]+1, min(n.next[from]-1, m.Match+1))
		n.replicate(from)
		return
	}
	n.match[from] = max(n.match[from], m.Match)
	n.next[from] = n.match[from] + 1
	for i := n.last(); i > n.commit; i-- {
		if n.copies(i) > len(n.servers)/2 {
			n.commit = i
			break
		}
	}
}

// Read asks for a linearizable read. As soon as a majority has answered a message
// of this round, the read may be answered from the state at index r.index.
func (n *Node) Read(id uint64) bool {
	if n.role != leader {
		return false
	}
	n.round++
	n.reads = append(n.reads, read{id: id, index: n.commit, round: n.round})
	n.broadcast()
	return true
}
```

One more question. `onAppend` uses `n.last()` twice after the append. Is this correct in the code above? Is it still correct after you have repaired the line that begins with `n.log =`?

<details>
<summary>Solution to Part D</summary>

| Error | What happens | Repair |
|---|---|---|
| **The vote isn't saved** | S2 votes for S1, crashes, comes back, and votes for S3 in the same term. Two leaders | save term and vote before the answer |
| **Only the lengths are compared** | an old leader with a long log of entries that were never committed wins against a shorter, newer log. Committed entries disappear | first the last term, then the length |
| **The log is always cut off** | an old message with fewer entries arrives late. The follower deletes entries that it has already confirmed, and the leader has counted them | go through the entries, and cut off only at the first *different term* |
| **Answers from an earlier term count** | S1 led in term 2, S2 confirmed index 5. S1 leads again in term 4, and index 5 is now something else. The old answer arrives, and S1 counts it | `if m.Term != n.term { return }` |
| **Old entries are counted** | Figure 8 | only if `n.termAt(i) == n.term` |
| **The read begins too early** | directly after the election, `n.commit` can be older than what clients have already seen: state 3 in Part A | refuse, or wait, until an entry of the own term is committed |

**The extra question.** In the code above, `n.last()` is correct *because of the error*: the log is always cut off, so its end is the last entry of the message. After the repair, there can be older entries behind it that nobody has compared. Then both places are wrong. The commit index covers wrong entries (state 8 in Part A), and `Match` confirms something that the leader doesn't have. Use `m.Prev + len(m.Entries)` in both.

This is the most dangerous moment of a review: one correct repair makes two harmless lines wrong.

### What does the simulator find?

For this checkpoint, each error was built into a small working Raft on its own, and then the test bench from [P3.2](./13-project-raft.md) ran, up to 120 seeds for each of the six levels:

| Error | Found | In the best level, after |
|---|---|---|
| the vote isn't saved | yes | 1 run |
| the log is always cut off | yes | 1 run |
| old entries are counted | yes | 1 run |
| the read begins too early | yes | 4 runs |
| only the lengths are compared | yes | 5 runs |
| `Match` up to the end of the log | rarely | 35 runs, in 2 of 720 |
| answers from an earlier term count | rarely | 106 runs, in 1 of 720 |
| commit up to the end of the log | **no** | never in 720 |

The last line is no proof of correctness. The model in `safetylab` finds a counterexample for it. In this small Raft, every message contains the next entries and the commit index together. So the new entries almost always remove the leftovers before the index covers them. Somebody "optimizes" the heartbeat a year later, and then it happens. **Random tests find what your program does often.** For the rest, you need a review, a directed test, or a model.

</details>

## Part E: decisions for a car-sharing company (15 minutes)

4,000 cars in five cities. For each task, choose the *cheapest* mechanism that is enough: a condition in one database, a lease without a token, a lease with a token, a consensus store, a saga, two-phase commit, or none of these. Say what happens if it fails.

1. Two people reserve the same car in the same second.
2. A job compresses yesterday's logs every night. Running it twice is harmless, but costs an hour of CPU time.
3. 400 servers have to know which database server is currently the primary.
4. Start a trip: block a deposit at the payment provider, create the trip in the database, unlock the car through the manufacturer's interface.
5. Every car sends its position each second.
6. Exactly one process may send commands to a given car, because the manufacturer's interface confuses commands that arrive at the same time. It knows no tokens and no conditions.

<details>
<summary>Solution to Part E</summary>

| | Mechanism | Reason, and what happens if it fails |
|---|---|---|
| 1 | **A condition in one database**: `UPDATE cars SET reserved_by = $1 WHERE id = $2 AND reserved_by IS NULL` | one row, one place. A lock service would only add a second place that can fail |
| 2 | **A lease without a token** | it only saves work. If two run, it costs an hour. Correctness doesn't depend on it |
| 3 | **A consensus store with a watch** | few changes, many readers, and two different answers would be expensive. If the store is gone, everybody continues with the last known value. The databases themselves have to refuse writes from an old primary |
| 4 | **A saga**: deposit, trip, unlock, in this order | the payment provider and the manufacturer don't take part in a two-phase commit. The step that can't be undone (a person drives away) comes last. Every step has the trip's ID. No answer from the car: ask for its state, and only then give the deposit back |
| 5 | **None of these.** Write locally, the last one wins | 4,000 writes per second of values that are worthless after a second. Losing one doesn't matter. In a consensus store, they would crowd out the important data |
| 6 | **A single writer per car**: a lease, and a handover with a gap | the resource can't check anything, so *no* mechanism makes it safe. A gap longer than the longest possible delay of a command makes a collision unlikely. Write down that a risk remains, and ask the manufacturer for a sequence number |

Number 6 has no completely satisfactory answer. Whoever gives one has overlooked something.

**What a weak answer misses.** It uses the consensus store for 1, 2 and 5, "because we have it anyway".

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least seven of nine right, with the rule | Explains why state 5 is an error although nothing is lost, and connects state 3 with the read |
| B | Corrects the clocks, and finds the lost version | Separates the two errors to the tenth of a second, and sees that A was still right at 30.2 |
| C | Writes the decision before rolling back | Refuses to touch 504, and tells X and Z apart |
| D | Four of the six errors, each with a sequence | Sees that the repair of one line breaks two others |
| E | A cheaper mechanism than consensus for at least three | Says for 6 that a risk remains |

**Ready to go on:** solid in all parts, and strong in B plus two others. If Part A was hard, change the rules in `safetylab` and draw the traces by hand. If it was Part B, build the demonstration from [P3.3](./14-project-lock-service.md) first.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then build [P3.2](./13-project-raft.md). It is the longest project so far, and the one that most changes how you read other systems.

You can now make several servers agree on *one* decision, and you know what that costs. Most of the communication between services needs less than that: a message that isn't lost, in an order that is good enough. That is the subject of [Module 14](../14-messaging/index.md).
