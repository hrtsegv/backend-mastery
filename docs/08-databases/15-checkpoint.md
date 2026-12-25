---
title: "Checkpoint: one outage, three causes"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 08: untangle an incident with a flipped plan, a lock queue and a lagging replica, then solve problems on isolation, failover, pool sizing, indexing and data models."
---

# Checkpoint: one outage, three causes

Set aside 120 minutes. Part A is one large incident, and Parts B to F are shorter. Work in writing. For each part, commit to an answer before you open the solution.

:::warning[Attempt first]
In an incident, nobody shows you the solution next to the evidence. If you read the solutions early, you will recognize them, and you will learn little about whether you could have found them.
:::

The incident is constructed. Its numbers are not from one real event, but each mechanism in it was measured in this module's lab. You can reproduce all of them.

## Part A: the incident (50 minutes)

A document service runs on one PostgreSQL 18 primary and one asynchronous replica. It has 20 instances with 10 connections each. One customer, tenant 1, owns 90% of all documents.

**Timeline**

| Time | Event |
|---|---|
| 14:00 | Deployment. The changelog says: "Report query now uses bind parameters instead of building the SQL string (security)" |
| 14:05 | Reports for tenant 1 are slow. Nobody is alerted |
| 14:20:00 | The deployment of another team starts a migration: `ALTER TABLE documents ADD COLUMN archived_at timestamptz` |
| 14:20:05 | Every endpoint returns errors, including those that do not use `documents` |
| 14:24 | On call sends all reads to the replica. Most errors disappear |
| 14:26 | Customers report: "I saved my document, and my changes are gone" |

**Evidence 1.** From the primary at 14:21:

```text
 pid  | state               | wait_event_type | xact_age | blocked_by | query
------+---------------------+-----------------+----------+------------+---------------------------------------------
 4101 | active              |                 | 00:01:52 | {}         | SELECT ... FROM documents d JOIN authors a ... WHERE d.tenant = $1
 4377 | idle in transaction | Client          | 00:03:10 | {}         | SELECT ... FROM documents d JOIN authors a ... WHERE d.tenant = $1
 5020 | active              | Lock            | 00:01:00 | {4101,4377}| ALTER TABLE documents ADD COLUMN archived_at timestamptz
 5033 | active              | Lock            | 00:00:59 | {5020}     | SELECT ... FROM documents WHERE id = $1
 5034 | active              | Lock            | 00:00:59 | {5020}     | SELECT ... FROM documents WHERE id = $1
 ...  | (196 more like 5033)
```

**Evidence 2.** The report, run by an engineer in `psql` with the value written into the query, and then the plan that `auto_explain` logged from the application:

```text
-- psql: WHERE d.tenant = 1                                        Execution Time: 3,900 ms
 Hash Join  (cost=... rows=9,008,000 ...) (actual rows=9,000,000 loops=1)

-- application, connection open since 14:01                        Execution Time: 141,000 ms
 Nested Loop  (cost=... rows=20,000 ...) (actual rows=9,000,000 loops=1)
   ->  Index Scan using documents_tenant_idx on documents d (rows=20,000) (actual rows=9,000,000 loops=1)
         Index Cond: (tenant = $1)
   ->  Index Scan using authors_pkey on authors a (rows=1) (actual rows=1 loops=9000000)
```

**Evidence 3.** From the application's report handler:

```go
tx, _ := pool.Begin(ctx)
defer tx.Rollback(ctx)
rows, _ := tx.Query(ctx, reportSQL, tenantID)
pdf := render(rows)
url, err := storage.Upload(ctx, pdf) // object storage, 5 s to 4 min
```

**Evidence 4.** From the replica at 14:27. Its setting is `max_standby_streaming_delay = 5min`, "so that reports are not cancelled":

