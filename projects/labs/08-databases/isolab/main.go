// Command isolab runs each classic anomaly against a real PostgreSQL at every
// isolation level and reports whether it happened. Then it compares four ways
// to protect the same invariant when many clients compete for it.
// Run from projects/labs: go run ./08-databases/isolab
package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var levels = []pgx.TxIsoLevel{pgx.ReadUncommitted, pgx.ReadCommitted, pgx.RepeatableRead, pgx.Serializable}

const setup = `
	SET client_min_messages = warning;
	DROP TABLE IF EXISTS iso_doctors, iso_accounts;
	CREATE TABLE iso_doctors (name text PRIMARY KEY, on_call boolean);
	INSERT INTO iso_doctors VALUES ('alice', true), ('bob', true);
	CREATE TABLE iso_accounts (id int PRIMARY KEY, balance int);
	INSERT INTO iso_accounts VALUES (1, 100), (2, 100);`

func main() {
	ctx := context.Background()
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	defer pglab.Exec(ctx, c, "DROP TABLE IF EXISTS iso_doctors, iso_accounts")

	fmt.Printf("%-22s", "anomaly")
	for _, l := range levels {
		fmt.Printf(" %-18s", l)
	}
	fmt.Println()
	for _, a := range []struct {
		name string
		run  func(ctx context.Context, a, b pgx.Tx) (bool, error)
	}{
		{"dirty read", dirtyRead}, {"non-repeatable read", nonRepeatable}, {"phantom", phantom},
		{"lost update", lostUpdate}, {"write skew", writeSkew},
	} {
		fmt.Printf("%-22s", a.name)
		for _, level := range levels {
			pglab.Exec(ctx, c, setup)
			fmt.Printf(" %-18s", trial(ctx, level, a.run))
		}
		fmt.Println()
	}

	fmt.Printf("\n%d clients toggle doctors, 2.5s each. Rule: in every pair, at least one stays on call\n", clients)
	fmt.Printf("%-40s %6s %10s %10s %8s\n", "method", "pairs", "commits/s", "retries/s", "broken")
	for _, pairs := range []int{20, 5000} {
		contend(ctx, c, "read committed, no protection", pgx.ReadCommitted, "", pairs, "")
		contend(ctx, c, "read committed + SELECT ... FOR UPDATE", pgx.ReadCommitted, " FOR UPDATE", pairs, "")
		contend(ctx, c, "repeatable read", pgx.RepeatableRead, "", pairs, "")
		contend(ctx, c, "serializable, index lookups", pgx.Serializable, "", pairs, "enable_seqscan")
		if pairs == 20 {
			contend(ctx, c, "serializable, sequential scans", pgx.Serializable, "", pairs, "enable_indexscan,enable_bitmapscan")
		}
	}
}

// trial runs an anomaly in two concurrent transactions a and b.
func trial(ctx context.Context, level pgx.TxIsoLevel, run func(context.Context, pgx.Tx, pgx.Tx) (bool, error)) string {
	c1, c2 := pglab.Connect(ctx, pglab.Primary), pglab.Connect(ctx, pglab.Primary)
	defer c1.Close(ctx)
	defer c2.Close(ctx)
	a, err := c1.BeginTx(ctx, pgx.TxOptions{IsoLevel: level})
	pglab.Check(err)
	b, err := c2.BeginTx(ctx, pgx.TxOptions{IsoLevel: level})
	pglab.Check(err)
	happened, err := run(ctx, a, b)
	if isSerializationFailure(err) {
		return "refused (40001)"
	}
	pglab.Check(err)
	if happened {
		return "HAPPENS"
	}
	return "prevented"
}

func isSerializationFailure(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40001"
}

func balance(ctx context.Context, tx pgx.Tx) (n int, err error) {
	err = tx.QueryRow(ctx, "SELECT balance FROM iso_accounts WHERE id = 1").Scan(&n)
	return n, err
}

func dirtyRead(ctx context.Context, a, b pgx.Tx) (bool, error) {
	if _, err := b.Exec(ctx, "UPDATE iso_accounts SET balance = 0 WHERE id = 1"); err != nil {
		return false, err
	}
	n, err := balance(ctx, a) // b has not committed
	return n == 0, errors.Join(err, b.Rollback(ctx), a.Commit(ctx))
}

func nonRepeatable(ctx context.Context, a, b pgx.Tx) (bool, error) {
	first, err := balance(ctx, a)
	if err != nil {
		return false, err
	}
	_, err = b.Exec(ctx, "UPDATE iso_accounts SET balance = 50 WHERE id = 1")
	if err = errors.Join(err, b.Commit(ctx)); err != nil {
		return false, err
	}
	second, err := balance(ctx, a)
	return first != second, errors.Join(err, a.Commit(ctx))
}

