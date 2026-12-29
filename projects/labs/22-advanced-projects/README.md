# Labs for Module 22: Advanced Projects

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./22-advanced-projects/headlab` | 3 | 45 s, Linux, 4 GB of memory, 1 GB in `/var/tmp` |
| `go run ./22-advanced-projects/cutlab` | 4 | 15 s |
| `go run ./22-advanced-projects/windowlab` | 5 | 6 s |
| `go run ./22-advanced-projects/gaplab` | 6 | 10 s |
| `go run ./22-advanced-projects/oncelab` | 8 | 25 s |
| `go run ./22-advanced-projects/doorlab` | 9 | 12 s |
| `go run ./22-advanced-projects/shapelab` | 10 | 1 s |
| `go run ./22-advanced-projects/crowdlab` | 11 | 25 s, Linux, 1 GB of memory, 20,000 open files |
| `go run ./22-advanced-projects/listlab` | 13 | 3 s |
| `go run ./22-advanced-projects/filelab -dir ~` | 14 | 50 s, a real disk |
| `go run ./22-advanced-projects/polllab` | 15 | 1 s |
| `go run ./22-advanced-projects/takeoverlab -dir ~` | 16 | 3 s, a real disk |
| `go run ./22-advanced-projects/epochlab` | 17 | 25 s, up to 4 GB of memory for a moment |
| `go run ./22-advanced-projects/rememberlab` | 18 | 1 s |
| `go run ./22-advanced-projects/cachelab -dir ~` | 19 | 45 s, Linux with `systemd-run --user`, 4 GB on a real disk |
| `go run ./22-advanced-projects/versionlab` | 22 | 1 s |
| `go run ./22-advanced-projects/relaylab` | 23 | 1 s, with `-pg` 15 s and Docker |

Notes:

- **What's measured and what's calculated.** `headlab` and the second part of `cutlab` measure
  your machine. Don't run anything else at the same time. So do
  `doorlab` and `crowdlab`; both warm up the processor first. The first table of `oncelab` uses
  real connections and changes a little from run to run. The rest counts or simulates with
  fixed seeds and always prints the same.
- `filelab` and `takeoverlab` measure `Sync`. They make a directory in `-dir` and remove it at the
  end. On a `tmpfs`, `Sync` costs nothing, and the tables say nothing.
- `cachelab` starts itself again with a limit of 600 MB for its memory and the page cache of its
  files. It removes its directory at the end.
- `versionlab` and `relaylab` try all orders of a small world and always print the same. With
  `-pg`, `relaylab` starts a PostgreSQL 18 in a container of its own and removes it afterwards.
- `epochlab` looks at all orders of a small world and prints the shortest way to lose a confirmed
  record, for nine wrong versions of the rules. `-show "name of the rule"` prints another story. If
  you want to find the rules of P4.3 yourself first, don't read its source: it contains them.
- `crowdlab` starts itself a second time as the gateway and connects from 50 addresses in
  `127.0.1.0/24`. Its "memory of the kernel" is an estimate from `/proc/meminfo`.
- `headlab` writes real files and syncs them, so it depends on your disk.
- The table about late samples in `gaplab` is calculated from the numbers of `headlab`. If yours
  are different, change the constants at the top of `late`.
- `internal/gorilla` is the encoder from Module 15 together with a decoder. If you want to write
  yours first (milestone 3 of P4.1), don't open it.