```text
LOG:  recovery still waiting after 1000.077 ms: recovery conflict on lock
DETAIL:  Conflicting process: 902.

 pid | state  | xact_age | query
-----+--------+----------+------------------------------------------------
 902 | active | 00:03:40 | SELECT ... FROM documents ... (nightly export, started by hand)

 received up to    | replayed up to
 4A/91C03D28       | 4A/8E1177F0        (difference: about 60 MB, growing)
```

**Your tasks**

1. Draw the chain of causes. For each arrow, name the mechanism and the evidence.
2. Why did endpoints fail that never touch `documents`?
3. Why did the engineer's test in `psql` look harmless? What proves your explanation?
4. Why is the replica behind? Which decision during the incident made this visible to customers?
5. It is 14:21. Write down your actions in order. Which single action ends the outage fastest, and what does it not solve?
6. Propose permanent fixes and alerts. Which alert would have fired first?

<details>
<summary>Solution to Part A</summary>

**1. The chain**

```mermaid
flowchart TB
    D["14:00 bind parameters"] --> G["Generic plan from the 6th execution on each connection"]
    G --> S["Report takes 141 s instead of 4 s"]
    U["Upload inside the transaction"] --> I["Transactions stay open for minutes"]
    S --> I
    I --> Q["ALTER TABLE waits for ACCESS EXCLUSIVE"]
    Q --> R["All reads of documents wait behind it"]
    R --> P["All 200 connections are used up"]
    P --> O["Every endpoint fails"]
    Q --> L["Once granted, the lock is replayed on the replica"]
    E["Export on the replica"] --> W["Replay waits for up to 5 min"]
    L --> W
    W --> X["Stale reads after the switch"]
```

- **Generic plan.** Evidence 2 shows `tenant = $1` in the slow plan and an estimate of 20,000 rows, where 9 million were found. Without knowing the value, the planner assumes an average tenant. It chose a nested loop, which then ran 9 million lookups. Before 14:00 the value was part of the SQL text, so that every plan was made for the real tenant. ([Chapter 4](./04-the-planner.md))
- **Long transactions.** Session 4101 is a slow report. Session 4377 has *finished* its query and is uploading a file (Evidence 3). Both hold `ACCESS SHARE` on `documents` until their transactions end.
- **Lock queue.** `ALTER TABLE` waits for both. The reads do not conflict with the reports, but they queue behind the `ALTER TABLE` (`blocked_by = {5020}`). ([Chapter 7](./07-locking.md))

**2. The other endpoints.** 20 × 10 = 200 connections, and 198 of them wait for this lock. The rest are the two reports. A request for another table finds no free connection. The lock is on one table, and the *pool* is shared by all.

**3. The test in `psql`.** The engineer typed the value, so the planner made a custom plan. Proof: `SET plan_cache_mode = force_generic_plan; PREPARE ...; EXPLAIN ANALYZE EXECUTE ...(1)` shows the nested loop in `psql` as well. The counters `generic_plans` and `custom_plans` in `pg_prepared_statements` confirm it, but only from within the affected connection.

**4. The replica.** The `ALTER TABLE` was finally granted on the primary, and its `ACCESS EXCLUSIVE` lock was sent with the log. On the replica it conflicts with the export (process 902). Because of `max_standby_streaming_delay = 5min`, the replay waits, and **all** changes behind that point wait as well, for every table. The log had been received, as the difference shows, but not replayed. Then on call sent the reads there. The decision restored availability and gave up freshness, and nobody had checked the lag. ([Chapter 9](./09-replication-and-failover.md))

**5. Actions at 14:21**

1. Save the output of `pg_stat_activity`. It takes seconds, and the evidence disappears with the next step.
2. **Cancel the `ALTER TABLE`**: `SELECT pg_cancel_backend(5020)`. The 198 reads continue at once, because they only waited for it. This is the fastest action, it costs nothing, and it can be repeated.
3. End 4377 with `pg_terminate_backend`. It is idle, so there is no query to cancel. Cancel 4101 if it can be repeated.
4. Stop the migration tool, so that it does not try again.
5. Set `ALTER ROLE app SET plan_cache_mode = force_custom_plan` and let the connections be renewed, or roll back the 14:00 release.

