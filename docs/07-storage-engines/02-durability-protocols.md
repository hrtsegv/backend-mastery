---
title: "Durability is an ordering protocol"
sidebar_label: Durability protocols
description: "Specify visibility, persistence and acknowledgment separately, and derive a file-publication protocol that survives the declared crash model."
---

# Durability is an ordering protocol

A store builds an SSTable, renames it into place, updates a manifest and deletes the old WAL. After a reboot, the manifest exists but the table does not. Every ordinary read before the reboot worked.

[Module 02](../02-operating-systems/08-filesystems.md) established file versus directory synchronization. Here those operations become dependencies in a multi-file engine protocol. This is advanced material: a mutex establishes an order between goroutines; it does not establish persistence order between files.

Three files appear throughout this module, and later chapters build each one:

- An **SSTable** (sorted string table) is a file of records sorted by key. It is never modified after it is written ([Chapter 6](./06-lsm-trees.md)).
- The **WAL** (write-ahead log) is an append-only file of recent changes, used to rebuild whatever was only in memory ([Chapter 3](./03-write-ahead-log.md)).
- The **manifest** is a small file that lists which SSTables make up the database right now. A file the manifest does not mention is not part of the database.

:::tip[Predict first]
You write a replacement file, sync it, rename it over `CURRENT`, then return success. Which failure can still lose the acknowledged replacement? If the directory is synced but the replacement file is not, is the result safer?
:::

## Replay the opening failure

Follow what was durable, not what had been called:

| Step | The program did | Durable afterwards |
|---|---|---|
| 1 | Wrote `000042.sst.tmp` | Nothing; the bytes are in the page cache |
| 2 | Renamed it to `000042.sst` | Nothing; the rename is in the page cache too |
| 3 | Appended "add 000042.sst" to the manifest and synced **the manifest** | The manifest entry |
| 4 | Deleted the old WAL | The manifest entry, and perhaps the deletion |

Power fails. The manifest names a table whose content and name were only ever in memory, and the log that could have rebuilt it is gone. Nothing looked wrong earlier because every read was served from the page cache.

The bug is not a missing call at the end. Step 3 made a *reference* durable before the thing it refers to. Syncing the table, and then its directory, before step 3 fixes it. The rest of the chapter turns that into a rule.

**[Implementation detail]** A given filesystem may persist more than you asked for. On ext4, syncing one file commits the journal, which can carry other files' renames with it. That makes this bug rarer in testing, not absent.

## Define the failure before promising survival

| Failure | State that can survive | What the test must actually remove |
|---|---|---|
| Process termination | Kernel cache and completed filesystem operations | Process memory and buffered application writes |
| Kernel crash / power loss | State accepted as persistent by the storage stack | Volatile kernel/device state, subject to the device contract |
| Torn write | Only part of an intended update | An allowed subset of bytes/blocks |
| I/O error | Some earlier writes may have reached storage | The assumption that a failed operation changed nothing |
| Lost device | Nothing on that device | The whole failure domain |

