# Curriculum Status

The authoring-side tracker: which modules exist, in what state, and what comes next. Update at the end of every session. The learner-side tracker is `docs/00-orientation/08-knowledge-map.md`.

**Last updated:** 2026-09-12 · **Iteration:** 2 (Module 02)

## Status values

| Status | Meaning |
|---|---|
| planned | Landing page with outcomes and a tentative chapter list; no chapters |
| drafting | Chapters being written; module not yet coherent end to end |
| draft | All chapters, projects, and checkpoint written; not yet reviewed |
| reviewed | Reviewed for technical accuracy, difficulty, prerequisites, navigation; issues fixed |
| stable | Reviewed and used; only maintenance changes expected |

## Modules

| # | Module | Status | Chapters | Projects | Checkpoint | Notes |
|---|---|---|---|---|---|---|
| 00 | Orientation | reviewed | 10/10 | — | — | Roadmap, dependency graph, projects, milestones, capstone, graduation, challenges, knowledge map, checklist |
| 01 | Engineering Foundations | draft | 10/10 | 5 experiments in `projects/labs/01-foundations` | yes | Self-review checklist run 2026-09-12; promote to *reviewed* once the learner has worked through it |
| 02 | Operating Systems | draft | 12/12 | 25 Linux experiments in `projects/labs/02-operating-systems` + lab image `projects/labs/linux` | yes | Self-review run 2026-09-12; every number measured in the lab container; promote to *reviewed* once the learner has worked through it |
| 03 | Networking | planned | 0/15 | P1.1 P1.2 P1.3 | no | **Next up** |
| 04 | Go Runtime | planned | 0/12 | lab | no | |
| 05 | Go Concurrency | planned | 0/13 | P1.4 P1.5 | no | |
| 06 | Go Production Engineering | planned | 0/15 | P2.1 | no | |
| 07 | Storage Engines | planned | 0/11 | P2.2 P2.3 P2.4 | no | |
| 08 | Databases | planned | 0/15 | — | no | |
| 09 | Caching | planned | 0/9 | P1.6 P2.5 | no | |
| 10 | Scalability & Load | planned | 0/11 | (P2.5) | no | |
| 11 | Distributed Foundations | planned | 0/11 | P2.6 | no | |
| 12 | Replication & Consistency | planned | 0/11 | P3.1 | no | |
| 13 | Consensus & Coordination | planned | 0/12 | P3.2 P3.3 P3.4 | no | |
| 14 | Messaging | planned | 0/12 | P2.7 P3.5 | no | |
| 15 | Observability | planned | 0/9 | pass | no | |
| 16 | Performance Engineering | planned | 0/12 | pass | no | |
| 17 | Reliability Engineering | planned | 0/11 | pass | no | |
| 18 | Testing & Verification | planned | 0/12 | P3.6 | no | |
| 19 | Security | planned | 0/11 | pass on P4.2 | no | |
| 20 | System Design | planned | 0/24 | designs | no | |
| 21 | Production Engineering | planned | 0/12 | pass | no | |
| 22 | Advanced Projects & Capstone | planned | 0/4+ | P4.1 P4.2 P4.3 | defense | |
| 23 | Expert Practice | planned | 0/9 | — | graduation | |

Chapter counts are the tentative counts from each module's landing page; they change as modules are written.

## Grand checkpoints

| Stage | Status |
|---|---|
| 1 | not written |
| 2 | not written |
| 3 | not written |
| 4 | not written |
| 5 | not written |
| 6 | not written |
| 7 | graduation assessments defined in `docs/00-orientation/06-graduation.md` |

## Next up

1. **Module 03 · Networking** — write all 15 chapters and the checkpoint, and the first three projects (P1.1 TCP server, P1.2 HTTP/1.1 server, P1.3 connection pool) as project pages plus `projects/tcpserver`, `projects/httpserver`, `projects/connpool` modules in the workspace. Packet captures and `ss` output should come from the lab container (`tcpdump` is installed in the image); cross-region RTTs cannot be measured locally and must be sourced.
2. Learner review of Modules 01 and 02 (work through them; record weak areas in the knowledge map); promote their status to *reviewed*.
3. Add a local search plugin to the site once there is enough content to search.

## Session log

Short entries; git history has the details.

- **2026-09-12 · Iteration 2.** Module 02 written in full: 11 chapters + checkpoint (6 incidents with solutions and rubric). Built a Linux lab image (`projects/labs/linux/Dockerfile`: Go 1.26 + strace/procps/iproute2/sysstat) and 25 Linux-only experiments under `projects/labs/02-operating-systems`; ran every one in the container (Docker Desktop WSL2 VM, kernel 6.18, 16 vCPUs) and pasted the real output. Notable measured findings folded into the chapters: Go 1.26 keeps `/sys/fs/cgroup/cpu.max` open and sets `GOMAXPROCS` from the quota (ceil, min 2); thread switch 2 µs pinned vs. 32 µs unpinned in the VM; `O_DIRECT` 216 µs vs. fsync 1.5 ms; overwrite-in-place gives 98.7% partial reads; PID 1 changes Go's SIGTERM exit code to 2; Docker's default swap doubles `--memory`; a pids limit aborts the runtime. Self-review fixes: pids abort message quoted verbatim; Kubernetes pids-limit wording softened. Ubuntu WSL distro still not installed; Docker Desktop had to be started for this iteration.

- **2026-09-12 · Iteration 1.** Module 01 written in full: 9 chapters + checkpoint (6 parts with solutions and rubric); 5 runnable experiments added under `projects/labs/01-foundations` with `projects/go.work` created; all experiment output in the chapters was measured on the authoring machine (i7-11850H, Windows 11, Go 1.26). Self-review fixes: TIME_WAIT/MSL wording (ch 7), `vegeta` install path (ch 9), error-propagation arithmetic (ch 3). Lab findings recorded in ch 9: no C toolchain on Windows so `-race` needs WSL2; Ubuntu WSL distro not yet installed; Docker daemon was not running (DB and Linux-tool steps documented, not executed).

- **2026-09-11 · Iteration 0.** Curriculum architecture, roadmap, dependency graph, project catalogue, milestones, capstone proposal, graduation criteria, challenge forecast, knowledge map, engineering checklist, 23 module landing pages, Docusaurus site, authoring templates and style guide, `CLAUDE.md`. No chapters written by design.
