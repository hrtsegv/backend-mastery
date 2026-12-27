---
title: "21 · Production Engineering"
description: Getting changes into production safely, and getting them back out — readiness, deployment strategies, compatibility, online migrations, flags and configuration, graceful shutdown, rollbacks, secrets, capacity and cost, several regions, and a team that can keep it up.
---

# 21 · Production Engineering

<span class="status status--draft">draft</span> · Stage 6 · Size M · Prerequisites: [06](../06-go-production/index.md), [08](../08-databases/index.md), [17](../17-reliability/index.md); recommended: [10](../10-scalability/index.md), [18](../18-testing/index.md), [19](../19-security/index.md)

## Why this module exists

Two versions of a program are both correct, and together they charge a customer twice. A migration follows the usual recipe, and three of 800,000 orders are wrong. An update is withdrawn after 78 minutes, and 8.5 million computers stay down. A network becomes slow, and the autoscaler takes away the servers. A canary says "passed" *because* the new version hurts the old one.

Most outages begin with a change. Not because people work badly, but because a change has a property that no test on your computer shows: **for a while, old and new exist at the same time.** Two versions of the program, two forms of the data, two passwords, two regions. Nearly everything in this module is about this time in between: how long it lasts, who notices something, and whether there's a way back out of it.

The modules before were about building things that work. This one is about changing them while they're working. It ends with the team that does it, because a system that only survives as long as nobody goes on holiday isn't finished.

## You should be able to

- Review a service before its launch with questions that a program can check, and say what no program can.
- Choose between eight ways of bringing out a version, and calculate how large and how long a canary has to be before its silence means something.
- Change a message, a row or a file in two releases, so that old and new versions can work next to each other, and prove it with an N−1 test.
- Carry out a schema change on a large table without a pause, and name for each step what has to be true before it and how you get back.
- Bring out configuration as carefully as code, and find the switches that nobody has ever tried.
- Draw what happens in the seconds after SIGTERM, from the load balancer to the connection pool, and stop with 0 failed requests.
- Say at each moment what can still be taken back, and turn "irreversible" into "later".
- Change a database password and a certificate under load, and keep secrets out of images.
- Choose signals and limits for an autoscaler, and estimate a bill at ten times the load, line by line.
- Find out where data and backups really are, calculate the reserve for a region, and write a runbook that can be started twice.
- Recognize when a team can no longer free itself from repeated work, and choose what to automate first.

## Chapters

1. [Eighteen warnings, and six people got through](./01-production-readiness.md) — "is there …?" against "show me"; 16 questions that a program asks your service.
2. [8.5 million computers in 78 minutes](./02-deployment-strategies.md) — eight ways, six faults; canaries, and what Kubernetes does of this.
3. [The customer paid twice, and both versions were right](./03-compatibility.md) — eight changes, two releases, the test with a proxy that throws dice.
4. [A perfect migration, and three wrong orders](./04-online-migrations.md) — seven ways on a real PostgreSQL, and the complete plan.
5. [The file was twice as long as usual](./05-flags-and-configuration.md) — twelve wrong files, six checks; flags that nobody has tried.
6. [The shop closed before the sign was turned around](./06-graceful-shutdown.md) — two clocks, six ways to stop, a budget of seconds.
7. [883 sites were deleted in 23 minutes, and it took two weeks to get them back](./07-rollbacks.md) — every way back at every moment.
8. [A date had passed, and 32 million phones were offline](./08-secrets-and-certificates.md) — certificates, a new password under load, tokens in images.
9. [The network was slow, so the autoscaler took away the servers](./09-capacity-and-cost.md) — what a signal is blind to, 600 servers at once, the bill at ten times the load.
10. [The backup was "physically isolated", in the building that burned down](./10-several-regions.md) — where is it really, a customer who doesn't exist, a runbook that you can start twice.
11. [There was no time to automate, because everything was done by hand](./11-operational-maturity.md) — the line, small releases, who owns what.
12. [Project: Deployment pass](./12-project-deployment-pass.md)
13. [Checkpoint](./13-checkpoint.md) — a canary that said yes, a schema change planned completely, ten mistakes in a deployment, calculations, and a freeze.