**[Guaranteed — Linux interface contract]** Successful `fsync` synchronizes file data and relevant metadata; persisting the containing directory entry requires synchronizing that directory too. The guarantee depends on the lower stack honoring completion. See the [Linux manual](https://man7.org/linux/man-pages/man2/fsync.2.html). A local sync does not promise survival of losing the device.

Name the scope of a promise: “after a successful durable append, the record survives a process or system crash on a storage stack honoring sync” is testable. “Never loses data” hides the failure model.

**[Common practice]** Treat a write or sync error as an uncertain storage outcome. Stop accepting durable writes, retain evidence and recover through an explicit procedure. Returning an error does not prove the operation is absent; clients need the [idempotency discipline](../06-go-production/10-client-resilience.md) already introduced.

## Publish immutable content before publishing its name

For replacing one file in one already-existing directory on Linux:

```text
create temporary file in destination directory
write all bytes, checking every result
sync temporary file
close temporary file, checking error
rename temporary file to final name
sync destination directory
acknowledge success
```

**[Implementation detail — this Linux publication protocol]** The sequence assumes same-directory rename, a filesystem that supports directory sync, and storage honoring successful synchronization. If a directory was itself just created, its reachability also needs a parent-directory persistence protocol. Cross-directory moves add namespace dependencies; do not generalize the simple recipe without analyzing both parents.

The ordering argument is more valuable than memorizing calls:

```mermaid
flowchart LR
  D[Complete file content] --> F[File content durable]
  F --> N[Publish final name]
  N --> P[Directory entry durable]
  P --> A[Acknowledge]
```

Before publication, recovery may find the old file. After publication but before acknowledgment, old or new can be acceptable under the declared crash model. After acknowledgment, the new file must be recoverable. An unacknowledged operation may nevertheless persist: acknowledgment is an external observation, not a bit atomically written with storage.

For an LSM flush, there is an additional dependency: make all referenced SSTables durable and durably named **before** committing a manifest that references them. Only after the manifest commit can the old WAL be made obsolete. A durable pointer to missing content is corruption, not a cache miss.

## Run the counterexamples

From `projects/labs/`:

```bash
go run ./07-storage-engines/crashlab
go test -race ./07-storage-engines/crashlab
```

Actual Go 1.26.6 output on the Linux authoring machine:

```text
both syncs         cut-points=5 invalid-outcomes=0 after-ack=[new]
no file sync       cut-points=4 invalid-outcomes=3 after-ack=[empty new]
no directory sync  cut-points=4 invalid-outcomes=1 after-ack=[old new]
```

**[Approximation]** This is an enumerated model, not a power-cut experiment. It permits file content and namespace state to persist independently until synchronized, and models an unsynced new file as empty or complete. It omits partial blocks, filesystem-specific recovery and lying devices. Zero invalid outcomes proves the invariant only inside this model. The useful finding is a concrete counterexample when either dependency is missing.

The `empty` outcome is not hypothetical. It was common enough on ext4 that the filesystem gained a workaround: with `auto_da_alloc`, on by default, ext4 detects the replace-by-rename pattern and forces the new file's data out before the rename commits. The [kernel documentation](https://www.kernel.org/doc/html/v6.8/admin-guide/ext4.html) introduces the option with "many broken applications don't use fsync()". **[Implementation detail — ext4]** Do not rely on it: it covers that pattern on that filesystem, and it does not make the replacement durable by the time you acknowledge.

Extend the model to publish a manifest referencing two files. Introduce directory creation, partial file content and a crash during recovery. Keep the allowed persistence transitions explicit; an unrealistically strong fake disk can “verify” a broken engine.

## Faster I/O does not remove the protocol

- **[Guaranteed — Linux API distinction]** `fdatasync` can omit metadata unnecessary for retrieving data; file size is still relevant. It is not “sync only the existing blocks.”
- **[Implementation detail — Linux direct I/O]** `O_DIRECT` changes caching and alignment requirements, not the durability contract. Alignment depends on filesystem/device support. The lab's normal buffered I/O avoids making unsupported direct-I/O assumptions.
- **[Guaranteed — io_uring API]** Submission order alone does not establish execution/completion order. Enforce the required write-before-sync dependency with supported ordering mechanisms and inspect completion errors. An asynchronous barrier is still a barrier. See [io_uring(7)](https://man7.org/linux/man-pages/man7/io_uring.7.html).

## `mmap`: simple reads, hard writes

Mapping the database file into memory looks like the easy option: no read calls, no copy into your own buffer, no cache to write. [bbolt](https://github.com/etcd-io/bbolt/blob/v1.4.3/bolt_unix.go) and LMDB read this way. The costs appear elsewhere. [Crotty, Leis and Pavlo](https://www.cidrdb.org/cidr2022/papers/p13-crotty.pdf) group them into four:

| Problem | Why it happens |
|---|---|
| **Ordering** | The kernel may write a modified mapped page to disk whenever it likes, including before the log record that protects it. The protocol in this chapter needs control over that moment. |
| **Stalls** | Any memory access can become a disk read. In Go the page fault blocks an OS thread, and the scheduler cannot see why. |
| **Errors** | A failed read arrives as a `SIGBUS` signal, not as an `error`. **[Implementation detail — Go]** By default that crashes the process; `debug.SetPanicOnFault` turns it into a panic. |
| **Scaling** | When the data exceeds memory, eviction and the TLB shootdowns that go with it become a bottleneck on many cores. |

**[Implementation detail — bbolt v1.4.3]** bbolt avoids the first problem by design. It maps the file read-only (`PROT_READ`), writes new pages with ordinary writes, and never modifies a page that a reader can reach. So this is a **trade-off** that suits a read-mostly, copy-on-write engine whose data mostly fits in memory. An engine that updates pages in place, or must control its own I/O, needs a buffer pool ([Chapter 9](./09-engine-concurrency.md)).

## When the sync itself fails

In 2018 PostgreSQL's developers found that their handling of a failed `fsync` could lose committed data. The sequence is short:

1. The database writes a page. It is dirty in the page cache.
2. The kernel tries to write it to disk and gets an I/O error.
3. The kernel records the error and **marks the page clean**.
4. The database calls `fsync` and gets the error. It keeps running and tries again later.
5. There is nothing dirty left to write, so the second `fsync` **succeeds**.
6. The page is evicted. The next read returns the old version from disk.

**[Implementation detail — Linux]** The [PostgreSQL account](https://wiki.postgresql.org/wiki/Fsync_Errors) records how this varied. Before kernel 4.13 the error could be lost altogether. Reporting has improved since, but a retry can still report success after the data is gone. **[Implementation detail — PostgreSQL 12, backpatched to 9.4–11]** The server now crashes itself on a failed sync and recovers from the WAL. The setting that restores the old behaviour, `data_sync_retry`, is off by default. InnoDB and WiredTiger made similar changes.

The rule for your engine: **a failed sync is not retryable.** Stop accepting writes, reopen, and rebuild from the last state you know is durable.

## Drives that lie

Everything above assumes the drive tells the truth when it reports that a flush has finished. Most drives have a volatile write cache, and Linux shows whether it thinks yours does:

```bash
cat /sys/block/nvme0n1/queue/write_cache     # "write back" here: volatile cache, flushes needed
```

An honest drive empties that cache before it answers a flush. Some do not. [SQLite's list of corruption causes](https://www.sqlite.org/howtocorrupt.html) singles out consumer drives and especially USB sticks, which report completion while they are still writing. No software protocol can repair that. What you can do:

- **Check for plausibility.** A 7,200 rpm disk turns 120 times a second, so a loop that syncs after every small append to one file cannot honestly do much more than 120 per second. A bare disk reporting thousands is answering from its cache.
- **Buy the property.** Enterprise SSDs with power-loss protection carry capacitors that can finish the write after the power goes. They answer a flush quickly *and* truthfully, which is the main reason their syncs are so much faster.
- **Do not depend on one drive.** Replication to another machine covers a lying drive as well as a dead one.

## What breaks this design?

At 10× throughput, synchronizing multiple files per operation becomes expensive. Batch publication or use an append-only manifest, but preserve the dependency graph. At 100× data size, temporary outputs and retained old files can exhaust space before publication. Reserve space and stop ingestion before recovery becomes impossible.

A checksum detects many torn or corrupted writes; it cannot make an arbitrary overwrite atomic. A newer kernel's explicitly negotiated atomic-write facility is a separate contract, not a guarantee for ordinary Go writes on this machine's Linux 6.8 kernel.

## Exercises

1. **Failure injection.** Add a case where directory sync fails after rename. What can the caller conclude? What must recovery tolerate?
2. **Code review.** Find every durability dependency in “write table; rename table; append manifest; sync manifest; unlink WAL.” Which successful sync is missing, and where is acknowledgment safe?
3. **Design.** Specify a Linux-only helper for atomic replacement, including permissions, close errors, temp-file cleanup and recovery after an uncertain rename outcome. Test failures at each step.
4. **Reflection.** Explain why `kill -9` followed by a successful reopen is valuable evidence for process recovery but weak evidence for power-loss durability.

## Common misconceptions

- **"Rename is atomic, so it is durable."** Atomic means nobody sees half a rename. Whether it survives a power cut is a separate question, answered by syncing the directory.
- **"Syncing the file covers its name."** The name lives in the directory, which is a different object.
- **"The mutex guarantees the order."** It orders goroutines. The disk never sees it.
- **"The sync failed, so I will retry it."** A retry can succeed without writing anything.
- **"The write returned an error, so it did not happen."** Part or all of it may be on disk.

## Interview perspective

"How do you replace a file safely?" is a compact test of this chapter. A weak answer is "write to a temp file and rename it". A strong answer syncs the file before the rename and the directory after it, and says what each sync protects: without the first, the new name can point to an empty file; without the second, the old version can come back after success was reported. Expect two follow-ups: what you do when a sync returns an error, and how you would test any of this without pulling a power cable.

## Solution to the prediction

**A power loss or kernel crash can still lose it.** The new content is durable, but the rename that made it `CURRENT` may exist only in memory. After the reboot, `CURRENT` can be the old file. (A crash of your process alone cannot do this, because the kernel still holds the rename.) The missing step is syncing the directory.

**The other way round is worse, not safer.** Now the new name survives and the content may not, so `CURRENT` can point at an empty or partial file and the old version is gone. In the lab, "no file sync" produces three invalid outcomes and "no directory sync" produces one.

## Summary

Persistence follows dependencies between content, names and roots: make a thing durable before anything durable refers to it. Declare the failure model, publish only durable dependencies, and acknowledge only after the promised boundary. Errors create uncertainty that must survive into recovery.

## Further reading

- [Atomic Commit](https://www.sqlite.org/atomiccommit.html) — SQLite (type: docs). A complete storage protocol and its environmental assumptions.
- [Can Applications Recover from fsync Failures?](https://www.usenix.org/conference/atc20/presentation/rebello) — Rebello et al., USENIX ATC 2020 (type: paper). Why ordinary error handling does not establish recovery correctness.
- [Atomic block writes](https://kernel.org/doc/html/latest/filesystems/ext4/atomic_writes.html) — Linux kernel documentation (type: docs). Versioned, conditional atomic-write support; read its prerequisites before using it to simplify an engine.
