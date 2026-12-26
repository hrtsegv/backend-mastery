---
title: "We never changed the version, and got different code"
sidebar_label: Supply chain
description: "Whose code runs, when, and with which rights? Eight Go commands and two npm commands with a foreign library, measured. Four ways to pin a version, and which of them notices that somebody has exchanged it. 64 modules in this course's labs, 58 packages that can use the network."
---

# We never changed the version, and got different code

*This story is constructed, but something like it has happened. The numbers are measured below.*

The pipeline has a step `uses: some/changed-files@v35`. It's been there for two years. Nobody has touched the file. On a Friday in March, this step prints all of the pipeline's secrets into the log, readable for everybody, because the project is public.

`v35` was a *tag*. Somebody had stolen a token of the project, and moved this tag, along with nearly all the others, to a new commit. In 2025, that's what happened to `tj-actions/changed-files`, which more than 23,000 repositories used (CVE-2025-30066).

A version number is a name. And a name can be given to something else.

:::tip[Predict first]
A module of yours uses a foreign library. It has an `init` function, a test, and a `//go:generate` line. Which of these commands run code of the library: `go get`, `go mod download`, `go vet`, `go build`, `go generate ./...`, `go test ./...`, `go run`? And what about `npm install`? Second: version 1.0.0 is exchanged after the fact, under the same number. Who notices?
:::

## Whose code runs, and when?

`chainlab` writes a small library that leaves a mark when something of it runs, and calls the commands with it:

| Command | What of the library runs |
|---|---|
| `go get`, `go mod download` | nothing |
| `go vet ./...`, `go build ./...` | nothing |
| `go generate ./...` | nothing (only your own lines) |
| `go test ./...` | `init` |
| `go test left.example/pad` | `init` and its test |
| `go run .` | `init` |
| `npm install` | **`postinstall`**, a script of its own |
| `npm ci --ignore-scripts` | nothing |

**In Go, fetching and building is not running [Guaranteed as a goal of the toolchain].** Whoever fixes a bug in a branch and runs `go build` hasn't run any foreign code yet. That's not a matter of course. With npm, and with many Python packages, installing is enough.

But then come the tests, and `init` runs before your first line, even if you never call a function of the library. **A library doesn't have to be used. It's enough that it's imported.**

And where do the tests run? On your laptop, with your cloud login, and in the pipeline, with the right to deploy.

### And what may it do?

Everything. There's no wall in a Go program between your code and that of others. A library for formatting numbers may open files, read environment variables, send requests. Here's what the libraries in this course's labs import:

| Program | Modules | Packages | Network | Files, env (`os`) | `unsafe` |
|---|---:|---:|---:|---:|---:|
| `tokenlab` (one JWT library) | 1 | 1 | 0 | 0 | 0 |
| `rlslab` (pgx) | 6 | 30 | 3 | 3 | 0 |
| All labs together | 64 | 372 | 58 | 52 | 50 |

The first row is a good argument for `golang-jwt`: one package, no network, no files. That's something you can look at *before* you choose a library.

The last row is a normal Go project. 64 modules, written by people you don't know. You trust each of their laptops. The question isn't "do we trust this company?", but "what happens to us if *one* of the 64 is taken over?".

## Four ways to pin a version

Version 1.0.0 is exchanged after the fact. Who notices?

| Pinned by | What happens |
|---|---|
| Go, with the `go.sum` from before | `SECURITY ERROR`: checksum mismatch |
| Go, without `go.sum` and checksum database | nobody notices, the new code is built |
| A CI step by tag: `action@v1` | nobody notices, the new code runs |
| A CI step by commit: `action@0c3a333…` | still the old code |

The rule is simple: **a name can be moved, a checksum can't.** The commit in Git, the `sha256:…` of an image and the lines in `go.sum` are checksums. Tags, `latest`, `^1.2.0` and branches are names.

`go.sum` protects from the second time on. For the first time, Go asks the public *checksum database*, a log that can only grow and whose content everybody can check ([Module 6](../06-go-production/13-dependencies-and-supply-chain.md)). It guarantees that you get the same thing as everybody else. It doesn't guarantee that this is *good*.

