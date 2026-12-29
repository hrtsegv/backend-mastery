---
title: "Your dependency list is not what you run"
sidebar_label: Dependencies and supply chain
description: MVS selecting v0.40.0 while v0.42.0 exists, go.sum as a verification database rather than a lock file, 46 modules and 111 external packages from one import, and govulncheck reporting different findings for two programs on the identical vulnerable version.
---

# Your dependency list is not what you run

A security scanner files 23 tickets against a service: every one is a vulnerable version in `go.mod`. An engineer spends two days upgrading, discovers that eleven of them are in modules whose code the binary never links, and that one genuinely exploitable call path was not among the 23 because the scanner looked at versions rather than at what the program calls.

Meanwhile the same service's build is not reproducible, for a reason nobody connects to this: someone ran `go get -u ./...` before a release.

This chapter is about the three questions that make dependency management tractable — what version will I get, are these the right bytes, and which of this do I actually run — each answered by a tool that already exists and is usually misunderstood.

:::tip[Predict first]
(1) A module imports only `google.golang.org/grpc`. `golang.org/x/text` arrives indirectly. The newest `x/text` is v0.42.0, grpc requires v0.40.0, and `golang.org/x/net` requires v0.40.0. Which version does the build use, and why is that *not* a lock-file question?

(2) You alter one hash in `go.sum`. Does `go build` warn, fail, or re-download?

(3) Importing one package from grpc: how many modules enter the build list, and how many packages actually compile?

(4) Two programs depend on the identical vulnerable `x/text` v0.3.0. One calls `language.Parse`; the other calls `cases.Upper`. Predict each one's `govulncheck` finding count.
:::

## Minimal version selection: the highest minimum, not the newest

`projects/labs/06-go-production/deplab`:

```
  the module imports only google.golang.org/grpc. golang.org/x/text arrives
  indirectly, so no `latest` lookup applies to it and MVS alone decides.
  selected:            golang.org/x/text v0.40.0
  every requirement on x/text in the graph:
    mvsdemo golang.org/x/text@v0.40.0
    golang.org/x/net@v0.57.0 golang.org/x/text@v0.40.0
    google.golang.org/grpc@v1.84.0 golang.org/x/text@v0.40.0
  newest available:    golang.org/x/text v0.40.0 [v0.42.0]
```

**v0.40.0 is selected while v0.42.0 exists.** Minimal version selection takes, for each module, the **maximum of the minimum versions anyone requires** — never the newest published. **[Guaranteed]** by the module specification, and it is the single most consequential design decision in Go's dependency system:

- **A build is reproducible from `go.mod` files alone, with no lock file.** Nothing floats: given the same `go.mod` graph you get the same versions this year and next. `go.sum` is *not* what makes this true (see below), which is the most common misunderstanding of the pair.
- **Upgrades are explicit events.** A dependency publishing v0.42.0 changes nothing until someone edits a requirement. Compare an ecosystem with version ranges, where a transitive publish changes your build overnight.
- **The highest requirement wins, so one laggard cannot hold the fleet back**, but one eager dependency *can* drag everyone forward: a single module requiring v0.42.0 raises it for everybody in the graph.

A detail worth knowing because it bites: **a direct import is resolved differently from an indirect one.** `go mod tidy` adds a *newly imported* module at its latest release, which is why the demonstration above had to make `x/text` indirect — with a direct import, `tidy` would have written v0.42.0 and MVS would have had nothing to decide. So "MVS picks the minimum" describes resolution of the graph, not the moment you first type an import.

The commands that follow, and what each means:

| command | does |
|---|---|
| `go get example.com/m@v1.4.2` | raise one requirement to an exact version |
| `go get example.com/m` | raise it to the latest release |
| `go mod tidy` | add missing requirements, drop unused ones, keep existing versions |
| `go get -u ./...` | **raise every requirement to its latest minor or patch release**, which is the command in the opening story |
| `go mod graph` | every requirement edge, so you can see who forced a version |

**[Common practice]** `go get -u ./...` is not an upgrade policy. A defensible one: `go mod tidy` in every PR (so the file is always accurate), scheduled upgrades of direct dependencies one at a time with tests, immediate targeted upgrades for a reachable vulnerability, and a deliberate quarterly sweep of indirect ones. The property worth protecting is that **you can say why every version in `go.mod` is the version it is.**

## `go.sum` verifies; it does not pin

