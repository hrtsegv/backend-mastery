---
title: "A bad plan is usually a bad row count"
sidebar_label: The planner
description: "How PostgreSQL chooses a plan: statistics, the cost formula worked by hand, three join methods measured, and five ways an estimate goes wrong, including the generic plan that appears on the sixth execution."
---

# A bad plan is usually a bad row count

A service starts up and serves its largest customer's report in 0.4 seconds. Then again, and again. From the sixth request on, the same report takes 1.7 seconds, and it stays that way until the service is restarted. Nothing else changed: not the code, the data, the statistics or the load.

The database did exactly what it is documented to do. To see why, you have to know what the planner knows, which is much less than you might expect.

:::tip[Predict first]
You join 500,000 customers to their 2 million orders. PostgreSQL can look up each customer's orders in an index, or build a hash table and read both tables completely. Which is faster? And what if you want only 10 customers? Now the opening story: what is special about the *sixth* execution?
:::

## What the planner does

SQL says what you want and not how to get it. For most queries there are many ways: which index to use, which table to read first, how to join. The **planner** lists candidates, estimates the cost of each and takes the cheapest. It never tries them out. All it has are estimates, and they are built in two steps:

1. **How many rows** will each step produce? This comes from statistics about your data.
2. **What does it cost** to process that many? This comes from a formula.

The formula is rarely the problem. The row counts often are.

## The cost formula, by hand

Costs have no unit. By convention, reading one page in sequence costs 1.0, and everything else is relative to that. **[Implementation detail — PostgreSQL 18 defaults]**

| Setting | Default | Charged for |
|---|---:|---|
| `seq_page_cost` | 1.0 | A page read in sequence |
| `random_page_cost` | 4.0 | A page read by jumping to it |
| `cpu_tuple_cost` | 0.01 | Processing a row |
| `cpu_operator_cost` | 0.0025 | Evaluating a comparison or function |

`SELECT * FROM orders WHERE amount > 900` on the lab's table reads 12,739 pages holding 2,000,000 rows, and compares each row once:

```text
12,739 × 1.0  +  2,000,000 × 0.01  +  2,000,000 × 0.0025  =  37,739

 Seq Scan on orders  (cost=0.00..37739.00 rows=206816 width=20)
```

It matches exactly. The two numbers in `cost=0.00..37739.00` are the cost before the first row comes out and the cost of all rows. The first one matters when you only want a few.

**[Common practice]** The default `random_page_cost` of 4.0 comes from spinning disks, with an allowance for caching. On SSDs, many teams lower it to around 1.1, which makes the planner choose indexes more readily. Change it for the whole system based on measurements, and not to fix one query.

## Where row counts come from

`ANALYZE` reads a random sample of each table (30,000 rows with the default settings) and stores a summary per column: the share of NULLs, the number of distinct values, a list of the most common values with their frequencies, and a histogram of the rest. Autovacuum runs it after enough rows have changed. You can read the summary in the `pg_stats` view.

For `status = 'pending'`, the planner finds `pending` in the list of common values, reads its frequency and multiplies by the number of rows. For `amount > 900`, it works out how much of the histogram lies above 900. For a value not on the list, it assumes an average value.

This works surprisingly well for one condition on one column. Errors grow when estimates are combined.

## Three ways to join

| Method | How it works | Good when |
|---|---|---|
| **Nested loop** | For each row on the left, look up its matches on the right, usually through an index | The left side is small |
| **Hash join** | Build a hash table from the smaller side, then read the larger side once | Both sides are large, joined with `=` |
| **Merge join** | Walk through both sides in sorted order | Both are already sorted, for example by an index |

The lab forces each method in turn for three sizes of the left side:

| Customers | Nested loop | Hash join | Merge join |
|---:|---:|---:|---:|
| 10 | **0.1 ms**, 71 pages | 115 ms, 12,743 pages | **0.0 ms**, 45 pages |
| 1,000 | 3.9 ms, 7,000 pages | 132 ms, 12,745 pages | **1.4 ms**, 4,010 pages |
| 500,000 | 1,393 ms, 3,505,399 pages | **653 ms**, 18,415 pages | 1,024 ms, 2,004,217 pages |

No method is "the fast one". The hash join costs about the same whatever you ask for, because it reads the whole orders table. The nested loop's cost grows with every row on the left. So the choice depends on one number: **how many rows come from the left side?** If the planner believes 10 and gets 500,000, it picks a method that reads 190 times as many pages as necessary. In the lab everything was in memory. With real disk reads, this mistake is the difference between a second and many minutes.

## Reading `EXPLAIN ANALYZE`

