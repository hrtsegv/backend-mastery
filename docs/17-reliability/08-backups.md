---
title: "Six broken backups, and the job said ok six times"
sidebar_label: Backups are restores
description: "Seven backups of a real PostgreSQL database, six of them unusable, and seven checks that are supposed to find them. How long a restore takes, how to repair a wrong UPDATE without losing the new orders, and what protects backups from whoever deletes the database."
---

# Six broken backups, and the job said ok six times

*This story is constructed. All six faults were measured with a real PostgreSQL 18.7, and the case of GitLab further down is real.*

Every night at 2:00, a job runs, and every morning, there's an `ok` in the log. For 14 months. Then somebody deletes the wrong table, and the team looks for the last backup. The file is there. It's 0 bytes long.

The password had been changed in the spring. `pg_dump` failed every night and said so. But the command was `pg_dump … | cat > backup.dump`, and a shell reports the exit status of the *last* command in a pipe. `cat` had worked without a fault every time.

:::tip[Predict first]
Six backups are broken, each in a different way: password changed, upload cut off at 93%, 8 bytes flipped, a table missing, yesterday's file again, the roles missing. How many of them does the job report? How many are found if you also check the size and the table of contents? And is a restore without error messages enough?
:::

## Seven checks for seven backups

`restorelab` creates a shop with 2 million orders in a container that's thrown away afterwards, makes seven backups, and lets seven checks loose on them:

| Backup | Job says | Not empty | Size | Contents list | Restores | Rows, newest too | Shop can write |
|---|---|---|---|---|---|---|---|
| A good one | ok | ok | ok | ok | ok | ok | ok |
| Password changed, pipe | ok | ✗ | ✗ | ✗ | ✗ | ✗ | ✗ |
| Cut off at 93% | ok | ok | ok | ok | ✗ | ✗ | ok |
| 8 bytes flipped | ok | ok | ok | ok | ✗ | ✗ | ok |
| Table missing | ok | ok | ok | ok | **ok** | ✗ | ✗ |
| Yesterday's file again | ok | ok | ok | ok | **ok** | ✗ | ✗ |
| Roles forgotten | ok | ok | ok | ok | ✗ | **ok** | ✗ |

**The job finds nothing.** All six are `ok`.

**Everything that only looks at the file finds one of six.** Even `pg_restore --list`, which many instructions recommend: the table of contents is at the beginning of the file, and the damage is behind it.

**Restoring finds four.** The other two are perfect backups of the wrong thing. The list of tables was written last year, before `payments` existed. And the file from yesterday is flawless, but old.

