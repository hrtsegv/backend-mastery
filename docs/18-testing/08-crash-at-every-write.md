---
title: "We pulled the plug once, and everything was fine"
sidebar_label: A crash at every write
description: "One crash test at a random moment misses most errors of a store. A simulated disk that forgets, a power failure at each single write, a second one during the recovery, and a sync that fails: six planted errors, seven ways of testing, and what each of them can never see."
---

# We pulled the plug once, and everything was fine

*This story is constructed. The numbers are measured below.*

A team has built a small store and takes durability seriously. Before the release, somebody pulls the plug of a test computer while it's writing. After the restart, everything's there. They do it twice more. Everything's fine.

Four months later, a data center has a power failure. On 3 of 40 machines, the store doesn't start any more: a damaged record in the middle of a file.

Thirty calls to this store cause about 80 changes on the disk, and for some errors, only one of them is dangerous. The three attempts had simply hit others.

:::tip[Predict first]
A store has six errors that only show in a crash: a missing `fsync`, a missing sync of the directory, a rename that's too early, a merge that forgets deletions, half a record that isn't cut off, and a sync that's repeated after an error. Which of them does (1) `kill -9` at *every* point find? (2) A power failure at *one* random point? (3) A power failure at every point? (4) Which one needs two crashes?
:::

## `kill -9` isn't a power failure

If the *process* dies, everything that was handed to the kernel with `write` is still there. The kernel writes it later. If the *power* fails, everything's gone that wasn't synced ([Module 7](../07-storage-engines/02-durability-protocols.md)). In a test with `kill -9`, a missing `fsync` is invisible. It can't be found this way, however often you try.

And pulling a real plug is slow, hits one moment out of thousands, and can't be repeated.

## A disk that forgets

The way out is a disk made of Go code. Your store doesn't call `os.OpenFile`, but a small interface:

```go
type FS interface {
	Open(name string) (File, error)
	Rename(from, to string) error
	Remove(name string) error
	List() ([]string, error)
	SyncDir() error // makes Open, Rename and Remove permanent
}

type File interface {
	Append(p []byte) error
	ReadAt(p []byte, off int64) (int, error)
	Truncate(size int64) error
	Sync() error
	Size() int64
}
```

In production, there are a few lines with `os` behind it. In the test, it's `internal/disk`: 290 lines that remember two things for each file, **what the program sees** and **what's safe**. `Sync` turns the first into the second. And there are three settings:

- `PowerOff = 17`: the power fails during the 17th change. After that, every call returns an error.
- `Restart(how)`: what's left? *Everything* (only the process died), *nothing* that wasn't synced, or *something*: any part of it, in any order, the last record half written.
- `FailSync = 3`: the third `Sync` reports an error.

"Something" is the honest setting. The kernel may write pages in any order, and it may already have written some without being asked. File names are a matter of their own: a new file whose directory wasn't synced can be gone completely, with its synced content. A study of 11 applications found [60 errors of this kind](https://www.usenix.org/system/files/conference/osdi14/osdi14-paper-pillai.pdf), and whether an error does any harm often depends on the file system, because each one makes changes permanent in a different order.

## Every single one

Because the disk is simulated, a run takes microseconds. So you don't choose a moment. You take them all:

```go
for at := 1; at <= writes(ops); at++ {
	fs := disk.New()
	fs.PowerOff = at
	allowed := life(fs, ops)          // until the power fails
	fs = fs.Restart(disk.Something, rnd)
	check(fs, allowed)               // what does the next start find?
}
```

`powerlab` takes 200 random sequences of 30 calls each. In how many of them is each error found?

| Way of testing | No sync | No dir sync | Rename early | Merge forgets | Tail stays | Sync again |
|---|---:|---:|---:|---:|---:|---:|
| No crash, only a restart | 0 | 0 | 0 | 0 | 0 | 0 |
| `kill -9`, at every write | **0** | **0** | **0** | 16% | 0 | 0 |
| Power off once, at random | 88% | 28% | **2%** | **2%** | 0 | 0 |
| Power off at every write, unsynced is gone | 100% | 100% | 96% | 16% | 0 | 0 |
| … a part of it survives | 100% | 100% | 100% | 16% | **0** | 0 |
| … and a second time after the restart | 100% | 100% | 100% | 39% | **100%** | 0 |
| A sync fails, then power off | 100% | 100% | 96% | 14% | 0 | **99%** |

