# wal — P2.2

Learner implementation of the segmented, checksummed write-ahead log.

Read [the specification and build guide](../../docs/07-storage-engines/11-project-wal.md)
before implementing it. This directory is a scaffold, not a completed log.

Start with the bounded codec and exhaustive recovery tests. Add `DESIGN.md`
for the persistence/acknowledgment protocol and `REPORT.md` for measurements.
Keep sync-each, group-commit and buffered results labeled by their different
durability contracts.
