---
title: "Detecting damage is not recovering data"
sidebar_label: Corruption and backups
description: "Separate crash recovery, corruption detection, snapshots and backups, and build a failure matrix whose checks cannot be satisfied by silently dropping acknowledged state."
---

# Detecting damage is not recovering data

The engine reports a checksum mismatch. An operator deletes the offending file so startup succeeds. A week later, a supposedly deleted account reappears from an older table. Meanwhile, the only backup has the same missing manifest dependency.

Checksums, recovery and backups solve different problems. This chapter makes their boundaries explicit, then asks you to test the recovery path as aggressively as the write path.

:::tip[Predict first]
An immutable SSTable has a valid checksum, but it belongs to another database and was copied under a plausible filename. Is it safe to use? Is a directory full of individually valid SSTables a valid backup?
:::

## Why the deleted account came back

The damaged file was table 52, and it held a tombstone: "account 1017 was deleted". The account's old record was still in table 31, which compaction had not reached yet. Table 31 was intact.

Before the damage, a lookup found the tombstone first and answered "not found". After the operator removed table 52, the same lookup passed the gap, reached table 31, and returned the account. Nothing reported an error, because every remaining file had a valid checksum.

So deleting a corrupt file does not remove only the records inside it. It also uncovers everything those records were hiding. A database with a missing file is not a smaller correct database. It is a different, wrong one.

## Integrity has several dimensions

| Check | Detects examples such as | Does not establish |
|---|---|---|
| Record/block checksum | Many accidental bit changes and torn blocks | Correct database identity, freshness, membership or malicious tampering |
| Bounds/structure validation | Impossible offsets, lengths, ordering | That complete acknowledged history is present |
| Database/file identity | Wrong file or generation | That its manifest was committed |
| Sequence and membership invariants | Gaps, wrong file set, dangling references | Survival of losing the whole failure domain |
| Restore comparison at a known logical point | Missing or incorrect recovered state | Future backups being valid without continued checks |

**[Approximation]** A 32-bit checksum has a finite collision space. The often-used `2^-32` residual probability describes an idealized random-error setting, not an adversarial guarantee or a proof for every error distribution. Use authenticated integrity when the threat model requires it; that is distinct from accidental-corruption detection.

**[Common practice]** On corruption, preserve the original files and produce a diagnostic identifying the file, offset and violated invariant. Do not convert an I/O error or checksum failure into “key not found.” That can trigger application behavior, including recreating deleted state, that compounds the damage.

## Recover only from a committed root

For `minikv`, recovery reads the committed manifest, verifies each referenced file and replays the uncovered WAL suffix. Files outside that membership set are candidates for orphan cleanup, not extra tables to merge opportunistically. For the COW B-tree, the valid root metadata determines reachability.

The [WAL chapter](./03-write-ahead-log.md) distinguishes incomplete active tails from corruption. Apply the same discipline to manifests: a manifest edit installing several outputs and removing several inputs must recover atomically. A partially interpreted edit can produce a file set that never existed while the engine was live.

**[Guaranteed — the proposed recovery contract within its declared fault model]** A successful reopen must not silently discard acknowledged history merely to obtain a coherent smaller database. If the observed damage contradicts that model, return a corruption error and require an explicit salvage operation with a report of uncertainty/loss. Salvage and normal recovery are different APIs. As Chapter 3 explains, missing-tail detection under arbitrary external corruption needs independent committed-end evidence; a parser cannot infer history for which no evidence survives.

## A snapshot is a view; a backup must outlive the source

A logical snapshot identifies a visible sequence and pins the versions needed to answer reads at that sequence. It need not be a durable standalone artifact. A physical checkpoint must capture a consistent committed file set and every dependency needed to reopen it, including relevant WAL if not all visible state has been flushed.