**Only the content finds these.** Two questions are enough: *how old is the newest row*, and *are all tables there?* The last column asks the most complete question, "can the application work with it?", and it finds the missing roles and rights. `pg_dump` saves one database, and roles belong to the whole server. For these, you need [`pg_dumpall --globals-only`](https://www.postgresql.org/docs/18/app-pg-dumpall.html).

No single column finds all six. The last two together do.

PostgreSQL's documentation says the same about its own checking tool `pg_verifybackup`: even if you use it, you [should still perform test restores](https://www.postgresql.org/docs/18/app-pgverifybackup.html).

### It has happened

In January 2017, an engineer at GitLab deleted the data directory of the wrong server: the primary, about 300 GB. [Their report](https://about.gitlab.com/blog/2017/02/10/postmortem-of-database-outage-of-january-31/) is one of the most honest ever published. There were several ways to get the data back, and one after the other turned out not to exist. The daily `pg_dump` had been running with version 9.2 against a 9.6 server, and ended with an error every time. The errors were sent by email. The receiving server rejected the emails, because they weren't signed.

What saved them was a snapshot that somebody had made by hand six hours earlier, for a test. The data of those six hours was lost: about 5,000 projects, 5,000 comments and 700 users.

## The backup job is a restore job

From this follows a rule that sounds exaggerated and costs little: **a backup counts as successful when it has been restored.**

```bash
set -euo pipefail        # a failure in the middle of a pipe is a failure
pg_dump -Fc shop > new.dump
pg_dumpall --globals-only > roles.sql
# On another machine, with other credentials:
psql -f roles.sql
createdb check
pg_restore --exit-on-error -d check new.dump
# Newest row younger than 25 h? All tables there? Sums right?
psql -v ON_ERROR_STOP=1 -d check -f checks.sql
# And this number is what you alert on:
date +%s > last_good_restore
```

The last line matters the most. Don't alert on "the job has failed", because a job that doesn't run can't fail. Alert on **"the last proven restore is older than 26 hours"**. This also catches the crontab that somebody has deleted, the full disk, and the emails that don't arrive.

And it has a second use: the restored copy can serve as the source for reports or a test environment. Then somebody complains if it's missing.

## How long does it take?

The restore is the part that users wait for. In the lab (Ryzen 7 5800U, everything on one SSD, `fsync=off`):

| | Time | Amount |
|---|---:|---:|
| `pg_dump -Z1` | 1.7 s | 68 MB from 313 MB |
| `pg_restore`, 1 worker | 3.0 s | about 100 MB/s |
| `pg_restore`, 8 workers | 2.9 s | the same |
| Copy the files (`pg_basebackup`) | 1.4 s | 352 MB, about 250 MB/s |

Eight workers don't help here, because one table contains nearly everything, and one table is loaded by one worker.

Now multiply. A database with 2 TB at 100 MB/s takes **5.6 hours**, and that's with a fast disk and no network in between. **[Approximation]** GitLab needed about 18 hours for its 300 GB, because the disks they copied from were slow and throttled.

So from about 100 GB on, a dump is no longer the main way. Use copies of the files plus the archive of the log ([Module 8](../08-databases/08-wal-and-recovery.md#going-back-in-time)), and snapshots of the storage. Keep a dump in addition: it's the only one of these that a *different* version of PostgreSQL can read, and it doesn't carry over a damaged index.

And calculate for your case: how large will it be in two years? If the answer is ten hours, the plan needs something else: split it, or first restore what's needed to sell something, and the old orders later.

## The most frequent case isn't a fire

Disks rarely fail so badly that you need the backup, because there's a replica. What happens instead: an `UPDATE` with the wrong condition, a migration with a mistake, a bug that has been writing nonsense since Tuesday. It arrives at the replica within milliseconds, and you notice it hours or days later.

In the lab, a job set 11,149 orders to `canceled` by mistake. Until somebody noticed, 1,180 new orders arrived, and 445 of the wrong ones were changed again for good reasons.

**Going back to the moment before** would undo the mistake, and delete 1,180 real orders. That's the reason why nobody presses the button, and hours go by with discussions.

**Restore aside, and repair.** The backup goes into a *second* database. Then you fetch only what's needed:

```sql
UPDATE orders o SET status = a.status      -- a is the restored copy
FROM   aside.orders a
WHERE  a.id = o.id AND o.xmin = '854';     -- last written by the mistake
```

`xmin` is the number of the transaction that has written this version of the row. **[Implementation detail]** of PostgreSQL. So the repair hits exactly the rows whose *last* writer was the mistake. Result: 10,704 repaired in 4 seconds, the 445 later changes kept, no order lost. You don't have to know SQL tricks for it, if your tables have a column such as `updated_by_job`, or a history.

This works only if you still *have* a backup from before the mistake. If a bug is noticed after three weeks and you keep seven days, there's nothing to compare with. So the time that you keep backups follows from **how late you notice mistakes**, and not from the price of the storage.

## Who can delete the backup?

Everything so far assumes that the backup still exists. Ask the question from [Chapter 3](./03-failure-domains.md): what do the database and its backup have in common?

| Common | What happens | What helps |
|---|---|---|
| The server, the disk | both gone | another machine |
| The building | fire | another region |
| **The credentials** | an attacker, or a script with a mistake, deletes both | another account, in which production can only *add* |
| **The account** | canceled, blocked, deleted by the provider | a copy with somebody else |
| **The key** | the backup is there and can't be read | the key in a second place, and practice with it |
| The person | who made it has left | instructions, tried out by somebody else |

An old rule of thumb is 3-2-1: three copies, on two kinds of storage, one of them somewhere else. **[Common practice]** Today, a fourth thing belongs to it: one copy that **nobody can delete before a certain date**, not even an administrator. Object storage offers this as a setting (object lock).

At UniSuper, the pension fund from Chapter 3, the provider itself deleted the private cloud. What helped were backups in a separate service, and software from a third company.

## What else has to be in there?

A database isn't a system. Go through what you need to start again from nothing: files that users have uploaded, settings, secrets, certificates, the definition of the infrastructure, the container images, and the place where these instructions are written. For a queue (P2.7): after going back by one hour, jobs that have already been done appear as open again. Are they allowed to run twice?

Two stores that belong together are never backed up at the same moment. The database refers to a file that's only in the newer backup, or the other way round. Decide beforehand which one is right, and write the program that finds the differences.

## What breaks this design?

- **The restore test only runs with little data.** Then you know that it works, but not how long it takes. Measure the full size at least four times a year.
- **Deleting has to be possible.** Users have a right to be deleted, and a backup that can't be changed contradicts it. The usual ways are short periods of storage, or a key per user that you throw away.
- **The restored system does things.** It sends emails, charges cards, takes jobs from the queue. Restore into a network without a way out.
- **The backup itself is a load.** `pg_dump` holds a snapshot for hours, and `VACUUM` can't clean up in the meantime ([Module 8](../08-databases/index.md)). Take it from a replica.

## Experiment

```bash
cd projects/labs
./17-reliability/restorelab/run.sh      # needs Docker, one minute
```

It starts a container without a port and without a volume, and removes it at the end.

1. Add an eighth case: the backup is encrypted, and the key is wrong. Which column finds it first?
2. The size check compares with yesterday and allows 10% less. Which of the six would be found with 1%? How often would it give a false alarm?
3. Write the repair *without* `xmin`. What do you have to know about the wrong job, and which rows do you risk?

## Exercises

1. **Investigation.** Find the newest backup of something that belongs to you (your laptop, your notes, a database). Restore it, now. Write down how long it took, and what was missing.
2. **Estimation.** 800 GB, restore at 150 MB/s, plus one day of log at 40 GB, replayed at 30 MB/s. How long is the outage? What are the two cheapest ways to halve it?
3. **Design.** How long do you keep what? Hourly, daily, monthly: justify it with *how late a mistake is noticed*.
4. **Failure analysis.** Read GitLab's report. List every protection that should have worked, and the reason why it didn't. Which one of these would your team have noticed?

## Common misconceptions

- **"We have a replica."** It copies the mistake in milliseconds ([Module 12](../12-replication-and-consistency/01-why-replicate.md)).
- **"The provider makes backups."** Of its own system, by its own rules, in the same account. Read what exactly, and try a restore.
- **"The backup job is monitored."** Is it monitored whether it *ran*, or whether it can be *restored*?
- **"We'd restore to the moment before the mistake."** And explain to 1,180 customers why their orders are gone?

## Interview perspective

"How do you do backups?" Talk about restoring. How old may the data be, how long may it take, when was it last tried, and what came of it? Strong candidates distinguish three cases that need three different answers: a machine is gone (replica), a person made a mistake (restore aside and repair), the account or region is gone (a copy somewhere else, with other credentials). And they mention without being asked that the alert is on the age of the last *proven restore*.

## Solution to the prediction

The job reports **none** of the six. With size and table of contents, it's **one**, the empty file. And a restore without error messages **isn't enough**: it finds four, but not the missing table, and not yesterday's file. For these you have to look at the content: how old is the newest row, and is everything there?

## Summary

A backup is only a backup once it has been restored. Exit status, size and table of contents find one of six typical faults, a restore finds four, and a look at the content the rest. Alert on the age of the last proven restore. Measure how long it takes at full size. The most frequent case is a mistake that's noticed late, and it's repaired from a copy to the side, without losing what's new. And the backup must not be deletable with the same credentials as the original.

## Further reading

- [Postmortem of database outage of January 31](https://about.gitlab.com/blog/2017/02/10/postmortem-of-database-outage-of-january-31/) — GitLab, 2017 (type: postmortem). Each protection, and why it wasn't there.
- [Data Integrity: What You Read Is What You Wrote](https://sre.google/sre-book/data-integrity/) — Raymond Blum, Rhandeev Singh, Site Reliability Engineering (type: book). Why nobody needs backups but everybody needs restores, and how Google brought back deleted emails from tape.
- [pg_verifybackup](https://www.postgresql.org/docs/18/app-pgverifybackup.html) — PostgreSQL 18 (type: documentation). What a tool can check, and what it can't.
