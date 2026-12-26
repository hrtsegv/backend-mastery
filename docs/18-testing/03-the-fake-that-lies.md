---
title: "Every test rolled back, and the constraint never fired"
sidebar_label: The fake that lies
description: "Tests against a real database are cheap if you copy a finished one, and they lie if they roll everything back. Six ways to isolate tests, measured; what a rollback hides; and a fake that gives a different answer to six of nine questions until it has to pass the same tests as the original."
---

# Every test rolled back, and the constraint never fired

*This story is constructed. The numbers are measured below.*

A team is proud of its database tests. They run against a real PostgreSQL, 400 of them in five seconds, because each test runs in a transaction that's rolled back at the end. Nothing remains, nothing has to be cleaned up.

After a release, every import fails: `violates foreign key constraint`. The import writes the children before the parents, and the constraint is `DEFERRABLE INITIALLY DEFERRED`, so PostgreSQL checks it at `COMMIT`. There is a test for this import. But the test never commits, so the check never ran.

:::tip[Predict first]
You need an empty, migrated database for each test (30 tables, 60 migrations). Estimate the price per test for: (a) a container of its own, (b) a new database with all migrations, (c) a copy of a finished database, (d) `TRUNCATE` of all tables, (e) a transaction with a rollback. And: an in-memory fake for a table of names is asked nine simple questions. How many answers differ from PostgreSQL's?
:::

## Why the real thing?

A repository layer consists of SQL. A test that replaces the database replaces exactly the part that's to be tested. In the [last lab](./01-what-does-a-test-buy.md#24-errors-five-suites), eight errors were around SQL: a wrong column name, a `NULL` that can't be read, an integer column that's too small, a sort order that isn't unique. A mock that checks whether `Query` was called with a certain text finds none of them.

The old objection is speed. Let's measure it.

## What does isolation cost?

Each test inserts five rows and has to find an empty database. `dblab` measures everything together, including cleaning up:

| Per test | As installed | `fsync` off | `fsync` off, in memory |
|---|---:|---:|---:|
| A container of its own | 1.31 s | 1.22 s | 1.1 s |
| New database, 60 migrations | 117 ms | 84 ms | 65 ms |
| **Copy of a finished database** | 65 ms | 50 ms | **32 ms** |
| `TRUNCATE` of all 30 tables | 32 ms | 29 ms | 18 ms |
| `DELETE` from the 5 tables used | 4 ms | 0.9 ms | 0.9 ms |
| Transaction, then rollback | 0.8 ms | 0.6 ms | 0.5 ms |

For 500 tests one after the other: 11 minutes with containers, 16 seconds with copies in memory, a quarter of a second with rollbacks.

Three things help, and none of them changes your tests:

**1. Tell PostgreSQL that it's a toy.** Nothing in a test has to survive a power failure. The documentation has [a page of its own](https://www.postgresql.org/docs/18/non-durability.html) about this: `fsync=off`, `synchronous_commit=off`, `full_page_writes=off`, and the data directory in memory (`--tmpfs`).

**2. Migrate once, then copy.** `CREATE DATABASE … TEMPLATE` copies the files of a finished database:

```go
// once per run: a database "ready" with all migrations.
// Nobody may be connected to it while it's being copied.
func newDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	name := fmt.Sprintf("t%d_%d", os.Getpid(), next.Add(1))
	exec(t, admin, "CREATE DATABASE "+name+" TEMPLATE ready")
	pool := connect(t, name)
	t.Cleanup(func() {
		pool.Close()
		exec(t, admin, "DROP DATABASE "+name)
	})
	return pool
}
```

Now each test has its own world: it may commit, open several connections, change the schema, and run with `t.Parallel()`. Copying in parallel helps, but not without limit: with 8 at the same time, the server made 3.3 times as many copies per second as with one, and with 16 no more than that.

