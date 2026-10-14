# btree — P2.4 (recommended, optional)

Learner implementation of a copy-on-write B+ tree with durable root metadata.

Read [the specification and build guide](../../docs/07-storage-engines/13-project-btree.md).
This directory is a scaffold. Begin with page codecs and tree invariants,
then add root publication and crash tests before page reuse.

Record the commit/reclamation proof in `DESIGN.md` and matched-workload
measurements against `minikv` in `REPORT.md`.