func phantom(ctx context.Context, a, b pgx.Tx) (bool, error) {
	count := func() (n int, err error) {
		err = a.QueryRow(ctx, "SELECT count(*) FROM iso_accounts WHERE balance >= 100").Scan(&n)
		return n, err
	}
	first, err := count()
	if err != nil {
		return false, err
	}
	_, err = b.Exec(ctx, "INSERT INTO iso_accounts VALUES (3, 500)")
	if err = errors.Join(err, b.Commit(ctx)); err != nil {
		return false, err
	}
	second, err := count()
	return first != second, errors.Join(err, a.Commit(ctx))
}

// lostUpdate: both read 100, a writes 100+10, b writes 100+20.
func lostUpdate(ctx context.Context, a, b pgx.Tx) (bool, error) {
	na, err1 := balance(ctx, a)
	nb, err2 := balance(ctx, b)
	if err := errors.Join(err1, err2); err != nil {
		return false, err
	}
	const write = "UPDATE iso_accounts SET balance = $1 WHERE id = 1"
	if _, err := a.Exec(ctx, write, na+10); err != nil {
		return false, err
	}
	if err := a.Commit(ctx); err != nil {
		return false, err
	}
	if _, err := b.Exec(ctx, write, nb+20); err != nil {
		return false, err
	}
	return true, b.Commit(ctx) // 120: a's 10 is gone
}

// writeSkew: each doctor checks that two are on call, then goes off call.
func writeSkew(ctx context.Context, a, b pgx.Tx) (bool, error) {
	onCall := func(tx pgx.Tx) (n int, err error) {
		err = tx.QueryRow(ctx, "SELECT count(*) FROM iso_doctors WHERE on_call").Scan(&n)
		return n, err
	}
	na, err1 := onCall(a)
	nb, err2 := onCall(b)
	if err := errors.Join(err1, err2); err != nil {
		return false, err
	}
	if na < 2 || nb < 2 {
		return false, nil
	}
	const leave = "UPDATE iso_doctors SET on_call = false WHERE name = $1"
	if _, err := a.Exec(ctx, leave, "alice"); err != nil {
		return false, err
	}
	if _, err := b.Exec(ctx, leave, "bob"); err != nil {
		return false, err
	}
	if err := a.Commit(ctx); err != nil {
		return false, err
	}
	return true, b.Commit(ctx) // nobody is on call
}

const clients = 8

const readPair = "SELECT on_call FROM iso_shift WHERE pair = $1 ORDER BY side"

// contend lets clients take random doctors off call, or put them back. "Broken"
// counts the transactions that found a pair with nobody on call.
func contend(ctx context.Context, c *pgx.Conn, name string, level pgx.TxIsoLevel, lock string, pairs int, disable string) {
	pglab.Exec(ctx, c, fmt.Sprintf(`
		SET client_min_messages = warning;
		DROP TABLE IF EXISTS iso_shift;
		CREATE TABLE iso_shift (pair int, side int, on_call boolean, PRIMARY KEY (pair, side)) WITH (fillfactor = 50);
		INSERT INTO iso_shift SELECT p, s, true FROM generate_series(1, %d) p, generate_series(0, 1) s;
		VACUUM ANALYZE iso_shift`, pairs))
	defer pglab.Exec(ctx, c, "DROP TABLE iso_shift")
	dsn := pglab.Primary
	for i, setting := range strings.Split(disable, ",") { // force one kind of plan
		if setting != "" {
			dsn += string("?&"[min(i, 1)]) + setting + "=off"
		}
	}
	pool := pglab.Pool(ctx, dsn, clients)
	defer pool.Close()
	var commits, retries, broken atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for range clients {
		wg.Go(func() {
			for time.Since(start) < 2500*time.Millisecond {
				pair, side := 1+rand.IntN(pairs), rand.IntN(2)
				for {
					sawNobody, err := toggle(ctx, pool, level, lock, pair, side)
					if err == nil {
						commits.Add(1)
						if sawNobody {
							broken.Add(1)
						}
						break
					}
					if !isSerializationFailure(err) {
						panic(err)
					}
					retries.Add(1)
				}
			}
		})
	}
	wg.Wait()
	secs := time.Since(start).Seconds()
	fmt.Printf("%-40s %6d %10.0f %10.0f %8d\n", name, pairs, float64(commits.Load())/secs, float64(retries.Load())/secs, broken.Load())
}

func toggle(ctx context.Context, pool *pgxpool.Pool, level pgx.TxIsoLevel, lock string, pair, side int) (sawNobody bool, err error) {
	err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: level}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, readPair+lock, pair)
		if err != nil {
			return err
		}
		onCall, err := pgx.CollectRows(rows, pgx.RowTo[bool])
		if err != nil {
			return err
		}
		sawNobody = !onCall[0] && !onCall[1]
		if onCall[side] && !onCall[1-side] {
			return nil // the other one is away, so this one must stay
		}
		_, err = tx.Exec(ctx, "UPDATE iso_shift SET on_call = $1 WHERE pair = $2 AND side = $3", !onCall[side], pair, side)
		return err
	})
	return sawNobody, err
}
