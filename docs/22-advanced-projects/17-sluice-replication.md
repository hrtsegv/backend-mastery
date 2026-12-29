---
title: "987 confirmed, 468 still there"
sidebar_label: "P4.3: Replication"
description: "Phase 4 of the capstone: copies on several machines, and one question behind all rules: who may lead next, and does it have the record? How a list gets shorter and longer without losing anything, where two logs become different, and two errors that 4,000 green runs didn't find."
---

# 987 confirmed, 468 still there

In September 2013, Kyle Kingsbury tested a version of Kafka that hadn't been released yet. It was the first one with replication. A producer writes numbers, and then the network is cut. [His result](https://aphyr.com/posts/293-jepsen-kafka):

```text
1000 total
987 acknowledged
468 survivors
520 acknowledged writes lost!
```

More than half of what had been *confirmed* was gone. There was no error in the code. It did what the design said:

1. The leader is cut off from its followers. They don't answer any more.
2. So it takes them off the list of those who are in sync. Now it's alone on the list.
3. "Everybody on the list has it" is now true for every record, at once. It goes on confirming, on its own.
4. Then it also loses its connection to ZooKeeper. A new leader is needed, and nobody else is on the list.
5. So *anybody* is taken. Somebody who has nothing of the last 520 records.

Each step is sensible on its own. A dead follower shouldn't stop everybody. A partition without a leader is bad. But together they mean: "confirmed" depends on a list, the list can shrink to one, and then the list isn't asked at all.

Kafka closed this hole with two settings, `min.insync.replicas` and one that forbids step 5. You're going to build it closed.

:::tip[Predict first]
Three copies, A leads, and at least two have to be on the list. (a) B and C are gone. May A confirm? May the list become `[A]`? (b) A follower was away for a second. It has records up to 10, and it knows that everything up to 7 is final. What should it cut off before it goes on? (c) A wants to add C to the list and has asked the controllers. There's no answer yet. For whom does A wait before it confirms, for `[A, B]` or for `[A, B, C]`?
:::

## One question

Every rule in this chapter is an answer to the same question:

> **Who might lead next, and does it have the record?**

*Might* is the important word. It's not about who's a good candidate, but about everybody whom the controllers could still choose, including decisions that they've already made and that you haven't heard of yet.

Hang it over your desk. Further down, you'll find a table with nine wrong versions of this protocol. In each of them, one line answers it a bit too optimistically.

## Milestone 4a: the question is the confirmation

A follower asks: "partition 7, epoch 4, I have everything before 512, and my last batch is from epoch 4." The leader answers with batches from 512 on, and with its high watermark. The follower writes, calls `Sync`, and asks again, from 540 on. That's when the leader learns that everything before 540 is safe there.

```text
offset             500      512      540      560
A leader            ├────────┼────────┼────────┤ end: 560
B follower          ├────────┼────────┤          asks from 540
C follower          ├────────┤                   asks from 512
                             ▲
              high watermark: the smallest one on the list = 512
```

Two rules about disks, and the bench knows both as errors:

- **The follower asks after its `Sync`.** In a core with one `Output`, that's automatic, if the question is built *behind* the `Sync`.
- **The leader counts itself only up to its own `Sync`**, and it only sends what's synced. The second half isn't necessary, but it saves you from a whole class of stories in which a follower has more than its leader.