**[Implementation detail — RocksDB's documented checkpoint facility]** Its [checkpoint design](https://github.com/facebook/rocksdb/wiki/Checkpoints) uses the immutability of table files to avoid copying unchanged data when hard links are available. That optimization relies on coordinated membership and file lifetime; manually hard-linking whatever files you find is not equivalent.

For a project backup procedure:

1. Pin a committed file-set version and choose a sequence boundary. Flush to that boundary or include a precisely defined WAL suffix.
2. Copy/link immutable files while keeping source references alive. Capture immutable metadata representing that same set, not a manifest that continues changing beneath the copier.
3. Verify identities, lengths, checksums and membership. Write a backup descriptor with the boundary and format version.
4. Durably publish the completed backup in its destination. An interrupted directory must not look complete.
5. Restore into a separate empty directory and compare point/range results with the reference state at that boundary.

A hard link on the same device shares that device's fate. Copy to another failure domain when the objective is device-loss recovery. An incremental backup must retain its base dependencies and prohibit deletion of files still needed by any retained backup. “Incremental” changes the retention graph, not the need for a consistent root.

## Build a failure matrix with an independent oracle

Use [Module 06's testing discipline](../06-go-production/12-testing-in-go.md). Record every operation's ID, logical batch and whether durable success was observed. After each injected crash, an independent in-memory reference model checks the recovered state:

- Every acknowledged batch is present unless superseded by later recovered operations.
- Recovered unacknowledged batches are allowed when the protocol permits uncertain outcomes.
- No batch is partially visible, and sequence ordering obeys the chosen recovery rule.
- Re-running recovery, including after a crash during recovery, preserves the accepted logical state.

For a single-writer engine that recovers an ordered prefix, those rules fit in one function. The recovered state must equal the replay of *some* prefix of the history that includes every acknowledged operation:

```go
type op struct {
    key   string
    value string // empty means delete
    acked bool   // the caller saw durable success
}

// recoverable reports whether state could be the result of a correct recovery.
func recoverable(history []op, state map[string]string) bool {
    mustReach := 0
    for i, o := range history {
        if o.acked {
            mustReach = i + 1
        }
    }
    model := map[string]string{}
    for i := 0; i <= len(history); i++ {
        if i >= mustReach && maps.Equal(model, state) {
            return true
        }
        if i < len(history) {
            if o := history[i]; o.value == "" {
                delete(model, o.key)
            } else {
                model[o.key] = o.value
            }
        }
    }
    return false
}
```

Try it on three operations: `a=1` (acknowledged), `b=1` (acknowledged), then delete `a`, with a crash before the reply.

| Recovered state | Verdict | Why |
|---|---|---|
| a and b | Correct | The delete was lost. It was never acknowledged. |
| only b | Correct | The delete survived. That is allowed too. |
| only a | **Wrong** | The acknowledged `b=1` is gone. |
| nothing | **Wrong** | No prefix of this history is empty and also contains `b=1`. |

The oracle must reason about history, not merely compare current keys with the last acknowledged map: a later unacknowledged but recovered delete may legitimately remove an earlier acknowledged value. Persist the test's operation history outside the simulated disk so the crash does not erase its evidence.

| Injection | Where | Required observation |
|---|---|---|
| Short write / error | Header, payload, footer, manifest | No unsupported durable success; bounded recovery |
| Sync failure | WAL, table, root, directory | Writer becomes unhealthy; uncertain outcome documented |
| Truncation | Every final-frame byte boundary | Valid prefix or explicit corruption under the stated policy |
| Bit flip | Data and interpretation-critical metadata | Detection or documented checksum limitation |
| Missing/wrong file | Committed manifest dependency | Corruption, not empty state |
| Recovery crash | Tail repair and orphan cleanup | Idempotent retry, no expanded loss |
| Pinned snapshot | Compaction and cleanup | No premature deletion/reuse |

## Experiment

Run the existing codec and persistence-model tests:

```bash
# from projects/labs
go test -race -count=1 ./07-storage-engines/wallab ./07-storage-engines/crashlab
```

**[Implementation detail — these labs]** The codec tests examine every truncation of their short record sequence; the publication model tests every modeled cut and allowed file/name persistence combination. They do not model a complete engine or real power loss. Extend them with manifest membership and an independent history oracle rather than claiming the existing tests validate `minikv`, which you have not implemented yet.

For a real process-level test, run the engine in a child process, kill it at instrumented boundaries, then reopen in a new process. This exercises initialization, buffers and actual files, while the surviving kernel cache means it still does not represent a power cut. Dedicated VM/device fault testing is a separate escalation of evidence, not something to run against the learner's ordinary filesystem casually.

## What breaks this design?

At 10× size, full validation and backup compete with foreground I/O. Bound their bandwidth and report progress. At 100×, restore time can exceed the operational objective even when the backup is valid. Measure restore duration and required free space, not only backup creation rate.

An online scrub can detect corruption earlier but cannot repair it without another trusted copy or reconstruction source. Replication can copy corruption or operator mistakes, so retention and independent restore testing still matter. Never repair a missing dependency by blindly accepting whichever old file happens to exist.

## Exercises

1. **Failure injection.** Add a manifest test that references an absent table and assert an explicit corruption error. Add an orphan table and assert it is not made visible.
2. **Design.** Specify backup interruption semantics at every publication step. How does a restore tool distinguish incomplete from complete artifacts?
3. **Debugging.** An engine reopens after truncating its log at the first CRC mismatch. Its tests compare only key count. Construct a history where these checks pass despite losing acknowledged state.
4. **Estimation.** A 600 GiB backup restores at a sustained 200 MiB/s. Compute the transfer floor, then list the missing contributors to a realistic recovery-time objective.

## Common misconceptions

- **"The checksum passed, so the data is right."** It means the bytes are the ones that were written. They can still be old, or belong to another database.
- **"We have replicas, so we have backups."** A replica copies a mistaken delete within milliseconds. A backup lets you go back to before it.
- **"A snapshot is a backup."** It is a view inside the same database, on the same disk.
- **"The backup job succeeded."** That shows a file was written. Only a restore shows it can be used.
- **"Removing the corrupt file gets us running again."** It does, with wrong answers.

## Interview perspective

"The database will not start because of a checksum error. What do you do?" A weak answer is to delete or truncate the bad file. A strong answer preserves the files first, establishes what the damaged part contained and what it might have been hiding, and then prefers restoring a backup and replaying the log over editing the live copy. If salvage is unavoidable, it is a separate procedure that reports what was lost. The usual follow-up is "how do you know your backups work?", and the only good answer describes the last restore.

## Solution to the prediction

**The table is not safe to use.** Its checksum proves that its bytes are intact, not that they belong here. Opening it would mix another database's records into yours, with sequence numbers that may outrank your own. Store a database identity in every file and check it on open.

**A directory of valid tables is not a valid backup.** Without the manifest you cannot tell which tables were live, so an obsolete one can bring back overwritten or deleted records. The newest data may not be in any table yet, because it was still in the WAL. A backup needs the file set, the manifest that names that set, and the log from that point on.

## Summary

Checksums detect some damage; roots establish membership; recovery interprets history; backups preserve a recoverable view outside the source's fate. Test each obligation independently and preserve uncertainty rather than hiding it behind successful startup.

## Further reading

- [Checkpoints](https://github.com/facebook/rocksdb/wiki/Checkpoints) — RocksDB (type: docs). A concrete use of immutable files for coordinated physical snapshots.
- [Reliability](https://www.postgresql.org/docs/18/wal-reliability.html) — PostgreSQL 18 (type: docs). Storage-stack assumptions and the difference between software recovery and hardware reliability.