Step 2 ends the outage. It does not repair the slow report, and the next migration would cause the same outage. Ending both reports instead would also have worked, and the migration would then have finished within milliseconds. But it costs two customers their reports, and it only helps if you find *every* session that holds the lock. Cancelling the one that waits has no such conditions.

**6. Permanent fixes**

- The report: use a custom plan for this statement, for example with `plan_cache_mode` set by `SET LOCAL`. Keep the bind parameters, because they are correct.
- The handler: read the rows, end the transaction, and *then* upload. Set `idle_in_transaction_session_timeout` as a safety net.
- Migrations: `lock_timeout` of a few hundred milliseconds with retries, and a check for long transactions before starting.
- The pool: a `statement_timeout` for the application role, and a separate pool for reports.
- The replica: one replica for exports with a long delay, and another for application reads with a short one. The switch of reads must depend on the measured lag.

**Alerts.** "Oldest transaction older than 60 s" would have fired **shortly after 14:05**, a quarter of an hour before the outage. Next come sessions waiting for locks for more than 5 s, use of the pool above 80%, and replay lag above 10 s.

**What a weak answer misses.** It names the `ALTER TABLE` as "the cause" and stops there. The migration was harmless on any other day. It also misses 4377, which is easy to overlook because it does nothing. Weaker still is the proposal to increase the pool: 400 connections would have been used up five seconds later.

**Follow-ups.** What would have happened with `lock_timeout` set but the plan still wrong? (No outage, and a slow report. That is the point of independent safety nets.) Why did the slow report appear only some minutes after the deployment? (Each connection needs five executions first.)

</details>

## Part B: the voucher (15 minutes)

A voucher may be used 100 times in total. The code, at read committed:

```go
tx.QueryRow(ctx, "SELECT count(*) FROM redemptions WHERE voucher = $1", v).Scan(&n)
if n >= 100 { return ErrUsedUp }
tx.Exec(ctx, "INSERT INTO redemptions (voucher, customer) VALUES ($1, $2)", v, c)
```

After a campaign there are 104 redemptions.

1. Name the anomaly. Would `REPEATABLE READ` prevent it?
2. Would `SELECT ... FOR UPDATE` on the matching redemptions prevent it?
3. Give two correct solutions and compare them at 2,000 attempts per second for the same voucher.

<details>
<summary>Solution to Part B</summary>

**1.** It is **write skew**. Several transactions read the same condition (99 used), and each inserts a *different* row. At `REPEATABLE READ` each of them sees its own snapshot with 99, no row is changed twice, and all commit.

**2. No.** `FOR UPDATE` locks the rows that exist. The problem comes from rows that do not exist yet. (PostgreSQL also rejects `FOR UPDATE` together with `count(*)`.)

**3.**

- **A counter with a condition:** `UPDATE vouchers SET used = used + 1 WHERE id = $1 AND used < 100`, and insert the redemption in the same transaction if one row was changed. The condition is checked again on the newest version after waiting. Everyone queues for one row. With a commit of about 1 ms, that is at most around 1,000 per second, and the attempts after the hundredth are cheap, because they change nothing.
- **`SERIALIZABLE` with retries.** It is correct without changing the schema. At 2,000 attempts per second on *one* voucher, nearly all transactions conflict, and most of the work is retries.

The counter is better here, because the conflict is certain. Waiting in line beats failing and starting over. Serializable would be better if the rule were complicated and conflicts were rare. ([Chapter 6](./06-isolation-levels.md))

A **weak answer** says "use a transaction". There was one.

</details>

## Part C: the failover (15 minutes)

At 03:12:07 a primary loses its network. At 03:12:40 an automatic script promotes the asynchronous replica, whose replay was 1.5 s behind. At 03:14 the old primary's network returns. The script never spoke to it again. On average there are 400 orders per second.

