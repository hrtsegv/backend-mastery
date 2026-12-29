---
title: "Committed means the log is on disk, not the table"
sidebar_label: WAL and recovery
description: "PostgreSQL's write-ahead log in operation: what COMMIT waits for, full-page images and checkpoints measured, a crash that loses acknowledged commits, and restoring to a point in time."
---

# Committed means the log is on disk, not the table

Every five minutes, a service's write latency rises for a minute and then recovers. The traffic is constant. The team finds a setting called `synchronous_commit`, turns it off, and the latency graph becomes flat. Two months later a server crashes. PostgreSQL restarts cleanly, all checks pass, and 781 orders that customers have confirmations for do not exist.

Both events have the same root, the write-ahead log. [Module 07](../07-storage-engines/03-write-ahead-log.md) built one. This chapter is about living with PostgreSQL's.

:::tip[Predict first]
You update one integer in a 100-byte row. How many bytes go to the log? And if you do the same update again a second later? Then: with `synchronous_commit = on`, the server is killed in the middle of a stream of inserts. Can the database contain a row that the client was never told about?
:::

## What COMMIT waits for

An update changes pages in shared buffers, in memory. The changed pages are written to the table files later. What makes the change durable is a description of it in the **write-ahead log** (WAL). `COMMIT` adds one more record and waits until the log is on disk up to that point.

This is fast because the log is written in sequence, and because commits share the wait. While one sync is running, other transactions add their records, and the next sync covers all of them. This **group commit** happens by itself:

| Clients, each committing constantly | Commits/s | Latency |
|---:|---:|---:|
| 1 | 1,235 | 0.81 ms |
| 16 | 12,695 | 1.26 ms |

Sixteen clients get ten times the throughput from the same disk. So "my disk can do 1,200 syncs per second" does not mean 1,200 transactions per second. It is the limit for *one client at a time*. The way around it is more concurrency or [larger transactions](./01-executing-a-query.md).

## Checkpoints and full pages

The log cannot grow forever. A **checkpoint** writes all changed pages to the table files. After that, the log before the checkpoint is no longer needed for recovery. **[Implementation detail — PostgreSQL 18]** One starts every 5 minutes (`checkpoint_timeout`), or earlier when about 1 GB of log has been written (`max_wal_size`), and it spreads its work over 90% of the interval.

A checkpoint has a second effect, and it explains the opening graph. If the server crashes while an 8 KB page is being written, the page can end up half old and half new. A log record that says "change byte 40" cannot repair such a **torn page**. So the first time a page is changed after a checkpoint, PostgreSQL writes the **whole page** to the log. This is `full_page_writes`, and [Module 07](../07-storage-engines/05-btrees.md) explained why it is needed.

The lab looks at the log records of the same one-row update, run twice after a checkpoint:

```text
 record_type | record_length | fpi_length |                     blocks
-------------+---------------+------------+-------------------------------------------------
 HOT_UPDATE  |         15829 |      15636 | 0: fork main blk 19 (FPW)3: fork vm blk 0 (FPW)
 COMMIT      |            46 |          0 |
 HOT_UPDATE  |           175 |          0 | 0: fork main blk 19
 COMMIT      |            46 |          0 |
```

The first update logged 15,829 bytes, and the second 175. The first contains two full pages: the table page and a page of the visibility map, because the table page stopped being "all visible".

Now with 50,000 updates of random rows, twice:

| | WAL written | Of that, full pages |
|---|---:|---:|
| First 50,000 after a checkpoint | **81 MB** | 84% |
| Next 50,000 | 14 MB | 3% |

The same work produces six times as much log right after a checkpoint. That is the wave in the latency graph: after each checkpoint, WAL volume jumps, and it falls as more and more pages have had their first change.

**[Common practice]** So make checkpoints rarer. Raise `max_wal_size` until checkpoints are started by the timer and not by volume, and consider a `checkpoint_timeout` of 15 to 30 minutes. The log then contains fewer full pages. The price is a longer recovery after a crash. You can also set `wal_compression = lz4`, which shrinks the full pages for some CPU time.

