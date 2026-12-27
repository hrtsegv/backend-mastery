# Labs for Module 21: Production Engineering

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./21-production-engineering/readylab` | 1 | 13 s; `-each` 27 s |
| `go run ./21-production-engineering/rolloutlab` | 2 | 10 s |
| `go run ./21-production-engineering/k3slab rollout` | 2 | 60 s, Docker |
| `go run ./21-production-engineering/mixlab` | 3 | 1 s |
| `go run ./21-production-engineering/miglab` | 4 | 80 s, Docker |
| `go run ./21-production-engineering/miglab -part plan` | 4 | 15 s, Docker; also `-part star`, `-part two`, `-check "<SQL>"` |
| `go run ./21-production-engineering/pushlab` | 5 | 7 s |
| `go run ./21-production-engineering/k3slab config` | 5 | 3.5 min, Docker; most of it is waiting |
| `go run ./21-production-engineering/k3slab stop` | 6 | 55 s, Docker |
| `go run ./21-production-engineering/undolab` | 7 | 30 s, Docker |
| `go run ./21-production-engineering/rotatelab password` | 8 | 25 s, Docker |
| `go run ./21-production-engineering/rotatelab image` | 8 | 5 s, the first time 30 s, Docker |
| `go run ./21-production-engineering/rotatelab calendar` | 8 | at once |
| `go run ./21-production-engineering/scalelab` | 9 | at once |
| `go run ./21-production-engineering/regionlab` | 10 | 1 s; also `places`, `load`, `marker`, `runbook` |
| `go run ./21-production-engineering/toillab` | 11 | at once; also `team`, `tasks`, `rotation`, `releases` |
| `go run ./21-production-engineering/wronglab incident` | 13 | 4 s |
| `go run ./21-production-engineering/wronglab plan` | 13 | 60 s, Docker |

**Spoiler:** `wronglab` contains the solutions to Parts B and C of the checkpoint. Do them first.

Notes:

- **What's real and what isn't.** `readylab`, `k3slab`, `miglab`, `undolab`, `rotatelab` (except
  `calendar`) and `wronglab plan` measure real programs, a real PostgreSQL and a real Kubernetes.
  `mixlab`, `pushlab`, `regionlab marker` and `wronglab incident` run real code on invented data.
  `rolloutlab`, `scalelab`, `toillab` and the rest of `regionlab` calculate or simulate. Their
  assumptions are at the top of each part. Put in your own.
- **`k3slab` starts a privileged container**, because Kubernetes starts containers itself. A
  Kubernetes node also changes settings of the kernel (`vm.overcommit_memory`, `kernel.panic`
  and others), and from a privileged container, these are the settings of *your computer*.
  `internal/cluster` puts files with the wanted values over them, so that nothing changes, and
  compares them at the end. Without root rights for containers, it doesn't work.
- The first run of `k3slab` loads the image `rancher/k3s:v1.37.4-k3s1` (280 MB on the disk). It
  stays in your Docker. `rotatelab image` builds on `busybox:1.37`, and Docker keeps that in its
  build cache.
- `readylab -print > my.json` and `readylab -target my.json` let it ask your own service.
- Containers are removed at the end, also after Ctrl-C and when the output is cut off
  (`| head`). If a lab was killed with `kill -9`, `docker ps` shows what's left.

Measured with Go 1.26.6, PostgreSQL 18.7 and k3s 1.37.4 on Ubuntu 24.04, Linux 6.8.0-155,
Ryzen 7 5800U (8 cores, 16 threads), 14 GB of memory, on battery.