```
  with one hash altered, `go build` says (error: true):
    verifying golang.org/x/text@v0.42.0: checksum mismatch
    	downloaded: h1:JbOZXgfeCPU9gacVtYliJqOhD+zhrEqK4LfdpmlUZqI=
    	go.sum:     h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=

    SECURITY ERROR
    This download does NOT match an earlier download recorded in go.sum.
    The bits may have been replaced on the origin server, or an attacker may
    have intercepted the download attempt.
```

**The build fails.** Not a warning, not a re-download. `go.sum` holds two hashes per module version — the module zip and its `go.mod` — and answers one question: *are these the same bytes everyone else got?* It does not select versions (MVS does) and it does not prevent an upgrade (editing `go.mod` does).

What makes that answer trustworthy for a module nobody in your organisation has seen before is the **checksum database**: `sum.golang.org` is an append-only transparency log, and `GONOSUMDB`/`GOPRIVATE` are how you exempt private modules from it. Three practical consequences:

- **Commit `go.sum`, and treat an unexpected diff in review as a security event**, not noise. A changed hash for an unchanged version is the signal the whole mechanism exists to produce.
- **`GOFLAGS=-mod=mod` in CI defeats part of this** by letting the build edit `go.mod`. Use `-mod=readonly` (the default since 1.16) so CI fails rather than silently resolving.
- **`GOPRIVATE` is a correctness setting, not a convenience one**: without it, private module paths are sent to the public proxy and sum database, which is both a failure and a disclosure.

**Vendoring** (`go mod vendor`) is a separate decision from either. It commits the dependency *source* into your repository, which buys builds that work with no network and no proxy, and a diff you can actually read during an incident; it costs repository size and noisy reviews. **[Trade-off]** With a proxy you control (Athens, Artifactory, or `GOPROXY` pointing at a cache), vendoring's availability argument mostly disappears, and the auditability argument mostly does not. Reach for it when you need builds in an air-gapped environment or when a regulator wants the source you shipped.

## The build list is not the compiled set

```
  importing one package from grpc brings 46 modules into the build list.
  of which 311 packages are compiled in total, 111 of them outside the standard library.
  `go mod why -m golang.org/x/net`:
    # golang.org/x/net
    whydemo
    google.golang.org/grpc
    golang.org/x/net/trace
```

Three different numbers, and keeping them distinct is what makes dependency hygiene tractable:

- **46 modules in the build list** — what `go list -m all` reports and what most scanners read. This is your *exposure*: versions that participate in resolution.
- **311 packages compiled, 111 non-standard-library** — what the linker actually includes. This is what you *run*.
- **One import** — what you asked for.

`go mod why -m` prints the chain, and it is the first command to run when a scanner files a ticket: it answers "why is this here" in three lines. Chapter 2's `go list -deps` counts are the same tooling applied to your own packages.

The gap between 46 and what you run is why **"reduce dependencies" is better advice than it sounds**: each module in the build list is a version you may have to upgrade, a `go.sum` entry to verify, a maintainer to trust, and a potential vulnerability ticket — whether or not a single line of it links into your binary.

## `govulncheck` analyses the call graph, not the version list

Two programs, identical vulnerable module version:

```
  calls language.Parse (using golang.org/x/text v0.3.0):
    Vulnerability #1: GO-2021-0113
    Your code is affected by 1 vulnerability from 1 module.
  calls cases.Upper and language.English (using golang.org/x/text v0.3.0):
    Vulnerability #1: GO-2026-5970
    Vulnerability #2: GO-2021-0113
    Vulnerability #3: GO-2020-0015
    Your code is affected by 3 vulnerabilities from 1 module.
```

Same version, **1 finding versus 3**, because `govulncheck` builds the call graph and reports vulnerable *symbols your code can reach*. That is what makes its output triageable rather than a backlog: a scanner reading `go.mod` would file the same tickets for both programs, and would be wrong about both.

Note the direction of the surprise, which is why this is worth measuring rather than assuming: **the program that was meant to be the unaffected one reaches more vulnerabilities, not fewer.** "We depend on a vulnerable version" and "we are vulnerable" differ in both directions.

Using it well:

