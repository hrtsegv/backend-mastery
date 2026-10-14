---
title: "Durability is an ordering protocol"
description: "Specify visibility, persistence and acknowledgment separately, and derive a file-publication protocol that survives the declared crash model."
---

# Durability is an ordering protocol

A store builds an SSTable, renames it into place, updates a manifest and deletes the old WAL. After a reboot, the manifest exists but the table does not. Every ordinary read before the reboot worked.

[Module 02](../02-operating-systems/08-filesystems.md) established file versus directory synchronization. Here those operations become dependencies in a multi-file engine protocol. This is advanced material: a mutex establishes an order between goroutines; it does not establish persistence order between files.

## Predict first

You write a replacement file, sync it, rename it over `CURRENT`, then return success. Which failure can still lose the acknowledged replacement? If the directory is synced but the replacement file is not, is the result safer?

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

Extend the model to publish a manifest referencing two files. Introduce directory creation, partial file content and a crash during recovery. Keep the allowed persistence transitions explicit; an unrealistically strong fake disk can “verify” a broken engine.

## Faster I/O does not remove the protocol

- **[Guaranteed — Linux API distinction]** `fdatasync` can omit metadata unnecessary for retrieving data; file size is still relevant. It is not “sync only the existing blocks.”
- **[Implementation detail — Linux direct I/O]** `O_DIRECT` changes caching and alignment requirements, not the durability contract. Alignment depends on filesystem/device support. The lab's normal buffered I/O avoids making unsupported direct-I/O assumptions.
- **[Common practice]** With `mmap`, separate memory visibility, mapped-page writeback and engine commit. Changing mapped bytes is not a transaction commit. Coordinate against truncation and mapping lifetime as well as synchronization.
- **[Guaranteed — io_uring API]** Submission order alone does not establish execution/completion order. Enforce the required write-before-sync dependency with supported ordering mechanisms and inspect completion errors. An asynchronous barrier is still a barrier. See [io_uring(7)](https://man7.org/linux/man-pages/man7/io_uring.7.html).

**[Implementation detail — historical Linux/filesystem error handling]** The 2018 PostgreSQL investigation showed why a failed sync followed by a successful retry could not be interpreted as repaired persistence. The [PostgreSQL account](https://wiki.postgresql.org/wiki/Fsync_Errors) records version and filesystem differences; it is not evidence that every current `fsync` silently fails. The lasting lesson is to make error recovery a protocol, not a retry loop that erases uncertainty.

## What breaks this design?

At 10× throughput, synchronizing multiple files per operation becomes expensive. Batch publication or use an append-only manifest, but preserve the dependency graph. At 100× data size, temporary outputs and retained old files can exhaust space before publication. Reserve space and stop ingestion before recovery becomes impossible.

A checksum detects many torn or corrupted writes; it cannot make an arbitrary overwrite atomic. A newer kernel's explicitly negotiated atomic-write facility is a separate contract, not a guarantee for ordinary Go writes on this machine's Linux 6.8 kernel.

## Exercises

1. **Failure injection.** Add a case where directory sync fails after rename. What can the caller conclude? What must recovery tolerate?
2. **Code review.** Find every durability dependency in “write table; rename table; append manifest; sync manifest; unlink WAL.” Which successful sync is missing, and where is acknowledgment safe?
3. **Design.** Specify a Linux-only helper for atomic replacement, including permissions, close errors, temp-file cleanup and recovery after an uncertain rename outcome. Test failures at each step.
4. **Reflection.** Explain why `kill -9` followed by a successful reopen is valuable evidence for process recovery but weak evidence for power-loss durability.

## Summary

Persistence follows dependencies between content, names and roots. Declare the failure model, publish only durable dependencies, and acknowledge only after the promised boundary. Errors create uncertainty that must survive into recovery.

## Further reading

- [Atomic Commit](https://www.sqlite.org/atomiccommit.html) — SQLite (type: docs). A complete storage protocol and its environmental assumptions.
- [Can Applications Recover from fsync Failures?](https://www.usenix.org/conference/atc20/presentation/rebello) — Rebello et al., USENIX ATC 2020 (type: paper). Why ordinary error handling does not establish recovery correctness.
- [Atomic block writes](https://kernel.org/doc/html/latest/filesystems/ext4/atomic_writes.html) — Linux kernel documentation (type: docs). Versioned, conditional atomic-write support; read its prerequisites before using it to simplify an engine.
