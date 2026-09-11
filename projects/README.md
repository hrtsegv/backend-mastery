# Projects

Go implementations for the curriculum's projects. The curriculum text lives in `docs/`; this directory holds only code, tests, benchmarks, and per-project design notes and reports.

## Layout

```
projects/
  README.md              this file
  go.work                Go workspace (created with the first project)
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

- **One module per project**, so dependencies stay isolated and a broken project never breaks another. Cross-project reuse (for example `raft` importing `minikv` and `wal`) goes through the workspace, not through published modules. Module paths use the `backend-mastery/` prefix; they are not meant to be fetched.
- **Go version:** the version in `go.work` (currently the toolchain installed on the learner's machine, Go 1.26). Projects may use newer language features as they become available; note the minimum version in the project's `go.mod`.
- **Standard library first.** Third-party dependencies need a reason stated in `DESIGN.md`. Expected exceptions: `golang.org/x/sync`, `golang.org/x/sys`, OpenTelemetry, `pgx`, `testcontainers-go`, a property-testing library, `porcupine`.
- **Tests:** `go test -race ./...` must pass. Every project has at least one failure-injection test. Integration tests that need Docker are guarded by a build tag or a `testing.Short()` check so `go test ./...` still runs without Docker.
- **Benchmarks:** `go test -bench . -benchmem` with results compared using `benchstat` and recorded in `REPORT.md` with the machine and Go version noted.
- **Lint:** `go vet ./...` clean. `staticcheck` recommended.
- **No generated artifacts committed:** binaries, profiles, coverage files are ignored (see the repository `.gitignore`).
- **Flawed code for exercises** lives in the curriculum text, not here — unless a project deliberately ships a flawed variant for a debugging exercise, in which case it is under `internal/flawed/` and marked `// FLAWED: do not copy`.

## Running

From `projects/`:

```bash
go work sync
go build ./...
go test -race ./...
```

Individual projects can be built and tested from their own directory as ordinary modules.

## Environment

Several projects and experiments need Linux (`strace`, `perf`, cgroups, `epoll` behavior). On Windows, use WSL2 with the repository mounted inside the Linux filesystem for correct performance and `fsync` semantics; Docker Desktop with the WSL2 backend for PostgreSQL, Kafka, and the observability stack.
