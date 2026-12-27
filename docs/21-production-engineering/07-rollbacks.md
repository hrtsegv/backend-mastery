---
title: "883 sites were deleted in 23 minutes, and it took two weeks to get them back"
sidebar_label: Rollbacks
description: "Every way back at every moment of a migration, tried against a real database: why it's only ever one release, how NOT NULL silently takes the way back away, and why going back and forward again leaves 4% of the rows wrong. Plus: how to turn something irreversible into something late, and why a script is a deployment."
---

# 883 sites were deleted in 23 minutes, and it took two weeks to get them back

In April 2022, Atlassian wanted to remove an old app from its customers' sites. One team asked another one for the list of IDs. It got a list, but with the IDs of the *whole sites* on which the app was installed. The interface for deleting takes both kinds. It deletes whatever has this ID, and doesn't ask.

The script had been reviewed: is it calling the right interface, in the right way? It had been tested in staging, where these IDs didn't exist. And it had even run in production for 30 customers without a problem, because *those* IDs had been collected earlier and were the right ones.

On April 5, it ran with the rest of the list. From 7:38 to 8:01 UTC, it [deleted 883 sites](https://www.atlassian.com/blog/atlassian-engineering/post-incident-review-april-2022-outage) that belonged to 775 customers: their tickets, their documents, everything. There were backups. But bringing back single customers, without touching all the others who share the same databases, was manual work. Some of them waited for 14 days.

:::tip[Predict first]
(a) The plan from [Chapter 4](./04-online-migrations.md#the-complete-plan) has eight steps. After how many of them can the program go back by one release? And by two? (b) You go back by one release, repair a small bug, and go forward again the next day, exactly to where you were. What's wrong with the data now? (c) Which of these can be taken back: a release, a flag, a column that was dropped, an email to 40,000 customers, a deleted file, a payment?
:::

[Module 17](../17-reliability/11-incidents.md) measured why you should go back *first* and look for the cause afterwards: 7 minutes instead of 50. This chapter is about the condition behind it. The way back has to exist.

## What comes back, and what doesn't

| What was changed | The way back | Takes |
|---|---|---|
| The program | start the old version | 3 minutes, or 10 s if it's still running |
| A setting, a flag | the old value | seconds, or [87](./05-flags-and-configuration.md#through-which-door-does-it-come) of them |
| The form of the database | usually none. You go forward | days |
| Data | only if the old value still exists somewhere | hours to weeks |
| The world outside: emails, payments, parcels | none. Only a second action that makes up for the first | – |

The further down, the more has to be prepared *before*. And most releases change several of these lines at the same time. A program can go back in three minutes. But it goes back into a world that the new version has already changed.

## Every way back, at every moment

`undolab` plays the move from `amount` to `amount_cents` against a real PostgreSQL. After each step, the shop works for a while: new orders, changes. Then the *program* goes back, and the database stays as it is. All orders are read, new ones are placed, and the lab looks at what's broken.

First, two plans that are popular because they're short:

| Plan | One release back |
|---|---|
| Rename the column, and a release that knows the new name | **nothing works** |
| New column, no filling-in: the new version reads "whatever is there" and writes only the new one | **12% unreadable, 11% wrong** |

The second one looks elegant, and it needs only one release. But everything that customers have done since then is only in the new column. The old version sees the old values, or nothing.

Now the careful plan, step by step:

| After the step … | One release back | Two releases back |
|---|---|---|
| Release: writes both | fine | |
| Fill in | fine | |
| Release: reads the new one | fine | fine |
| `NOT NULL` moves to the new one | fine | **no new orders** |
| Release: only the new one | fine | **8% unreadable, 8% wrong** |
| `DROP COLUMN amount` | **no new orders, no changes** | nothing works |

There are three things to learn from this table.

**It's one release, never two.** That's not a weakness of the plan. It's what a plan *can* give you. "The previous version always works" can be promised and tested ([Chapter 3](./03-compatibility.md)). "Any version of the last month" can't. But your deployment tool shows you a list of the last 20 versions, with a button next to each one. Somebody will press the wrong one at three in the morning. Mark the version behind which there's no way back, or take the older ones off the list.

**Deleting waits for one more release.** Right after `DROP COLUMN`, not even one release back works, because the previous version still writes to the old column. If you bring out *any* other release first and drop the column afterwards, the previous version is one that doesn't know the column any more. And then it's safe.

**It isn't only `DROP` that takes your way back.** I'd first planned to set `NOT NULL` right after the filling-in, as it's often done. The lab showed what happens then:

| `NOT NULL` for the new column … | One release back |
|---|---|
| right after the filling-in | **no new orders** |
| one release later | fine |

The original version doesn't know the new column. It can't fill it, so the database refuses each new order. A constraint is a promise that *all* running versions have to keep, and also the one that you might go back to.

### Back, and forward again

You go back in the evening. Next morning, the bug is fixed, and you continue with the plan where you stopped. The lab does this at every step:

| You went back after … | … and continued with the plan |
|---|---|
| Release: writes both | fine |
| Fill in | the next constraint is **refused** |
| `NOT NULL` right after the filling-in | **4% of the rows are wrong** |
| all others | fine |

During the night, the old version was running. It created orders without the new column, and it changed amounts only in the old one. The filling-in was already finished, so nobody does it again. In the first case, you're lucky, and the database notices it. In the second one, nobody notices.

**After a way back, a plan doesn't continue where it was. It continues at the filling-in.** With this, the result was "fine" again.

This is so easy to miss that Kubernetes asks everybody about it. Whoever wants to add a feature has to fill in a form, and one of the questions is: ["Was the upgrade->downgrade->upgrade path tested?"](https://github.com/kubernetes/enhancements/blob/master/keps/NNNN-kep-template/README.md). Put this into your pipeline: old version, new version, old one, new one, with requests at each stage and a comparison at the end. If you already have the test from Chapter 3, it's 20 more lines.

## Turn "irreversible" into "later"

You can't take back a deletion. But you can almost always decide that it only happens *later*:

| Irreversible | Make it late |
|---|---|
| `DELETE` | move it to a trash table or mark it. Really delete it after 30 days |
| `DROP COLUMN`, `DROP TABLE` | give it a different name, drop it a week later |
| Destroy a key | disable it first. AWS [makes you wait](https://docs.aws.amazon.com/kms/latest/developerguide/deleting-keys.html) for 7 to 30 days |
| Overwrite a file | keep the versions ([Module 20](../20-system-design/14-object-storage.md)) |
| An email to 40,000 customers | 100 first. The rest waits in the queue for an hour, next to a stop button |
| A payment | reserve first, collect later ([Module 20](../20-system-design/20-payments.md)) |

This is the first lesson in Atlassian's report: deletions like this one shouldn't be possible at all, or have several layers of protection. If the 883 sites had only been *marked*, the way back would have been one statement.

It has a price. Marked rows need a condition in every query, and [Module 8](../08-databases/11-schema-design.md) warns against that. A separate table avoids it. And customers have a right to be deleted, so "after 30 days" has to really happen. The job that empties the trash needs an alarm, just like a backup.

## A script is a deployment

It changes production. So it needs what a release has. For a script that deletes, changes or sends something to many:

1. **It says what it's going to do, in the words of the business.** Not "883 IDs", but "883 *sites*, 114,000 people have worked in them this week". Anybody would have stopped here.
2. **Steps.** 1, then 10, then 100, with a look in between. After each step, it's the *customer* who's checked, not the return code. All 883 calls were successful.
3. **The rest is of the same kind as the step.** Atlassian did have a first step, with 30 customers. But the list for the rest came from somewhere else. A canary says nothing about a different input.
4. **A limit.** One deletion every 1.6 seconds leaves nobody the time to notice something. For the first ten minutes, one per minute would have been fast enough. The interface that deletes can enforce this: not more than ten per hour without a second person.
5. **An ID says what it is.** At Stripe, each one [begins with its kind](https://dev.to/stripe/designing-apis-for-humans-object-ids-3o5a): `cus_…` is a customer, `pi_…` a payment. If you pass `site_81f` to something that deletes apps, it's an error and not a catastrophe. This costs nothing if you do it from the beginning.

## The page for the way back

Before each release, it has to be clear how you'd go back. For ordinary ones, that's always the same page. It has six lines:

| Question | A good answer |
|---|---|
| Who may decide? | Whoever is on call. Alone, without asking |
| How? | one command, used last week |
| How far? | to release 418, not further. 417 doesn't know the column |
| How do I see that it has worked? | errors under 0.1% for five minutes |
| What stays? | 1,200 emails have been sent. Orders since 14:20 need the job `refill` |
| And if it doesn't work? | the flag off. Then the person who wrote the change |

**When do you go forward instead?** If the old version can't read the data any more, or if the fault has been there for weeks and only shows now. Otherwise, go back. "The fix is only one line" is the sentence before the second incident. It was written in ten minutes under stress, and it skips the tests that would have helped.

## What breaks this design?

- **The pipeline rolls it out again.** You went back, and 20 minutes later somebody merges a text change. The bad version goes out again, with it. Going back has to *lock* the pipeline.
- **Five changes in one release.** You take back one bug and four good things, and one of these was the security update. Small releases make going back cheap.
- **The old version doesn't start any more.** Its image was cleaned up, or its password was changed yesterday ([Chapter 8](./08-secrets-and-certificates.md)). Try it: once a month, roll back a *healthy* release.
- **Two services were released together.** Then the way back has an order, too, and it's the reverse one ([Chapter 3](./03-compatibility.md)). If you need two services at the same time to go back, they're one service.
- **Nobody dares.** In a team in which going back means failure, people look for the cause for 50 minutes first. The number to be proud of is the time until it doesn't hurt any more.

## Experiment

```bash
cd projects/labs
go run ./21-production-engineering/undolab     # 30 seconds, needs Docker
```

1. Add a step to the last plan before `DROP COLUMN`: a release that does the same as the one before (`&onlyNew`). What does the last line show now?
2. Take the version `either` as the release between "writes both" and "only the new one", instead of `readsNew`. It writes only the new column. Where's the hole now?
3. In `again`, let the old version work for longer: call `s.work` ten times. How does the share of wrong rows grow? What does this say about "we'll repair it on Monday"?

## Exercises

1. **Plan.** A release changes how passwords are stored, from bcrypt to Argon2. Old passwords are converted when somebody logs in. What does the previous version do after a way back? Write a plan in which one release back always works.
2. **Script.** You have to cancel the subscriptions of 3,000 customers who haven't paid for 90 days. Write down what the script shows, in what steps it works, what it checks, and how you'd undo it.
3. **Calculation.** Going back takes 7 minutes and works in 95% of all cases. Fixing it takes 45 minutes, and in 25% of all cases it needs a second try. How long does it take on average, for both? What if going back only works in 50% of all cases?
4. **Debugging.** After a way back, everything has been green for a day. Then you go forward again, and customers report old addresses. Which question do you ask first, and which query do you run?

## Common misconceptions

- **"We can go back at any time, we have the images."** The images, yes. The data has moved on.
- **"For each migration, there's a down migration."** It creates the column again, but it's empty. The values are gone.
- **"The first step went well, so the rest will too."** If it's the same kind of input.
- **"We have backups."** Atlassian had them as well. The question is how long it takes for *one* customer, and for 800.

## Interview perspective

"Tell me about a rollback" is a frequent question, and most answers end with the button. Say which changes the button doesn't take back. Then explain that a migration gives you exactly one release at each moment, and which steps take that away: `DROP`, and also `NOT NULL`. If you'd like to impress, add the case "back and forward again". For questions about dangerous operations, use the word *late*: mark, wait, delete.

## Solution to the prediction

(a) After **seven of eight**, everything except `DROP COLUMN` (after the first, there's no older release yet). By two releases, only right after the release that reads the new column. (b) Rows that were created or changed in between **are missing or wrong in the new column**, because the filling-in had already been done. If you're lucky, a constraint notices it. (c) The release and the flag. The file and the column only if you made it *late* before. The email and the payment never. You can apologize, and you can pay it back.

## Summary

Going back is the fastest way out of an incident, and it's something that you build before. A careful migration gives you one release back at each moment, not two, until something is deleted. Constraints take the way back away as well, so they come one release later. After going back, a plan continues at the filling-in. What can't be undone should happen late, and scripts that change many things need steps, limits and plain words. And once a month, go back from a version that has nothing wrong with it.

## Further reading

- [Post-incident review of the April 2022 outage](https://www.atlassian.com/blog/atlassian-engineering/post-incident-review-april-2022-outage) — Atlassian (type: postmortem). Long and honest. Read the part about restoring 883 sites, and compare it with your own restore test.
- [Ensuring rollback safety during deployments](https://aws.amazon.com/builders-library/ensuring-rollback-safety-during-deployments/) — AWS (type: article). Two phases, prepare and activate, and how they're tested.
- [The form for new features in Kubernetes](https://github.com/kubernetes/enhancements/blob/master/keps/NNNN-kep-template/README.md) (type: template). The section "Production Readiness Review Questionnaire" is a good list for your own releases.
- [Designing APIs for humans: Object IDs](https://dev.to/stripe/designing-apis-for-humans-object-ids-3o5a) — Stripe (type: article). Why the kind belongs in the ID.
