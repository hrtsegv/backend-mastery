---
title: "Two correct transactions can break a rule together"
sidebar_label: Isolation levels
description: "Isolation levels as the anomalies they allow, tested against a real PostgreSQL: lost updates, write skew, snapshot isolation, how serializable detects conflicts, and how to choose and retry."
---

# Two correct transactions can break a rule together

A hospital requires at least one doctor on call. Alice and Bob are both on call, and both feel ill. At the same moment, each clicks "leave". For each of them the application checks that two doctors are on call, which is true, and takes one off. Both transactions commit without an error. Now nobody is on call.

Each transaction was correct. If they had run one after the other, in either order, the second would have been refused. Only running them together broke the rule. Isolation levels are about which of these combinations the database allows.

:::tip[Predict first]
PostgreSQL's `REPEATABLE READ` gives each transaction a frozen view of the whole database. Does it prevent the hospital's problem? And if you test the unprotected version with 8 concurrent clients and 5,000 pairs of doctors, how often will you see the rule broken in 15,000 transactions?
:::

## Five anomalies

An *anomaly* is a result that could not have happened if the transactions had run one at a time.

| Anomaly | What happens |
|---|---|
| **Dirty read** | You read a change that is not committed and may be rolled back |
| **Non-repeatable read** | You read a row twice and get different values |
| **Phantom** | You run a query twice, and the second time there are additional rows |
| **Lost update** | Two transactions read a value, both change it, and one change overwrites the other |
| **Write skew** | Two transactions read the same data, then write *different* rows, and together they break a rule |

The SQL standard defines four isolation levels by the first three. What a database really does under those names differs between products. So the lab does not trust the names. It runs each anomaly against a live PostgreSQL 18.7 with two connections:

| | Read uncommitted | Read committed | Repeatable read | Serializable |
|---|---|---|---|---|
| Dirty read | prevented | prevented | prevented | prevented |
| Non-repeatable read | **happens** | **happens** | prevented | prevented |
| Phantom | **happens** | **happens** | prevented | prevented |
| Lost update | **happens** | **happens** | refused, `40001` | refused, `40001` |
| Write skew | **happens** | **happens** | **happens** | refused, `40001` |