- **Run it in CI and fail on reachable findings**, not on every known vulnerability in the build list. The second is how teams learn to ignore the scanner.
- **`-mode=binary`** scans a built binary, which answers a different and sometimes better question: what did we actually ship, including for a binary whose source you no longer have.
- **A "not affected" result is a statement about today's call graph.** Adding one call to a function you already depend on can make a dormant vulnerability live without any dependency change — so the check belongs on every build, not on dependency updates.
- **It only knows the Go vulnerability database.** A vulnerability in a cgo library, a container base image, or a service you call is outside its scope entirely (Chapter 14 and [Module 19](../19-security/12-supply-chain.md)).

## What breaks this design?

- **MVS makes upgrades safe and staleness invisible.** Nothing tells you that an indirect dependency is three years old; `go list -m -u all` must be run deliberately, and most teams never do.
- **One eager dependency drags the graph forward.** A module requiring the newest `x/text` raises it for everyone, which is MVS working as designed and still a surprise when a minor upgrade changes behaviour you depended on.
- **A single compromised maintainer defeats everything here.** `go.sum` proves you got the same bytes as everybody else, including when those bytes are malicious. The transparency log makes a *targeted* attack detectable; it does nothing about a backdoor published to the world. The defences are social and procedural — fewer dependencies, pinned versions, review of upgrade diffs — not cryptographic.
- **`govulncheck`'s reachability analysis is static and therefore approximate.** Reflection, `plugin`, and interface dispatch it cannot resolve all push it toward over- or under-reporting, and it cannot see data flow at all: "reachable" is not "exploitable", and "not reachable" is not "safe".
- **Private modules complicate every mechanism**: `GOPRIVATE`, an internal proxy, and vendoring all interact, and getting one wrong usually fails closed (a broken build) but can fail open (a private path sent to a public proxy).
- **Reproducible dependency resolution is not a reproducible build.** Same versions, different toolchain or flags, different binary — which is Chapter 14.

## Experiment

The claims under test: *MVS selects the highest minimum rather than the newest; one altered `go.sum` hash fails the build with a security error; one grpc import brings 46 modules and 111 external packages; and two programs on the same vulnerable version get different `govulncheck` findings.*

```bash
cd projects
go run ./labs/06-go-production/deplab
```

Predict, then measure:

1. Add a direct import of `golang.org/x/text` to the MVS module and re-run `go mod tidy`. Predict the selected version, then explain the difference from the indirect case — this is the distinction the lab had to be rewritten for.
2. Run `go list -m -u all` on a project of your own and count how many dependencies have newer versions. Then run `go mod why -m` on the three oldest and decide which, if any, you would upgrade.
3. Delete `go.sum` and run `go mod download`. What is restored, from where, and what would have had to be true for that to be unsafe?
4. Run `govulncheck ./...` on the same module twice: once as written, and once after adding a call to a vulnerable function you already depend on. The dependency list is identical in both runs.
5. Run `go mod vendor` on the grpc module and measure the directory size. Then decide what that size buys you.
6. Build a binary, then run `govulncheck -mode=binary` on it and compare with the source-mode result. Where they differ, say which answer you would want during an incident.

## Exercises

1. **Design.** Write your team's dependency policy in one page: when direct dependencies are upgraded, when indirect ones are, what fails CI, who reviews a `go.sum` diff, and how an urgent vulnerability is handled out of band. Then say which part of it a tool can enforce.
2. **Code review.** What do you ask about, and why: a PR adding a dependency to format dates; `GOFLAGS=-mod=mod` in CI; a `go.sum` diff with one changed hash and no version change; `replace` directives pointing at a developer's local path; a vendored tree with uncommitted modifications.
3. **Estimation.** A service has 46 modules in its build list; a scanner files tickets at a rate of 1.5 per module per year, and 40% of flagged modules have no code in the binary. Estimate annual triage hours at 20 minutes a ticket, then recompute with reachability-based scanning. State the assumption that dominates.
4. **Debugging.** A build that worked yesterday fails today with a checksum mismatch for a version nobody changed. Give three possible causes in order of likelihood, the command that distinguishes them, and what you do if it is the worst one.
5. **Implementation.** Add to a project of yours: `go mod tidy` with a diff check in CI (fail if `go.mod`/`go.sum` change), `govulncheck` failing only on reachable findings, and a weekly job reporting `go list -m -u all`. Three small CI steps.
6. **Reasoning.** Explain why Go needs no lock file, what plays the role one would have played, and what you lose by not having one.

## Common misconceptions

