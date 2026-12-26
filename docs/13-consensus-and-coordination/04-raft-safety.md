---
title: "Three of five servers have it, and it still disappears"
sidebar_label: "Raft II: safety"
description: "Nine rules, and what happens without each one. Why a leader may not commit an old entry by counting copies, what must be on disk before an answer, and why 100,000 random tests don't find the most famous error."
---

# Three of five servers have it, and it still disappears

A team writes its own Raft. The code looks at `matchIndex`: if a majority has an entry, it is committed. What else could "committed" mean? The unit tests pass, and so does a test that runs all night with random crashes.

After a bad week with several leader changes, a customer's booking is missing. The logs prove that it was on three of five servers. It had been confirmed. Then another leader overwrote it.

:::tip[Predict first]
A new leader finds an entry from an older term in its log, and copies it to a majority. Is it committed now? If not: what must happen first? Second question: we remove this one rule from Raft and let 100,000 random runs search for the error, each with up to 40 steps. How many find it: 10,000, 100 or none?
:::

## What Raft promises

Five properties. The paper lists them, and everything in this chapter serves them:

| | Means |
|---|---|
| **Election safety** | at most one leader per term |
| **Leader append-only** | a leader never changes or deletes entries in its own log |
| **Log matching** | if two logs have an entry with the same index and term, they are identical up to there |
| **Leader completeness** | what is committed is in the log of every later leader |
| **State machine safety** | no two servers execute different commands at the same index |

The last one is what the user cares about. The others are the way to get there.

## Log matching: one comparison is enough

A follower accepts entries only if it has *exactly* the entry before them. That sounds like a small check. By induction, it proves everything before it too. If entry 41 matches, then 41 was only accepted because 40 matched, and so on.

It needs a second fact: there is only one leader per term, and it creates only one entry per index. So the pair (index, term) is unique. **Two servers can compare their entire history by exchanging two numbers.**

## Leader completeness: the majority remembers

Why does every new leader have all committed entries?

- A committed entry is on a majority.
- A new leader needs votes from a majority. One server, at least, is in both.
- It only votes for candidates whose log is at least as new as its own.
- So the candidate has the entry too.

The last step is where it gets subtle. "At least as new" compares only the *last* entry: its term, then the index. Does this really imply that the candidate has *all* committed entries? Yes, if "committed" is defined carefully. If not, no. That is the next section.

## The trap: Figure 8

Here is the shortest sequence that `safetylab` found, with three servers. The rule "a leader may only count copies of entries of its *own* term" is missing:

```mermaid
sequenceDiagram
    participant S1
    participant S2
    participant S3
    Note over S1: leads in term 1, writes a¹<br/>and doesn't get to send it
    Note over S2: leads in term 2 (votes S2, S3)
    Note over S1: leads in term 3 (votes S1, S3)
    Note over S2: hasn't noticed this yet,<br/>and writes b² into its own log
    S1->>S3: append a¹
    S3-->>S1: I have it
    Note over S1,S3: a¹ is on two of three servers.<br/>S1 says: committed. The client gets "ok"
    Note over S2: leads in term 4 (votes S2, S3)
    S2->>S3: append b² at index 1
    Note over S3: overwrites a¹
```

Why does S3 vote for S2 at the end? S3's log ends with term **1**, the one of S2 with term **2**. S2's log is newer, according to the rule. And the rule isn't wrong. The mistake was to call `a¹` committed.

Look at what the vote compares. It is the term *in the entry*. An old entry keeps its old term, no matter how many servers have it. So it doesn't protect itself against a log that ends with something newer. An entry of term 3 would.

So the rule is:

> A leader commits by counting **only entries of its own term**. Everything before them is then committed too, indirectly.

If S1 had appended an entry `c³` and copied it to S3, S3's log would end with term 3. S3 wouldn't vote for S2 in term 4 any more. Now both are safe, `a¹` *and* `c³`.

And this is why the first act of a new leader is to write an **empty entry**. Without it, old entries would remain undecided until the next client writes something. On a quiet system, that could be hours, and until then the leader doesn't even know what is committed.

