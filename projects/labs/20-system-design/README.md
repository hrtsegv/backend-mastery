# Labs for Module 20: System Design

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./20-system-design/asklab` | 1 | 10 s |
| `go run ./20-system-design/blocklab` | 2 | 55 s, Docker, Linux |
| `go run ./20-system-design/billlab` | 2 | calculation only |
| `go run ./20-system-design/shortlab` | 3 | 6 s |
| `go run ./20-system-design/shortlab -serve` | 3 | a small web server on port 8320, until Ctrl+C |
| `go run ./20-system-design/idlab` | 4 | 6 s, about 700 MB of memory |
| `go run ./20-system-design/replaylab` | 5 | 3 s |
| `go run ./20-system-design/flaglab` | 6 | 2 s |
| `go run ./20-system-design/disclab` | 7 | 2 s |
| `go run ./20-system-design/leaselab` | 8 | 1 s |
| `go run ./20-system-design/sharelab` | 9 | 14 s, 2 GB of memory |
| `go run ./20-system-design/weightlab` | 10 | 4 s |
| `go run ./20-system-design/serieslab` | 11 | 17 s, Linux, 1 GB of disk space for a moment |
| `go run ./20-system-design/needlelab` | 12 | 22 s, 1.4 GB of memory |
| `go run ./20-system-design/recountlab` | 13 | 20 s, 2 GB of memory |
| `go run ./20-system-design/piecelab` | 14 | 5 s, 600 MB of memory |
| `go run ./20-system-design/ranklab` | 15 | 3 s; with `-pg` 7 s and Docker |

Notes:

- `blocklab` starts Redis, PostgreSQL and two NATS servers in containers without published
  ports, and removes them at the end. It talks to the addresses of the containers directly,
  because Docker's proxy would cost more than Redis itself. That needs Linux. It writes about
  2 GB into the containers. Options: `-clients 256`, or `-size 10000 -items 20000`.
- `shortlab` takes real random numbers, so its codes and a few of its counts differ from run
  to run. All other simulations have a fixed seed and print the same result every time.
- `serieslab` writes about 3 GB to a real disk, in a directory of its own under `/var/tmp`, and
  removes it at the end. Use `-dir` if that's not on the disk that you want to measure.
- `ranklab` searches the chapters of Modules 1 to 19 in `docs/`. If you change them, its
  results change a little. The questions with their right answers are in
  `ranklab/questions.txt`, and the synonyms in `ranklab/synonyms.txt`. With `-pg`, it starts
  PostgreSQL in a container and removes it again.
- `piecelab` has its own small code for pieces, to show how it works. For real data, use a
  library that uses the special instructions of the processor.
- `asklab`, `billlab`, `leaselab` and `weightlab` are made to be changed: put in your own questions, prices
  and outages. The numbers that you'd change are at the top of each file.
- Probabilities, weeks and customers in these labs are invented. The texts say so, and
  `asklab` shows how much the result depends on them.

Measured with Go 1.26.6, PostgreSQL 18.7, Redis 8.12.2 and NATS 2.15.4 on Ubuntu 24.04, Linux
6.8.0-155, Ryzen 7 5800U (8 cores, 16 threads), 14 GB of memory, on battery. `blocklab` warms
up the processor for nine seconds first, since this laptop runs at half its clock otherwise, and
so does `needlelab`.