If the leader has nothing new, the question waits, as with [consumers](./15-sluice-consumers.md#milestone-2a-waiting). But when the *high watermark* moves, answer all of them, even without a record. Otherwise followers learn very late what's final.

## Milestone 4b: the list

The leader notices who's behind. But the list belongs to the controllers. So each change is a question to them, with the epoch and the revision that the leader knows. If one of the two is outdated, they refuse.

**Shorter:** C hasn't been at the end of the log for a second. The leader asks for `[A, B]`. Until it *reads* in the controllers' log that this has been decided, it goes on waiting for C. If it doesn't wait and the request gets lost, the controllers still think that C may lead.

**Longer:** C is back and has caught up. The leader asks for `[A, B, C]`, and **from this moment on, it counts C too.** The controllers may have agreed long ago, and only the answer is late. That's (c). [KIP-497](https://cwiki.apache.org/confluence/display/KAFKA/KIP-497%3A+Add+inter-broker+API+to+alter+ISR) has the shortest formulation of this: the leader always assumes the *largest* list that's possible right now.

**Never shorter than two.** With `MinInSync: 2`, the controllers refuse every list with one member. If B and C are both dead, then the list stays `[A, B]`, B doesn't answer, and A can't confirm. That's (a): no and no. The partition is read-only, and nothing is lost.

Kafka's list *does* shrink to one, and `min.insync.replicas` then forbids confirming. That left a small hole for over ten years: the last one on the list loses its power and comes back with less. [KIP-966](../14-messaging/04-broker-replication.md#the-last-one-standing) closes it with a second list. Our rule is simpler, because we could begin from scratch.

**And if both on the list are gone for ever?** Then the partition stands still until a person decides. Give them a command for it, `sluice force-leader`, with a question in between that says how many records are at stake. A program must not make this decision at 3 o'clock at night, and a person shouldn't have to invent the command at that time.

## Milestone 4c: where two logs become different

Now (b). B has records up to 10 and knows that everything up to 7 is final. So 8 to 10 aren't certain. Cut them off, and fetch them again?

That's how Kafka did it until 2017, and it sounds careful. `epochlab` needs eight steps to lose a confirmed record with it:

1. A leads. Record 1 is on A and on B. A has confirmed it.
2. A starts again. The high watermark was in its memory. It knows nothing about record 1 being final.
3. B is made the leader. A is a follower now, and cuts off "what isn't certain": record 1.
4. Before A can fetch it again, B dies. A is on the list, and leads.

The mistake is to confuse *I don't know whether it's final* with *it isn't final*. The follower mustn't decide this with its own memory. It has to **compare with the leader**, and epochs are good for that:

```text
offset          0  1  2  3  4
A, was away     1  1  1  2  2     ← the epoch of each record
B, leads        1  1  1  3
```

A asks: "My end is 5, and my last epoch is 2." B looks: with me, everything up to epoch 2 ends at offset 3. So it answers: "Cut to 3. Before that, we have epoch 1." A cuts, asks again with (3, epoch 1), and gets the record from epoch 3.

Why is that enough? Because one epoch has *one* leader, and it writes each offset once. If two logs have the same epoch at the same place, everything before is equal too. You proved that for Raft ([Module 13](../13-consensus-and-coordination/04-raft-safety.md)).

**Such an answer is only good once.** "Cut to 222" was right at the moment in which it was sent. If the network delivers it a second time, two seconds later, there are new and confirmed records after 222, in the *same* epoch. My reference broker obeyed, and the bench caught it. So give each question a number, repeat it in the answer, and ignore every answer that doesn't belong to your latest question.

## Milestone 4d: a new leader knows nothing

B becomes the leader. What does it know for certain? Its own log, and nothing else.

- **It doesn't know the high watermark.** What it has heard is old. The true one may be higher. So it can't confirm or show anything new until everybody on the list has asked in *its* epoch.
- **It forgets what it knew about others.** Whatever C reported in an earlier epoch, it may have been cut off since.
- **It asks nobody to join the list before they've reached the beginning of its epoch**, that is the end of its log at the moment when it took over. "Has reached the high watermark" isn't enough, because its own high watermark may be too low. Kafka had this error until 2018, [KAFKA-7128](https://issues.apache.org/jira/browse/KAFKA-7128), and the ticket says how it was found: "Some model checking".
- **It doesn't refuse readers.** One of them asks for offset 60, and the new leader's high watermark is 55. It isn't the reader who's wrong. Let the question wait. An error at this point makes many clients begin at the start of the log.

And a follower whose log ends before the leader's *begins* (it was away for a week, and the old files are gone)? It throws everything away and starts at the leader's first offset. That needs one more thing, the memory of the producers. It comes in [phase 5](./18-sluice-delivery.md#forgetting).

## What 4,000 runs didn't find

I had planted 41 errors in the reference broker, one at a time, and the bench found 39 of them. With the other two, the level `replication` stayed green for 4,000 runs, with 11 crashes in each:

- a leader that believes what it knew about its followers in an *earlier* epoch
- a leader that goes on in the *old* epoch after a restart

Both lose confirmed records. Both need two or three changes of leaders within milliseconds, and between them exactly the right messages. Chance rarely gets there, and more runs hardly help.

So `epochlab` does the opposite. It has no files, no time, and no network. It has the protocol as a table of rules, three brokers, *two* records, at most three new leaders, one restart, and one change of the list. In this tiny world, it tries **every order** ([Module 18](../18-testing/07-every-interleaving.md)):

| | Worlds until a confirmed record is lost | Steps in the shortest story |
|---|---:|---:|
| **all rules** | **11,176,767, and none is lost** | – |
| a majority confirms, and anybody on the list leads | 889 | 5 |
| the list shrinks to one, then anybody leads | 12,824 | 7 |
| cuts off what isn't known to be final | 11,042 | 8 |
| never cuts anything off | 16,900 | 8 |
| a new leader without a new epoch | 17,023 | 8 |
| a proposed copy doesn't count yet | 32,372 | 9 |
| **a restart doesn't end the epoch** | 57,900 | **10** |
| a copy is proposed before it has reached the epoch | 223,894 | 12 |
| **a leader believes what it knew in an old epoch** | 3,985,496 | **18** |

*(All orders, so the result is always the same. 25 s, and for a moment up to 4 GB of memory.)*

The last one, shortened. Each line is harmless:

1. A leads in epoch 1 and writes record 1. C fetches it and reports that. A remembers: **C has record 1.**
2. A is taken for dead. B leads in epoch 2, and doesn't have the record. That's fine, it was never confirmed.
3. C follows B, cuts record 1 off, and gets onto the list.
4. B is taken for dead. A leads again, in epoch 3, with the list `[A, C]`.
5. A looks into its memory. C has record 1, and so do I. So everybody on the list has it. **Confirmed.**
6. A dies. C leads. Record 1 is nowhere.

One line prevents this: `r.progress = map[int]int64{}`, when a new epoch begins. You'd write it by accident, or forget it by accident, and in both cases, all your tests would be green.

**What does that say about tests?** That there are two kinds, and each is blind where the other one can see:

| | A thousand random runs | All orders of a small world |
|---|---|---|
| Checks | your *program*, with files, torn writes, group commit | the *rules*, written down once more |
| Finds | errors in 30 places that you hadn't thought of | errors that need 18 exact steps |
| Doesn't find | rare coincidences | what isn't in the small world: disks, more records, your typos |

`epochlab` proves nothing about your code. It says that the *rules* are good for a world of this size. **[Approximation]** Most errors in protocols need only a few steps and few participants, but nobody guarantees that for yours. So use both, and in this order: first the rules in the small world, then the program in the large one. There are languages for the first part, TLA+ above all. `epochlab` is 450 lines of Go, so that you can read it on an evening.

## What it costs, what you get

| What happens | With 3 copies and `MinInSync: 2` |
|---|---|
| one broker dies | a pause of the timeout plus a moment, then everything goes on |
| the power fails for all, and all come back | everything confirmed is there |
| one machine burns down with its disk | everything confirmed is there, and new records are possible |
| one burns down, and then a second one before the copy is finished | perhaps lost. That's why [the speed of the copy](../20-system-design/10-message-log.md#what-a-machine-weighs) counts |
| two are away for an hour | reading: only if the leader is the third one. Writing: no |

The last line is the price of the whole chapter. If a customer says "but one machine was still running!", you need this table.

## Finished when

- `replication` passes with 5,000 seeds, and in half of the runs, one machine burns
- the two errors from above are switched on in *your* broker, one after the other. Predict whether your 5,000 runs find them
- three real processes, 1,000 records per second, 100 times `kill -9` for the leader. Your own checker compares what was confirmed with what's there
- the same with `kill -STOP`, because a dead process is more polite than a sleeping one
- `sluice describe` shows epoch, list, end and high watermark for each partition

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/epochlab   # 25 s, needs 4 GB for a moment
go run ./22-advanced-projects/epochlab \
  -show "a restart doesn't end the epoch"
```

1. Before you read the second story: write down your own, with at most ten steps. Then compare.
2. Invent an eleventh rule that sounds sensible, for example "a follower with the longest log is preferred", and put it in. Is it better, worse, or only different?
3. Allow only *two* new leaders instead of three. Which errors aren't found any more? What does that tell you about the size of a small world?

## Exercises

1. **Reasoning.** Why does the leader wait for the list `[A, B, C]` after it has asked for C, although it can't be sure that the controllers agree? What does it cost if they refuse?
2. **Debugging.** After a network failure, a partition confirms nothing any more. All three brokers are alive, the list is `[1, 2, 3]`, the leader is 1. Broker 3 asks regularly, and gets answers. Its log ends at 8,812, and that number doesn't rise. What do you look for?
3. **Design.** You have five copies and set `MinInSync` to 3. How many machines may burn down without losing anything? How many may be away while you're still able to write? Compare with a majority of five.
4. **Decision.** Your service for vehicle positions stands still, because both brokers on the list are away. The third one is 40 seconds behind. The product owner writes: "Just take that one." What do you ask?

<details>
<summary>Solutions</summary>

1. Because "they've agreed, and I don't know it yet" is possible, and
   then C may lead. Waiting for one more is always safe: whoever has
   records on A, B and C also has them on A and B. If the controllers
   refuse, the leader waited for C a few milliseconds for nothing.
   And C is a copy that has just caught up, so it's fast.
2. Broker 3 gets answers, and its log doesn't rise. So it ignores
   them, or it can't use them. Candidates: the answer doesn't have the
   number of the latest question (it asks again before the answer
   arrives, for ever). Or the batches begin at another offset than its
   end. Or it's told "begin again" or "cut", does so, and gets the
   same answer again. I had the third one, for an empty log. And why does the leader
   leave it on the list? That's a second error: it counts the
   questions, not the progress.
3. A confirmed record is on at least 3 disks. So 2 may burn down.
   Writing works while 3 are alive, so 2 may be away. It's the same
   as with a majority of five. The difference is that you can choose.
   With MinInSync 2, you can still write with only 2 machines left,
   and one may burn down. A majority of five can't do that.
4. "Are 40 seconds of positions worth more than being able to write
   now?" For positions, usually not: in 10 seconds, each vehicle
   sends a new one. So take it, with the command that you've built
   for this. But write down which offsets were lost, tell the readers
   (their bookmarks may be after the new end), and don't let the two
   old brokers lead when they return. The epoch takes care of the
   last point.

</details>

## Common misconceptions

- **"All copies have it, so it's safe."** All *on the list*, and only if the list decides who leads.
- **"The follower cuts off what isn't final."** It cuts off what *differs from the leader*. What isn't known to be final may well be final.
- **"The high watermark rises with every leader."** The true one does. What a broker *knows* about it can be lower after a change, and your readers will notice it if you show it to them.
- **"The simulator was green, so the protocol is right."** The simulator didn't get there.

## What breaks this design?

- **A follower that's nearly fast enough.** It leaves the list, catches up, joins again, 30 times per hour. Each change is an entry in the controllers' log. Let it stay away for a while after the third time.
- **All partitions want to catch up at once.** A broker returns after an hour, and 1,000 partitions fetch what's missing. That's the whole network. The ones that nearly have it first, and a limit for the rest.
- **The checksum is wrong on one copy.** Then this one copy has to throw the file away and fetch it again. And if it's the *leader's*, it has to give up leading first. Our bench doesn't test that. Write it into the list of what you don't promise.

## Interview perspective

"How does your system make sure that nothing is lost?" Draw three lines of different lengths, the high watermark, and write the question over it: who might lead next, and does it have the record? Then derive the rules from it, instead of reciting them. If they ask how you tested it, tell them about the 18 steps. Most candidates say that their tests were green. You say what they couldn't see, how you noticed, and what you did about it.

## Solution to the prediction

(a) **No, and no.** The list stays as it is, and the partition can only be read. (b) **Nothing**, until it has compared epochs with the leader. Perhaps 8 to 10 are final, and it just doesn't know it. (c) For **`[A, B, C]`**, from the moment in which it asks.

## Summary

- Who might lead next, and does it have the record? All rules follow from that.
- The follower's question is its confirmation, after its `Sync`.
- The list belongs to the controllers. Shorter counts when it's decided, longer counts at once, and never shorter than `MinInSync`.
- Two logs are compared by epochs. An answer belongs to one question.
- A new leader forgets everything except its log.
- Random runs check the program. All orders of a small world check the rules. You need both.

## Further reading

- [Jepsen: Kafka](https://aphyr.com/posts/293-jepsen-kafka) (type: test report). Also read the discussion about how small the list may get. It's the argument for `MinInSync`, before that setting existed.
- [KIP-101](https://cwiki.apache.org/confluence/display/KAFKA/KIP-101+-+Alter+Replication+Protocol+to+use+Leader+Epoch+rather+than+High+Watermark+for+Truncation) (type: design document). Two drawn stories. The first one is the eight steps from above.
- [KAFKA-7128](https://issues.apache.org/jira/browse/KAFKA-7128) (type: bug report). One page, four states, and a sentence at the end that you now have in your code.
- Leslie Lamport, [The TLA+ Video Course](https://lamport.azurewebsites.net/video/videos.html) (type: course). If `epochlab` has made you curious.
