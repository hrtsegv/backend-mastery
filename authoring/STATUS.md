# Curriculum Status

The authoring-side tracker: which modules exist, in what state, and what comes next. Update at the end of every session. The learner-side tracker is `docs/00-orientation/08-knowledge-map.md`.

**Last updated:** 2026-09-11 · **Iteration:** 0 (foundation)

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
| 01 | Engineering Foundations | planned | 0/10 | lab | no | **Next up** |
| 02 | Operating Systems | planned | 0/12 | experiments | no | |
| 03 | Networking | planned | 0/15 | P1.1 P1.2 P1.3 | no | |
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

1. **Module 01 · Engineering Foundations** — write all chapters, the lab chapter with a verified setup on this machine (Windows + WSL2), and the checkpoint. Then review against the module-review checklist in `CLAUDE.md`.
2. Add a local search plugin to the site once there is enough content to search.
3. Create `projects/go.work` with the first project (P1.1, Module 03).

## Session log

Short entries; git history has the details.

- **2026-09-11 · Iteration 0.** Curriculum architecture, roadmap, dependency graph, project catalogue, milestones, capstone proposal, graduation criteria, challenge forecast, knowledge map, engineering checklist, 23 module landing pages, Docusaurus site, authoring templates and style guide, `CLAUDE.md`. No chapters written by design.