`pg_stat_checkpointer` counts both kinds: `num_timed` and `num_requested`. If the second one grows during normal operation, `max_wal_size` is too small.

## What the settings promise

Four settings are often confused. They differ greatly in what they put at risk:

| Setting | If turned off | After a crash |
|---|---|---|
| `synchronous_commit` | `COMMIT` returns before the log is on disk | The last commits may be **missing**. The database is consistent |
| `full_page_writes` | No full pages after a checkpoint | Pages may be **corrupt** |
| `fsync` | PostgreSQL never waits for the disk | **Everything** may be corrupt |
| `data_checksums` | Damaged pages are not noticed | On by default for new clusters since version 18 |

The middle two are never worth it for data that you want to keep. The first is a legitimate choice, as long as somebody has really made it. **[Guaranteed]** [The documentation](https://www.postgresql.org/docs/18/wal-async-commit.html) limits the loss to about three times `wal_writer_delay`, which is 600 ms with the default settings.

The gain is large for a single client. The lab measured 7,031 commits per second instead of 1,235.

You can choose for each transaction. Turn it off for page views, and leave it on for payments:

```sql
BEGIN;
SET LOCAL synchronous_commit = off;
INSERT INTO page_views ...;
COMMIT;
```

## Killing the server

`crash.sh` starts a client that inserts the numbers 1, 2, 3 and so on, each in its own transaction, and notes each one that the server confirmed. After three seconds it kills every PostgreSQL process with `SIGKILL` and restarts the server. Then it compares:

```text
synchronous_commit=on:  last id acknowledged: 3720;  highest id after recovery: 3721;  lost: 0
synchronous_commit=off: last id acknowledged: 11085; highest id after recovery: 10304; lost: 781
```

With `off`, the client was told "committed" 781 times for rows that no longer exist. PostgreSQL recovered perfectly, and no check would report a problem. This is the opening story.

Now look at the first line. The database contains row **3721**, and the client never received a confirmation for it. The commit had reached the disk, and the server died before it could answer. This is not an error, and no setting prevents it. **When a connection breaks during `COMMIT`, the client cannot know whether it happened.** If it simply tries again, the order may exist twice. So operations that matter need a key that makes a repetition harmless, such as a unique request ID that the client creates.

This experiment kills processes and leaves the operating system running. It does not show what a power failure does, which also involves the drive's cache. [Module 07](../07-storage-engines/02-durability-protocols.md) covers that.

## Recovery

After a crash, PostgreSQL goes back to the last checkpoint and replays the log from there. From the same experiment:

```text
LOG:  database system was not properly shut down; automatic recovery in progress
LOG:  redo starts at 5/FD081030
LOG:  redo done at 6/3B742848 ... elapsed: 6.27 s
```

The difference between the two positions is about 1 GB of log, left over from earlier experiments. It took 6 seconds, around 160 MB per second. During that time the database accepts no connections. So `max_wal_size` also decides **how long a restart can take**. With 50 GB of log on a slower disk, that is many minutes.

## Going back in time

A replica does not protect you from mistakes. `DROP TABLE` reaches it within milliseconds. What helps is **point-in-time recovery** (PITR). Take a full copy of the files from time to time (a *base backup*), and keep every segment of the log after it (the *archive*). Then you can rebuild the database as it was at any moment since the backup.

`pitr.sh` plays it through in a temporary cluster:

```text
orders when the base backup is taken:  1000
orders just before the mistake:        1500
the table is gone; restoring the backup and replaying the archive up to 2026-12-25 02:02:01.77+00
orders in the restored cluster:        1500
  recovery stopping before commit of transaction 755, time 2026-12-25 02:02:02.84+00
```

The backup contained 1,000 rows. The other 500 came from the archive, and replay stopped right before the `DROP TABLE`.

Two numbers describe any recovery plan:

- **RPO**, the recovery *point* objective: how much data may be lost? With an archive, that is the time since the last archived segment. Each segment is 16 MB, so on a quiet database it can be old. `archive_timeout` forces a new one at regular intervals.
- **RTO**, the recovery *time* objective: how long may it take? That is copying the base backup plus replaying the log. For a terabyte with a week-old backup, it can be most of a day.

**[Common practice]** Use a proven tool, such as pgBackRest or WAL-G, instead of your own `archive_command`. Whichever you use, restore from it regularly and automatically. A backup that nobody has ever restored is a hope.

## What breaks this design?

- **The archive fails silently.** If `archive_command` does not succeed, PostgreSQL keeps every segment until it does. The disk fills up, and the database stops. Alert on `pg_stat_archiver.failed_count` and on the size of `pg_wal`.
- **At 10× the write volume**, replaying the log takes longer than you planned, because replay is mostly done by one process. An RTO that was measured a year ago is no longer true.
- **Bulk loads.** They write everything twice, once to the log and once to the table, and push out checkpoints. Load in batches, and create the indexes afterwards.
- **Latency on shared storage.** On network-attached disks, a sync often takes several milliseconds. Everything in this chapter's first table gets slower by that factor.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/08-wal.sql
./commit.sh          # what each durability level costs, a minute
./crash.sh on && ./crash.sh off
./pitr.sh
```

PostgreSQL 18.7 in Docker, Ryzen 7 5800U, WDC SN530 SSD, ext4. `pgbench` runs inside the container over a Unix socket, so there is no network in the commit numbers. `crash.sh` kills only this lab's container.

## Exercises

1. **Estimation.** A service performs 3,000 updates per second on random rows of a 200 GB table, with a checkpoint every 5 minutes. Estimate the WAL per second right after a checkpoint and at a steady state. What changes with a checkpoint every 30 minutes?
2. **Debugging.** `pg_wal` has grown to 400 GB, although `max_wal_size` is 4 GB. Name three causes that this module has covered, and the query for each.
3. **Design.** For each of these, choose a `synchronous_commit` setting and defend it: payments, a shopping cart, click tracking, an audit log, and session tokens.
4. **Implementation.** Change `crash.sh` so that the client repeats the one uncertain insert after recovery, with `ON CONFLICT DO NOTHING`. Show that nothing is lost and nothing is duplicated.

## Common misconceptions

- **"After `COMMIT`, my row is in the table file."** It is in the log. The table file may follow minutes later.
- **"`synchronous_commit = off` can corrupt the database."** It can lose the last commits. `fsync = off` corrupts.
- **"No answer to the commit means that it failed."** It means that you do not know.
- **"We have a replica, so we have a backup."** A replica copies your mistakes, immediately.

## Interview perspective

"What does the database guarantee when `COMMIT` returns?" A weak answer is "the data is saved". A strong answer says that the log record is on stable storage *under the current settings*, that the table pages follow later, and what a crash at each moment would leave behind. Good follow-ups are "the connection dropped during the commit, what now?" and "when did you last test your restore?"

## Solution to the prediction

**15,829 bytes the first time and 175 the second.** The first change to a page after a checkpoint logs the whole page, and here two of them.

**Yes.** Row 3721 was on disk, but its confirmation was never sent. An acknowledged commit is always there. An unacknowledged one *may* be.

## Summary

`COMMIT` waits for the log, and the table follows at the next checkpoint. The first change to each page after a checkpoint logs the whole page, so frequent checkpoints multiply the log volume. Turning off `synchronous_commit` risks the last half second of confirmed work, and turning off `fsync` risks everything. A broken connection during a commit leaves you uncertain, so make operations repeatable. And only a restore proves that a backup works.

## Further reading

- [Reliability and the Write-Ahead Log](https://www.postgresql.org/docs/18/wal.html) — PostgreSQL 18 (type: documentation). Short, and worth reading completely.
- [Continuous Archiving and PITR](https://www.postgresql.org/docs/18/continuous-archiving.html) — PostgreSQL 18 (type: documentation). Includes incremental backups and timelines.
- [GitLab.com database incident, January 31, 2017](https://about.gitlab.com/blog/postmortem-of-database-outage-of-january-31/) — GitLab (type: postmortem). Five backup methods, and none of them worked when it mattered.
