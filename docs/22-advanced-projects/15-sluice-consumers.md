---
title: "The bookmark went backwards 481 times, and everybody had followed the rules"
sidebar_label: "P4.3: Consumers"
description: "Phase 2 of the capstone: readers who wait without asking all the time, groups that share partitions, and a bookmark that must never move back. Why checking the generation in the broker isn't enough, what the client has to forget, and where bookmarks live."
---

# The bookmark went backwards 481 times, and everybody had followed the rules

*This story is constructed. Its numbers are simulated below.*

A group of four programs handles twelve partitions. Now and then, one of them stands still for half a minute: a long garbage collection, a laptop that's been closed, a virtual machine that's being moved. After ten seconds, the others take over. When it comes back, it's told that it belongs to an old generation. It joins again, gets partitions, and goes on. That's all in the textbook, and it's all implemented.

On Tuesday, somebody notices that the group handled 859,030 records *again* within a day. Not because of a crash. The bookmark itself had moved back, 481 times, by up to half a minute of records each time.

The broker is right: it has refused every bookmark from an old generation. The client is right, too: it only sends bookmarks for partitions that it owns, with the generation that it was given. Between the two, there's something that nobody had written down.

:::tip[Predict first]
(a) 200 readers, and in each partition, something new comes every two seconds. The readers ask again every 100 ms. How many requests is that per second, and how many are left if the broker keeps the question until there's something to say? (b) What did the client in the story forget to do? Or rather: what did it *not* forget? (c) 1,000 groups with 50 partitions each move their bookmarks every 5 seconds. How many writes per second does the broker get?
:::

## Milestone 2a: waiting

`polllab` compares two ways to hear of something new:

| 200 readers, a record every 2 s | Requests per second | Half of the records arrive within | 99% within |
|---|---:|---:|---:|
| ask again after 10 ms | 18,182 | 6.0 ms | 11.4 ms |
| ask again after 100 ms | 1,981 | 51 ms | 101 ms |
| ask again after 1 s | 200 | 498 ms | 992 ms |
| **the broker waits for up to 0.5 s** | 451 | **0.5 ms** | 0.5 ms |
| **… for up to 10 s** | **101** | **0.5 ms** | 0.5 ms |

*(Simulated: 0.5 ms for each direction, and a broker that needs no time.)*

Whoever asks again and again has to choose between many questions and late answers. Whoever waits *at the broker* gets both. It's a **long poll**, and it needs few lines: a list of waiting questions for each partition. When the high watermark moves, look through it. When a tick comes, answer those whose time is over with "nothing, and the high watermark is 512".

The few lines contain five mistakes that are easy to make:

- **Between looking and waiting, something comes.** The question arrives, there's nothing new, then a record arrives, and only then the question is put on the list. In a program with goroutines, that's a classical race. In a core that handles one thing after the other, it can't happen. That's one of the gifts of this form.
- **The leader changes.** Everybody who's waiting has to get `Moved` *at once*. Otherwise, they wait for ten seconds at a broker where nothing will ever come.
- **The client is gone.** Its question still waits. A thousand clients that connect again and again, with a `Wait` of an hour, are a hole in your memory. Limit `Wait`, and throw away the questions of a connection when it ends.
- **"Nothing" too early, or never.** The bench tests both: nobody is told "nothing there" before the time is over, and somebody for whom nothing comes hears that, too. Without the second one, the client can't tell an empty partition from a dead broker.
- **The offset is after the end.** Don't answer with an error. This broker may be the one that's behind ([Chapter 17](./17-sluice-replication.md)). Let the question wait.