1. How many confirmed orders are missing on the new primary?
2. What else could have happened between 03:12:07 and 03:14, and what does it depend on?
3. Would `synchronous_commit = on` with this one replica have been the solution?

<details>
<summary>Solution to Part C</summary>

**1. Up to about 600.** 1.5 s × 400/s. Precisely, what counts is what the replica had *received*, not what it had replayed, because received log is still replayed on promotion. So 600 is an upper limit if the lag was in the replay.

**2. Split brain.** The old primary kept running. Clients that could still reach it, for example on the same side of the network, went on writing there until 03:14 and possibly afterwards. Those orders are on a different timeline. How many depends on which clients were on which side, and on how they learn about the new primary. After 03:14 it is even more dangerous, because the old primary is reachable again and looks healthy. Nothing had *fenced* it.

**3. Only partly.** The primary could then not have confirmed any order that the replica did not have, so nothing confirmed would be lost. But with one synchronous replica, the primary stops committing whenever the *replica* is unavailable. You need at least two (`ANY 1 (a, b)`). And split brain is prevented by agreement and fencing, not by synchronous replication, although the old primary would at least have been unable to commit. ([Chapter 9](./09-replication-and-failover.md))

**Fix:** a tool with leader election and an expiring lease, such as Patroni, or a managed service. Then practice it. Compare the received positions before promoting, and rebuild the old primary with `pg_rewind` before it may join again.

</details>

## Part D: the pool (10 minutes)

A measurement with your workload shows 9,000 transactions per second at 48 active connections, at 5 ms each. At 200 connections it is 6,500. You run 60 instances and want to be able to double that. The service holds a transaction open for 5 ms on average, and at peak needs 7,000 transactions per second.

1. How many connections are busy at peak? Is one database server enough?
2. How large may the pool of each instance be without a pooler, during a deployment that runs all instances twice?
3. What do you propose, and what must be checked in the code?

<details>
<summary>Solution to Part D</summary>

**1.** By [Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md): 7,000/s × 0.005 s = **35 busy connections**. That is below the peak at 48, so one server is enough, with 22% to spare in throughput. This is not much. Plan the next step now.

**2.** 120 instances now need to share about 48: **0.4 connections each**. That is impossible. With a pool of only 2 per instance there are already 240 connections, and at 200 throughput was measurably lower.

**3.** PgBouncer in transaction mode with a pool of about 45, at least two processes, and 5 to 10 connections per instance to PgBouncer. Check the code for `SET` without `LOCAL`, session-level advisory locks, `LISTEN`, temporary tables and SQL `PREPARE`. Set timeouts per role. Give migrations a direct connection. Also look for transactions that wait for something outside the database, because each one now occupies one of 45. ([Chapter 10](./10-connection-pooling.md))

</details>

## Part E: the index (15 minutes)

`tickets` has 40 million rows (12 GB): `id bigint`, `team_id int` (2,000 teams), `status text` (3% are open), `updated_at timestamptz`, `subject text`, `body text`. Every change to a ticket sets `updated_at`. The queries:

- **Q1**, 800/s: the 20 most recently updated open tickets of a team.
- **Q2**, 50/s: the number of open tickets of a team.
- **Q3**, once a day: tickets that have not been updated for a year, for archiving.

1. Propose indexes. Estimate the number of entries that Q1 reads, and the size of the index.
2. Which cost do your indexes add to each ticket update?
3. After a month, Q2 has become ten times slower. What do you check?

<details>
<summary>Solution to Part E</summary>

**1.** One index serves Q1 and Q2:

```sql
CREATE INDEX CONCURRENTLY tickets_open ON tickets (team_id, updated_at DESC) WHERE status = 'open';
```

Q1 reads **20 entries**, from the beginning of the team's block. There are 1.2 million open tickets, about 600 per team, and Q2 counts those with an index-only scan. An entry takes 16 bytes of key, 8 of header and 4 of line pointer, so roughly 1.2 M × 28 B ≈ 34 MB, plus free space: **about 40 MB**, against more than 1 GB for an index on all rows.