## Leave out one rule

`safetylab` describes Raft with a switch for every rule. It searches through all orders for the shortest way into trouble, with three servers. Then it lets 100,000 random runs search for the same error:

| Missing rule | Shortest way | Random runs that find it |
|---|---:|---:|
| the vote is on disk before the answer | 3 steps | 27,228 |
| ignore leaders of older terms | 7 steps | 6,276 |
| compare the entry before | 7 steps | 2,723 |
| commit only up to what the message has verified | 7 steps | 1,307 |
| vote only for logs that are at least as new | 5 steps | 216 |
| delete entries only if they contradict | 6 steps | 116 |
| an entry is on disk before the answer | 6 steps | 55 |
| compare the *term* first, not the length | 7 steps | 13 |
| **count only entries of the own term** | **8 steps** | **0** |

The last line is the error from the beginning. Only eight steps, and 100,000 random runs didn't find it. The steps have to come in exactly the right order, and chance doesn't do that. This is the difference between "we've tested a lot" and "we've searched systematically".

With all rules in place, there is nothing to find: 380,455 different situations with up to 3 terms and 3 entries, 1,207,232 with 4 terms and 2 entries. This isn't a proof for all sizes. The proof is in Ongaro's dissertation, and there are others that were checked by a computer. But for small systems it is complete, and most errors show up in small systems.

### The three that are easy to overlook in code

**Delete only what contradicts.** The obvious code for a follower is `log = append(log[:prev], entries...)`. It is wrong. Messages can overtake each other. An older, shorter one arrives late, and the follower cuts off entries that it has already confirmed. Compare entry by entry, and cut off only from the first one with a *different term*.

**Commit up to `min(leaderCommit, last new entry)`.** The follower gets a heartbeat: "committed up to 50, after index 10". Its log goes up to 50, but it only knows about the first 10 that they match the leader's. The rest could be left over from an old leader. If it commits up to 50, it executes the wrong commands.

**A refused message still carries a term.** If a server gets a higher term, in whatever message, it adopts it and forgets its old vote. If you only update the term in *some* handlers, you get a leader that doesn't resign.

## What must be on disk, and when

| Before this server ... | ... this must be safely stored |
|---|---|
| answers a request for a vote with yes | the term and the vote |
| asks for votes itself | the new term, and its vote for itself |
| confirms entries | the entries, and the term |
| **counts itself** toward the majority, as a leader | its own entries |
| applies a snapshot and forgets the log | the complete snapshot |

"Stored" means `fsync`, with an error check, as in [Module 07](../07-storage-engines/02-durability-protocols.md). In the table above, the line "vote on disk" is the one that random tests find most quickly, because three steps are enough. In production, you find it after a power failure in the data center, when all servers restart at the same time.

`commitIndex` isn't in the list. If it is lost, the next leader finds it out again. What about the state machine? If it stores its state itself, as `minikv` does, then it must store **the index of the last command together with the change**, atomically. Otherwise, it executes commands twice after a crash. etcd had this very error in version 3.5.0: after a refactoring, the index was no longer stored atomically with the data, and after a crash at the wrong moment, one server could have different contents than the others.

## What you can compare in the logs of a real system

Three servers, printed as terms per index:

```text
index   1  2  3  4  5  6
S1      1  1  2  3  3
S2      1  1  2  3  3  3
S3      1  1  2  2
```

This is healthy. S3 has an entry 4 of term 2 that never got a majority, and it will be overwritten. Which signs aren't healthy?

| You see | Verdict |
|---|---|
| a different length, or a different end | normal |
| entry 4 of term 2 on one server and of term 3 on another | normal, if at most one of them is committed |
| the terms *decrease* somewhere in a log | **error**. A leader only appends its own, higher term |
| same index and term, different command | **error**: two leaders in one term, or damaged data |
| logs differ at index 3 and are equal at index 4 | **error**: log matching is violated |
| a server's log becomes shorter than its `commitIndex` | **error**: a committed entry is lost |
| two servers say "leader" at the same time, with different terms | normal, for a moment. The old one doesn't know yet |
| two servers say "leader", with the same term | **error** |

