---
title: "The file was twice as long as usual"
sidebar_label: Flags and configuration
description: "Two outages in 17 days, and neither came from a new version of a program. Twelve wrong files and which of six checks stops them, why ten lines of code find more than a schema, a setting that needs 87 seconds to arrive and just as long to be corrected, and how nine tests are enough for 4,096 combinations of flags."
---

# The file was twice as long as usual

On November 18, 2025, Cloudflare changed the permissions in one of its databases. From then on, a query returned some lines twice. This query produces a file every five minutes, with the features by which robots are recognized, and the file goes to all servers in the world. Usually, it has about 60 entries. Now it had more than 200, and the program had reserved space for exactly 200. [It stopped](https://blog.cloudflare.com/18-november-2025-outage/). For more than three hours, a large number of websites showed an error page.

17 days later, on December 5, a security hole had to be closed quickly. The change for it went out in steps, as it should. An internal test tool couldn't cope with it, and nobody needed the tool at that moment. So it was switched off. The emergency switches had been used several times before, but [never for a rule of this kind](https://blog.cloudflare.com/5-december-2025-outage/). They reach every server within seconds. A line that had been wrong for years ran for the first time. For 25 minutes, 28% of the HTTP traffic was affected.

No new version of a program was at fault in either case. The company's own conclusion: it rolls out *programs* carefully, and it had ["not applied that methodology to configuration changes"](https://blog.cloudflare.com/fail-small-resilience-plan/).

:::tip[Predict first]
(a) Six checks for a new file: its form, the ranges of its values, the program loads it, comparison with yesterday's file, 10,000 recorded requests, steps from 1% to 100%. We send in twelve wrong files. Which check finds the most? Which one would you build first? (b) A wrong value is in a Kubernetes ConfigMap, mounted as a file. You notice it at once and correct it. How long until all instances have the right one? (c) 12 flags, 4,096 combinations. How many tests do you need to find 99% of the bugs?
:::

[Module 6](../06-go-production/05-configuration-and-secrets.md) showed how a program reads its settings, and [Module 20](../20-system-design/06-feature-flags.md) how a flag gets to 60,000 servers. This chapter is about the way before that: from the idea to the file, without a compiler and usually without a test.

## Twelve mistakes, six checks

`pushlab` has a small service that really runs: with a timeout, two backends, rules, limits for customers and emergency switches. It gets twelve wrong files. "At once" says how many requests fail if all instances get the file at the same moment. (On an ordinary day, 0.3% are refused, because they want to see `/admin`. The lab's output contains them, this table doesn't.)

| The mistake | At once | Form | Ranges | Program | Compared | Replay | Steps |
|---|---:|:-:|:-:|:-:|:-:|:-:|---:|
| File cut in half | 100% | ✓ | ✓ | ✓ | ✓ | ✓ | 1% |
| `timeout_ms`, not `timeoutMs` | 100% | ✓ | ✓ | ✓ | ✓ | ✓ | 1% |
| Seconds, not milliseconds | 100% | | ✓ | | ✓ | ✓ | 1% |
| Everything is in it twice | 100% | | | ✓ | ✓ | ✓ | 1% |
| A backend that doesn't exist | 100% | | | ✓ | ✓ | ✓ | 1% |
| A field unknown to the old version | 10% | | | ✓ | | | 10% |
| 90 and 10 the wrong way round | 60% | | | | ✓ | | 50% |
| A rule for `/a`, not `/admin` | 45% | | | | | ✓ | 1% |
| A switch, for the first time like this | 28% | | | | | ✓ | 1% |
| 5000 becomes 5, for one customer | 0.4% | | | | ✓ | ✓ | |
| The list of rules is empty | **0%** | | | | ✓ | ✓ | |
| Blocks everything, from January 1 | **0%** | | | | | | |
| **Found** | | **2** | **3** | **5** | **8** | **9** | **9** |

**Form and ranges** are what a schema can say. Many teams stop here, with 3 of 12.

**The program loads it:** the pipeline starts the *same code* that reads the file in production, for example as `app -check file`, and does so for *every version that's running*. This finds the file from November. The limit of 200 was in the program, and no schema knew about it. A schema that repeats the rules of a program will be out of date one day.

**Compared with yesterday** is about ten lines. Has a list become longer or shorter by more than 30%? Has a number changed by more than a factor of 5? Then a person has to confirm it. This finds 8 of 12, among them two that nothing else but the replay sees. Does it ask too often? For ten ordinary changes, it asked twice. *This is the check that I'd build first.*

**Replay:** 10,000 recorded requests go through the old and the new settings, and the pipeline shows which answers are different. This needs a program that can decide without doing anything, and that's worth having anyway.

**In steps** is the only check that sees real load. Look at the seventh line. With 1% of the instances, it was fine, with 10% too. With 50%, the small backend collapsed.

And three things that steps *don't* see:

- **No errors.** The empty list of rules. `/admin` is now open to everybody, and the error rate has *fallen*, because nobody is refused any more.
- **Only one customer.** All of their requests fail, but that's 0.4% of the total.
- **Later.** The rule that begins on January 1 passes all six checks. At midnight, 100% of the requests fail. **A date in a setting is a deployment at a time when nobody is there.** Run the replay with the date set forward, and it's found. Then replay and steps together find all twelve.

What's the smallest set that finds as much as all six? *Comparison and steps*, 11 of 12. The price of the switch from December in our lab: 28,080 failed requests in ten minutes, and 27 in steps.

## What does the program do with a bad file?

Something will always get through. Then it depends on what the program does. In `pushlab`, the files are bad for an hour. 100 instances are running. Now and then one is replaced, and after half an hour, the autoscaler adds 30:

| If it can't read the new file, it … | Every second one is bad | All are bad |
|---|---:|---:|
| stops | 50% of the capacity is gone | 100% |
| keeps the last good one | 3% | 25%, at the end **41%** |
| keeps it, even after a restart | 0% | 0% |

The second line is what most people write: an `if err != nil`, a line in the log, and carry on. For the instances that are running, that's right. But the *new* ones don't have a last good file. An hour later, almost half of the capacity is missing, and the cause was an hour ago.

So the last good file has to be outside of the process: on the disk, in the image, or as "the last version that worked" at the source.

This has a price. The third line looks perfectly healthy, and its settings are 60 minutes old. **The age of the settings is a metric, with an alarm.** Otherwise you'll notice after three weeks that nothing you changed has arrived.

And ask one more question for each setting: *could we also do without it?* The file in November was for recognizing robots. A program that lets all requests pass without this knowledge would have been a small problem instead of a large one.

## Through which door does it come?

The same wrong value (a limit of 0), brought into a real Kubernetes 1.37 in three ways by `k3slab`. 4 instances, 50 requests per second:

| Way | Arrives after | Correction arrives after | Failed |
|---|---:|---:|---:|
| File from a ConfigMap, changed in place | 70–87 s, everywhere | **59–85 s** | **4,039** |
| Environment variables from it, changed in place | the next start | – | 0, *for now* |
| A new ConfigMap for each version | in steps | 0.5 s | **0** |

**The first one** has no steps and no brake. The kubelet looks after its files [about once a minute](https://kubernetes.io/docs/concepts/configuration/configmap/#mounted-configmaps-are-updated-automatically), so the value arrives at some moment in the next one and a half minutes, at all instances. The unpleasant part is the correction. It takes just as long. You know what's wrong, you've corrected it, and you watch for more than a minute.

**The second one** is a time bomb. Nothing happens on the day of the change. Three weeks later, a node is repaired at night, an instance moves, reads the new value and doesn't start: `LIMIT is 0, must be at least 1`. Nobody thinks of a change from three weeks ago.

**The third one** makes a setting part of the deployment. The ConfigMap is called `limits-7f3a`, and the next one gets a new name. Then a change is a rollout, with everything from [Chapter 2](./02-deployment-strategies.md): the first new instance didn't start, the four old ones stayed, and `rollout undo` was finished after half a second. Kustomize [creates such names](https://kubernetes.io/docs/tasks/manage-kubernetes-objects/kustomization/#configmapgenerator) by itself. With Helm, people usually put a [checksum into the pod's annotations](https://helm.sh/docs/howto/charts_tips_and_tricks/#automatically-roll-deployments). That gives you steps, but no way back with `rollout undo`: it starts pods from the old description, and they find the new content.

The rule that follows from this:

| What | Door |
|---|---|
| Timeouts, pool sizes, addresses | with the program. Same pipeline, same steps, same way back |
| Release flags | a flag service, **on** in steps |
| Emergency switches | a flag service, everywhere at once |
| Generated lists: prices, models, block lists | a pipeline of their own: comparison and steps |
| Certificates and keys | [Chapter 8](./08-secrets-and-certificates.md) |

**Speed is for emergencies.** On December 5, nobody was in a hurry to switch off the test tool. It took the fast door because the fast door was there.

## A switch that nobody has tried

The code behind an emergency switch is code that never runs. Everything around it changes. Suppose that each month, there's a 5% chance that one of these changes breaks the switch **[Approximation]**. After a year without a try, the chance that it's broken is 1 − 0.95¹² = **46%**. And you'll find out on the worst day.

So treat it like a fire door:

- Every switch has a date on which it was last used, and the dashboard shows it.
- Once a month, it's used in production: during the day, for 1% first.
- If a new kind of thing is added that can be switched off, trying it is part of the work. That was the missing step in December.

## 4,096 combinations

Twelve flags can be combined in 4,096 ways. "We can't test that" is true, and it's also the wrong question. `pushlab` switches twelve flags one after the other, with thousands of invented bugs. 60% of them need one flag in a certain state, 30% need two, and 10% need three. (NIST found that [most failures need one or two](https://csrc.nist.gov/projects/automated-combinatorial-testing-for-software/combinatorial-methods-in-testing/interactions-involved-in-software-failures), and fewer and fewer need more. The exact numbers are my assumption.) Which tests find the bug before a customer does?

| Tests | How many | In the plan | After a hasty switch-off |
|---|---:|---:|---:|
| Everything off, everything on | 2 | 78% | 75% |
| Today, and each flag alone | 13 | 78% | 89% |
| **All pairs** | **9** | **99%** | **97%** |
| 100 by chance | 100 | 100% | 100% |
| Before each switch: what comes next | 12 | 100% | **13%** |
| … and every flag that's on, off again | 90 | 100% | 100% |

**All pairs** is a small trick with a large effect. Nine combinations are enough so that *any two* flags occur in all four states. Each combination tests 66 pairs at the same time. Even if all bugs needed three flags, these nine would find 79%.

The fifth line is worth a second look. If you test exactly what comes next, you find everything that you've planned. But at night, somebody switches something *off*, and this state was never tested. The rule: nine combinations every night, plus, before each switch, the state that comes next.

## What breaks this design?

- **"It's only data."** Whoever says that has a door without checks. Make the list from [Chapter 2](./02-deployment-strategies.md#which-ways-lead-to-your-production).
- **A generated file.** Nobody reads it, so nobody notices that it's twice as long. The comparison is most important where no person is involved.
- **Your way back needs what's broken.** In November, many customers couldn't log in to Cloudflare's dashboard, because the login used one of the services that were down. Test the way back while your own service is off.
- **The checks have an exception for emergencies.** Then most changes are emergencies. Make the careful way fast enough so that nobody wants to avoid it.
- **Test and production have different files.** Then what's tested is the program, and what fails is the file. Check production's file in the pipeline, with the production version of the program.

## Experiment

```bash
cd projects/labs
# 7 seconds
go run ./21-production-engineering/pushlab
# 3.5 minutes, needs Docker
go run ./21-production-engineering/k3slab config
```

1. In the check `replay` (`service.go`), use the day `2027-01-01` instead of `s.day`. It finds ten mistakes now. How would you choose the days automatically?
2. In `compared`, change 0.3 to 0.05, then to 1.0. How many mistakes does it find, and how often does it ask for nothing? Which value would you take for *your* longest list?
3. In `flags`, let all bugs need three flags. How many do the nine tests find? How many tests do you need for "all triples"? Estimate it first.

## Exercises

1. **Design.** Every night, a program writes a file with 40,000 prices, and all shops load it at 5:00. Design the way from the database to the shops: checks, steps, what a shop does with a bad file, and who's woken up at 5:01.
2. **Debugging.** For two days, a single one of 30 instances has been answering with an old tax rate. Name three possible reasons, and the metric that would have shown each one on the first day.
3. **Calculation.** You have 25 flags. Two tests per flag and all combinations of today's state are too many. How many tests need "all pairs", roughly: 25, 12, or 300? Why does the number grow so slowly?
4. **Decision.** Which door? (a) Connection pool from 20 to 40. (b) The new checkout for 5% of the customers. (c) Block an attacker's network. (d) The list of holidays for next year. (e) The address of the new database.

## Common misconceptions

- **"We have a schema, so a wrong file can't get through."** 3 of 12.
- **"If the file is broken, the program should stop. Fail fast."** At the *first* start, yes. While it's running, the last good file is better than none.
- **"Changing a ConfigMap is a deployment."** It's a change for everybody within 90 seconds, without a way back that's faster.
- **"A flag off is the safe state."** Only if somebody has tried it lately.

## Interview perspective

"How do you change settings in production?" is a question about judgment. Say first that you treat them like code, and then where you *don't*: an emergency switch has to act at once. Name the check that finds the most for the least money, the comparison with the previous version. Then say what a running program does with a file that it can't read, and what a *starting* one does. The second half is what separates good answers from very good ones.

## Solution to the prediction

(a) **Replay and steps** find the most, with nine each. But the comparison finds eight for ten lines of code, and it finds what the steps miss. (b) **Up to a minute and a half.** In our run, 59 to 85 seconds, although we corrected it immediately. (c) **Nine**, if most bugs need one or two flags.

## Summary

Settings, flags and generated lists change your production as much as a new program, so they need checks, steps and a way back. Let the program itself read the file before it goes out, compare it with yesterday's, and roll it out in steps. A running program keeps the last good file, a starting one needs it as well, and the age of the settings is a metric. What rarely changes goes through the same door as the program. The fast door is for emergencies, and an emergency switch that isn't tried every month doesn't exist.

## Further reading

- [Cloudflare outage on November 18, 2025](https://blog.cloudflare.com/18-november-2025-outage/) and [on December 5](https://blog.cloudflare.com/5-december-2025-outage/) (type: postmortems). Read both in one go, and look for the sentence that connects them.
- [Code Orange: Fail Small](https://blog.cloudflare.com/fail-small-resilience-plan/) — Cloudflare, December 2025 (type: plan). What a company changes after that: steps for all settings, and a defined behavior for each failure.
- [Configuration Design and Best Practices](https://sre.google/workbook/configuration-design/) — Google SRE Workbook (type: book chapter). Fewer settings are better settings.
- [Feature Toggles](https://martinfowler.com/articles/feature-toggles.html) — Pete Hodgson (type: article). The kinds of flags, and how to keep their number small.
