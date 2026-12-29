---
title: "The same broker, with a thousand partitions, was sixty times slower"
sidebar_label: "P4.3: The log"
description: "Phase 1 of the capstone: a durable log on one machine. What a confirmation costs when a broker has a thousand files, why a record that you can read isn't on the disk yet, which file is deleted first, and a protocol in which one waiting reader doesn't stop the others."
---

# The same broker, with a thousand partitions, was sixty times slower

*This story is constructed. Its numbers are measured below.*

The first version of the log is finished after two weeks, and it's fast. One loop takes everything that has arrived, writes it, calls `Sync` once, and confirms. 256 producers get 130,000 confirmations per second out of a laptop. "Group commit," says the author, and shows the chapter in which they've learned it.

Then somebody creates a topic with a thousand partitions, as people do. The same 256 producers, the same amount of data, the same program. Now it's **2,200** per second, and a producer waits up to a sixth of a second for its answer.

Nothing in the program is slow. It still takes everything that has arrived, and still calls `Sync` once. Once *for each file*. And a `Sync` for many producers only helps if they've all written to the same one.

:::tip[Predict first]
(a) The loop from the story starts all its `Sync` calls for the different files at the same time, instead of one after the other. Does that repair it? (b) A broker is killed with `kill -9`, starts again, and reads its files. It finds a record that was never confirmed, with a good checksum. May it count that record as "on the disk"? (c) Five files, 200 MB each, and you want to keep at least 500 MB. How many may you delete?
:::

## One `Sync`, and how many files?

`filelab` lets 256 producers send batches of 1 KB to a random partition. Each waits until its batch is on the disk, and then sends the next one:

| Confirmed batches per second, with | 1 partition | 10 | 100 | 1,000 |
|---|---:|---:|---:|---:|
| a goroutine per partition, a `Sync` for every batch | 1,250–1,700 | 7,500–8,900 | 27,000–41,000 | **31,000–67,000** |
| one loop, one file after the other | **116,000–137,000** | 20,000–26,000 | 4,400–5,200 | 2,100–2,250 |
| one loop, all files at the same time | **111,000–139,000** | 61,000–89,000 | 21,000 | 11,000–12,600 |
| one loop, **one journal for all** | 102,000–128,000 | **98,000–132,000** | **84,000–117,000** | **41,000–76,000** |

| How long 99% wait at most | 1 | 10 | 100 | 1,000 |
|---|---:|---:|---:|---:|
| a goroutine per partition | 156–253 ms | 79–154 ms | 25–67 ms | 17–23 ms |
| one after the other | 3–5 ms | 16–29 ms | 96–146 ms | 121–172 ms |
| at the same time | 3–8 ms | 5–26 ms | 21 ms | 30–64 ms |
| one journal | 5–6 ms | 3–15 ms | **3–20 ms** | **9–11 ms** |

*(Measured: Ryzen 7 5800U, NVMe with ext4, Linux 6.8, Go 1.26.6, on mains power. The range of three runs, each the median of three rounds. A disk isn't a constant.)*

**Line 1 is upside down.** The simplest program is by far the worst with one partition, and with a thousand, it's as good as the best. With many goroutines in `Sync` at the same time, the *file system* does the group commit: ext4 writes the changes of many files together in one step of its own journal **[Implementation detail, Linux 6.8]**. It's free, but only if enough of them ask at the same moment. With 16 producers instead of 256, this line doesn't get above 13,000.

**Line 3 is the answer to (a): it helps, but it doesn't repair it.** The loop has to wait for the *slowest* of its files before it can go on. With a thousand of them, one is always slow.

**Line 4 has the same idea one level higher.** All batches of all partitions go into *one* file, one after the other, and there's one `Sync` for it. The files of the partitions are written as well, but without a `Sync`. Nobody has to wait for that. You know this construction: it's your [write-ahead log](../07-storage-engines/12-project-minikv.md) in front of your store. Pulsar's storage, [Apache BookKeeper](https://bookkeeper.apache.org/docs/getting-started/concepts/), works like this too.

### Ours

Begin with line 2 or 3. It's 20 lines shorter, it passes the bench, and up to ten partitions it's just as good. Then build the journal, because the core has *one* place for `Sync`, in `Output`, and the journal is what makes one call out of it. What it costs:

- **Everything is written twice.** At 100 MB/s from producers, that's 200 MB/s for the disk. (With a follower on each machine, it's more.) That's the price, and at some point it's too high. Write into `DESIGN.md` where that point is on your disk.
- **A start has two steps.** First the files of the partitions, then everything from the journal that's missing in them.
- **When may the journal be deleted?** When everything in it has reached the files of the partitions *with* a `Sync`. A journal of 256 MB gets full, a new one begins, and *then* all files are synced once. That's 1,000 `Sync` calls every few seconds, and nobody waits for them.