**3. One container for all.** Start it in `TestMain`, or let [`testcontainers-go`](https://golang.testcontainers.org/modules/postgres/) do it. Its PostgreSQL module has `Snapshot` and `Restore`, which work with a template as well. In CI, a service container of the platform does the same.

## What the rollback hides

The transaction is unbeatably fast. It also changes the behavior of what you test. The lab runs the same code twice, once inside a test transaction, and once with real commits:

| Question | Rolled back | Real |
|---|---|---|
| Insert a child without a parent, constraint is deferred | fine | `23503`, no such parent |
| Does `now()` move on between two statements? | no | yes |
| How many of the new rows does another connection see? | 0 | 1 |
| The next query after a duplicate key | `25P02`, transaction is aborted | fine |
| `CREATE INDEX CONCURRENTLY` | `25001`, not allowed here | fine |

The first three are the dangerous ones, because the *test* is green, or proves something that isn't so:

- **What happens at commit never happens.** Deferred constraints, `ON COMMIT` rules, serialization errors at `COMMIT` ([Module 8](../08-databases/06-isolation-levels.md)), triggers that are deferred.
- **Time stands still.** `now()` is the start of the *transaction* **[Guaranteed]**. "The most recent row" has the same timestamp as all others, and the sort order becomes an accident.
- **There's only one connection.** So there are no two sessions, no lock conflict, no race. Everything about concurrency is untestable this way.

And something does remain: sequences aren't rolled back. After three tests that were rolled back, the next ID is 4. A test that expects `id = 1` depends on the order of the tests.

**[Common practice]** Rollback for the large number of simple reads and writes, if you need the speed. A database of its own for everything that has to do with commit, time, several connections or locks. If you only want *one* way, take the copy. It has no blind spot, and 32 ms are affordable.

## A fake that's too kind

For your business logic, you don't want a database at all. You want a small implementation in memory. That's right, and it has a price: from now on, there are two implementations of the same interface, and one of them is only ever used in tests.

Here's such a fake. It's 40 lines long, looks harmless, and gets nine simple questions:

| Question | Fake | PostgreSQL |
|---|---|---|
| Add a name twice | error | error |
| Read an unknown name | error | error |
| Read back what was written (with the time) | the same | **not the same** |
| Sort `B, a, Z, ä` | `B Z a ä` | `a ä B Z` |
| A name with 41 characters | fine | **error** |
| A name with 40 umlauts (80 bytes) | fine | fine |
| A zero byte in the name | fine | **error** |
| Bytes that aren't UTF-8 | fine | **error** |
| An empty name | fine | **error** |

**Six of nine answers are different.** Each of these lines has caused real incidents. The third one is the best known: Go's `time.Time` has nanoseconds, and `timestamptz` has microseconds. What you've written isn't equal to what you read.

The fake is nearly always *kinder* than the original. That's no accident. Whoever writes a fake writes down what they know, and the differences are what they didn't know.

### The same tests for both

There's an old and simple remedy: a test suite that's written against the *interface*, and that both have to pass.

```go
// RunNames is the contract. Every implementation has to pass it.
func RunNames(t *testing.T, create func(*testing.T) Names) {
	t.Run("duplicate", func(t *testing.T) {
		n := create(t)
		must(t, n.Add(ctx, "a"))
		if err := n.Add(ctx, "a"); !errors.Is(err, ErrExists) {
			t.Fatalf("second Add: %v, want ErrExists", err)
		}
	})
	// … length, order, time, empty name
}

func TestFake(t *testing.T)     { RunNames(t, newFake) }
func TestPostgres(t *testing.T) { RunNames(t, newPostgres) }
```

`TestFake` and `TestPostgres` together say: whatever is checked here, the fake does like the original. The suite grows with every surprise. When production shows a difference, it becomes a line in `RunNames` first, and then the fake is repaired.

You've seen this pattern before: Go's `testing/fstest.TestFS` and `testing/iotest.TestReader` are suites for *your* implementation of a standard interface. And in the job queue (P2.7), the same suite runs against the WAL and against PostgreSQL.

If you don't own the original (a payment provider, a cloud service), then `TestPostgres` can't run with every change. Run it nightly against their sandbox. A fake that has never been compared with its original is an opinion.

## What you don't test like this

- **Every combination of rules.** If a price depends on six conditions, then test the rule without a database, and *one* path through it with a database.
- **The database itself.** That a foreign key works has been tested by PostgreSQL. That you've *declared* it is your task.
- **Speed.** A plan for 5 rows says nothing about 5 million ([Module 8](../08-databases/04-the-planner.md)). That needs a separate test with a lot of data, and one which counts pages rather than milliseconds.

## What breaks this design?

- **The version drifts.** The test runs with `postgres:latest`, production with 15. Pin the version, and change both together. SQLite "instead of" PostgreSQL is the extreme case of this error.
- **The locale is different.** The `sort` row in the table depends on the collation of the database. A container's default needn't be yours.
- **The template becomes stale.** If somebody caches the finished database between CI runs, a changed migration goes unnoticed. The key of the cache has to contain a checksum of the migrations.
- **500 databases at the same time.** Each test pool opens connections, and `max_connections` is 100. Limit the pools in tests to a few, and `-parallel` too. But keep in mind what this does to races ([Chapter 7](./07-every-interleaving.md#races-in-the-database)).
- **An interrupted run leaves containers behind.** `t.Cleanup` doesn't run on Ctrl-C. Use `--rm`, and stop the container when the process gets a signal. That happened to us with this lab.

## Experiment

```bash
cd projects/labs
go run ./18-testing/dblab     # about 25 seconds, needs Docker
```

1. Add a tenth question to the fake and to PostgreSQL. Suggestions: a name that differs only in upper and lower case; `é` as one character and as `e` plus an accent; 10,000 names and `LIMIT 10` without `ORDER BY`.
2. Repair the fake until all answers are the same. Which of the differences would you rather document than repair?
3. Your schema has 300 tables, not 30. Predict which rows of the first table grow, and which don't. Then change the constant.

## Exercises

1. **Calculation.** 800 tests, 8 at the same time, the server allows 100 connections, each test pool opens at most 4. Does it fit? How long does the isolation take with copies (50 ms)? What does the whole thing look like with `TRUNCATE` instead, and why can't those tests run in parallel?
2. **Debugging.** A test inserts two orders and expects the newer one first (`ORDER BY created_at DESC`). It's green with commits, and red about every second time in a test transaction. Why? Repair the *query*, not the test.
3. **Design.** Write the contract suite for a `BlobStore` (put, get, delete, list) that has to pass for a directory, for S3 and for the memory. Which questions would you ask that your fake probably answers wrongly?
4. **Decision.** The payment provider's sandbox is down about once a week. Should the contract test against it block a merge?

## Common misconceptions

- **"Database tests are slow."** Migrating is slow. Copying costs 32 ms.
- **"The transaction rolls everything back, so it's the same."** It's the same up to the point where somebody commits, looks at the clock or opens a second connection.
- **"The fake has the same interface, so it's compatible."** The compiler checks the types. It doesn't check the answers.
- **"We use SQLite in tests because it's faster."** Then you're testing whether your program works with SQLite.

## Interview perspective

"Do you mock the database?" is a good opportunity. State the trade-off with numbers: a copy per test costs tens of milliseconds, a rollback under one, and the rollback hides what happens at commit. Then the second half, which many forget: you *do* use fakes for the logic above, and you keep them honest with a suite that both have to pass. Whoever tells a story about microseconds and nanoseconds has the interviewer nodding.

## Solution to the prediction

As installed: (a) 1.3 s, (b) 117 ms, (c) 65 ms, (d) 32 ms, (e) 0.8 ms. With `fsync` off and the data in memory, a copy costs 32 ms. The fake gives a different answer to **6 of 9** questions.

## Summary

Test SQL against the real database, in the same version as production. The expensive part is migrating, so do it once and copy the finished database for each test: tens of milliseconds, and no blind spot. A rollback is fifty times faster and hides everything that happens at commit, over time, or between two connections. Fakes belong above the database layer, and they're nearly always kinder than the original. Only a common test suite keeps them honest.

## Further reading

- [Software Engineering at Google, Chapter 13: Test Doubles](https://abseil.io/resources/swe-book/html/ch13.html) — Andrew Trenk, Dillon Bly (type: book chapter). When to use fakes, stubs and mocks, and why fakes need tests of their own.
- [Non-Durable Settings](https://www.postgresql.org/docs/18/non-durability.html) — PostgreSQL (type: documentation). Half a page with the settings for a database that may forget everything.
- [Testcontainers for Go: Postgres](https://golang.testcontainers.org/modules/postgres/) (type: documentation). Read the part about snapshots.
