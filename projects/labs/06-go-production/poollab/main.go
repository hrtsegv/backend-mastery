// poollab: database/sql's connection pool, measured against a driver with no
// database behind it (driver.go).
//
//	go run ./06-go-production/poollab
//
// Sections:
//  1. sizing: throughput against MaxOpenConns, and where it stops helping.
//  2. the idle/open mismatch: churn with no errors, Module 03's finding again,
//     first with a pool that is always full, then with arrivals at random times.
//  3. ConnMaxLifetime: deliberate churn, and what it costs.
//  4. the leak: one missing rows.Close().
//  5. the self-deadlock: a transaction that needs a second connection.
//  6. db.Stats(), and which field names each of the above.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	sizing()
	idleMismatch()
	lifetimeChurn()
	theLeak()
	selfDeadlock()
}

// query runs one query and releases the connection properly.
func query(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
	}
	return rows.Err()
}

// load runs `workers` goroutines issuing queries for `dur`, and reports how many
// completed.
func load(db *sql.DB, workers int, dur time.Duration) (done, failed int64) {
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	var wg sync.WaitGroup
	var ok, bad atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := query(ctx, db); err != nil {
					if ctx.Err() == nil {
						bad.Add(1)
					}
					continue
				}
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	return ok.Load(), bad.Load()
}

// ------------------------------------------------------------------ 1. sizing

func sizing() {
	fmt.Println("=== 1. throughput against MaxOpenConns (query takes 5ms, 64 callers) ===")
	fmt.Printf("  %-12s %-12s %-12s %-10s %s\n", "MaxOpenConns", "queries/s", "p = N/5ms", "opens", "efficiency")
	for _, n := range []int{1, 2, 4, 8, 16, 32, 64} {
		db, st := openPool(0, 5*time.Millisecond)
		db.SetMaxOpenConns(n)
		db.SetMaxIdleConns(n)
		const dur = 600 * time.Millisecond
		done, _ := load(db, 64, dur)
		rate := float64(done) / dur.Seconds()
		theory := float64(n) / 0.005
		fmt.Printf("  %-12d %-12.0f %-12.0f %-10d %.0f%%\n", n, rate, theory, st.opens.Load(), 100*rate/theory)
		db.Close()
	}
	fmt.Println("  Throughput is MaxOpenConns / query latency (Little's Law, Module 01): the pool")
	fmt.Println("  size IS the concurrency limit, and raising it past what the database can serve")
	fmt.Println("  moves the queue from your process into the database.")
	fmt.Println()
}

// -------------------------------------------------- 2. the idle/open mismatch

func idleMismatch() {
	fmt.Println("=== 2. MaxIdleConns below MaxOpenConns: churn, with no errors ===")
	fmt.Printf("  %-26s %-10s %-10s %-10s\n", "configuration", "queries", "opens", "closes")
	for _, tc := range []struct {
		name             string
		maxOpen, maxIdle int
	}{
		{"open 32, idle 2 (default)", 32, 2},
		{"open 32, idle 8", 32, 8},
		{"open 32, idle 32", 32, 32},
	} {
		db, st := openPool(200*time.Microsecond, 2*time.Millisecond)
		db.SetMaxOpenConns(tc.maxOpen)
		db.SetMaxIdleConns(tc.maxIdle)
		done, failed := load(db, 32, 500*time.Millisecond)
		fmt.Printf("  %-26s %-10d %-10d %-10d  errors: %d\n", tc.name, done, st.opens.Load(), st.closes.Load(), failed)
		db.Close()
	}
	fmt.Println("  The same pool with 2,000 arrivals per second at random times: about 5 busy on average")
	for _, idle := range []int{2, 8, 32} {
		db, st := openPool(200*time.Microsecond, 2*time.Millisecond)
		db.SetMaxOpenConns(32)
		db.SetMaxIdleConns(idle)
		done, failed := arrivals(db, 2000, 2*time.Second)
		fmt.Printf("  %-26s %-10d %-10d %-10d  errors: %d\n", fmt.Sprintf("open 32, idle %d", idle),
			done, st.opens.Load(), st.closes.Load(), failed)
		db.Close()
	}
	fmt.Println("  SetMaxIdleConns defaults to 2. A connection that comes back while 2 are already idle")
	fmt.Println("  is closed instead of kept. A pool that is always full hides this, because a waiter")
	fmt.Println("  takes the connection first. Real arrivals don't. Set MaxIdleConns equal to")
	fmt.Println("  MaxOpenConns unless you know why not.")
	fmt.Println()
}

// arrivals starts queries at random moments (a Poisson process) and doesn't wait
// for the previous ones: an open loop, like the callers of a service.
func arrivals(db *sql.DB, perSecond float64, dur time.Duration) (done, failed int64) {
	var wg sync.WaitGroup
	var ok, bad atomic.Int64
	start := time.Now()
	for at := time.Duration(0); at < dur; at += time.Duration(rand.ExpFloat64() / perSecond * float64(time.Second)) {
		time.Sleep(time.Until(start.Add(at)))
		wg.Go(func() {
			if err := query(context.Background(), db); err != nil {
				bad.Add(1)
				return
			}
			ok.Add(1)
		})
	}
	wg.Wait()
	return ok.Load(), bad.Load()
}

// ------------------------------------------------------ 3. ConnMaxLifetime

