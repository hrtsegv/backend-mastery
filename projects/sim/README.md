# sim — P3.6

A deterministic simulation harness: network, disk, clock and chance come from one plan, and
your Raft (P3.2), WAL (P2.2) and `minikv` (P2.3) run in it together. It checks rules at every
moment, judges histories, shortens what it finds, and repeats it exactly.

**Specification and build guide:** `docs/18-testing/13-project-simulation-harness.md`

```bash
go test -race ./...
```

`projects/labs/internal/sim` and `projects/labs/18-testing/internal/disk` are smaller relatives.
Write your own first, and compare afterwards.
