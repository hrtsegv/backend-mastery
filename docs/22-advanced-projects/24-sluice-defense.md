---
title: "Checkpoint: \"And how do you know that?\""
sidebar_label: "Checkpoint: the defense"
description: "Phase 10 of the capstone and the checkpoint of Module 22: look back at your own design, then defend it. Ten statements, an incident with the recorded evidence of a real run, twelve questions of a skeptical reviewer, five calculations, and a requirement that changes in the last quarter of an hour."
---

# Checkpoint: "And how do you know that?"

In 2010, a few people at LinkedIn built a log for 90 million members. It became Kafka. Fifteen years later, LinkedIn had 1.2 billion members, 32 trillion records per day, 400,000 topics, and 150 clusters on more than 10,000 machines. In June 2025, the company [published what it's building instead](https://www.linkedin.com/blog/engineering/infrastructure/introducing-northguard-and-xinfra).

The text is worth reading as a piece of craft. It doesn't say that Kafka was bad. It names what had become too narrow: all metadata in one place, a partition as the unit that's copied and moved, and durability that was "insufficient for our more critical applications". For each of them, it says what they do now, and what that costs.

That's a retrospective. Not "what went wrong?", but: **which decision was right at that time, for which numbers, and where does it stop being right?** You've made about ten such decisions. In this chapter, you look at them once more, and then you defend them.

Set aside an evening for Part 0, and 180 minutes on another day for the rest.

:::warning[Attempt first]
Write your answers down before you open a solution. In Part C, an answer only counts if it has three parts: the **claim**, the name of the **test** or the measured **number** behind it, and what you gave up for it. "It should" and "normally" are zero points.
:::

## Part 0: looking back (an evening)

Four documents. None of them is longer than two pages.

**1. The design, corrected.** Take `DESIGN.md` from phase 0 and correct it so that it describes what you've *built*. Don't delete the old sentences. Cross them out and write the reason next to them. These places are the most interesting part of your project.

**2. The index of decisions.** One line per decision:

| Decision | Instead of | Because | Turns around when |
|---|---|---|---|
| a list, not a majority | Raft per partition | one copy less for the same promise | a slow copy may never be felt |
| one journal for all | a `Sync` per file | [100 partitions, three times as fast](./19-sluice-performance.md) | the disk is the limit, because of writing twice |
| … | | | |

The last column is what makes a senior engineer. A decision without it is a belief.

**3. The guarantees.** The table from the [specification](./12-project-sluice.md#guarantees), G1 to G8, with two more columns: *the test that would fail*, and *where the promise ends*. For G1, the second one says for example: "two machines lost with their disks at the same time".

**4. What you'd do differently.** Three things, not ten. For each: what you believed, what you saw, and what you'd do on the first day.

**And one page for telling.** Problem, three numbers, the one decision that everything hangs on, the worst bug, what it can't do. Read it aloud. It has to be over after two minutes.

## Part A: ten statements (20 minutes)

For each: right, wrong, or half right? And the *one* sentence that explains it.

1. "We've killed the leader a hundred times with `kill -9`, and nothing was missing. So our `Sync` is in the right place."
2. "In the load test, 256 producers got 23,000 batches per second through. So with 20,000, we still have some reserve."
3. "Our record is on two of three disks, so it's safe."
4. "The follower's log is longer than the leader's. That's an error."
5. "A broker that's just come back is running, so we can restart the next one."
6. "The controllers are down. So the cluster is down."
7. "Version 2 can read everything that version 1 has written. So we can roll out, and back again if we have to."
8. "Whoever connects to this port is one of our brokers. The network is private."
9. "The relay was started twice by mistake. So there must be events in the log twice."
10. "All 1,000 runs of the simulation are green, so the replication is correct."

<details>
<summary>Solution to Part A</summary>

1. **Wrong.** After `kill -9`, the operating system is alive, and with it everything that was only in the page cache. A broker without a single `Sync` passes this test, too ([Chapter 20](./20-sluice-chaos.md)).
2. **Wrong.** That's a closed loop: the producers wait for you. With a fixed rate of 20,000, the same broker fell behind in two of three runs ([Chapter 19](./19-sluice-performance.md#which-load-test-tells-the-truth)).
3. **Half right.** It's safe if both are on the list, *and* nobody can lead who isn't on it ([Chapter 17](./17-sluice-replication.md)).
4. **Wrong.** It may be the end of an old epoch that was never confirmed, or a follower that was faster than the leader's own disk. It's only an error if it isn't cut off before the next record.
5. **Wrong.** It runs, and is a few seconds behind. If the next one goes now, the list is too short, and nothing is confirmed ([Chapter 21](./21-sluice-operation.md)).
6. **Wrong.** Leaders go on leading, and producers and readers notice nothing. But from now on, no *change* is possible: no new leader, no bookmark, no shorter list. So it's an emergency that nobody feels.
7. **Wrong.** The question for the way back is the opposite one: can version *1* read what version *2* has written ([Chapter 22](./22-sluice-upgrades.md))?
8. **Wrong.** In our own tests, two clusters became one through a port that was used again ([Chapter 21](./21-sluice-operation.md)).
9. **Half right.** If the relay chooses the numbers, yes. If the numbers come from the table, the broker recognizes each repetition ([Chapter 23](./23-sluice-application.md)).
10. **Wrong.** Two planted errors survived 4,000 runs. "Green" means: what we've looked for, with this chance, wasn't there ([Chapter 17](./17-sluice-replication.md#what-4000-runs-didnt-find)).

</details>

## Part B: an incident (50 minutes)

This is the recording of a real run, not an invented one. Three brokers, four partitions, three copies, at least two in sync. A producer load runs for ten seconds, and four times, **all three machines lose their power at the same moment**. Then everything is repaired, and the audit compares:

```text
 0.008 s  blackout
 2.734 s  blackout
 6.416 s  blackout
 7.095 s  blackout
10.608 s  everything is repaired
56.707 s  6840 records are there

partition 2: 1020 records that were confirmed or shown aren't
there any more. The first one is at offset 386. The log ends
at 386
```

Partitions 0, 1 and 3 are complete. Here's everything that the three brokers have written about partition 2. "Is here up to" is what a broker finds on its disk when it starts, and the number is the last offset.

```text
broker 1
05:31:09  is here up to -1
05:31:09  leads in epoch 2 from 0 on, in sync: [3 1 2]
05:31:11  is here up to -1
05:31:14  is here up to 385
05:31:16  is here up to 385
05:31:16  leads in epoch 6 from 386 on, in sync: [3 1 2]
05:31:19  is here up to 385
05:31:19  leads in epoch 8 from 386 on, in sync: [3 1 2]

broker 2
05:31:09  is here up to -1
05:31:11  is here up to -1
05:31:14  is here up to 119
05:31:16  is here up to 119
05:31:19  is here up to 201

broker 3
05:31:09  is here up to -1
05:31:11  is here up to -1
05:31:11  leads in epoch 3 from 0 on, in sync: [3 1 2]
05:31:14  is here up to 611
05:31:14  leads in epoch 5 from 612 on, in sync: [3 1 2]
05:31:16  is here up to 1405
05:31:16  cuts off 386 to 1405
05:31:19  is here up to 385
```

Partitions 0 and 3 were led by broker 1 the whole time, and partition 1 by broker 3. And the bench has counted how often each broker has called `Sync` for the file of each partition:

| | P0 | P1 | P2 | P3 |
|---|---:|---:|---:|---:|
| broker 1 | 394 | 2 | 6 | 371 |
| broker 2 | 3 | 3 | 4 | 3 |
| broker 3 | 3 | 354 | 259 | 4 |

Answer in writing:

1. Which records are gone? Show that the number of the audit and the logs fit together.
2. A colleague says: "It's in the log. Broker 3 has cut off 1,020 records. We have to forbid that." Are they right?
3. Which broker has broken which rule? Which *two* places in the recording prove it, independently of each other?
4. All four partitions have lived through the same four accidents, with the same error. Why is only one of them damaged?
5. After 05:31:16, partition 2 has a leader and a full list. Nevertheless, not a single record is added. Why?
6. What do you repair, and which test would have found it before? Why doesn't `kill -9` find it?

<details>
<summary>Solution to Part B</summary>

1. **Offsets 386 to 1405**, and `1405 − 386 + 1 = 1,020`. That's exactly the number of the audit, so *every* record in this range had been confirmed or shown.

2. **No.** Broker 3 is the only one that did everything right. It had all the records on its disk. Then it came back as a follower, its new leader ended at 385, and a follower has to cut off what its leader doesn't have. If you forbid that, two copies have different records at the same offset, and that's worse ([Chapter 17](./17-sluice-replication.md)). The line that destroys the data is almost never the line with the error.

3. **Brokers 1 and 2 have reported records to the leader that weren't on their own disks yet.** The rule: a follower may only say "I have everything up to 1405" after its `Sync`.
   - *The first proof is in the logs.* Broker 3 had confirmed up to 1405, with a full list. So brokers 1 and 2 must have said that they had it. After the power failure, they start with 385 and 119.
   - *The second one is in the table.* For partition 2, the leader has called `Sync` 259 times, and the followers 6 and 4 times. It's the same in every column: only the leader does it.

4. **Because only there, somebody else became the leader.** In partitions 0, 1 and 3, the old leader was elected again each time, and *its* disk was complete. Its followers lacked just as much, but they simply fetched it again. In partition 2, broker 3 led twice, and then broker 1 was elected. By the rules, that was allowed, because it was on the list. So the error was there in all partitions, all the time. The damage needs the error *and* a change of the leader.

5. **Because the broker is right to refuse.** The producers go on with their next numbers, but the log's memory ends with what's in front of offset 386. Between the two, there's a gap, and a broker that takes a batch after a gap hides a loss ([Chapter 18](./18-sluice-delivery.md)). For the producers, that's the error `ErrGap`. It's the first sign that a *user* sees, and it's an alarm, not a nuisance.

6. The repair is one line in the right place: `Sync` the followers' logs, too, *before* the round's messages go out. The test is this one: **all at once without power, and then the audit.** `kill -9` doesn't find it, because the operating system stays alive and still writes the page cache to the disk. A power failure of *one* machine rarely finds it, because the others still have the records. In the simulation, it's the planted error "a follower reports before its `Sync`".

**Passed** if you have the right number, the right broker, and a repair that prevents it the next time. If you've blamed broker 3, read Chapter 17 once more. That's the most expensive mistake in this incident: whoever "repairs" the cutting makes a second error out of one.

</details>

## Part C: the skeptical reviewer (50 minutes)

Twelve questions. In a real defense, you get about eight of them, and each one is followed by "and how do you know that?" Answer in writing, in three to five sentences: claim, evidence, price.

1. Why don't you simply have a Raft group for each partition? You have the library anyway.
2. A producer gets "confirmed". Name everything that has to break at the same time so that the record is gone.
3. The leader dies in the middle of a batch. Tell me what happens, step by step, until the producer has its answer. Where's the longest wait?
4. When does a reader see something that later doesn't exist any more? "Never" isn't enough: which line of code makes sure?
5. A broker's network works in one direction only. It hears everybody, and nobody hears it. Who notices what, and when?
6. What's your worst number, and why haven't you improved it?
7. Your followers ask the leader. Why don't you let the leader send? What would be better, what worse?
8. What happens on the day on which the disk of *all* brokers is full?
9. You say that producers may repeat. For how long? What happens one minute later?
10. Your load generator runs on the same machine as the brokers. What are your numbers worth?
11. What did you find with chaos that the simulation hadn't found? And the other way around?
12. Which part of the code would you *not* let a new colleague change alone? Why is it still like that?

<details>
<summary>What a good answer contains</summary>

There's no single right text, but there are things that mustn't be missing.

1. The same promise with one copy less, and more bytes per disk. The price: a slow copy is felt until it's off the list, and a second mechanism (the controllers) is needed. Evidence: `listlab`, or your own table with the waiting times.
2. All copies on the list, with their disks. Or: one disk that lies about `Sync`, on each of them, and a power failure in the whole room. Or an operator who deletes. A good answer also counts *people*.
3. The connection breaks, the producer doesn't know, the controllers wait for the timeout (that's the longest part, one second here), new epoch, followers cut off, the producer finds the new leader, repeats with the same number. Evidence: the longest gap that you've measured.
4. The high watermark, and that a new leader doesn't move it before it has a confirmation from its own epoch. Name the function *and* the planted error that the bench finds.
5. The others notice that it's silent, and after a second it's dead for them. It notices itself that nobody confirms any more: its records don't become final. It may go on *believing* that it leads, and that does no harm. Why not: the epoch.
6. Everybody has one. If you say "none", the defense is over. Good: "the start with 10 GB takes 15 s, because …, and I know what I'd do, and it wasn't worth it because …".
7. Whoever asks sets the pace and says at the same time how far it has got. One message for two purposes. Sending would save half a round trip. Evidence: the way of a batch in [Chapter 19](./19-sluice-performance.md).
8. No one takes anything any more, and everybody can still read. Whether the brokers *stop* or only refuse is a decision. And: how do you make space if deleting needs an entry in the log?
9. As long as the broker remembers: your number, from the configuration. After that, `ErrGap` or a duplicate, depending on how you decide. And the relay's case from Chapter 23.
10. The comparisons ("three times as fast as before", with ranges) are worth a lot, the absolute numbers little. The network costs nothing here, and the disk is shared by three. An honest table says that in its caption.
11. Your own list. In mine: two clusters that became one, and a rollback that deleted records. The simulation had no ports and no second program. The other way around: orders of events that need a crash within one millisecond.
12. An honest answer names a place, for example the function that raises the high watermark, and what protects it: a comment with the rule, and the test that fails when the line is missing.

</details>

## Part D: five calculations (25 minutes)

1. 40 MB/s come in, three copies, kept for three days. Six brokers. How much disk does each need, if one of them may be missing and the disk shouldn't be fuller than 70%?
2. A batch passes three stations: the leader takes it, a follower takes it, and the leader hears of that. At each one, it waits for half a round on average, and then for the `Sync` of the next one. A `Sync` takes 1.2 ms, a round 1.5 ms. Roughly how long does a confirmation take? Which of the two improvements is worth more: `Sync` at the same time on the leader and the followers, or a disk that's twice as fast?
3. A crash hurts only if it falls into a window of 0.4 ms after each batch. There are 20 batches per second. How many random crashes do you need, to hit the window at least once with 99%?
4. A rolling restart needs 40 seconds per broker, because the copies have to catch up. You have 30 brokers and one maintenance window of 15 minutes per night. What do you change?
5. A view is calculated again: 900 million events, 15,000 per second, and 1,000 new ones per second arrive. When is it finished?

<details>
<summary>Solution to Part D</summary>

1. `40 MB/s × 259,200 s × 3 copies = 31.1 TB`. If one of six is missing, five carry it: `6.2 TB` each. At 70%, that's **8.9 TB**. The mistake that almost everybody makes: dividing by six.
2. Each station takes `0.75 + 1.2 = 1.95 ms`, so three of them take about **6 ms**. If the followers get the batch before the leader's own `Sync`, the first station loses 1.2 ms: 4.7 ms. With a disk twice as fast, a `Sync` takes 0.6 and a round 0.9 ms, so a station takes 1.05 and all of them 3.2 ms. The disk is worth more, but it costs money, and the other one costs an afternoon. Both are estimates, and that's why you measure.
3. The chance per crash is `20 × 0.0004 = 0.008`. `ln(0.01) / ln(1 − 0.008) = 573`. So about **570 crashes**. That's why you don't wait for chance, but choose the moment.
4. 30 × 40 s = 20 minutes, so it doesn't fit. **Several at once, if they have no partition in common.** With racks: a whole rack, if no partition has two copies in it. Or spread it over two nights. Both programs must be able to live together for a day anyway. Not a solution: waiting for a shorter time.
5. It catches up with 14,000 per second: `900 million / 14,000 = 64,286 s`, about **17.9 hours**, not 16.7. And in this time, the readers of the present have to live with a reader of the past.

</details>

## Part E: "What if we changed this requirement?" (35 minutes)

Choose **one**. Fifteen minutes for yourself, then explain it aloud for ten.

- **(a)** A confirmed record has to survive the loss of a whole region. The regions are 30 ms apart.
- **(b)** Not 1,000 partitions, but a million, because each customer gets one.
- **(c)** The law says: a customer's data must be gone within 30 days after they ask. Some topics are kept for a year.

For the one that you've chosen: Which of the six numbers is affected? Which guarantee do you have to change, or say more precisely? What's the smallest change of the design that's enough? What gets worse for those who don't need it? And how would you *test* it?

<details>
<summary>What a good answer contains</summary>

**(a)** The high watermark now has to wait for a copy in the other region: each confirmation takes at least 30 ms longer. Say at once that this is a property of light, and not of your code. The list needs a new condition: not "at least two", but "at least two, and one of them in the other region". The controllers also need a majority that survives a region, so there's a *third* place, at least for a vote. The smallest change: a policy per topic, because most topics don't need it. It gets worse for everybody if a region is cut off: then the topics with this policy stop. What was asked for is exactly that. Whoever promises both hasn't understood the question. The test: a link delayed by 15 ms per direction, and then a cut between the regions.

**(b)** The data aren't the problem, but everything that exists *per partition*: a file, a question from each follower, an entry for a new leader. A million partitions with one question per second each are a million messages for doing nothing. In this order: one question for many partitions, one journal for all (you have that), files that are opened only when needed, and in the end, more than one group of controllers. But first ask whether it has to be a *partition*. Per customer, you need an order, and that's already there if all records of a customer go into the same partition. The best answer to (b) begins with this question.

**(c)** A log is a promise that nothing changes, and now something has to. Three ways: keep it for 30 days at most (then the topics with a year need another place), write the files again without this customer (then offsets have holes, and G1 has to say "until deleted, also in the middle"), or encrypt each customer's records with their own key and throw away the key. The third one doesn't touch the log, and needs a store for keys that's now as important as the log itself. Name the copies that everybody forgets: views, parked events, backups, traces. The test: a program that searches for the customer's name in *all* files after 30 days.

</details>

## How did it go?

You've passed if all of this is true:

| | |
|---|---|
| **Part 0** | all four documents exist, and each guarantee has the name of a test that you've seen *red* at least once |
| **Part A** | at least 8 of 10, with the reason |
| **Part B** | the right number, the right broker, and a repair that prevents it the next time |
| **Part C** | at least 9 of 12 with claim, evidence and price. No answer where the evidence was invented |
| **Part D** | at least 4 of 5, off by 20% at most |
| **Part E** | a guarantee that you've said more precisely, and somebody for whom it gets worse |

If Part C was difficult, that's rarely because of knowledge. Usually, the test doesn't exist. Write it, and then come back.

For the real defense, you need another person. [Graduation](../00-orientation/06-graduation.md#6-capstone-defense) describes it: 60 minutes of questions, and 15 minutes of "what if". Give them this page, the specification and your four documents a day before. Ask them to choose the questions that *they'd* like to have answered.

And if nobody is there: record yourself while you answer the twelve questions, without notes, and listen to it the next day. You'll hear exactly where you've become quieter.

## What now?

You've built a system that you can explain from the first byte to the last customer. Hardly anybody can say that about the systems that they work on every day.

Two things don't end here. The first one is your list with "I'd do it differently": in half a year, build *one* of the three things in a weekend, and look whether you were right. And the second is the question from the title of this page. It works for every system that you'll ever meet, also for those that other people have built, and also for this book.

## Further reading

- [Introducing Northguard and Xinfra: scalable log storage at LinkedIn](https://www.linkedin.com/blog/engineering/infrastructure/introducing-northguard-and-xinfra) (type: engineering blog). Read it against your index of decisions: which of your lines turn around with their numbers? And look at what they say about testing: a simulation like yours, every day.
- [Jepsen: NATS 2.12.1](https://jepsen.io/analyses/nats-2.12.1) (type: test report). This is what a defense looks like when somebody else does it. Each sentence is claim, evidence, and limit.
- [Module 20: The design interview](../20-system-design/23-interview-perspective.md) (type: chapter in this book). What the other side writes down while you talk.
