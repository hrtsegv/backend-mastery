# tcpserver — P1.1

A TCP server on `net.Conn`: length-prefixed framing, deadlines, connection
limits, half-close handling, graceful shutdown.

**Specification and build guide:** `docs/03-networking/15-project-tcp-server.md`
(the six questions, the guarantees table, the milestones, and the required
failure-injection tests are there — read it before writing code).

Deliverables alongside the code:

- `DESIGN.md` — concurrency model (who starts/stops/waits for each goroutine),
  deadline strategy, failure model
- `REPORT.md` — throughput/latency, memory and threads at 1k/10k connections,
  syscalls per request (buffered vs. not), each with its environment

```bash
go test -race ./...     # needs a C toolchain: WSL2 or the lab container
go vet ./...
```