`EXPLAIN` shows the plan and estimates. `EXPLAIN ANALYZE` also runs the query and shows what happened. PostgreSQL 18 includes page counts automatically; on older versions write `EXPLAIN (ANALYZE, BUFFERS)`.

```text
 Nested Loop  (cost=0.72..8.76 rows=1 width=0) (actual rows=300000.00 loops=1)
   Buffers: shared hit=901039 read=821
   ->  Index Scan using events_kind_idx on events e
         (cost=0.30..4.32 rows=1 width=4) (actual rows=300000.00 loops=1)
   ->  Index Only Scan using customers_pkey on customers c
         (cost=0.42..4.44 rows=1 width=4) (actual rows=1.00 loops=300000)
```

Read it like this:

1. **Start at the innermost line** and compare the estimated `rows` with the actual ones. The first large difference, from the inside out, is where the plan went wrong. Everything above it follows from that. Here it is the first scan: 1 expected, 300,000 found.
2. **Multiply by `loops`.** Rows and times are averages per execution. The inner scan returned one row, 300,000 times.
3. **Look at the buffers.** Page counts are repeatable, and times are not. `read` means that the page was not in PostgreSQL's own cache. It may still have come from the operating system's cache.

## Five ways the count goes wrong

**1. The statistics are old.** The plan above ran right after 300,000 rows of a new kind had been loaded into a table of 1,000. The statistics still said that this kind did not exist. After `ANALYZE`, the planner expected 299,977 rows, chose a hash join, and read 7,304 pages instead of 901,860. So run `ANALYZE` after every bulk load, in the same script.

**2. The columns are related.** For several conditions, the planner multiplies their probabilities, as if they were independent. But a zip code determines its city, and the city its region. The lab filters on all three:

```text
estimated: 500,000 × 1/1000 × 1/100 × 1/10  →  1 row        actual: 500
```

You can tell PostgreSQL about the relationship:

```sql
CREATE STATISTICS customers_place (dependencies) ON region, city, zip FROM customers;
ANALYZE customers;                                           -- now estimates 498
```

In the lab, correcting this did not change the plan. The query was small, and a hash join was right either way. That is typical: a wrong estimate is a *risk*, and it does damage when the data grows or another join is added on top.

**3. The plan is generic.** This is the opening story, covered below.

**4. The matching rows are not where the planner thinks.** Consider `WHERE state = 'failed' ORDER BY created_at LIMIT 10` on 2 million jobs, with an index on `created_at`. About 1% have failed. The planner reasons: walk through the index in order, every hundredth job will match, so I'll have ten after about a thousand. But the failures were all recent. The scan read and threw away 1,980,000 jobs before the first match:

```text
 Limit  (cost=0.43..38.65 rows=10 width=15) (actual rows=10.00 loops=1)
   ->  Index Scan using jobs_created_at_idx on jobs
         Rows Removed by Filter: 1980000
 Execution Time: 237.762 ms
```

Its count of failed jobs was right. Its assumption that they were spread evenly was wrong, and no statistic records that. An index on `(state, created_at)` brings the query to 0.09 ms, because it needs no assumption. A `LIMIT` query that suddenly becomes slow is very often this.

**5. The planner cannot see the value.** Conditions such as `WHERE f(x) = 7` or `data->>'k' = 'v'` have no statistics unless there is an expression index or `CREATE STATISTICS` for the expression. The planner then uses a fixed guess, such as 0.5% of the table.

## The sixth execution

Planning takes time, so a prepared statement can reuse a plan. But the best plan may depend on the parameter. PostgreSQL has two options:

- A **custom plan** is made for this parameter value, each time.
- A **generic plan** is made once, without knowing the value.

