# httpserver — P1.2

An HTTP/1.1 server on top of P1.1: request parsing, keep-alive, chunked
encoding, header limits, the four timeouts.

**Specification and build guide:** `docs/03-networking/16-project-http-server.md`

The deliverable that matters most is in `DESIGN.md`: the write-up of **what
`net/http` does that yours does not, and why each item exists** — produced by
reading `net/http`'s source after your server works.

```bash
go test -race ./...
go test -fuzz FuzzParseRequest -fuzztime 2m ./...
```
