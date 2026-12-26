---
title: "Two gateways, two databases, one login"
sidebar_label: Failure domains
description: "A shop with everything in two copies, and four parts that take down both at once. A small program that finds them in a list of dependencies, why the third copy brings nothing, how changes spread around the world in seconds, and a system that can't be switched on any more."
---

# Two gateways, two databases, one login

*This story is constructed. The program that finds the fault is real, and so are the four incidents further down.*

The design document of the shop looks good. Two gateways, two order services, two databases, each in a zone of its own. "No single point of failure", it says on the second page.

On a Thursday, the login service fails, and after a few minutes, both databases are gone. They hadn't been touched. Their disks are encrypted, the key comes from the key service, and the key service checks who's asking. With the login.

:::tip[Predict first]
One copy of a service is available 99.9% of the time, so it's down for 526 minutes per year. With two independent copies, it would be 32 seconds. Now assume that 10% of the failures hit both copies at once. How many minutes are left with two copies? And with four?
:::

## Copies are worth as much as their independence

The calculation from the prediction, for several shares of common failures:

| Copies, 99.9% each | 0% common | 1% | 5% | **10%** | 30% |
|---|---:|---:|---:|---:|---:|
| 1 | 526 min | 526 min | 526 min | 526 min | 526 min |
| 2 | 32 s | 6 min | 27 min | **53 min** | 158 min |
| 3 | 0.03 s | 5 min | 26 min | **53 min** | 158 min |
| 4 | – | 5 min | 26 min | **53 min** | 158 min |

(Downtime per year. **[Approximation]**: a failure is either common to all or independent.)

The first column is the one in the design document. The others are reality, and there the second copy brings a lot, and **the third brings nothing**. What's left is the common part. From there on, every euro is better spent on making the copies *more different* than on more copies.

A **failure domain** is a set of things that fail together for the same reason. Machines in a rack, racks in a zone: everybody knows these. The more expensive ones aren't in the picture:

| Domain | Takes down together |
|---|---|
| Power, network, building | a rack, a zone |
| **The same version** | all servers that have received the release |
| **The same setting** | everything that reads it, often worldwide |
| **The same dependency** | everybody who needs it: login, DNS, keys, time |
| **The same calendar date** | all certificates that were created on the same day |
| **The same limit** | everything in one cloud account, one quota, one connection limit |
| **The same person** | everything for which this account has write access |