Q3 runs once a day. A sequential scan of 12 GB takes seconds to a minute, and does not justify a second index on a column that changes constantly. If it disturbs others, run it on a replica. A BRIN index does not help, because the order of `updated_at` has nothing to do with the physical order.

**2.** `updated_at` is now in an index, so updates of these tickets are **no longer HOT**: each one writes a new entry in *every* index of the table that contains the row. ([Chapter 2](./02-physical-layout.md)) That is the price for Q1. It is acceptable if tickets are read far more often than changed. The condition `status = 'open'` does *not* preserve HOT for closed tickets, because PostgreSQL looks at whether an indexed column changed and not at whether the row is in the index.

**3.** First, `Heap Fetches` in the plan of Q2. Constant updates clear the visibility map, and the index-only scan has to visit the table. Then compare `last_autovacuum` and `n_dead_tup`. With the default of 20%, autovacuum only starts after 8 million dead rows. Set `autovacuum_vacuum_scale_factor = 0.01` for this table. If vacuum runs and does not help, look for a long transaction. ([Chapter 3](./03-indexes-in-practice.md), [Chapter 5](./05-mvcc.md))

</details>

## Part F: the choice (15 minutes)

For each system, choose PostgreSQL, a wide-column or key-value store, or a combination. Give the partition key where you need one, and the question that would make you regret the decision.

1. An online shop with 50 orders per second, stock, vouchers and refunds.
2. Measurements from 2 million sensors, each once every 10 seconds. They are read by sensor and time range, and deleted after 90 days.
3. Session data for 30 million users: read on each request, 40,000 per second, expires after a day.

<details>
<summary>Solution to Part F</summary>

**1. PostgreSQL.** The rules span several entities (stock, payment, voucher), reports are certain to come, and 50 per second is far below what one server can do. *Regret:* hardly any. A flash sale on one product would be a hot row, and it would be one in any database.

**2. A wide-column store.** 200,000 writes per second is several times what this module's laptop reached with small commits, and the only access pattern is fixed. Partition key `(sensor, day)`, clustering by time: 8,640 rows per partition. Let the data expire with a TTL. Whole days age together, so that nobody reads across tombstones. *Regret:* "Which sensors measured more than 80 °C yesterday?" has no key. Send a copy to an analytics system from the start. PostgreSQL with batches of thousands of rows and daily partitions is a legitimate alternative, if you are willing to operate it at its limit.

**3. A key-value store** with the session ID as its key and a TTL. The value is read as a whole, there are no rules between sessions, and 40,000 per second on individual keys spreads evenly. *Regret:* "End all sessions of this user" needs a second index by user. Clarify that before you start, because it is a security requirement and not an extra. Module 09 discusses whether losing sessions is acceptable.

The choice is worth less than the reasoning. A different answer with a named constraint is better than this one without.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | Finds the lock queue and the long transaction | Connects all three causes, explains `psql` against the application, cancels the `ALTER TABLE` first, and names the alert that comes earliest |
| B | Names write skew | Explains why `FOR UPDATE` cannot help, and chooses by the rate of conflicts |
| C | Calculates the loss | Separates lost writes from split brain, and received from replayed |
| D | Calculates 35 and 0.4 | Lists what breaks in transaction mode, before switching |
| E | Partial index in the right order | Sees the loss of HOT updates and the visibility map |
| F | Sensible choices | Names the question that would prove each choice wrong |

**Ready to go on:** solid in all parts and strong in A plus two others. If Part A was hard, repeat `locklab`, `sql/04-planner.sql` and `replication.sh`, and write a sentence for each about what you would see in `pg_stat_activity`.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). [Module 09](../09-caching/index.md) puts a cache in front of this database and asks when that helps. Module 12 takes up replication and consistency where Chapters 9 and 14 stopped.
