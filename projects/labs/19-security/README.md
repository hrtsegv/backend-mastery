# Labs for Module 19: Security

Run everything from `projects/labs`. All attacks run on your own computer, against programs
that belong to these labs. Don't point them at anything else.

| Command | Chapter | Time |
|---|---|---|
| `go run ./19-security/threatlab` | 1 | 1 s |
| `go run ./19-security/tokenlab` | 2 | 3 s |
| `go run ./19-security/oauthlab` | 3 | 1 s |
| `go run ./19-security/mtlslab` | 4 | 1 s |
| `go run ./19-security/authzlab` | 5 | 1 s |
| `go run ./19-security/rlslab` | 5 | 25 s, Docker |
| `go run ./19-security/secretlab` | 6 | 5 s, Linux |
| `go run ./19-security/cryptolab` | 7 | 12 s |
| `go run ./19-security/injectlab` | 8 | 3 s, Docker, Linux |
| `go run ./19-security/ssrflab` | 9 | 1 s |
| `go run ./19-security/parselab` | 10 | 12 s; `node` and `python3` take part if installed |
| `go run ./19-security/abuselab` | 11 | 5 s, up to 1 GB of memory for a moment |
| `go run ./19-security/chainlab` | 12 | 5 s, `git`; `npm` takes part if installed |
| `go run ./19-security/auditlab` | 13 | under 1 s |
| `go run ./19-security/reviewlab` | 15 | 1 s |
| `go test -race ./19-security/...` | 15 | 3 s |

**Spoiler:** `reviewlab` carries out the ten attacks of the checkpoint and contains the
repaired program. Do Part C first.

Notes:

- `reviewlab/bank.go` is flawed on purpose. Its tests are green if all attacks *work* against
  it, and none against `fixed.go`.
- `secretlab` and `parselab` build a small helper with `GOEXPERIMENT` (`runtimesecret`,
  `jsonv2`). They need the source tree, so run them from `projects/labs`, not as a copied
  program. `chainlab` calls `go`, too.
- `chainlab` writes its "foreign" library itself, into a temporary folder with a module cache
  of its own. It downloads nothing and doesn't touch yours.
- `ssrflab` sends no request to the outside. Its second section asks your DNS server for
  "names" such as `127.1`.
- `labs/internal/pg` starts PostgreSQL. It's the same helper as in Module 18.

Measured with Go 1.26.6, PostgreSQL 18.7, Node 24.21 and npm 11.19 on Ubuntu 24.04, Linux
6.8.0-155, Ryzen 7 5800U (8 cores, 16 threads), 14 GB of memory, on battery. On battery,
this laptop runs at half its clock for the first seconds of load, so the times of `tokenlab`,
`cryptolab` and `abuselab` were taken with a warm processor. Cold, they're about twice as long.
