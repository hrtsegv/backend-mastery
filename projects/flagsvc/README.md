# flagsvc — Project P2.1 · Config & feature-flag service

The specification and build guide are in the curriculum:
[docs/06-go-production/15-project-config-service.md](../../docs/06-go-production/15-project-config-service.md).

This directory holds only code. Nothing is implemented yet by design — the point
of the project is to build it. Start at the project page's milestone 1.

Expected layout as it grows:

```
flagsvc/
  cmd/flagsvc/        the server binary
  cmd/flagctl/        a small CLI, for the operator story
  internal/flag/      the domain: flag, rule, variant, evaluation
  internal/store/     persistence and version history
  internal/httpapi/   HTTP handlers, long-poll watch
  internal/grpcapi/   gRPC service, streaming watch
  sdk/                the client SDK, with local cache and fallback
  DESIGN.md           the design note (required by the definition of done)
  REPORT.md           the measurements (required by the definition of done)
```

This is the first project held to the module's production bar (chapter 1's
twelve-row table), and every later service is compared against it.