In exchange, it takes everything else that has to be on the disk as well: the bookmarks from phase 2, and your Raft log from phase 3. One `Sync` for all of it.

## Milestone 1a: write

The files are as in [Module 14](../14-messaging/03-the-log.md#a-log-is-a-directory): a directory for each partition, one file per segment, and its name is the offset of the first record. You've decided on the header in [phase 0](./13-sluice-decisions.md#decision-3-what-does-a-batch-look-like). Append is then four steps: give out the offset, write epoch and offset into the header, append, note the position.

`Output` ends the round:

```go
func (b *broker) Output() sluicesim.Output {
    if b.dirty {
        if err := b.journal.Sync(); err != nil {
            return sluicesim.Output{Stop: err} // nothing else!
        }
        b.durable = b.written
    }
    // Only now: answers for everything before b.durable.
}
```

**After an error from `Sync`, this process is over.** You know from [Module 7](../07-storage-engines/02-durability-protocols.md#when-the-sync-itself-fails) that the second `Sync` after a failed one says "fine", although the data are gone. So no answer from this round may leave, not even one that has nothing to do with the disk. I got this wrong *twice* while writing the reference broker, once in the next call and once later in the same function. The bench found both. Put the error into a field that's checked at the very end, and there's only one place left where it can be forgotten.

## Milestone 1b: start again

Three things may be at the end of a file after a crash:

| What you find | What it means | What you do |
|---|---|---|
| a batch that's too short, or with a wrong checksum | the crash came in the middle of the write | cut it off |
| a complete batch that nobody has confirmed | the crash came before the `Sync` or before the answer | **keep it** |
| a file without a single byte | the crash came right after it was created | use it, or delete it |

The second line surprises many people. The producer got no answer, so it doesn't know. You're allowed to keep the batch or to lose it. But from the moment in which *somebody has seen it*, it has to stay.

And here's the trap from (b). After `kill -9`, the program is dead, but the operating system isn't. What the program had written without a `Sync` is still in the page cache. The new process reads it, and it looks perfect. Now the broker counts it as "on the disk", shows it to a reader, and a second later, the power fails. The record was never on the disk.

> What you can read isn't necessarily what survives. **The first thing that a broker does with its files is a `Sync`.**

One line in the code. The bench knows it as the planted error "believes after a restart that what it reads is on the disk".

**The start has to be fast.** The target is 5 seconds with 10 GB, so you can't read everything. You don't need to: before a new file is begun, the old one gets a `Sync`. So everything but the last file of each partition is complete. Only this one is read from the beginning. That's a promise that you have to *keep* in one place in order to *use* it in another. Such pairs belong into a test.

## Milestone 1c: read

A `Fetch` from offset 4,711: find the file by its name, look into its index, read from there on, and skip what comes before 4,711. The index has one entry for every 4 KB of the file, as [in Kafka](../14-messaging/03-the-log.md#the-search). It's made while you write, and again while you start if it's missing.

Two rules:

- **Only up to the high watermark.** On one machine, that's the synced end. Write it like this from the beginning: `end` for writing, `high` for reading. In phase 4, only the way in which `high` is calculated changes.
- **Whole batches.** The client gets the bytes as they are in the file, and throws away what's before its offset. A broker that opens batches loses the advantage of [the same bytes everywhere](./13-sluice-decisions.md#decision-3-what-does-a-batch-look-like).

(`Fetched` in the interface has single records, because that's easier to check for the bench. Inside `sluiced`, pass on bytes.)

## Milestone 1d: forget

"Keep at least 500 MB." Five files with 200 MB each. The sum is 1,000 MB, so delete until there are 500 left? Then you'd delete three files and have 400 MB. The rule is: a file may be deleted if **what's left without it** is still enough. So two. That's (c), and the bench has it as the planted error "counts the oldest file among what's left".

- **The oldest one first, and one after the other.** If the power fails between two deletions and the second one has already happened, there's a *hole* in the log. No reader and no program expects that. So call `SyncDir` after each deletion.
- **Only whole files.** That's why there are segments.
- **Never the last one**, and never something that isn't final.
- **Somebody may be reading it right now.** On Linux, an open file can be read to its end after it's been deleted. **[Guaranteed]** by POSIX for `unlink`. So let readers keep the file open, and not only its name.
- A reader who comes too late gets `OutOfRange{First: …}`. Its client has to decide: begin at `First`, or call for help? Don't decide that for it. Something was lost for this reader, and only a person knows how bad that is.

## Milestone 1e: the way in

A protocol of your own. Take the form of a frame from [Module 3](../03-networking/index.md): length, kind, number of the request, and then the content. Three decisions make the difference:

**1. The number of the request.** From phase 2 on, a `Fetch` may wait for ten seconds. If the answers have to come in the order of the questions, everything else on this connection waits behind it. With numbers, answers may overtake. A client then needs one connection per broker, one goroutine that reads, and a map from numbers to waiting callers.

**2. Look at the length before you believe it.** Four bytes that say "2 GB" must not lead to `make([]byte, 2<<30)`. Refuse everything above the largest batch that you allow.

**3. Where does it stop?** The loop takes events from a queue. If the queue has no limit, an overloaded broker dies of memory. Limit it by *bytes*, and not by number. When it's full, the goroutine that reads from the socket waits, TCP does the rest, and the producer notices it ([Module 3](../03-networking/index.md)). But there's a catch: signs of life from other brokers mustn't wait behind the producers. Give them a queue of their own.

**The client library** is a part of the system. It collects records into batches (up to 100 KB, or 5 ms), it knows who leads which partition, and it translates the errors:

```go
type Producer struct { … }
func (p *Producer) Send(ctx context.Context, partition int,
    record []byte) (offset int64, err error)
// err is nil, or it says whether the record may be in the log.
```

If a connection breaks while a batch is on its way, that's `ErrMaybe`. Until phase 5, your client passes it on to the caller. That's uncomfortable, and it's honest.

## Finished when

- `log` passes with 5,000 seeds, with and without the journal
- the table above, measured with *your* broker: three processes, TCP, 100 partitions
- a start with 10 GB in 5 seconds, after `kill -9` in the middle of a load
- a fuzz test for the reader of the files: any bytes at all, and never a panic
- one of your older projects writes its events into it, and you've read them with `sluice tail`

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/filelab -dir ~   # 50 s
```

`-dir` needs a directory on a real disk. If `/tmp` is a `tmpfs`, `Sync` costs nothing, and all four lines are the same.

1. Change `producers` to 16. Predict line 1 and line 4 with 1,000 partitions first. (Here: 12,788 and 11,200 per second. Who wins now, and what does that say about "it doesn't scale"?)
2. In a second terminal, copy a large file to the same disk. Which line suffers most in p99?
3. Kill the real broker with `kill -9` under load, 20 times. How often was there something at the end that had to be cut off? If never: why?

## Exercises

1. **Reasoning.** Somebody leaves out `Sync` completely: "Every record is on three machines. They won't all fail at once." For which failures is that right, and what exactly has to be different at the start of a broker then?
2. **Debugging.** After a power failure, a broker reports "gap between 86,340 and 120,551" and doesn't start. In the code, `Sync` is called for every file before it's confirmed. What was forgotten?
3. **Design.** With one journal, a `Sync` contains batches for 100 partitions. The disk reports an error. Who's affected, and is that worse than with a file for each partition?
4. **Implementation.** Your start reads only the last file of each partition. A colleague wants to check *all* checksums, "to be safe". Where's the right place for that?

<details>
<summary>Solutions</summary>

1. For a program that dies or a machine that burns: yes. For a
   power failure in the building: no. And even with a single machine:
   it comes back with a *shorter* log than it has reported. If it's
   still on the list, it may become the leader, and then it cuts off
   confirmed records at the others. So after an unclean end, a broker
   must not be on any list until it has caught up. Kafka works like
   that, with KIP-966 (Module 14).
2. `SyncDir` after a new file was created. The content of file 86,340
   and of the following ones was safe, but the *name* of one of them
   wasn't. "Before it's confirmed" has to include the directory.
3. All 100, and the whole broker, because after a failed `Sync`, it
   ends. With one file per partition, it's the same: a disk that has
   failed once isn't believed any more. So the journal changes
   nothing here. It would be different with several disks: then
   each disk needs its own journal, and maybe its own process.
4. In the background, slowly, at 20 MB/s, all the time. At the start,
   it costs a minute per 100 GB or so, exactly when everybody is
   waiting. And in the background it finds damage *before* the last
   good copy on another machine is deleted.

</details>

## Common misconceptions

- **"Group commit makes `Sync` cheap."** For one file. With many files, somebody has to bring them together: you with a journal, or the file system by accident.
- **"The checksum is right, so the record is safe."** It's readable. Whether it survives is a different question.
- **"A deleted file is gone."** Its name is. Whoever has it open can go on reading, and its space comes back when the last one has closed it.
- **"A record without a confirmation has to be removed at the start."** You don't have to. You couldn't tell which ones were confirmed anyway.

## What breaks this design?

- **A disk that's full.** Append fails, and that's an error like the others. But the producers' records have been taken already. So refuse new ones *earlier*, at 90%, with an error that says so ([Module 17](../17-reliability/index.md)).
- **One reader who wants old data.** Its reads fill the page cache and push out what all the others need. Nothing in the core sees that. Your measurement in Part 4 will.
- **Partitions without data.** 10,000 empty partitions are 10,000 open files and 10,000 names at the start. Open files only when somebody needs them.

## Interview perspective

"How would you make a durable log fast?" Everybody says "group commit". Then ask back: "With how many files?" Tell the four lines: one loop with one `Sync` per file is sixty times slower with a thousand partitions. The fix costs every byte twice, and with a hundred partitions, it keeps more than two thirds of the speed of a single one. If they ask what you'd do about a crash, don't begin with torn writes. Begin with the record that's readable and still not safe. That's the one that they haven't heard yet.

## Solution to the prediction

(a) **Partly.** About 12,000 instead of 2,200, and still only a tenth of what one partition gets. One journal gets 41,000 to 76,000. (b) **No.** It may only be in the page cache. After a `Sync`, yes. (c) **Two.** Without the third one, only 400 MB would be left.

## Summary

- One `Sync` for many producers only works if they write to the same file. One journal for all partitions makes sure of that, and writes everything twice.
- Answers leave through one door, after the `Sync`. After an error, nothing leaves any more.
- Readable isn't durable. A broker that starts begins with a `Sync`.
- Delete the oldest file first, one after the other, and only if what's left is enough.
- Answers may overtake each other. Otherwise one waiting reader stops a whole connection.

## Further reading

- [Kafka: Implementation, "Log"](https://kafka.apache.org/44/implementation/log/) (type: documentation). Two pages about files, recovery and deleting. Compare each sentence with your code.
- [Apache BookKeeper: Concepts and architecture](https://bookkeeper.apache.org/docs/getting-started/concepts/) (type: documentation). Read "Data management in bookies": a journal in front, sorted files behind it, and when the journal may go.
- [Module 7: Durability protocols](../07-storage-engines/02-durability-protocols.md) (type: chapter in this book). Milestones 1a and 1b are its application.
