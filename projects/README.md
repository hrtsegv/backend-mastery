# Projects

Go implementations for the curriculum's projects. The curriculum text lives in `docs/`; this directory holds only code, tests, benchmarks, and per-project design notes and reports.

## Layout

```
projects/
  README.md              this file
  go.work                Go workspace listing every module below
  labs/                  runnable experiments referenced from chapters, one dir per module (module backend-mastery/labs)
  <name>/                one directory per project, one Go module each
    go.mod               module backend-mastery/<name>
    DESIGN.md            short design note (data structures, concurrency model, failure model)
    REPORT.md            measurements supporting the project's claims
    cmd/                 binaries, if any
    internal/            implementation
    *_test.go            tests, including failure-injection tests
```

Project names are short and descriptive, not numbered: `tcpserver`, `httpserver`, `connpool`, `workerpool`, `ratelimit`, `memcache`, `flagsvc`, `wal`, `minikv`, `btree`, `distcache`, `discovery`, `jobqueue`, `replkv`, `raft`, `lockd`, `scheduler`, `streamproc`, `sim`, `metricsdb`, `gateway`, `sluice`. The mapping to project IDs (P1.1 …) is in `docs/00-orientation/03-projects.md`.

## Conventions

- **Experiments vs. projects.** Chapter experiments (a measurement, a simulation, a demo) live in `labs/<NN-module>/<name>/` inside the single `labs` module; they are small `main` packages or benchmark files and are not held to the project bar. Projects get their own module.
- **One module per project**, so dependencies stay isolated and a broken project never breaks another. Cross-project reuse (for example `raft` importing `minikv` and `wal`) goes through the workspace, not through published modules. Module paths use the `backend-mastery/` prefix; they are not meant to be fetched.
- **Go version:** the version in `go.work` (currently the toolchain installed on the learner's machine, Go 1.26). Projects may use newer language features as they become available; note the minimum version in the project's `go.mod`.
- **Standard library first.** Third-party dependencies need a reason stated in `DESIGN.md`. Expected exceptions: `golang.org/x/sync`, `golang.org/x/sys`, OpenTelemetry, `pgx`, `testcontainers-go`, a property-testing library, `porcupine`.
- **Tests:** `go test -race ./...` must pass. Every project has at least one failure-injection test. Integration tests that need Docker are guarded by a build tag or a `testing.Short()` check so `go test ./...` still runs without Docker.
- **Benchmarks:** `go test -bench . -benchmem` with results compared using `benchstat` and recorded in `REPORT.md` with the machine and Go version noted.
- **Lint:** `go vet ./...` clean. `staticcheck` recommended.
- **No generated artifacts committed:** binaries, profiles, coverage files are ignored (see the repository `.gitignore`).
- **Flawed code for exercises** lives in the curriculum text, not here — unless a project deliberately ships a flawed variant for a debugging exercise, in which case it is under `internal/flawed/` and marked `// FLAWED: do not copy`.

## Running

From `projects/` (the workspace root is not itself a module, so name the modules):

```bash
go work sync
go build ./labs/... ./wal/...        # etc.
go test -race ./labs/... ./wal/...
```

Individual modules can be built and tested from their own directory with a bare `./...`.

## Environment

Several projects and experiments need Linux (`strace`, `perf`, cgroups, `epoll` behavior), and Docker for PostgreSQL, Kafka, and the observability stack. The setup is described in [the lab chapter](../docs/01-engineering-foundations/09-the-lab.md). On Windows, use WSL2, and keep the repository inside the Linux filesystem for correct performance and `fsync` semantics.