The time limit of the client's connection has to be longer than `Wait`. It's in the [page of numbers](./13-sluice-decisions.md#the-page-of-numbers), and it's violated in every second project.

## Milestone 2b: the group

`Join` does two things: it makes somebody a member, and it's the sign of life. The broker keeps a **generation** for each group, a number that rises whenever the members change. The answer contains the generation and the partitions of this member.

Who calculates who gets what? In older versions of Kafka, a member did it, and in the [new protocol](../14-messaging/07-rebalancing.md#three-protocols) it's the broker. Take the broker. The simplest rule is enough for the bench: sort the members, and give out the partitions in turns. The order of the members has to be the *same* for everybody, so it can't come out of a Go map.

**A new member is a new generation, always.** If it isn't, there's a moment in which two members own the same partition with the same number, and no broker can tell them apart any more.

What does a generation promise? Read G5 closely: "In one generation, each partition belongs to one member." It doesn't say that only one *works* on it. Whoever is standing still doesn't know that it's been replaced. It wakes up and finishes the record that it has in its hands. Nobody can prevent that, only the damage: its bookmark is refused. You know that as **fencing** ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)), and the generation is the token.

## Milestone 2c: the bookmark

`Commit` says: everything before this offset has been handled. The broker compares the generation, writes the bookmark, calls `Sync`, and answers. Now the same day, with four sets of rules:

| Each of 4 members stands still every 20 minutes | The bookmark moved back | The group did again | Handled twice |
|---|---:|---:|---:|
| the broker accepts every bookmark | 980 times | 1,857,670 | 982,420 |
| it checks the generation. The client keeps its place | **481 times** | **859,030** | 986,690 |
| **… and whoever has missed a generation asks for its place** | **0** | **0** | 31,490 |
| … and everybody asks after every change | 0 | 0 | 41,530 |

*(Simulated: 24 hours, 100 records per second in each of 12 partitions, so 104 million records.)*

Line 2 is our story. Follow one member:

1. A owns partition 3 and is at offset 5,000. Generation 7.
2. A stands still. After ten seconds, B gets partition 3. Generation 8. B works, and moves the bookmark to 6,500.
3. A wakes up. Its bookmark for generation 7 is refused. Good.
4. A joins again. Generation 9, and as it happens, A gets partition 3 *again*.
5. In its memory, A finds: "partition 3, I'm at 5,000". It goes on there, and after a few records, it commits **5,200 with generation 9**. That's a valid bookmark from the rightful owner.

So the broker did its job. The mistake is in step 5: A's place comes from generation 7. In the generations between, somebody else has worked there. **A place in the log belongs to a generation, like everything else.** If you've missed one, throw away your places and ask with `Position`.

That's the answer to (b). The client *remembered* something that it should have forgotten.

Line 4 is simpler: ask after *every* change. It costs a third more repetitions, because a member that was only standing next to a change also forgets what it has done since its last bookmark. If you first commit and then ask, that's gone as well.

:::warning[Should the broker refuse a smaller bookmark?]
That would have hidden this error in five minutes. But a smaller offset is sometimes *right*: somebody found a bug, and wants to handle yesterday again ([Module 14](../14-messaging/06-consumers.md)). If the broker refuses, they'll delete the group. So let it through, but count it. A bookmark that moves back should be a line in the log, with the name of the member.
:::

I found this mistake in the *bench*. My simulated client had it, and for an afternoon, I believed that the reference broker was wrong. The rule for all clients is therefore in the specification now, and `clients.go` shows how it looks.

## Where do bookmarks live?

(c): 1,000 groups × 50 partitions ÷ 5 seconds = **10,000 bookmarks per second**, 50 bytes each. That's not much data, and a lot of small promises. Three places:

| | Advantage | Price |
|---|---|---|
| a file of the broker, or its journal | simplest. One `Sync` with everything else | gone with the machine |
| **the log of the controllers** (from phase 3) | copied, no new mechanism | every bookmark goes through *one* Raft group |
| a partition of their own, inside the system | scales like everything else | you need a leader for it, a memory that's rebuilt, and compaction |

Kafka uses the third one, a topic called `__consumer_offsets`. It's elegant: the log keeps its own bookmarks, with the same copies and the same leader changes as all other data. But the broker that leads this partition has to *read it to its end* before it may answer "where's the bookmark?". And without [compaction by key](../14-messaging/03-the-log.md#by-key-compaction), which we've left out, it grows for ever.

**Ours:** the journal now, and the controllers from phase 3 on. A Raft group with batches manages 10,000 small entries per second ([Module 13](../13-consensus-and-coordination/07-consensus-in-production.md#what-it-costs)). For 100,000 it wouldn't, so that's the sentence for "I'd change my mind if". Put your bookmarks behind a small interface today, and the step costs an evening.

There's a fourth place, the best one for many programs: the consumer's own database, in the same transaction as its work ([Module 14](../14-messaging/06-consumers.md#or-store-it-yourself)). Your broker doesn't have to know about it. It only has to give the records from the offset that it's asked for.

## How far behind?

The most important number of a consumer is its **lag**: high watermark minus bookmark. Three mistakes that you can avoid now, while there are few lines:

- **Count it in seconds as well.** "40,000 records" means nothing. "The oldest record that hasn't been handled is 90 seconds old" can wake somebody up. That's what the time in the batch header is for.
- **The broker calculates it**, not the consumer. A dead consumer doesn't report anything, and that's the moment in which you need the number.
- **A group without a bookmark isn't at 0.** `Position` answers −1, "there is none". Then the client decides between the beginning and the end. If you use 0 for "none", a new group begins at the beginning, silently, and with 100 GB in front of it.

## Finished when

- `consumers` passes with 5,000 seeds
- four real processes share twelve partitions, `kill -STOP` and `kill -CONT` arrive at random, and your own checker finds no bookmark that moves back
- `sluice groups` shows for each partition the member, the bookmark, and the lag in records and seconds
- one of your older projects uses the group. From now on, `sluice` isn't an exercise any more, it has a user

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/polllab   # 1 s, always the same result
```

1. The members stand still for up to 30 seconds, and the timeout is 10. Set `session` to 40. Which columns become 0? And what do you pay for that, in the case of a real death?
2. Let the readers wait for up to 0.05 s at the broker. Predict the number of requests. Above which `Wait` does it stop to matter?
3. In `simulate`, let a member commit only every 5 seconds instead of in every step. What happens to the column "handled twice" in the third line?

## Exercises

1. **Debugging.** A group has 12 partitions and 13 members. One of them has nothing to do, and that's fine. But every ten seconds, the generation rises, and all of them start again. Where do you look?
2. **Design.** Give a member that's leaving on purpose (a deployment) the chance to hand over without anything being done twice. Which messages does it need, and what does the broker do if the member dies in the middle?
3. **Reasoning.** In a generation, a member gets partition 3 and asks for its bookmark. At the same moment, a `Commit` of the *old* owner is on its way. Show that no order of events leads to a bookmark that moves back.
4. **Decision.** A team wants 500 consumers for 50 partitions, "because one record needs 2 seconds". What do you answer?

<details>
<summary>Solutions</summary>

1. The 13th member, probably. If a member without partitions gets no
   `Fetch` and your client sends its signs of life together with
   `Fetch`, it's silent. It's thrown out, joins again, and so on.
   Signs of life need their own timer. The other candidate: `Join`
   from a member that's in already counts as a change.
2. It stops fetching, finishes its work, sends `Commit`, waits for
   the answer, and only then sends `Leave`. The broker does nothing
   special: `Leave` is a change, the next owner asks for the
   bookmark, and it's complete. If the member dies before `Leave`,
   that's the ordinary case with the timeout. That's good: the
   polite way is only an acceleration, and never a condition.
3. The broker handles one thing after the other. Case 1: the `Commit`
   comes first, before the generation has changed. Then the new
   owner reads it. Case 2: the generation changes first. Then the
   `Commit` has the old number and is refused. Between checking and
   writing, nothing else can happen. With a lock that's released
   between the two, there would be a third case.
4. 50 can work at the same time, never 500. Either more partitions
   (and then no way back), or several records at once within a
   member, with a bookmark that only moves over what's finished
   without a gap (Module 14). First ask what takes 2 seconds. Often
   it's somebody else's API, and 500 at a time would stop that one.

</details>

## Common misconceptions

- **"The generation guarantees that only one member works."** Only that one member's bookmarks count.
- **"The broker checks everything, so the client can be simple."** The client holds a part of the state: its place. What it doesn't forget in time, no broker can repair.
- **"A long poll blocks the broker."** It blocks a line in a list, about a hundred bytes.
- **"Lag 0 means that everything is fine."** Or that no producer can write any more. Look at both ends.

## What breaks this design?

- **A record that kills the consumer.** It's fetched, the program dies, the next owner fetches it, and dies. The bookmark never moves. The broker sees only a restless group. The answer is in the consumer: [a place for bad records](../14-messaging/08-retries-and-dead-letters.md).
- **A member that lives, but doesn't work.** Its goroutine for signs of life is fine, and the one for the work hangs. The group is healthy and the lag rises. That's why there are [two clocks](../14-messaging/07-rebalancing.md#the-two-clocks).
- **One slow member.** Everything that's assigned to it is behind, and turns are blind to that.

## Interview perspective

If you're asked how consumer groups work, most people explain rebalancing. Take the bookmark. Tell the five steps: replaced, refused, joined again, the same partition, the old place. Then ask the interviewer who made the mistake. The answer "the broker should refuse smaller offsets" comes quickly, and you know why it's not the right one. It shows that you see a protocol as something with *two* sides, and that you know which side has to forget.

## Solution to the prediction

(a) **1,981** requests per second, and **101** if the broker waits for up to 10 s. The answers come a hundred times faster, too. (b) It kept its **place** from a generation in which it was the owner, although somebody else had worked in between. (c) **10,000** per second.

## Summary

- Let the question wait at the broker, and not the client between two questions.
- A generation is a token. It doesn't prevent work, it makes old work ineffective.
- A place in the log belongs to a generation. Whoever has missed one asks again.
- Bookmarks are small and many. The journal now, the controllers next.
- Lag is calculated by the broker, and in seconds.

## Further reading

- [KIP-848: The Next Generation of the Consumer Rebalance Protocol](https://cwiki.apache.org/confluence/display/KAFKA/KIP-848%3A+The+Next+Generation+of+the+Consumer+Rebalance+Protocol) (type: design document). The same decision as here, the broker decides, after ten years with the other one. Read the motivation.
- [Kafka: Design, "Push vs. pull"](https://kafka.apache.org/44/design/design/) (type: documentation). One page, and the reason for the long poll.
- `projects/sluice/sluicesim/clients.go` (type: source code, no spoiler). How a correct member behaves, in about a hundred lines.