With no error planted, all seven ways are green, in 216,000 runs. The whole table takes 10 to 15 seconds.

Read it column by column:

- **No sync** is found by any power failure. It's the error that everybody knows.
- **Rename early** (the file gets its final name before its content is safe) is found by one random crash in **2%** of the sequences. That's the team from the story, with its three attempts.
- **Merge forgets** is found by only 16%, even when everything is tried. Here it's the *sequence* that's rare, and not the moment. More and longer sequences help.
- **Tail stays** needs **two crashes**. The first leaves half a record at the end of the file. The store ignores it, correctly, starts, and writes behind it. Now there's a damaged record in the *middle*. Nothing's noticed until the next restart, and then the store refuses to start. No test with one crash will ever find this.
- **Sync again** needs a disk with an error, and no crash finds it.

**Each way of testing has a column that it can never see.** The same as in [Chapter 1](./01-what-does-a-test-buy.md): not "more", but "different".

### The shortest story

As in [Chapter 5](./05-properties-and-models.md#shortening), the sequence is data and can be shortened. `Merge forgets` becomes:

```text
Put(c, …)  Put(c, …)  Put(c, …)  Put(b, …)  Put(a, …)
Delete(c)
Put(a, …)
Merge(3)
power off during write 26 of 26
→ c is back
```

The merge combines the three oldest files into one and leaves out the deletion of `c`: after all, there's no older file left that could contain it. Then the result replaces the newest of the three, and the other two are deleted. The power fails before that has happened. After the restart, the old file with `c` is still there, and the deletion isn't.

The argument "there's no older file" was right for the *end* of the merge, and not for each moment in between. The repair: a deletion may only be forgotten when the oldest file is merged *alone*. Until then, it's carried along.

## What may the store contain afterwards?

The most difficult part of the test isn't the crash. It's the question of what's *right*:

- Everything that was confirmed has to be there.
- Nothing that never happened may be there.
- The one call that was running when the power failed got **no answer**. It may have taken effect, or not. **Both are right.**

So the model isn't one map, but a *set* of allowed maps:

```go
for i, op := range ops {
	next := now.with(op)
	if err := do(store, op); err != nil {
		return []state{now, next} // no answer: both are possible
	}
	now = next
}
return []state{now}
```

Whoever only allows `next` gets false alarms. Whoever only allows `now` as well. And whoever checks "at least it starts" misses nearly everything. You've met "no answer is also an observation" for a [distributed store](../12-replication-and-consistency/05-linearizability.md#no-answer-is-also-an-observation). It's the same here, on one computer.

After the restart, the state is *fixed*, though. Whatever the store shows once, it must show again after the next crash. Otherwise, a reader has seen something that disappears.

## If `fsync` fails

On Linux, after a failed `fsync`, ext4, XFS and Btrfs mark the pages as *clean* ([study from 2020](https://www.usenix.org/system/files/atc20-rebello.pdf)). A second `fsync` has nothing to do and reports success, and the data was never written. [Module 7](../07-storage-engines/02-durability-protocols.md#when-the-sync-itself-fails) told the story of how PostgreSQL found this out.

The simulated disk behaves the same way. In the last row, each sync fails once, in turn, and then the power fails. `Sync again` is found in 99% of the sequences. The right reaction is: stop writing, report the error, and rebuild the state from the log. "Try again" loses data and reports success.

SQLite has done the same for a long time: its tests simulate an error at the first I/O call, then at the second, and so on, [until the whole operation runs through](https://www.sqlite.org/testing.html). There's nothing to stop you from doing it as well with your repository layer: the first query fails, then the second, … What state remains?

## Where to put the interface

**[Common practice]** as low as possible. If you replace `store.Save` by a fake that fails, then you're testing the caller. If you replace the *disk*, then you're testing the store, including its recovery.

It costs something: every access to files has to go through the interface, also the one in the library that you use. For a store of your own, that's an afternoon. For a program that calls `os.WriteFile` in 40 places, it's a reason to clean up. Above the level of files, the principle is the same: a connection to a database that breaks at the n-th query, a queue that confirms and forgets.

## What breaks this design?

- **The simulated disk is friendlier than the real one.** Ours never returns wrong bytes, never loses something that was synced, and writes in blocks of any size. Real ones do all of that ([Module 7](../07-storage-engines/08-corruption-and-backups.md)). The green test only says something about the faults in the model. Write down which ones these are.
- **The real implementation is never tested.** The few lines with `os` behind the interface can forget the sync of the directory, and no simulation notices. So you still need a small number of tests with a real disk, with `strace`, or with a device that throws away writes (`dm-log-writes`).
- **Concurrency.** Here, one goroutine writes. With group commit, there are more, and a crash meets many open calls. The number of allowed states grows. That's what the [next chapter](./09-a-world-from-one-seed.md) and [Chapter 10](./10-judging-histories.md) are for.
- **All crashes × all sequences** grows quickly. 200 sequences with 83 writes and 5 attempts are 83,000 runs. Choose at random beyond that, and prefer the interesting places: rename, merge, change of file.

## Experiment

```bash
cd projects/labs
go run ./18-testing/powerlab     # 10 to 15 seconds
```

1. Repair `Merge forgets` in another way: write the name of the merged file into a manifest. Which new crash points do you create? Are they covered by the test without a change?
2. Let the power fail a third time. Predict which column changes.
3. Add a seventh setting to the disk: after a crash, one synced byte is wrong. What should the store do? Is "doesn't start" the right answer here?

## Exercises

1. **Practice.** Put `FS` into your WAL (P2.2). Run all crash points for 100 sequences, with a second crash. The rules for what's allowed are in the [specification](../07-storage-engines/11-project-wal.md).
2. **Thinking.** A store confirms a write, and after the crash, the write *before* it is missing. Can that happen with "unsynced is gone"? With "something survives"? What does it say about the order of the syncs?
3. **Transfer.** Apply the idea to a handler with three queries without a transaction. Let the connection break after query 1, 2 and 3. Which states remain? Which would you allow?
4. **Judgement.** `go test` with `t.TempDir()` and `kill -9` in a loop: what does it test well? Name two errors for which it's the better tool compared with the simulated disk.

## Common misconceptions

- **"`kill -9` is the hardest test."** For memory, yes. For the disk, it's the friendliest crash there is.
- **"The file system takes care of it, it has a journal."** The journal protects the *file system*. Your records are just bytes to it.
- **"One crash is enough, because the recovery is simple."** The recovery writes, too. It cuts off, it renames, it cleans up. It can be interrupted.
- **"If `fsync` fails, I'll try again."** Then you get a success for data that doesn't exist.

## Interview perspective

"How do you know that your store survives a power failure?" Most people describe pulling the plug or `kill -9`. Explain the difference, then the simulated disk, "at every write", and the second crash during the recovery. And say what the test *allows*: that a call without an answer may have two results shows that you've really built such a test.

## Solution to the prediction

(1) `kill -9` at every point finds only **one** of the six: `Merge forgets`, which has nothing to do with syncing. (2) One power failure finds the missing sync nearly always (88%), the directory sometimes (28%), and the early rename and the merge hardly ever (2%). (3) At every point: four of six. (4) The half record needs **two** crashes. The repeated sync isn't found by any crash, but only by a disk that reports an error.

## Summary

Put the disk behind an interface, and replace it with one that forgets. Then let the power fail at every single write, keep a random part of what wasn't synced, and start again. Do it twice, because the recovery can be interrupted as well. Let each sync fail once. The check afterwards has to allow two states for a call without an answer. And remember which faults your simulated disk doesn't know.

## Further reading

- [All File Systems Are Not Created Equal](https://www.usenix.org/system/files/conference/osdi14/osdi14-paper-pillai.pdf) — Pillai et al., OSDI 2014 (type: paper). The tool ALICE, and 60 errors in Git, SQLite, LevelDB and others. Table 1 on its own is worth it.
- [Can Applications Recover from fsync Failures?](https://www.usenix.org/system/files/atc20-rebello.pdf) — Rebello et al., USENIX ATC 2020 (type: paper). What ext4, XFS and Btrfs do, and how five well-known systems react.
- [How SQLite Is Tested](https://www.sqlite.org/testing.html) (type: documentation). Sections 3.2 and 3.3: errors and crashes, one place after the other.