func lifetimeChurn() {
	fmt.Println("=== 3. ConnMaxLifetime: churn you asked for ===")
	fmt.Printf("  %-22s %-10s %-10s %s\n", "ConnMaxLifetime", "queries", "opens", "opens per 1000 queries")
	for _, lt := range []time.Duration{0, 500 * time.Millisecond, 50 * time.Millisecond, 5 * time.Millisecond} {
		db, st := openPool(200*time.Microsecond, 2*time.Millisecond)
		db.SetMaxOpenConns(16)
		db.SetMaxIdleConns(16)
		db.SetConnMaxLifetime(lt)
		done, _ := load(db, 16, 600*time.Millisecond)
		label := "0 (unlimited)"
		if lt > 0 {
			label = lt.String()
		}
		per := 1000 * float64(st.opens.Load()) / float64(done)
		fmt.Printf("  %-22s %-10d %-10d %.1f\n", label, done, st.opens.Load(), per)
		db.Close()
	}
	fmt.Println("  A lifetime is how you survive a database failover, a DNS change or a proxy that")
	fmt.Println("  drops idle connections: it bounds how long a stale connection can persist. The")
	fmt.Println("  cost is dials. Minutes, not seconds.")
	fmt.Println()
}

// --------------------------------------------------------------- 4. the leak

// leakyQuery forgets rows.Close(). The connection is returned only when the rows
// are exhausted or closed, so an early return keeps it forever.
func leakyQuery(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT id")
	if err != nil {
		return err
	}
	// Reads one row, then returns early: no Close, no full iteration.
	if rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		return nil // <- the bug: rows (and its connection) are never released
	}
	return rows.Err()
}

func theLeak() {
	fmt.Println("=== 4. one missing rows.Close(), with and without a live context ===")

	// (a) Each leaked query uses a per-request context that is then cancelled.
	fmt.Println("  (a) leaked rows, but the request context is cancelled afterwards:")
	db, _ := openPool(0, 1*time.Millisecond)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	for i := 1; i <= 4; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := leakyQuery(ctx, db)
		cancel() // the request ends here, as it would in a handler
		time.Sleep(5 * time.Millisecond)
		s := db.Stats()
		fmt.Printf("      leak %d: err=%v open=%d inUse=%d idle=%d\n", i, err, s.OpenConnections, s.InUse, s.Idle)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	start := time.Now()
	err := query(ctx, db)
	cancel()
	fmt.Printf("      a correct query afterwards: err=%v after %s\n", err, time.Since(start).Round(10*time.Millisecond))
	fmt.Println("      database/sql closes the Rows when the query's context is done, so cancelling")
	fmt.Println("      the request returns the connection. The leak is real but self-limiting.")
	db.Close()

	// (b) The same bug on a context that never ends.
	fmt.Println("  (b) the same leaked rows on a context that is never cancelled:")
	db2, _ := openPool(0, 1*time.Millisecond)
	db2.SetMaxOpenConns(4)
	db2.SetMaxIdleConns(4)
	for i := 1; i <= 4; i++ {
		err := leakyQuery(context.Background(), db2)
		s := db2.Stats()
		fmt.Printf("      leak %d: err=%v open=%d inUse=%d idle=%d\n", i, err, s.OpenConnections, s.InUse, s.Idle)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	start = time.Now()
	err = query(ctx2, db2)
	cancel2()
	s := db2.Stats()
	fmt.Printf("      a correct query afterwards: err=%v after %s\n", errText(err), time.Since(start).Round(10*time.Millisecond))
	fmt.Printf("      stats: inUse=%d idle=%d waitCount=%d waitDuration=%s\n",
		s.InUse, s.Idle, s.WaitCount, s.WaitDuration.Round(time.Millisecond))
	fmt.Println("      Four leaks exhausted a pool of four. Every subsequent query waits for a")
	fmt.Println("      connection that is never coming back; inUse pinned at the maximum with a")
	fmt.Println("      rising waitCount is the signature in db.Stats().")
	db2.Close()
	fmt.Println()
}

// ----------------------------------------------------------- 5. self-deadlock

func selfDeadlock() {
	fmt.Println("=== 5. a transaction that needs a second connection ===")
	db, _ := openPool(0, 1*time.Millisecond)
	db.SetMaxOpenConns(1) // the smallest pool that shows it; any size deadlocks at that many
	db.SetMaxIdleConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		fmt.Printf("  begin: %v\n", err)
		return
	}
	start := time.Now()
	// Inside the transaction, querying db (not tx) asks the pool for another
	// connection, which the transaction itself is holding.
	err = query(ctx, db)
	fmt.Printf("  query on db while a tx is open (pool of 1): %v after %s\n",
		errText(err), time.Since(start).Round(10*time.Millisecond))
	fmt.Println("  (the connection it waits for is the one the transaction is holding)")
	s := db.Stats()
	fmt.Printf("  stats: inUse=%d waitCount=%d\n", s.InUse, s.WaitCount)
	tx.Rollback()
	fmt.Println("  The transaction holds the only connection and waits for itself. With a pool of")
	fmt.Println("  N it needs N concurrent transactions to do the same, so it appears under load")
	fmt.Println("  and never in a test. Pass tx everywhere inside a transaction, and never take a")
	fmt.Println("  second connection while holding one.")
	db.Close()
}

func errText(err error) string {
	if err == nil {
		return "no error (it got a connection)"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "context deadline exceeded (it waited for a connection that never came back)"
	}
	return err.Error()
}
