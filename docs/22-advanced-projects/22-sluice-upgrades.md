---
title: "We went back to the old version, and 4,668 confirmed records were gone"
sidebar_label: "P4.3: Upgrades"
description: "Phase 8 of the capstone, second part: a rolling upgrade that changes the format on the disk. Who may write the new format and when, why the way back ends with a decision, what an old program does with a file that it doesn't understand, and why a changed rule is worse than a changed format."
---

# We went back to the old version, and 4,668 confirmed records were gone

This story isn't constructed. I made it with the reference broker of this project, with three real processes, on one afternoon.

Version 2 of the broker adds a time to each batch, eight bytes. The highest bit of the length says "this is format 2". Version 2 can read both formats, of course. It's rolled out as it should be, one broker after the other, under load. Nobody notices anything.

Then somebody finds a slow query, and the team decides to go back. Again one broker after the other, with two seconds in between. No `kill -9`, no power failure, no network problem. Three copies of everything, on three disks.

| | Records |
|---|---:|
| confirmed to the producers | 7,910 |
| still there after the rollback | **3,242** |
| messages about it in the logs of the brokers | **0** |

*(Measured: 400 batches per second with 2 records each, four partitions, three copies, `TestRealRollback`.)*

What happened? Version 1 started, read its files, and found a length that can't be true. It knows what that means, because you taught it in [phase 1](./14-sluice-log.md#milestone-1b-start-again): the machine crashed in the middle of a write. So it did what's right after a crash. **It cut the rest off.** Then the next broker did the same, and then the last one.

:::tip[Predict first]
(a) The new version could translate for its neighbours: whoever is still old gets format 1 from it. Does that make the way back safe? (b) An operator upgrades two brokers. The third one is switched off because of a broken fan. All running brokers know the new format now. May it be switched on? (c) Version 2 changes no format at all. It only divides the partitions of a group in a fairer way. What can go wrong while old and new brokers run next to each other?
:::

## Four things that can change

An upgrade isn't one moment. For minutes or weeks, two programs live in one cluster. Ask for each change *where the two meet*:

| What changes | Old and new meet | For how long |
|---|---|---|
| what clients and brokers say | on a connection | until the last client is updated: years |
| what brokers say to each other | on a connection | until the last broker is updated: an hour |
| what's in the files | on a disk, across a restart | until the last old file is deleted: weeks |
| what's *calculated* from it | nowhere that you can see | for ever, if it's wrong |

[Module 21](../21-production-engineering/03-compatibility.md) is about the first two lines, and there's nothing to add: new fields are optional, the server learns first, and each connection begins with "I speak 1 to 3".

The third line is new, because a file has no "each connection begins with". It was written by a program that may not exist any more, and it's read by one that nobody has asked. And it's the line that decides whether you can go back.

## Who may write the new format, and when?

`versionlab` tries it out. Three brokers, one partition, and every possible order of upgrades, rollbacks, accidents, new leaders and records, up to six restarts. For each rule, it looks for the shortest story that ends badly:

| Who writes the new format? | During the upgrade | Going back before the decision | Going back later |
|---|---|---|---|
| the new program, at once | an old follower gets nothing any more | – | – |
| … and it translates for old followers | fine | **a broker can't read its own file** | – |
| after a decision, if all *running* brokers know it | the one that was off can't read anything | fine | **a broker is stuck** |
| after a decision, if *all* brokers know it | fine | fine | **a broker is stuck** |
| … and from then on, an old program doesn't start | **fine** | **fine** | **refused, nothing happens** |

*(Counted: all orders, up to about 21,000 states per rule. Always the same result.)*

**Line 2 is the answer to (a).** Translating is the first idea that everybody has, and it works on the *connection*. But the new leader has written its own file in the new format. After the rollback, it doesn't understand its own diary.

**Line 3 is the answer to (b): no.** "All running brokers" is a different set from "all brokers", and the difference comes back when the fan is repaired. The controllers have a list of everybody who belongs to the cluster. Use that one.