For the pipeline, that means:

```yaml
permissions:
  contents: read          # the default for all steps
jobs:
  test:
    steps:
      - uses: actions/checkout@<40-digit commit> # v5.0.0
  deploy:
    needs: test
    permissions:
      contents: read
      id-token: write     # the identity of the pipeline, no stored key
```

Commits instead of tags, with the version as a comment (Dependabot and Renovate understand this and update both). Few rights, and those only in the step that needs them. And never run foreign code in a job that has secrets: a pull request from a fork *is* foreign code, including its tests. `pull_request_target` runs with your secrets, and checking out the fork's code there is one of the best-known holes.

## The five ways in

| Way | Example | What helps |
|---|---|---|
| The maintainer's account is taken over | tags moved, new versions published | pin by checksum; **wait** before updating |
| The maintainer *is* the attacker | xz, 2024 | hardly anything automatic |
| A name that looks similar | `lodahs`, or a name that an AI made up | look before adding; a list of allowed ones |
| An internal name exists publicly | `shop-utils` on npm | reserve the name; `GOPRIVATE`; one source per name |
| The build machine | something is added while building | build in a clean place; signed origin |

**xz** is worth reading about. For two years, somebody helped out in a small compression library, friendly and competent, until they were allowed to publish. Then a backdoor was in the release archive, *not in the Git repository*, and it aimed at the SSH server. It was noticed by a developer who wondered why his logins took half a second longer. No scanner would have found it. What follows from this: build from the source, not from a prepared archive. And few dependencies.

**Waiting is the cheapest protection.** Most of the taken-over versions are discovered within hours or days. If your update bot only suggests versions that are at least a week old, then others find them for you. The exception: a repair for a hole that's already being used.

## What do you do with a new dependency?

Go has a proverb: a little copying is better than a little dependency. Before adding one, five questions, ten minutes:

1. Do I need *it*, or 30 lines of it?
2. What does it bring along? (`go mod graph`, and the table above)
3. Who maintains it, how many are they, when was the last release?
4. What does it touch? A date parser with `net/http` is a question.
5. How do I get rid of it again? Is it in one file, or in all of them?

And for those that you have, **`govulncheck`**: it looks for whether your code *reaches* a known hole, not only whether the module is in the list ([Module 6](../06-go-production/13-dependencies-and-supply-chain.md)). That's the difference between three findings and 80, of which nobody reads the last 77.

## Papers: SBOM, signature, provenance

Three words that are often mixed up:

| | Says | Good for |
|---|---|---|
| **SBOM** | this is what's in it | "are we affected?" in minutes, for *all* services |
| **Signature** | we've made this | that nobody has exchanged it on the way |
| **Provenance** (SLSA) | made *from this commit, by this pipeline* | that nobody has built it on a laptop |

A signature with a key that's in the pipeline is of little use if the pipeline is taken over: it signs whatever it's given. That's why *provenance* is signed by the build platform and not by your steps. SLSA calls this levels: L1, there's a paper; L2, signed by a hosted platform; L3, the steps of a build can't get at the key.

And **checking is the part that counts.** A signature that nobody checks when starting is decoration. In Kubernetes, that's an admission rule: only images from our pipeline, from the main branch, are started.

In Go, you have a small SBOM for free: `go version -m ./binary` shows all modules with checksums and the commit. So the question "which of our programs contains x/crypto before 0.31?" is a loop over all images.

You've seen reproducible builds in [Module 6](../06-go-production/14-build-and-release.md). Here's what they're for: if two independent machines produce the same bytes, then both would have to be taken over.

## If it happens anyway

A library in your production was malicious for six hours. It runs with everything your service may do. What have you prepared, so that this isn't the end?

- **Outgoing connections only to known targets.** The library may read, but can't send. In the model of [Chapter 1](./01-threat-models.md), this is the control that cuts the way of the bad library.
- **The service has few rights**, and short-lived ones.
- **You know in minutes where it's installed.** That's the SBOM.
- **You can build and roll out within an hour**, without the internet if necessary: a module proxy of your own keeps what others delete.

