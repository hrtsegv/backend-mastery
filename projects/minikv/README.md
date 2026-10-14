# minikv — P2.3

Learner implementation of a WAL-backed LSM key-value engine.

Read [the specification and build guide](../../docs/07-storage-engines/12-project-minikv.md).
This is a scaffold; implement P2.2 in `projects/wal/` first. Add a workspace
module dependency when the code begins importing it.

Start with the independent reference history, atomic batches and read views.
Keep publication/lifetime invariants in `DESIGN.md`, and account for WAL,
flush, compaction, retained versions and temporary output in `REPORT.md`.