[Module 12](../12-replication-and-consistency/01-why-replicate.md#durable-on-paper) showed this for lost disks. Here it's about whole systems.

## Finding what isn't in the picture

`fatelab` reads a text file. One line for each part, with what it needs: `a|b` means that one of them is enough, `~a` is nice to have, `^a` is only needed to start.

```text
gateway-1:     zone-1, certificate, orders-1|orders-2
orders-1:      zone-1, db-1|db-2, login, ^config, ~reviews
db-1:          zone-1, keys, ^config
login:         sessions-1|sessions-2, ^config
keys:          login               # the key service checks who's asking
```

The program then switches off each part once, and follows what falls over. For the shop with its 23 parts:

| Fails | Takes with it | Among them |
|---|---:|---|
| the cloud account | 22 | everything |
| **login** | **14** | both databases, both gateways, **alerts, deployment, status page** |
| keys | 12 | both databases, backup, alerts, deployment |
| DNS | 9 | both gateways, certificate, alerts, status page |
| zone 1 | 6 | one of each, and the backup |

A whole zone takes 6 parts with it, and the shop continues. The small login service, which nobody had drawn in red, takes 14. And look at *which* ones: the alerts, the deployment tool and the status page. The system loses the shop, and at the same time everything that you'd need to notice it, repair it and tell people about it.

The second question is about the pairs. Which failures hit both alternatives?

```text
db-1 | db-2            (for orders-1): account, keys, login
gateway-1 | gateway-2  (for alerts): account, certificate, dns, keys, login
```

That's the list to work on. For each entry there are only three answers:

1. **Need it less.** The databases keep the key in memory and only ask for it when they start (`^keys`). Then the login may be gone for hours. A system that continues to run with what it has when something else fails is called [statically stable](../10-scalability/02-capacity-planning.md#what-an-autoscaler-can-do).
2. **Make it different.** The alerts go through a provider that has nothing to do with your own gateway.
3. **Accept it**, in writing. Hardly anybody has a second cloud account that could take over.

The program is short, and the work is in the file. Two people need an afternoon for it. The entries that matter are those for which one of them says: "Wait, does it really need that?"

## Four real ones

- **Facebook, October 2021.** A command for maintenance disconnected the backbone. The DNS servers noticed that they couldn't reach the data centers, declared themselves unhealthy and withdrew from the internet. Then the engineers [couldn't use their tools](https://engineering.fb.com/2021/10/05/networking-traffic/outage-details/), because these needed DNS too, and the remote access was down as well. People had to drive to the data centers.
- **AWS, November 2020.** Kinesis failed, and with it the login service Cognito. The [tool for the public status page](https://aws.amazon.com/message/11201/) needed a login by Cognito. There was a second way without this dependency. It worked, but it was manual and unfamiliar, and that cost time.
- **Google Cloud, June 2025.** A new check had been rolled out region by region, carefully. But it was only used once a certain kind of setting existed. That setting was written on June 12, and the database [copied it to all regions within seconds](https://status.cloud.google.com/incidents/ow5i3PPK96RduMcb1SsW). It contained empty fields, and the program crashed, everywhere at once.
- **UniSuper, May 2024.** An Australian pension fund ran in two zones. When its private cloud had been created, one field in an internal tool of Google had stayed empty, and this meant "delete after one year". [Nobody was notified](https://cloud.google.com/blog/products/infrastructure/details-of-google-cloud-gcve-incident). Backups in storage of the same region had survived, and together with backup software from a third party, they made the recovery possible.

Two of the four were triggered by a *setting*, and not by code.

## Data is a deployment

The Google case has a pattern that you find in nearly every company. Code goes out in steps: one instance, one zone, one region. Settings, flags, rules, routes and block lists are "only data", and they're everywhere after five seconds. Cloudflare had the [same pattern in November 2025](https://blog.cloudflare.com/18-november-2025-outage/), with a generated file that suddenly had twice its size and exceeded a limit in the software.

So the zones are independent when it comes to power. When it comes to the settings, they're **one single domain**.

- **Settings go out in steps too**, at least in two: a small part, wait, the rest. If something has to be fast (blocking an attacker), limit *what* it can do instead.
- **Read defensively.** A setting that can't be read, is empty or is ten times as large as yesterday isn't used. The old one stays in use, and an alert goes out. A program that ends because of a bad setting turns a typing error into an outage.
- **Test old settings with new code and new settings with old code.** In the time in between, both exist.

## Can you switch it on again?

The third question to the program: everything is off. In which order does it start?

```text
a circle:       config keys login registry
waiting for it: 11 more parts
```

The login service reads its settings when it starts. The settings service is a container image from the registry. The registry's storage is encrypted, and it needs a key. The key service checks who's asking, with the login.

In daily operation, nobody notices this. One of the four can fail and come back, because the other three are running. Only if *all* are down at once, for example after a power failure or in the second region, does nothing start any more, ever.

Circles arise by themselves, and always for good reasons: each arrow makes sense on its own. You only find them by starting from zero. Remedies:

- **Order in layers.** The lowest layer (DNS, keys, time, login) must not need anything from above. That's a rule for reviews, and not for tools.
- **An emergency start.** The login service has a copy of its last settings on its own disk. A key lies in a safe, printed.
- **Practice it.** Build the system in an empty account, from nothing but the backup and the documents. It's the best test in this whole module ([Chapter 9](./09-losing-a-region.md)).

## What breaks this design?

- **The list is outdated after a month.** Generate a part of it from traces: who calls whom is known ([Module 15](../15-observability/05-tracing.md)). What's needed for starting, for deployment and for people isn't in any trace.
- **More domains, more to operate.** A second provider for DNS is useful, if somebody practices switching. Otherwise you have two things that you don't understand.
- **Independence costs capacity.** Two zones that must each carry everything are half empty ([Module 10](../10-scalability/02-capacity-planning.md#the-factors-one-at-a-time)). Cells limit the damage, and each has a reserve of its own.
- **The common part moves up.** If you distribute over two clouds, the tool that controls both becomes the new common part.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/fatelab                       # the shop
go run ./17-reliability/fatelab my-system.txt         # yours
```

1. Predict which *single* change to `fatelab/shop.txt` reduces the damage of a login failure the most. Then try it.
2. Break the circle by changing one line. How many different lines would do it?
3. Write the file for a system that you operate. Include: deployment, alerts, login of the *people*, certificates, the chat in which you coordinate. What surprises you?

## Exercises

1. **Calculation.** Your service has 99.9% per zone, and you estimate that 5% of the failures are common. What's more useful: a third zone, or reducing the common share to 2%? Calculate both.
2. **Design.** Your alerts are sent by a service that runs in the same cluster as everything else. Design a path that also reports when the cluster is completely gone. (Hint: who notices that something *doesn't* arrive?)
3. **Design review.** "We're in three zones, so we survive the loss of a zone." Name five questions that you ask.
4. **Debugging.** On January 14 at 00:00, 40 services in three regions fail in the same second. No deployment. What do you look at first?

## Common misconceptions

- **"Two of everything" means no single point of failure.** It means two of everything *that's in the picture*.
- **"The zones are independent."** For power and network, by design. For your software and your settings, you decide.
- **"It's only a config change."** It's the fastest deployment that you have, and usually the only one without steps.
- **"We've never had that dependency fail."** Then nobody knows what happens.

## Interview perspective

If you draw an architecture with two zones, the next question is: "What do both zones have in common?" Have an answer ready before it's asked: the version, the settings, login, DNS, the account. Strong candidates distinguish what a system needs for *running*, for *starting* and for *being repaired*. That makes an impression, because most outages that last for hours have their reason in the third category.

## Solution to the prediction

**53 minutes with two copies, and 53 minutes with four.** Of 526 minutes, 10% are common, and no copy helps against them. Two *independent* copies would have been down for 32 seconds. So a small common share removes nearly the whole advantage, and it's the reason why "99.9999% through two zones" is only true in a spreadsheet.

## Summary

Copies are worth as much as their independence. With 10% common failures, the second copy reduces the downtime by a factor of ten, and the third by nothing. The common parts are rarely in the picture: login, keys, DNS, settings, the account. Write a list of what everything needs, switch off each entry once in your head or with a program, and look especially at alerts, deployment and status page. Settings need steps, like code. And check whether the system can start from zero.

## Further reading

- [More details about the October 4 outage](https://engineering.fb.com/2021/10/05/networking-traffic/outage-details/) — Santosh Janardhan, Meta (type: postmortem). How a protection made it worse, and why practice for the restart paid off.
- [Minimizing correlated failures in distributed systems](https://aws.amazon.com/builders-library/minimizing-correlated-failures-in-distributed-systems/) — Joe Magerramov, Amazon Builders' Library (type: article). From power supplies to software.
- [Availability in Globally Distributed Storage Systems](https://research.google/pubs/availability-in-globally-distributed-storage-systems/) — Daniel Ford and others, OSDI 2010 (type: paper). What correlated failures do to calculations with independent ones, from a year of data.