The first two columns are the same: PostgreSQL has [no real `READ UNCOMMITTED`](https://www.postgresql.org/docs/18/transaction-iso.html). So there are three levels, and they differ mainly in **when the snapshot is taken**.

## Read committed: a new snapshot for every statement

This is the default. Each statement sees everything that was committed when the statement began. Two statements in one transaction can therefore see different data.

The danger is code that reads a value, computes with it and writes the result:

```go
// FLAWED: do not copy
var balance int
tx.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1", id).Scan(&balance)
tx.Exec(ctx, "UPDATE accounts SET balance = $1 WHERE id = $2", balance+10, id)
```

If two transactions do this at the same time, both read 100. One writes 110 and the other 120. The first change is lost. This is the check-then-act bug from [Module 05](../05-go-concurrency/08-racy-patterns.md), with a database in the place of a variable. Putting it in a transaction does not help.

There are three good fixes at this level:

**1. Let the database compute.** `UPDATE accounts SET balance = balance + 10 WHERE id = $1`. If another transaction has just changed the row, PostgreSQL waits for it, and then applies the change to the *new* version. **[Guaranteed]** The `WHERE` condition is also checked again on the new version. So this is a safe withdrawal:

```sql
UPDATE accounts SET balance = balance - 30 WHERE id = $1 AND balance >= 30;
-- 0 rows updated means that there was not enough money
```

**2. Lock what you read.** `SELECT ... FOR UPDATE` makes others wait until you commit. Use it when the decision needs application code.

**3. Check a version.** This is *optimistic* concurrency control. Read the row with a version number, and write only if it has not changed:

```sql
UPDATE documents SET body = $1, version = version + 1 WHERE id = $2 AND version = $3;
-- 0 rows updated means that somebody else was faster: read again and retry, or tell the user
```

This is the compare-and-swap loop from Module 05. It needs no open transaction between reading and writing. That makes it the only one of the three that works when a *person* edits a form for ten minutes in between.

## Repeatable read: one snapshot for the whole transaction

The snapshot is taken at the first statement (not at `BEGIN`) and used until the end. This is known as **snapshot isolation**. It is ideal for reports: every query sees the same moment, with no locks.

When you write, there is an additional rule. If the row you want to change was modified by a transaction that is not in your snapshot, PostgreSQL refuses:

```text
ERROR: could not serialize access due to concurrent update (SQLSTATE 40001)
```

That stops lost updates. It does not stop the hospital's problem, because Alice and Bob change *different* rows. Neither update conflicts with the other, and each transaction works with its own frozen view, in which two doctors are on call. **Write skew is the anomaly that snapshot isolation allows.**

It appears whenever a rule spans several rows:

- At least one administrator must remain in a team.
- The total of two accounts must stay above zero.
- A meeting room must not be booked twice for overlapping times.
- A username must be unique, checked with `SELECT` before `INSERT`.

## Serializable: refuse what could not have happened in order

**[Guaranteed]** At this level, the result is always one that *some* order of running the transactions one at a time would give. If each transaction keeps the rule when it runs alone, the rule holds. You no longer have to think about combinations.

PostgreSQL does not achieve this by making transactions wait. It uses **serializable snapshot isolation** (SSI). Transactions run on snapshots as before, and PostgreSQL also records what each one *read*. It looks for pairs in which one transaction read something that the other then changed:

```mermaid
flowchart LR
    A[Alice: reads both rows, writes Alice's] -->|read Bob's row before Bob changed it| B[Bob: reads both rows, writes Bob's]
    B -->|read Alice's row before Alice changed it| A
```

An arrow means "must have come first". Alice read Bob's row in its old state, so Alice comes before Bob. For the same reason, Bob comes before Alice. Both cannot be true, so one of them has to fail. PostgreSQL does not search for complete cycles. It looks for a transaction with an arrow in *and* an arrow out, which every such cycle contains. That is cheaper, and it sometimes refuses transactions that would have been fine.

### What it costs depends on what you read

The lab lets 8 clients toggle doctors in random pairs for 2.5 seconds per row. "Broken" counts the transactions that found nobody on call:

| Method | Pairs | Commits/s | Retries/s | Broken |
|---|---:|---:|---:|---:|
| Read committed, no protection | 20 | 6,320 | 0 | **783** |
| Read committed, `FOR UPDATE` | 20 | 5,002 | 0 | 0 |
| Repeatable read | 20 | 5,531 | 664 | **643** |
| Serializable, index lookups | 20 | 5,421 | 923 | 0 |
| Serializable, sequential scans | 20 | **1,223** | **4,097** | 0 |
| Read committed, no protection | 5,000 | 6,405 | 0 | **3** |
| Read committed, `FOR UPDATE` | 5,000 | 5,258 | 0 | 0 |
| Repeatable read | 5,000 | 6,124 | 3 | **4** |
| Serializable, index lookups | 5,000 | 6,067 | 4 | 0 |

Compare the two serializable rows with 20 pairs. The code, the data and the rule are the same. Only the plan differs. A query that uses an index records the rows it read. A sequential scan has to record *the whole table* as read, and then every write by anyone conflicts with it. Three out of four attempts failed. So under serializable, a missing index costs more than time. It causes conflicts. And because a small table is often scanned even if it has an index, a test database can behave much worse than production.

There is a second cause, and it can sit in a program that never touches this table. With **one** other session idle in a transaction, the last row of the table went from 4 retries per second to **between 1,900 and 2,500**, in three runs. The idle session did nothing. It only held a transaction ID. That ID keeps the lower limit (`xmin`) of every new snapshot in the past, and PostgreSQL uses this limit to decide whether a finished reader ran at the same time as you (**[Implementation detail]**, [`predicate.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/storage/lmgr/predicate.c) in version 18). So transactions that ended long ago count as conflicts. An idle session with a snapshot but no ID changed little: 25 per second. The [documentation](https://www.postgresql.org/docs/18/transaction-iso.html#XACT-SERIALIZABLE) recommends `idle_in_transaction_session_timeout` for this reason too.

Now look at the 5,000-pair rows without protection: 3 broken rules in about 16,000 transactions. That is the real danger of these bugs. **They are rare enough to pass every test and frequent enough to happen every day.**

## Retrying is part of the contract

With repeatable read and serializable, error `40001` is a normal answer that means "run this again". Retry the **whole transaction** from its first read, since the decisions made with the old data are void:

```go
func runSerializable(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	for attempt := 0; ; attempt++ {
		opts := pgx.TxOptions{IsoLevel: pgx.Serializable}
		err := pgx.BeginTxFunc(ctx, pool, opts, fn)
		var pg *pgconn.PgError
		retryable := errors.As(err, &pg) &&
			(pg.Code == "40001" || pg.Code == "40P01") // conflict, deadlock
		if !retryable || attempt == 5 {
			return err
		}
		select { // full jitter, as for any other retry
		case <-time.After(rand.N(10 * time.Millisecond << attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
```

Three rules come with it:

- **`fn` must have no effects outside the database.** It may run several times. Do not send an e-mail in it.
- **The error can arrive at `COMMIT`.** Nothing you read is valid until the commit succeeds.
- **Every transaction that touches the data must be serializable.** Protection only covers conflicts *between* serializable transactions. One background job at read committed can still break the rule.

## Choosing

Start from the rule you have to protect:

| Situation | Choice |
|---|---|
| The rule can be a constraint: unique, foreign key, check, exclusion | **Use the constraint.** It holds at every isolation level ([Chapter 11](./11-schema-design.md)) |
| Change a value based on its current value | One `UPDATE` with the computation inside, at read committed |
| Decide in application code, based on one or a few known rows | `SELECT ... FOR UPDATE` on those rows, at read committed |
| A person edits in between | A version column |
| A report over several queries | Repeatable read, read only |
| The rule covers several rows, or rows that *do not exist yet* | Serializable, with retries |

The last point matters because you cannot lock a row that does not exist. "No booking overlaps this one" depends on the absence of rows, and `FOR UPDATE` has nothing to hold on to. If you cannot use serializable, lock something that does exist and stands for the rule, such as the room.

**[Common practice]** Most systems run at read committed and protect a few critical paths explicitly. That is reasonable if you know which paths those are. The alternative, serializable everywhere, trades that analysis for retries.

## What breaks this design?

- **Contention.** Under serializable, more clients on the same data mean more retries, and each retry is additional load. At some point throughput falls. For a single hot row, `FOR UPDATE` is better, because waiting in line costs less than failing and starting over.
- **Long transactions.** The longer a serializable transaction runs, the more others overlap with it, and the more likely a conflict becomes.
- **Replicas.** **[Implementation detail — PostgreSQL 18]** A replica [does not offer serializable](https://www.postgresql.org/docs/18/mvcc-caveats.html). A repeatable-read report on a replica can even see a state that no serial order would have produced.
- **Moving to another database.** Names do not carry over. **[Implementation detail — MySQL 8.4]** InnoDB's `REPEATABLE READ`, its default, takes a snapshot for plain reads, but lets an `UPDATE` act on the newest version without an error. Lost updates are possible there, and are refused in PostgreSQL at the level with the same name.

## Experiment

```bash
cd projects/labs && go run ./08-databases/isolab     # 25 seconds
```

PostgreSQL 18.7 in Docker, Go 1.26.6, Ryzen 7 5800U. The first table should be identical for you. In the second, the zeros in the last column should be, and the other numbers will differ. Read `writeSkew` in the source before you run it.

To see what an idle transaction does, open a second terminal in `projects/labs/08-databases`, start one that holds an ID, and leave it open while the lab runs again:

```bash
docker compose exec primary psql -U postgres -d lab
lab=# BEGIN; SELECT txid_current();
```

## Exercises

1. **Debugging.** A coupon can be used 100 times, and 103 uses were recorded. The code runs `SELECT count(*)`, compares, and then inserts, in a transaction at read committed. Name the anomaly. Give one fix with a lock, one with a constraint or counter, and one with an isolation level.
2. **Implementation.** Add a trial to `isolab` in which two transactions each insert a booking after checking that nothing overlaps. Show the results at all levels. Then show that `FOR UPDATE` does not help.
3. **Production.** After a switch to serializable, 12% of the transactions on one endpoint are retried. Which plan do you look at first, and what are you looking for? If the plan is good, which view do you check next?
4. **Design.** An inventory service has to reserve several items of one order together. Compare row locks in a fixed order with serializable, for 10 and for 1,000 orders per second on the same popular item.

## Common misconceptions

- **"I use a transaction, so I am safe."** A transaction gives you all or nothing. What others can do in the meantime depends on the isolation level.
- **"Repeatable read prevents everything but phantoms."** That is the standard's definition of the minimum. In PostgreSQL it prevents phantoms and allows write skew.
- **"Serializable means that transactions run one at a time."** They run concurrently. The *result* is as if they had not.
- **"`40001` is a database problem."** It is the database doing its job. Handling it is the application's part.

## Interview perspective

"Which isolation level would you use for this?" The weak answer is "serializable, to be safe", or the name of the default. A strong answer states the rule first, names the anomaly that would break it, and picks the cheapest thing that prevents it. Often that is a constraint. Expect the follow-up "what does the application do with a serialization failure?"

## Solution to the prediction

**No, `REPEATABLE READ` does not help.** Both doctors see a consistent snapshot, and they change different rows, so there is no conflict to detect.

With 5,000 pairs, the unprotected version broke the rule **3 times in about 16,000 transactions**. A test suite would almost certainly pass.

## Summary

Isolation levels differ in which anomalies they allow. Read committed takes a snapshot for each statement and allows lost updates. Repeatable read keeps one snapshot and still allows write skew. Serializable allows none of them and answers conflicts with an error that you have to retry. Write down the rule, find the anomaly, and use the cheapest protection, starting with constraints.

## Further reading

- [Transaction Isolation](https://www.postgresql.org/docs/18/transaction-iso.html) — PostgreSQL 18 (type: documentation). Read the notes on serializable in full if you use it.
- [A Critique of ANSI SQL Isolation Levels](https://www.microsoft.com/en-us/research/publication/a-critique-of-ansi-sql-isolation-levels/) — Berenson et al., SIGMOD 1995 (type: paper). Shows that the standard's definitions are incomplete, and introduces snapshot isolation.
- [Serializable Snapshot Isolation in PostgreSQL](https://arxiv.org/abs/1208.4179) — Ports and Grittner, VLDB 2012 (type: paper). How it was built, including the shortcut with two arrows.
- [Hermitage](https://github.com/ept/hermitage) — Martin Kleppmann (type: test suite). The same idea as this chapter's lab, for many databases.
