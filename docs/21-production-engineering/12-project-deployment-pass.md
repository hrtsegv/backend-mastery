---
title: "Project: Deployment pass"
sidebar_label: "Project: Deployment pass"
description: "Your flag service and your replicated store get images, a small cluster, a change of format, a schema change on 20 million rows under load, and a canary that you write yourself. Then you build ten bad releases and see which of them get through."
---

# Project: Deployment pass

**Module:** 21 · Production Engineering · **Level:** 3 · **Builds on:** P2.1 (`flagsvc`) and P3.1 (`replkv`), as far as you've built them · **Code:** in the projects themselves, plus one `DEPLOY.md` for each, and a small program `canary`

Like the [reliability pass](../17-reliability/13-project-reliability-pass.md) and the [hardening pass](../19-security/14-project-hardening-pass.md), this project has no number, because it creates no new system. If you've built only one of the two, take that one. Sections that don't fit it are marked.

## Why are we building this?

Your flag service has tests, limits, alarms and an audit log. And it exists in exactly one version. You've never had two of them running at the same time, though that's the normal state during every release. You've never taken one back while the new one had already written data.

Many people learn this in production, in the worst hour. Here, you learn it on your own computer, with a load that counts every failed request.

**The goal of the pass is a zero:** a release, a change of format, a schema change and a way back, together, under load, without a single failed request. And then ten bad releases that try to get past you.

## What concepts does it teach?

- **Two versions at once as the normal case**, for requests, stored data, and messages between nodes
- **Order as a tool:** first everybody can read it, then somebody writes it
- **Stopping as a function with a test**, like any other
- **Deciding by comparison** instead of looking at a graph
- **The way back as part of the plan**, tried after every step

## What are we deliberately NOT implementing?

- **No deployment platform.** No Argo, no Flux, no Helm. You write YAML by hand and one small program, so that you know later what these tools do for you.
- **No real cloud, and no second machine.** One Kubernetes in a container is enough.
- **No own image registry, no signatures.** [Module 19](../19-security/12-supply-chain.md) has described them. Write down where they would go.
- **No second region.** [Chapter 10](./10-several-regions.md) has the drill for it, on paper.

## What assumptions are we making?

- Everything runs on one computer. So the network is too good, and a "machine" is a container. Name that in the report.
- The projects' tests are green, including `-race`, and the metrics from the [instrumentation pass](../15-observability/11-project-instrumentation-pass.md) exist. The canary needs at least: requests and errors by version, and a latency histogram.
- The load is your own: a program that sends `POST` and `GET` at a fixed rate and writes down *every* failed request with its time.

## What would break at larger scale?

- **You release alone.** With ten teams, releases meet each other, and "what changed?" becomes a question of its own.
- **Your canary compares two groups with a few thousand requests.** A service with ten requests per minute never gets there. It needs a synthetic user, or patience.
- **20 million rows fit into your page cache.** With two billion, the same steps take days, and other people's changes come in between.
- **Your store has three nodes.** With 300 groups of three, the order "followers first, leader last" becomes a program with a queue.

## How could we evolve it?

- The [capstone](../00-orientation/05-capstone.md) needs all of this for several brokers, including a [change of its format](../22-advanced-projects/22-sluice-upgrades.md) without a pause.
- The [API gateway in Module 22](../22-advanced-projects/07-project-api-gateway.md) can take over the distribution "5% to the new one".
- The ten bad releases become a test of the pipeline itself: once a month, one of them is sent on its way.

---

## Specification

### 1. The review