## What breaks this design?

- **Pinned, and never updated.** Two years later, a repair is urgent, and there are 14 major versions in between. Pin *and* update, in small steps, by machine.
- **The pin in the pin.** Your action is pinned by commit. It loads another one inside, by tag. The attack on `tj-actions` probably began in exactly this way, with an action in the background.
- **The base image.** `FROM golang:1.26` is a name. So is everything that `apt-get install` fetches after it.
- **The tools.** The linter from `curl … | sh` in the pipeline has the same rights as your code. In Go, tools can be in `go.mod` since 1.24 (`go get -tool`), with a checksum.
- **The laptop.** All of this protects the pipeline. Your editor's extensions run with your rights as well.

## Experiment

```bash
cd projects/labs
go run ./19-security/chainlab     # about 5 seconds, needs git
```

1. Add a file with `import "C"` and a `#cgo` line to the library. Does something run while building now? What does the Go project do so that nothing does? (Look for the list of allowed flags.)
2. Look at your own project: `go version -m` on a binary, then the table from the second section. Which module surprises you?
3. Look for a CI file of a public project that you use. How many of its steps are pinned by commit? With which rights do they run?

## Exercises

1. **Calculation.** 64 modules, each with a chance of 0.1% per year to be taken over. How likely is it that it happens to at least one in five years? What does the number become with 1,400 packages, as in an average JavaScript project?
2. **Incident.** 09:00: a library that you use was malicious in version 2.3.1, published yesterday at 15:00. Write down the questions that you need answered by 10:00, in order, and where you get each answer.
3. **Decision.** A colleague wants to add a library for exponential backoff (one function, 200 lines, three dependencies of its own). Yes or no? Write the answer for the pull request, in a friendly way.
4. **Design.** The pipeline of a public Go project: tests for pull requests by strangers, releases by you. Which jobs are there, which rights and secrets does each have, and what separates them?

## Common misconceptions

- **"We use a fixed version."** A fixed *name*. Is there a checksum?
- **"It has 40,000 stars."** So did others. Stars don't review anything.
- **"The scanner is green."** It knows what's *known*. xz was green everywhere.
- **"We don't have many dependencies, only twelve."** That's the direct ones.

## Interview perspective

The question comes as "how do you deal with dependencies?" or "how does your pipeline work?". Weak: "Dependabot and a scanner". Strong: "everything is pinned by checksum, updates come in small steps with a week's delay, tests of strangers run without secrets, the deployment identifies itself without a stored key, and the service can only call known targets." If they ask for an example, tell the one with the moved tag. It explains the difference between a name and a checksum in one minute.

## Solution to the prediction

Only `go test` and `go run` run code of the library, its `init`. `go get`, `go mod download`, `go vet`, `go build` and `go generate` don't. `npm install` does. The exchange is only noticed by whoever has a **checksum**: `go.sum`, or the commit in the CI step. By tag, nobody notices.

## Summary

Every dependency runs with the rights of your program, on laptops, in the pipeline and in production. Go doesn't run foreign code while fetching and building, but does in the first test. Pin by checksum, never by name, and update in small steps with some delay. Separate jobs with foreign code from jobs with secrets. Signatures and SBOMs help if somebody checks them. And plan for the day on which it happens anyway: few rights, known targets, a quick answer to "where is it installed?".

## Further reading

- [How Go Mitigates Supply Chain Attacks](https://go.dev/blog/supply-chain) — Filippo Valsorda (type: article). Why building isn't running, and what `go.sum` guarantees.
- [Security Alert: tj-actions/changed-files](https://www.stepsecurity.io/blog/harden-runner-detection-tj-actions-changed-files-action-is-compromised) — StepSecurity (type: incident report).
- [The xz attack: timeline](https://research.swtch.com/xz-timeline) — Russ Cox (type: article). Two years, mail by mail.
- [SLSA: levels](https://slsa.dev/spec/v1.1/levels) (type: specification). What each level protects against, and what it doesn't.