Good places for a break are after Chapter 4 and after Chapter 7. Chapters 1 to 4 bring a change in, 5 to 7 are about switching, stopping and going back, and 8 to 11 about everything that changes while nobody has released anything.

If you only have one evening, read Chapters 3 and 7. They belong together.

## Experiments

Commands and running times are in `projects/labs/21-production-engineering/README.md`. Those with (Docker) start a real PostgreSQL or a real Kubernetes in a container and remove it at the end.

| Experiment | What it shows |
|---|---|
| `readylab` | 16 questions to a running service, also to yours |
| `rolloutlab` | Eight ways to bring out a version, against six kinds of faults |
| `k3slab` | A real Kubernetes: a version that dies, stopping under load, a changed setting (Docker) |
| `mixlab` | Eight harmless changes, with old and new versions at the same time |
| `miglab` | Seven ways to move a column under load, the complete plan, and what a statement locks (Docker) |
| `pushlab` | Twelve wrong files against six checks; flags in combination |
| `undolab` | Four plans, and every way back at every moment (Docker) |
| `rotatelab` | A new password in five ways, tokens in images, certificates over the year (Docker) |
| `scalelab` | Five rules for an autoscaler in six situations, 600 new servers, the bill |
| `regionlab` | What survives a loss, the price of a reserve, where data goes, a move with failing commands |
| `toillab` | Repeated work over two years, twelve tasks, on-call turns, sizes of releases |
| `wronglab` | Both large tasks of the checkpoint (Docker). **Gives the solutions away** |

The measured numbers come from Go 1.26.6, PostgreSQL 18.7 and Kubernetes 1.37.4 (k3s) on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 8 cores and 14 GB of memory, **on battery**. With mains power, the times get shorter. Which way loses requests and which doesn't stays the same.

## Projects

- [**Deployment pass**](./12-project-deployment-pass.md): `flagsvc` (P2.1) and `replkv` (P3.1) get images, a small cluster, a change of format, a schema change on 20 million rows, and a canary that you write yourself. Then ten bad releases try to get past it.
- The capstone in [Module 22](../22-advanced-projects/index.md) needs the same for several brokers, with a protocol that changes without a pause.

## Source expedition

- **The kubelet**, [`killContainer`](https://github.com/kubernetes/kubernetes/blob/v1.37.4/pkg/kubelet/kuberuntime/kuberuntime_container.go#L864): when does the grace period begin, and what's left of it after `preStop`?
- **The autoscaler**, [`GetResourceReplicas`](https://github.com/kubernetes/kubernetes/blob/v1.37.4/pkg/controller/podautoscaler/replica_calculator.go#L80): what does it assume about instances that have no numbers yet, once when growing, and once when shrinking? Why is that the careful choice?
- **A checker for migrations**, [Squawk's rules](https://github.com/sbdchd/squawk/tree/master/crates/squawk_linter/src/rules): choose three, and find out with `miglab -check` whether PostgreSQL 18 still behaves like that.

The question for all three: *at which moment is a decision made, and what does the program not know at this moment?*

## Interview perspective

"How do you deploy without downtime?", "How do you change a schema on a huge table?" and "How do you roll back?" are asked to find out who has operated something and who has only built it. Weak answers name a tool or a color. Strong ones talk about the time in between: which versions run at the same time, who can read what the other one writes, and until when you can go back. Each chapter has a paragraph on what such an answer sounds like.

## Checkpoint

The [checkpoint](./13-checkpoint.md) takes about 180 minutes. You judge eight statements, work through a release that passed every check, plan a change from one phone number to several, find ten mistakes in a deployment, calculate four numbers, and answer the wish for a freeze in December. Solutions are collapsed. Write down your own first.