**[Implementation detail — PostgreSQL 18]** [The documented rule](https://www.postgresql.org/docs/18/sql-prepare.html): the first five executions get custom plans. Then PostgreSQL makes a generic plan and compares its *estimated* cost with the average of those five. If it is not much higher, the generic plan is used from then on.

In the lab, one tenant owns 900,000 of a million documents and 500 others share the rest. The statement is prepared once and executed eight times for the large tenant:

```text
 execution | join_method |      plan_uses      | estimated_rows |  ms
-----------+-------------+---------------------+----------------+------
         1 | Hash Join   | custom (tenant = 1) |         900800 |  381
         5 | Hash Join   | custom (tenant = 1) |         900800 |  394
         6 | Nested Loop | generic ($1)        |           2000 | 1687
         8 | Nested Loop | generic ($1)        |           2000 | 1689
```

Without a value, the planner assumes an average tenant: a million rows divided by 501 tenants, about 2,000. For 2,000 rows a nested loop looks very cheap, far cheaper than the five custom plans. So the generic plan wins the comparison *because* its estimate is wrong.

This matters in Go because pgx prepares every query automatically and caches it per connection. It also explains why the problem is hard to reproduce. Pasting the query into `psql` with the real value produces a custom plan, which is fine. To see what the application gets, use:

```sql
SET plan_cache_mode = force_generic_plan;
PREPARE q(int) AS SELECT ... WHERE tenant = $1;
EXPLAIN (ANALYZE) EXECUTE q(1);
```

The fix is `plan_cache_mode = force_custom_plan`, for the one query or the role that needs it. You pay for planning on every execution, which was [45 µs for a simple query](./01-executing-a-query.md) and can be milliseconds for a large join. It is the right trade when tenants differ a lot in size.

## What breaks this design?

- **Growth flips plans.** Costs change smoothly, but the choice between two plans is a switch. A table can grow for a year with no visible effect until one Tuesday the other plan becomes "cheaper". If its estimate is wrong, latency jumps by 100× without any deployment. This is why the [checkpoint](./15-checkpoint.md) starts there.
- **More joins multiply errors.** If each join's estimate is off by 3×, five joins can be off by 3⁵ = 243×.
- **Hints are not part of PostgreSQL.** The `pg_hint_plan` extension adds them. A hint fixes today's plan and also freezes it, so it will not follow when the data changes. First correct the estimate, then add the index that makes the choice obvious, and use hints last.
- **`enable_nestloop = off` is a diagnostic tool.** Use it in a session to see what the alternative would have cost. Do not leave it on in production, where it affects every query.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/04-planner.sql     # about 40 s
```

The numbers are from PostgreSQL 18.7 in Docker on a Ryzen 7 5800U, with default planner settings and parallel query turned off. The page counts and estimates should be close to yours, although `ANALYZE` samples at random, so they vary a little.

## Exercises

1. **Estimation.** A table has 50,000 pages and 5 million rows. Compute the cost of a sequential scan with two comparisons per row. Then estimate the cost of fetching 10,000 scattered rows through an index with `random_page_cost` at 4.0 and at 1.1. Which plan wins in each case?
2. **Debugging.** A query is slow in the application and fast in `psql`. List four possible reasons, and the command that tells them apart.
3. **Implementation.** In the lab, change the tenants so that the largest has 30% of the rows. Does the sixth execution still switch? Is it still slower? Explain both.
4. **Design.** Your product has 10,000 small tenants and 5 huge ones on the same tables. Compare `force_custom_plan`, a separate partition for each huge tenant, and separate databases.

## Common misconceptions

- **"The planner ignored my index, so it needs a hint."** Usually it expects too many rows for the index to pay off. Check whether that is true.
- **"The estimated cost is in milliseconds."** It is in units of one sequential page read, and it only serves to compare plans of the same query.
- **"Prepared statements are always faster."** They save parsing and planning. In the lab they cost 1.3 seconds per execution.
- **"`ANALYZE` and `VACUUM` are the same thing."** `ANALYZE` refreshes statistics. `VACUUM` removes dead rows. Autovacuum happens to run both.

## Interview perspective

"This query became slow overnight. What do you do?" Weak answers begin with adding an index. A strong answer begins by getting the *actual* plan, with `EXPLAIN ANALYZE` or `auto_explain`, and finding the first step where estimated and actual rows disagree. Then it names the cause (old statistics, related columns, a generic plan, uneven distribution), and says how to confirm it before changing anything.

## Solution to the prediction

**For all 500,000 customers, the hash join wins**, 653 ms against 1,393 ms, because it reads each page once and the nested loop visits 3.5 million. **For 10 customers, the nested loop wins by a factor of 1,000**, because the hash join reads the whole orders table anyway.

**The sixth execution** is the first at which PostgreSQL may use a generic plan, one that does not know which customer it is for.

## Summary

The planner turns row estimates into costs and picks the cheapest plan. The formula is simple, and the estimates are where it fails: old statistics, related columns, generic plans, unevenly placed rows, and values it cannot see. In `EXPLAIN ANALYZE`, find the innermost step where expected and actual rows differ. Fix the estimate, or add an index that makes it irrelevant.

## Further reading

- [Using EXPLAIN](https://www.postgresql.org/docs/18/using-explain.html) and [How the Planner Uses Statistics](https://www.postgresql.org/docs/18/planner-stats-details.html) — PostgreSQL 18 (type: documentation). The second works through each estimate with numbers.
- [How Good Are Query Optimizers, Really?](https://www.vldb.org/pvldb/vol9/p204-leis.pdf) — Leis et al., VLDB 2015 (type: paper). Measures that wrong row counts hurt far more than wrong cost models.
- [`plancache.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/utils/cache/plancache.c) — PostgreSQL 18 (type: source). Read `choose_custom_plan`. The rule about five executions is a few lines long.