[The checkpoint](./16-checkpoint.md) uses this list.

## What breaks this design?

- **An "optimization" of the safety rules.** "Three of five have it, so we can answer earlier." "We write the vote to disk in the background." Each line of the table was somebody's good idea.
- **`fsync` switched off** because the servers have a battery, or because the benchmark looks better. Then a power failure is the third line from the bottom.
- **A server restored from a backup.** It returns with an old term, and has forgotten votes and confirmations. That is a server that lies. Remove it from the cluster, and add it as a new one.
- **Testing only with crashes.** Most of the errors above need no crash, only messages in an unlucky order.
- **`panic` ignored.** If a follower notices that a committed entry contradicts the leader's, it must stop. Continuing spreads the damage.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/safetylab      # 20 seconds, no server needed
```

Take three of the nine sequences and find the step at which the missing rule would have intervened. Then combine: switch off "count only entries of the own term", but let each leader begin with an empty entry. Is it safe now? Predict it, with the sequence above on paper.

## Exercises

1. **By hand.** Five servers, index 1 to 3, terms: S1 `1 2 4`, S2 `1 2`, S3 `1 2`, S4 `1`, S5 `1 3`. S1 leads in term 4 and has just copied index 2 to S3. Is index 2 committed? Who could become the leader if S1 fails now? What if S2 and S3 already had index 3 as well?
2. **Code review.** `if req.LeaderCommit > r.commitIndex { r.commitIndex = min(req.LeaderCommit, len(r.log)) }`. Construct a sequence with three servers in which a wrong command is executed.
3. **Think.** A leader has an entry of an old term on *all* servers, not only on a majority. May it commit it by counting? Is it worthwhile to add this rule?
4. **Read.** Where in etcd-io/raft is the rule from this chapter? Look for `maybeCommit`, and follow it into `log.go`. What exactly is compared?

## Common misconceptions

- **"On a majority" means "committed".** Only for entries of the leader's own term.
- **"Raft's rules are redundant to be safe."** Without each one of these nine, something breaks after 3 to 8 steps.
- **"A random test overnight finds it."** One of the nine never, in 100,000 runs. Direct the test, or search systematically.
- **"Different logs are an error."** At the end, they are normal. Only the committed part must be identical.

## Interview perspective

"When is an entry committed in Raft?" is a question with a trap. If you say "when a majority has it", the follow-up is Figure 8. Draw it with three servers: a¹ on two of them, then a leader with b². Explain that the vote compares terms, and that an old entry doesn't become newer by being copied. Then the solution: count only your own term, and begin with an empty entry. If you also know what must be on disk before which answer, you have shown that you could implement it.

## Solution to the prediction

No. It is on a majority, but a server with a newer last entry could still win an election and overwrite it. It is committed as soon as an entry of the *current* term after it is on a majority.

**None** of the 100,000 random runs found it, although eight steps are enough. The systematic search finds it immediately.

## Summary

Raft's safety rests on two overlaps: the majority that has an entry, and the majority that votes. A vote compares the term of the last entry, so only an entry of the leader's own term protects itself and everything before it. That is why a leader may not count copies of older entries, and why it begins with an empty one. Votes and entries must be on disk before the answer. Followers compare the entry before, cut off only contradictions, and commit only what they have verified. Each of these rules has a sequence of three to eight steps that breaks the system without it, and random tests don't find all of them.

## Further reading

- [In Search of an Understandable Consensus Algorithm](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). Section 5.4 and Figure 8, with five servers.
- [Consensus: Bridging Theory and Practice](https://web.stanford.edu/~ouster/cgi-bin/papers/OngaroPhD.pdf) — Diego Ongaro, 2014 (type: dissertation). The formal specification and the proof are in the appendix.
- [etcd v3.5 data inconsistency postmortem](https://github.com/etcd-io/etcd/blob/main/Documentation/postmortems/v3.5-data-inconsistency.md) — the etcd maintainers, 2022 (type: postmortem). The log was right, and the servers differed all the same.