Let `readylab` ask your service its questions ([Chapter 1](./01-production-readiness.md#your-flag-service)), and add the four checks for P2.1. Write down beforehand how many will fail.

### 2. The image

- One image per project, at most 30 MB, not running as root, with no secret in any layer. Search for it, as in [Chapter 8](./08-secrets-and-certificates.md#while-the-image-is-being-built).
- The version is in the program (`/version`, and as a label in the metrics). It's the commit, not a number that somebody types in.
- **One image for all environments.** What's different comes from outside.

### 3. Stopping

With Docker Compose: two instances, a database, a proxy in front. Then in Kubernetes, with four. In both, 100 requests per second while each instance is replaced three times. **Failed requests: 0.**

For P3.1, stopping has one more step: a leader that ends hands over first. Measure how long writes are refused, with and without the handover.

### 4. A change of format

| Project | Change |
|---|---|
| P2.1 | `Percent` (0 to 100) becomes `Parts` (0 to 10,000), because somebody needs half a percent. The clients keep their file on the disk, so an *old* client may read a file that a *new* one has written |
| P3.1 | a new kind of entry in the log: "delete all keys with this prefix". An old follower doesn't know it. It must stop there, and never skip it |

Plan both with the [two releases from Chapter 3](./03-compatibility.md#two-releases-instead-of-one). For P3.1, the second release needs a switch that only turns on when *all* nodes have said that they can read the new entry.

### 5. A schema change

Generate a table with 20 million rows: which user has seen which flag, with which variant, and when. The flag is stored as a text. In the end, it's supposed to be a number that points to the table of flags. Work through [the complete plan](./04-online-migrations.md#the-complete-plan), with 200 writes and 200 reads per second at the same time.

### 6. The canary

A program with at most 200 lines. It gets the addresses of the old and the new instances and a way to distribute the traffic. Then:

1. It gives the new version 5%, then 25%, then 100%.
2. It compares the share of errors and the latency of *new against old, in the same time window*, and also old against yesterday ([Chapter 2](./02-deployment-strategies.md#compared-with-what)).
3. It decides: on, wait, or back. If it can't decide because it has too little data, it says so.
4. If it's stopped and started again, it continues ([Chapter 10](./10-several-regions.md#a-runbook-that-you-can-start-twice)).

### 7. Ten bad releases

Build each as a variant of your program (a build tag or an environment variable is enough), and send it on its way. **Write down beforehand who will notice it, and after how many failed requests.**

| No. | The release |
|---:|---|
| 1 | ends right after its start |
| 2 | starts, but is never ready |
| 3 | says it's ready, and dies after 20 seconds |
| 4 | gives an error for 2% of all requests |
| 5 | gives an error for *one* customer, always |
| 6 | is right, but takes three times as long for one route |
| 7 | loses 1 MB of memory per second |
| 8 | writes the new format immediately, without the first release |
| 9 | has a valid configuration with a wrong value |
| 10 | doesn't end when it's asked to |

### Guarantees

| Guarantee | Verified by |
|---|---|
| A release of a good version costs no request | section 3, 12 replacements, 0 errors |
| Old and new understand each other | the N−1 test with a proxy that throws dice, 200 customers, in both directions |
| Every step of the schema change has a way back | after each step: back, forward again, compare all rows |
| No statement waits longer than 2 seconds for a lock | `lock_timeout`, and the log of the load |
| A bad release reaches at most 5% of the requests | section 7, or a sentence in the report on why not |
| The canary doesn't stop a good release | 20 releases without a change: at most one is stopped |

The last line is easily forgotten. A canary that cries wolf is switched off after two weeks.

## Design

### Where does the version live?

In the program, in the metrics, in the log lines, and in the data. The last one is unusual, and it helps: if each row says which version has written it, you can find and repair everything that a bad release has left behind.

### Who distributes the traffic?

With four instances in Kubernetes, one new instance gets 25%, and not 5%. For smaller steps, you need something that knows weights: your own proxy with `httputil.ReverseProxy` is 30 lines. Decide by request or by customer? By request, a customer jumps back and forth between two versions, which is the harder test. By customer, fault no. 5 is found or missed by chance. Write down your choice, and why.

### The report

```markdown
# <Project>: how does a change get into production, and out again?

| Change | Steps | Way back until | Failed requests | Duration |
|---|---|---|---:|---:|

## Ten bad releases
| No. | Predicted: who, after how many | Really | What we changed |

## What can't be taken back, and from which moment on
```

## Build guide

### Milestone 1: the review and the image

Sections 1 and 2. Repair what the review finds, but let the list stand.

### Milestone 2: the zero

First the load program. Test it: kill an instance with `kill -9`, and see whether the load reports the failures. A counter that always shows 0 is worth nothing.

> **Hint:** Go's HTTP client repeats a failed `GET` by itself. Use `POST`, or you measure the politeness of the client.

### Milestone 3: the cluster

`projects/labs/21-production-engineering/internal/cluster` starts a small Kubernetes in one container. Copy it. Probes, `minReadySeconds`, a grace period, `preStop`, a disruption budget: write each value with a comment that says *why this number*.

> **Hint:** your image has to get into the cluster without a registry. `k3slab` shows how.

### Milestone 4: the format

The N−1 test first, against the *wrong* way: the new version writes the new format at once. It has to fail. Then the right way in two releases.

### Milestone 5: the 20 million

Generate, plan, carry out. Write down for each step: which lock, how long, how do I get back?

> **Hint:** keep `pg_stat_activity` open in a second window and watch who's waiting for whom. You'll need this view in a real migration.

### Milestone 6: the canary, and the ten

First the good release, twenty times. Only when that's quiet, the bad ones. **At least two of your ten predictions must turn out wrong.** If all are right, your releases were too harmless: make no. 4 a fault of 0.2%, or let no. 7 lose memory ten times more slowly.

### Milestone 7: the evening

Everything at once: load, a release with the new format, step 4 of the schema change is still running, and then you want to go back. Do you know what's allowed now? Write the page from [Chapter 7](./07-rollbacks.md#the-page-for-the-way-back) *before* you try it.

## Testing

- The N−1 test and the stop test run in CI, with every change. The old version is the one that was released last, and not the previous commit.
- After each schema step, a comparison over all rows, not over a sample.
- `up → down → up` for each migration file, on a copy with data.
- The canary's decision is a pure function (numbers in, decision out) with a table of cases. Include "no data" and "the old version is broken as well".

## Measurement

Name the machine and the toolchain.

| What | Number |
|---|---|
| Failed requests per release, 12 replacements | |
| Duration of a release, and of a way back | |
| Longest wait for a lock, for each step of the schema change | |
| p99 of the load during the filling, and without it | |
| Failed requests until the canary goes back, for releases 3 to 10 | |
| Good releases that it stopped, out of 20 | |

## Definition of done

- [ ] The review from Chapter 1 has no open question, or a sentence for each one
- [ ] An image without root, without secrets, with its version in it
- [ ] 0 failed requests in 12 replacements, in Compose and in Kubernetes
- [ ] A change of format in two releases, with a test that fails if you skip the first one
- [ ] A schema change on 20 million rows under load, with a tested way back after each step
- [ ] A canary that decides by itself, and doesn't stop 19 of 20 good releases
- [ ] Ten bad releases, with a prediction *before* each one, and at least two surprises
- [ ] `DEPLOY.md` for each project: somebody else can carry out a release with it, and take it back

## Reflection

1. Which of the ten got through, and what would have caught it? Is it worth building?
2. At which moment in the schema change could you no longer go back? Could you have moved this moment?
3. Which value in your YAML can't you justify even now?
4. How many minutes pass from your last commit until the change serves all users? Which part of that is waiting without a reason?

## Interview perspective

This project gives you the answer to "tell me about a deployment that went wrong", and it's better than most: you know ten. Tell one of those that got through. Say what you'd predicted, what happened, and what you changed. And if somebody asks how you release without downtime, you don't have to list tools. You can say which request fails if a line is missing.

## Further reading

- [Analysis in Argo Rollouts](https://argo-rollouts.readthedocs.io/en/stable/features/analysis/) (type: documentation). What a finished program offers. Read it *after* milestone 6, and look for what yours can't do: for example, the result "inconclusive".
- [Pod lifecycle: termination](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/) — Kubernetes (type: documentation). Keep it open during milestone 3.
- [Upgrading etcd](https://etcd.io/docs/v3.6/upgrades/upgrade_3_6/) (type: documentation). A real store with three nodes, replaced one by one, with a common version that only rises when all nodes are ready.
