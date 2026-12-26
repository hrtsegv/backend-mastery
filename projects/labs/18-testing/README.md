# Module 18 labs

Go programs on testing. `suitelab` and `dblab` need Docker (`postgres:18.7`). Everything
listens on `127.0.0.1` with free ports, and nothing on your system is changed.

From `projects/labs/`:

| Command | Chapter | Time |
|---|---|---|
| `go run ./18-testing/suitelab` | 1: 24 errors, five test suites (**needs Docker**) | 10 s |
| `go run ./18-testing/hiddenlab` | 2: six hidden inputs; all courses of a retry | 1 s |
| `go test -v ./18-testing/hiddenlab` | 2: the same retry with `synctest` | 1 s |
| `go run ./18-testing/dblab` | 3: price of isolation, rollback, a fake (**needs Docker**) | 25 s |
| `go run ./18-testing/contractlab` | 4: 13 changes to an API, three checks | 1 s |
| `go run ./18-testing/proplab` | 5: a store against a map; shortening | 17 s |
| `go test ./18-testing/proplab [-bug name]` | 5: the same with `rapid` | 1–15 s |
| `go run ./18-testing/fuzzlab` | 6: four fuzz targets, four errors | 60 s |
| `go run ./18-testing/interlab` | 7: a scheduler of its own | 3 s |
| `go run ./18-testing/powerlab` | 8: power failure at every write | 15 s |
| `go run ./18-testing/simlab [-bug name]` | 9: an order system from one seed | 18 s |
| `go test -v ./18-testing/simlab` | 9: is a `synctest` bubble repeatable? | 1 s |
| `go run ./18-testing/historylab` | 10: histories, two checkers, shortening | 28 s |
| `go run ./18-testing/soaklab` | 11: five leaks, with and without errors | 27 s |
| `go test -v ./18-testing/soaklab [-waiting]` | 11: 30 days in a bubble | 1 s |
| `go run ./18-testing/flakelab` | 12: eight flaky tests, eight conditions | 15 s |
| `go run ./18-testing/mysterylab` | 14: the checkpoint's test and histories | 30 s |

**Spoiler:** `mysterylab` gives away the solution of the checkpoint. Look at it afterwards.

```bash
go vet ./18-testing/...
go test -race ./18-testing/...
```

## Notes

- **Much of the code is wrong on purpose.** The errors can be switched on one at a time, and
  without them, every lab reports zero finds. `flakelab/flaky` is skipped by an ordinary
  `go test`; `flakelab` sets `FLAKY=1`. The checkpoint's flawed batcher needs `BATCH=flawed`.
- `internal/disk` is a disk that forgets, `internal/logkv` a small store with eleven errors,
  `internal/sched` a scheduler that runs one goroutine at a time, `labs/internal/pg` starts
  PostgreSQL. The first and the third are worth copying into your own projects.
- `go test ./18-testing/proplab -bug …` and `-waiting` in `soaklab` fail, and that's their
  purpose. After a failure, `rapid` stores the case in `proplab/testdata/rapid`; `go test -fuzz`
  stores its find in `fuzzlab/frame/testdata/fuzz`. Delete both afterwards.
- `fuzzlab` limits its memory with `ulimit -v` in a shell, because one of the errors asks for
  100 GB. So it needs Linux or macOS.
- `soaklab` counts open files in `/proc/self/fd`, so it needs Linux.
- The PostgreSQL containers have no volume and are removed at the end, also after Ctrl-C. If
  one is left after a crash: `docker ps --filter ancestor=postgres:18.7`.
- Programs with a fixed seed (`proplab`, `powerlab`, `simlab`, `historylab`, parts of `interlab`)
  give the same results everywhere, apart from the times. The others vary a little, and the share
  of red runs in `mysterylab` varies a lot (8% to 29% on the same computer).
- The numbers in the chapters were measured on 2026-12-26 with Go 1.26.6 on Ubuntu 24.04 (Linux
  6.8.0-155), a Ryzen 7 5800U on mains power.