- **"`go.sum` is Go's lock file."** It is a verification database. **MVS** is what makes builds reproducible; `go.sum` answers whether the bytes are the ones everyone else got, and fails the build when they are not.
- **"MVS picks the newest compatible version."** It picks the **highest minimum anyone requires** — measured, v0.40.0 while v0.42.0 existed.
- **"`go get -u ./...` keeps us current and safe."** It raises every requirement at once, which is the opposite of being able to explain why each version is what it is, and makes a bisect impossible when something breaks.
- **"A vulnerable version in `go.mod` means we are vulnerable."** Measured: two programs on the identical version got 1 and 3 findings. Reachability is the question, and it surprises in both directions.
- **"If `govulncheck` says we are not affected, we are done."** It is a statement about today's call graph; one new call can make a dormant vulnerability live with no dependency change.
- **"Vendoring makes the build more secure."** It makes it more *available* and more auditable. `go.sum` already provides the integrity guarantee.
- **"Fewer dependencies is an aesthetic preference."** Each module in the build list is a version to upgrade, a hash to verify, a maintainer to trust and a ticket to triage — 46 of them from one import.

## Interview perspective

This topic rewards precision about mechanism. The highest-signal answer is being able to say what MVS does — the maximum of the minimums, so builds are reproducible without a lock file — and then that `go.sum` is a verification database rather than the thing providing reproducibility. Most candidates conflate them. Distinguishing the build list from the compiled set, and knowing `go mod why -m` as the first command when a scanner files a ticket, demonstrates having done the triage. The strongest supply-chain point is that reachability-based scanning is what makes the output actionable, with the honest caveat that static reachability is neither "exploitable" nor, in the negative, "safe". Expect "how do you keep dependencies up to date" — where an upgrade *policy* with a reviewable rationale beats naming a bot — and "what would you do if a dependency's maintainer was compromised", where the useful answer admits that `go.sum` does not help and talks about dependency count, pinning, and reading upgrade diffs.

## Solution to the prediction

(1) **v0.40.0**, while v0.42.0 exists: the maximum of the minimums required anywhere in the graph. It is not a lock-file question because MVS makes the `go.mod` graph itself fully determine the answer — nothing floats, so there is nothing to lock.

(2) It **fails**, with `SECURITY ERROR` and both hashes printed. No warning, no re-download.

(3) **46 modules** in the build list; **311 packages** compiled, of which **111** are outside the standard library.

(4) **1 finding for the `language.Parse` program and 3 for the `cases.Upper` one** — the opposite of the intuition that the second is "not using the vulnerable part". Same module version; different call graph; different answer.

## Summary

- MVS selects the highest minimum version anyone requires, never the newest — measured, v0.40.0 with v0.42.0 available. That is what makes Go builds reproducible without a lock file, and it makes every upgrade an explicit edit.
- A newly added *direct* import resolves to the latest release; indirect versions are decided by MVS. The two are often confused.
- `go.sum` verifies bytes and fails the build on a mismatch; it neither selects versions nor pins them. Commit it, review its diffs as security events, and keep CI at `-mod=readonly`.
- Vendoring buys availability and auditability, not integrity, and a proxy you control covers most of the first.
- One import brought 46 modules into the build list and compiled 111 external packages: exposure, and what you run, are different numbers, and `go mod why -m` explains any entry in three lines.
- `govulncheck` analyses the call graph: two programs on the identical vulnerable version got 1 and 3 findings. Fail CI on reachable findings only, run it on every build, and remember that static reachability is approximate in both directions.
- `go get -u ./...` is not a policy. Be able to say why every version in `go.mod` is the version it is.

## Further reading

- [Go Modules Reference — minimal version selection, `go.sum`, and the checksum database](https://go.dev/ref/mod#minimal-version-selection) — Go team (docs). The specification for everything in this chapter, including the pruning rules for `go 1.17+` modules.
- [Go Modules: v2 and Beyond](https://go.dev/blog/v2-go-modules) and [Keeping Your Modules Compatible](https://go.dev/blog/module-compatibility) — Go blog (blog). The consumer-side counterpart to Chapter 3's compatibility table.
- [`govulncheck` documentation and the Go vulnerability database](https://go.dev/doc/security/vuln/) — Go team (docs). What reachability analysis does, what `-mode=binary` answers, and the data model behind a GO-ID.
- [Transparent Logs for Skeptical Clients](https://research.swtch.com/tlog) — Russ Cox (blog). How `sum.golang.org` can be trusted without trusting it, which is the reasoning behind the whole checksum design.
