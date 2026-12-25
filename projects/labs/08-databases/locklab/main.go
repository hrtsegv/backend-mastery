// Command locklab reproduces two lock incidents against a real PostgreSQL:
//
//  1. a lock queue: a long SELECT, an ALTER TABLE that waits behind it, and
//     ordinary reads that then wait behind the ALTER TABLE;
//  2. a deadlock between two transactions that lock two rows in opposite order.
//
// Run from projects/labs: go run ./08-databases/locklab
package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func main() {
	ctx := context.Background()
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	pglab.Exec(ctx, c, `
		SET client_min_messages = warning;
		DROP TABLE IF EXISTS ll_orders;
		CREATE TABLE ll_orders (id int PRIMARY KEY, amount int);
		INSERT INTO ll_orders SELECT i, i FROM generate_series(1, 1000) i;`)
	defer pglab.Exec(ctx, c, "DROP TABLE ll_orders")

	fmt.Println("A report holds the table for 6s. At t=1s a migration adds a column.")
	fmt.Println("Reads of one row by primary key arrive every 5ms.")
	queue(ctx, c, "ALTER TABLE without a timeout", "")
	queue(ctx, c, "ALTER TABLE with lock_timeout = 200ms, retried every second", "200ms")
	deadlock(ctx)
}

// queue runs the incident and prints the worst read latency per second.
func queue(ctx context.Context, c *pgx.Conn, title, lockTimeout string) {
	fmt.Printf("\n%s\n", title)
	start := time.Now()
	at := func() string { return fmt.Sprintf("t=%.1fs", time.Since(start).Seconds()) }
	var wg sync.WaitGroup
	defer wg.Wait()

	wg.Go(func() { // the report: a SELECT holds its table lock until its transaction ends
		r := pglab.Connect(ctx, pglab.Primary)
		defer r.Close(ctx)
		pglab.Exec(ctx, r, "SELECT count(*), pg_sleep(6) FROM ll_orders")
	})
	wg.Go(func() { // the migration
		time.Sleep(time.Second)
		m := pglab.Connect(ctx, pglab.Primary)
		defer m.Close(ctx)
		if lockTimeout != "" {
			pglab.Exec(ctx, m, "SET lock_timeout = '"+lockTimeout+"'")
		}
		for attempt := 1; ; attempt++ {
			t := time.Now()
			_, err := m.Exec(ctx, "ALTER TABLE ll_orders ADD COLUMN IF NOT EXISTS note text")
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "55P03" { // lock_not_available
				time.Sleep(time.Second)
				continue
			}
			pglab.Check(err)
			fmt.Printf("  migration done at %s, attempt %d, last attempt took %v\n", at(), attempt, time.Since(t).Round(time.Millisecond))
			return
		}
	})
	wg.Go(func() { // who waits for whom, seen from outside
		time.Sleep(2500 * time.Millisecond)
		rows, err := c.Query(ctx, `
			SELECT CASE WHEN query LIKE '%pg_sleep%' THEN 'report' WHEN query LIKE 'ALTER%' THEN 'ALTER TABLE' ELSE 'read' END,
			       coalesce(wait_event_type, 'running'), count(*), max(cardinality(pg_blocking_pids(pid)))
			FROM pg_stat_activity WHERE query LIKE '%ll_orders%' AND state = 'active' AND pid <> pg_backend_pid()
			GROUP BY 1, 2 ORDER BY 1`)
		pglab.Check(err)
		var who, wait string
		var n, blockers int
		_, err = pgx.ForEachRow(rows, []any{&who, &wait, &n, &blockers}, func() error {
			fmt.Printf("  at t=2.5s pg_stat_activity shows: %3d x %-11s wait=%-8s blocked by %d session(s)\n", n, who, wait, blockers)
			return nil
		})
		pglab.Check(err)
	})

	pool := pglab.Pool(ctx, pglab.Primary, 50)
	defer pool.Close()
	const seconds = 7
	var mu sync.Mutex
	worst := make([]time.Duration, seconds)
	var reads sync.WaitGroup
	for time.Since(start) < seconds*time.Second {
		reads.Go(func() {
			t := time.Now()
			var n int
			pglab.Check(pool.QueryRow(ctx, "SELECT amount FROM ll_orders WHERE id = 7").Scan(&n))
			mu.Lock()
			defer mu.Unlock()
			sec := min(int(t.Sub(start).Seconds()), seconds-1)
			worst[sec] = max(worst[sec], time.Since(t))
		})
		time.Sleep(5 * time.Millisecond)
	}
	reads.Wait()
	fmt.Printf("  worst read started in each second:")
	for _, d := range worst {
		fmt.Printf(" %v", d.Round(time.Millisecond))
	}
	fmt.Println()
}

func deadlock(ctx context.Context) {
	fmt.Println("\nTwo transfers lock rows 1 and 2 in opposite order")
	var wg sync.WaitGroup
	both := make(chan struct{}, 2)
	for _, order := range [][2]int{{1, 2}, {2, 1}} {
		wg.Go(func() {
			c := pglab.Connect(ctx, pglab.Primary)
			defer c.Close(ctx)
			tx, err := c.Begin(ctx)
			pglab.Check(err)
			defer tx.Rollback(ctx)
			const q = "UPDATE ll_orders SET amount = amount + 1 WHERE id = $1"
			_, err = tx.Exec(ctx, q, order[0])
			pglab.Check(err)
			both <- struct{}{}
			for len(both) < 2 {
				time.Sleep(time.Millisecond)
			}
			t := time.Now()
			_, err = tx.Exec(ctx, q, order[1])
			waited := time.Since(t).Round(time.Millisecond)
			var pg *pgconn.PgError
			if errors.As(err, &pg) {
				fmt.Printf("  %v: %s %s after %v\n", order, pg.Code, pg.Message, waited)
				return
			}
			pglab.Check(err)
			pglab.Check(tx.Commit(ctx))
			fmt.Printf("  %v: committed after waiting %v\n", order, waited)
		})
	}
	wg.Wait()
}