**Line 4** is right as long as people do what they should. Line 5 doesn't need that.

And with the old program from the story, the one that cuts off what it doesn't understand? Then all rules except the last one can lose confirmed records, as soon as the operator is in a hurry. The shortest story for rule 3 has eleven steps, and each single one looks reasonable:

```text
 1. B1 is upgraded              7. B2 gets it in format 2
 2. B1 leads                    8. B3 starts again
 3. B2 is upgraded              9. B1 is rolled back
 4. B3 stops                   10. B2 is rolled back
 5. the operator decides       11. → a confirmed record is gone,
    on the new format              and nobody has reported an error
 6. B1 writes a record
    in format 2
```

## Milestone 8d: version 1 has to be ready first

The most important line of code for the upgrade to version 2 belongs into **version 1**:

> A batch from a *newer* format isn't a torn write. Stop, say which version you need, and don't touch anything.

For that, the program has to be able to tell the two apart. So [phase 0](./13-sluice-decisions.md#decision-3-what-does-a-batch-look-like) put a version byte into the header, *before* there was anything to put into it. The rule for reading is now:

| What's there | What it means | What the program does |
|---|---|---|
| too short, or a wrong checksum | torn, or damaged | cut off (only at the end of the last file!) |
| a good checksum, a version that I know | a batch | read it |
| a good checksum, a version that I **don't** know | I'm too old | **stop with a message** |

The order matters: the checksum comes *before* the version, and it covers the version byte. And where the length and the checksum are must never change again, in any version. If they do, line 3 looks like line 1, and you're in the story.

If your version 1 is already running without this check, there's no trick. You release a version 1.1 that knows nothing new and only stops in the right place. Then you wait until it's everywhere. Then comes version 2. It's an additional release for ten lines of code, and it costs a week. The story shows what it saves.

## Milestone 8e: a decision that's written down

"All brokers know it" is a fact about the whole cluster, and you have a place for such facts: the log of the [controllers](./16-sluice-controllers.md). So:

1. When a broker registers, it says which formats it knows: `formats 1–2`.
2. The controllers keep that for **every** broker that belongs to the cluster, whether it's running or not.
3. A new entry, `format = 2`. The controllers only accept it if all of them have said that they know it.
4. A leader writes the format that's *decided*, not the best one that it knows.
5. Whoever registers after that and doesn't know format 2 is refused. That happens **before** it opens a single file.

The upgrade is then two steps, and they're of a completely different kind:

```mermaid
flowchart LR
  A["all old"] -->|"new program,<br/>one broker<br/>at a time"| B["all new,<br/>format 1"]
  B -->|"one program back"| A
  B ==>|"sluice upgrade<br/>--finalize"| C["all new,<br/>format 2"]
```

There are two arrows between the first two boxes, and only one to the third. **Between the two steps, you wait.** For a day or a week, version 2 runs with format 1, and everything about it can be tested, except the new format itself. If the slow query from the story is found *there*, going back costs nothing.

Kafka works in the same way. In the [upgrade guide for 4.0](https://kafka.apache.org/40/getting-started/upgrade/), the brokers are updated one at a time, then comes "verify that the cluster's behavior and performance meets expectations", and only then `kafka-features.sh … upgrade --release-version 4.0`. The next sentence is the thick arrow: "Note that cluster metadata downgrade is not supported in this version since it has metadata changes." The design behind it is [KIP-584](https://cwiki.apache.org/confluence/display/KAFKA/KIP-584%3A+Versioning+scheme+for+features).

### The way back that didn't exist

Reddit was gone for [314 minutes](https://newsletter.pragmaticengineer.com/p/real-world-engineering-10) on March 14, 2023. An upgrade of Kubernetes from 1.23 to 1.24 had failed in one of their large, old clusters. Going back was the obvious idea, and the team's report has the sentence that you should remember before *your* first thick arrow: ["Kubernetes has no supported downgrade procedure. Because a number of schema and data migrations are performed automatically by Kubernetes during an upgrade, there's no reverse path defined. Downgrades thus require a restore from a backup and state reload!"](https://geek-cookbook.funkypenguin.co.nz/blog/2023/03/24/post-mortem-reddit-pi-day-kube-1.25/)

They had a backup, and a procedure that was several years old. It had been tested on small clusters, and never on this one.

Your cluster can't be restored from a backup in minutes either. So write down for each release, in one line: *until when can we go back, and what do we do after that?* "After that, we repair forwards" is a good answer, if somebody has said it before.

## When only the rule changes

Now (c), and it's the worst of the four lines.

All controllers read the same entries in the same order, and each calculates for itself what follows. That's why there's no need to send the *result* around: whoever has the same log has the same state. Now version 2 calculates something in another way. No byte in the log is different. Both programs can read everything.

I built that into the reference broker. Version 1 gives the partitions of a group to its members in turns: 0, 1, 0, 1. Version 2 gives them in blocks: 0, 0, 1, 1. If all brokers have version 1, the bench is satisfied, and if all have version 2, it is, too. Then I gave version 2 to only one of the five:

```text
seed 1, after 30.235 s: in generation 11, partition 2 belongs
to m1.1 and to m3.5
```

It was found in the very first run (`TestTwoRules`).

No crash, no error message, and no format that somebody could have checked. Two members own the same partition, and both are right, each according to the broker that it asked. In the end, G5 is broken, and the only thing that anybody has done is an update.

> For a state machine that's copied, the *code* is a part of the format.

So the rule changes with an entry, too: from the entry `rules = 2` on, everybody who reads it calculates in the new way, at the *same place in the log*. The old rule stays in the program as long as there can be entries before that place. It looks ugly, an `if` with a version number in the middle of the logic. Leave a comment with this chapter's address.

## Finished when

- a batch with format 7 and a good checksum at the end of a file: your broker stops, names the version, and the file is unchanged
- three old brokers, new program one after the other, under load: `Audit` finds nothing missing. Then all of them back, and again nothing
- the decision is refused while one broker is off and has never said that it knows format 2
- after the decision, an old program doesn't start, and it hasn't changed any file
- the bench runs with two *different* programs in one cluster. `sluicesim.New` gets the number of the broker, so that's three lines
- `DESIGN.md` has a table with all formats and rules that ever existed, and from which release on they're no longer needed

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/versionlab   # 1 s
cd ../sluice
go test ./sluicesim -run TestRealRollback -real -v   # 30 s
```

1. In the first block of `versionlab`, the operator waits until a broker has caught up, before they go on. Take that away (`hasty: true`). Predict: does one of the last two rules break now? What does that say about patience as a protection?
2. `TestRealRollback` waits two seconds between two brokers. Repeat it with `-pause 10s -keep`. Predict first: does more patience save the records? Then find out from the logs why two of the three brokers end with `panic: damaged`.
3. Take your own two last commits that changed something in `wire` or `log`. Start the older program on the directory of the newer one.

## Exercises

1. **Debugging.** After a finished upgrade, a new, empty broker is added in place of a dead one. The image is from the runbook and is two versions old. What happens with each of the five rules, and what does the person on call see?
2. **Design.** The new format compresses batches with zstd. Old consumers can't read that, and they belong to 40 teams. Who translates, what does it cost, and when does it end?
3. **Reasoning.** "We could write *both* formats for a month." What does that solve, and what doesn't it?
4. **Decision.** The new version has been running for three days with the old format. A security hole is found in the *old* version. Nobody has pressed "finalize" yet. Does that change the plan?

<details>
<summary>Solutions</summary>

1. Rules 1 to 4: it starts, asks for a copy, and gets batches that it
   doesn't understand. If it takes them for damage, it asks again,
   for ever. The person on call sees a copy that never gets in sync
   and a lot of traffic. With rule 5: "I know formats 1 to 1, the
   cluster has decided on 2", in the first second. By the way, the
   image in the runbook is a finding of its own.
2. The leader translates for clients that say "I speak 1". It has to
   open and decompress each batch, so the way with the same bytes
   everywhere is lost, for exactly those clients. Count the bytes
   that are translated, per client, as a metric: that's your list of
   teams. It ends on a date that you've announced, and before it with
   a test: a day on which translating is switched off for one hour.
3. It solves the rollback: the old program finds its own format. It
   doesn't solve who reads what in which order: two files can differ
   after a crash, so you need a rule about which one is right. And it
   costs twice the disk and twice the Sync. For a small file that's
   written rarely (the epoch, a checkpoint), it's a good way. For the
   log, the decision is cheaper.
4. It takes away the way back, and not by your decision. You can still
   go back to the old *format*, but not to the old *program*. So what
   you'd need is a repaired old version. Build it now, while there's
   no hurry, or finalize earlier and say so. What's wrong is to
   believe that you still have both.

</details>

## Common misconceptions

- **"We test the upgrade."** Almost everybody does. Test `old → new → old` on the same directory. That's one line more in the CI, and it would have found the story.
- **"Our format has a version number, so we're safe."** Only if the *old* program looks at it, and stops.
- **"Unknown fields are ignored, so nothing can happen."** Ignored is the best case for a message. For a promise ("this batch belongs to a transaction"), ignoring is a lie.
- **"A rolling upgrade is done when all brokers have the new version."** That's the middle. It's done when nobody can go back any more, and somebody has decided that.

## What breaks this design?

- **Two versions at once.** Somebody skips from 1 to 3, and 3 can't read format 1 any more. Say which jumps are allowed, and let the controllers check that, too.
- **One number for everything.** Format of the batches, rules of the groups, messages between brokers: with a single number, a harmless change waits for a dangerous one. Kafka has several features with a level each. With three brokers and two of you, one number is right.
- **The decision itself.** `finalize` is an entry in the log of the controllers. If the *old* controllers don't know this kind of entry, you have the problem of this chapter inside of its solution. Unknown entries have to stop a controller, from version 1 on.

## Interview perspective

"How do you upgrade a cluster without downtime?" Most answers describe a loop over the machines. Begin with the other end: *until when can I go back?* Then the two steps, new program first and new format later, with a decision in between that the cluster itself checks. If you're asked for an example, tell the one with the 4,668 records, and that the cause was a rule that was right: cutting off a torn write. The best sentence for the end is the one about the state machine: the code is a part of the format.

## Solution to the prediction

(a) **No.** It helps on the connection. The file of the new leader stays in the new format, and after the rollback, it can't read it. (b) **No.** The third broker comes back and understands nothing. Everybody who *belongs* to the cluster has to know it. (c) **Two members own the same partition.** Old and new controllers calculate different results from the same log.

## Summary

- An old program takes a new format for damage, and it has learned what to do with damage. Teach it the difference one version earlier.
- First the new program everywhere, with the old format. Then wait. Then a decision that's written down, and from then on, there's no way back.
- "All brokers" means the ones that are switched off, too.
- A changed rule has no format and no error message. Change it at one place in the log.
- Test old → new → old, on the same files.

## Further reading

- [KIP-584: Versioning scheme for features](https://cwiki.apache.org/confluence/display/KAFKA/KIP-584%3A+Versioning+scheme+for+features) (type: design document). Milestone 8e in all its details. Read why a downgrade needs a flag of its own.
- [Upgrading to 4.0](https://kafka.apache.org/40/getting-started/upgrade/) — Apache Kafka (type: documentation). Two steps and one warning, on half a page.
- [Post mortem of Reddit's Pi Day outage](https://geek-cookbook.funkypenguin.co.nz/blog/2023/03/24/post-mortem-reddit-pi-day-kube-1.25/) (type: incident report, with long quotes from Reddit's own text and comments by another engineer). Also read what the actual cause was: a label that had been renamed, and a configuration that nobody remembered.
- [Module 21: Compatibility](../21-production-engineering/03-compatibility.md) and [Rollbacks](../21-production-engineering/07-rollbacks.md) (type: chapters in this book). The same questions for services with a database.
