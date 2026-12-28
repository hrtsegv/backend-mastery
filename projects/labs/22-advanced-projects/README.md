# Labs for Module 22: Advanced Projects

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./22-advanced-projects/headlab` | 3 | 45 s, Linux, 4 GB of memory, 1 GB in `/var/tmp` |
| `go run ./22-advanced-projects/cutlab` | 4 | 15 s |
| `go run ./22-advanced-projects/windowlab` | 5 | 6 s |
| `go run ./22-advanced-projects/gaplab` | 6 | 10 s |

Notes:

- **What's measured and what's calculated.** `headlab` and the second part of `cutlab` measure
  your machine. Don't run anything else at the same time. The rest counts or simulates with
  fixed seeds and always prints the same.
- `headlab` writes real files and syncs them, so it depends on your disk.
- The table about late samples in `gaplab` is calculated from the numbers of `headlab`. If yours
  are different, change the constants at the top of `late`.
- `internal/gorilla` is the encoder from Module 15 together with a decoder. If you want to write
  yours first (milestone 3 of P4.1), don't open it.
