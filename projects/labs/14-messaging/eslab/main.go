// Command eslab stores the events of bank accounts in a real PostgreSQL instead of their
// balance. Who prevents that two withdrawals overlook each other? What does it cost to
// compute a balance again and again? And how old is the list that the customer looks at?
//
//	cd 14-messaging && docker compose up -d --wait postgres && cd ..
//	go run ./14-messaging/eslab      # 20 s
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ctx = context.Background()
	db  *pgxpool.Pool
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func exec(sql string, args ...any) {
	_, err := db.Exec(ctx, sql, args...)
	check(err)
}

func main() {
	cfg, err := pgxpool.ParseConfig("postgres://postgres:lab@127.0.0.1:55435/shop")
	check(err)
	cfg.MaxConns = 40
	db, err = pgxpool.NewWithConfig(ctx, cfg)
	check(err)
	defer db.Close()
	reset()
	race()
	replay()
	views()
	exec(`DROP TABLE IF EXISTS es_events, es_snapshots, es_balances, es_position`)
}

func reset() {
	exec(`DROP TABLE IF EXISTS es_events, es_snapshots, es_balances, es_position`)
	exec(`CREATE TABLE es_events (
		position bigint GENERATED ALWAYS AS IDENTITY,
		tx xid8 NOT NULL DEFAULT pg_current_xact_id(),
		stream text NOT NULL, version int NOT NULL,
		type text NOT NULL, cents bigint NOT NULL, at timestamptz NOT NULL DEFAULT clock_timestamp())`)
	exec(`CREATE TABLE es_snapshots (stream text PRIMARY KEY, version int NOT NULL, cents bigint NOT NULL)`)
	exec(`CREATE TABLE es_balances (stream text PRIMARY KEY, cents bigint NOT NULL)`)
	exec(`CREATE TABLE es_position (tx xid8 NOT NULL, position bigint NOT NULL)`)
	exec(`INSERT INTO es_position VALUES ('0', 0)`)
}

// load computes the present state of an account from its events.
func load(stream string, snapshots bool) (version int, cents int64, read int) {
	if snapshots {
		err := db.QueryRow(ctx, `SELECT version, cents FROM es_snapshots WHERE stream = $1`, stream).Scan(&version, &cents)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			check(err)
		}
	}
	rows, err := db.Query(ctx, `SELECT version, type, cents FROM es_events WHERE stream = $1 AND version > $2 ORDER BY version`, stream, version)
	check(err)
	var v int
	var kind string
	var c int64
	_, err = pgx.ForEachRow(rows, []any{&v, &kind, &c}, func() error {
		read++
		version = v
		if kind == "deposited" {
			cents += c
		} else {
			cents -= c
		}
		return nil
	})
	check(err)
	return version, cents, read
}

// race: an account has 100 euros, and 50 clients want to withdraw 30 each.
func race() {
	fmt.Println("1. An account with 100 euros. 50 clients withdraw 30 euros at the same time, if there is enough")
	fmt.Printf("   %-46s %12s %12s %12s\n", "", "withdrawals", "balance", "conflicts")
	for _, unique := range []bool{false, true} {
		exec(`TRUNCATE es_events`)
		exec(`DROP INDEX IF EXISTS es_one_version`)
		if unique {
			exec(`CREATE UNIQUE INDEX es_one_version ON es_events (stream, version)`)
		}
		exec(`INSERT INTO es_events (stream, version, type, cents) VALUES ('a', 1, 'deposited', 10000)`)
		var ok, conflicts atomic.Int64
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				for {
					version, cents, _ := load("a", false)
					if cents < 3000 {
						return
					}
					_, err := db.Exec(ctx, `INSERT INTO es_events (stream, version, type, cents) VALUES ('a', $1, 'withdrawn', 3000)`, version+1)
					var pg *pgconn.PgError
					if errors.As(err, &pg) && pg.Code == "23505" {
						conflicts.Add(1)
						continue // somebody was faster: read again, decide again
					}
					check(err)
					ok.Add(1)
					return
				}
			})
		}
		wg.Wait()
		_, cents, _ := load("a", false)
		name := "without a unique (stream, version)"
		if unique {
			name = "with a unique (stream, version)"
		}
		fmt.Printf("   %-46s %12d %10d €  %12d\n", name, ok.Load(), cents/100, conflicts.Load())
	}
}

func replay() {
	fmt.Println("\n2. How long does it take to load one account? (median of 15)")
	fmt.Printf("   %-12s %18s %24s\n", "events", "all events", "snapshot + 100 events")
	for _, n := range []int{10, 1000, 10_000, 100_000} {
		exec(`INSERT INTO es_events (stream, version, type, cents) SELECT $1::text, i, 'deposited', 100 FROM generate_series(1, $2::int) i`, fmt.Sprint("s", n), n)
		exec(`INSERT INTO es_snapshots VALUES ($1, $2, $3)`, fmt.Sprint("s", n), max(0, n-100), int64(max(0, n-100))*100)
		exec(`ANALYZE es_events`)
		var t [2]time.Duration
		for i, snapshots := range []bool{false, true} {
			var d []time.Duration
			for range 15 {
				start := time.Now()
				_, cents, _ := load(fmt.Sprint("s", n), snapshots)
				if cents != int64(n)*100 {
					log.Fatal("wrong balance")
				}
				d = append(d, time.Since(start))
			}
			slices.Sort(d)
			t[i] = d[len(d)/2]
		}
		fmt.Printf("   %-12d %15.2f ms %21.2f ms\n", n, t[0].Seconds()*1000, t[1].Seconds()*1000)
	}
}

// views: a table with the balances of all accounts is computed from the events.
func views() {
	const accounts, n = 20_000, 1_000_000
	fmt.Printf("\n3. A table with the balances of %d accounts, computed from %d events\n", accounts, n)
	reset()
	exec(`CREATE UNIQUE INDEX es_one_version ON es_events (stream, version)`)
	exec(`CREATE UNIQUE INDEX es_pos ON es_events (tx, position)`)
	exec(`INSERT INTO es_events (stream, version, type, cents)
		SELECT 'c' || (i % $1::int), i / $1::int + 1, 'deposited', 100 FROM generate_series(0, $2::int - 1) i`, accounts, n)
	exec(`ANALYZE es_events`)
	start := time.Now()
	for project(10_000) > 0 {
	}
	fmt.Printf("   built from the beginning, 10,000 events at a time: %.1f s\n", time.Since(start).Seconds())

	// The shop goes on. Every client writes an event and looks at the table at once.
	var stop atomic.Bool
	var projector sync.WaitGroup
	projector.Go(func() {
		for !stop.Load() {
			if project(1000) == 0 {
				time.Sleep(20 * time.Millisecond)
			}
		}
	})
	var mu sync.Mutex
	old, all := 0, 0
	var lag []time.Duration
	var wg sync.WaitGroup
	for c := range 16 {
		wg.Go(func() {
			for i := range 50 {
				stream := fmt.Sprint("c", c*100+i)
				version, cents, _ := load(stream, false)
				exec(`INSERT INTO es_events (stream, version, type, cents) VALUES ($1, $2, 'deposited', 500)`, stream, version+1)
				written := time.Now()
				for first := true; ; first = false {
					var seen int64
					check(db.QueryRow(ctx, `SELECT cents FROM es_balances WHERE stream = $1`, stream).Scan(&seen))
					if first {
						mu.Lock()
						all++
						if seen != cents+500 {
							old++
						}
						mu.Unlock()
					}
					if seen == cents+500 {
						break
					}
					time.Sleep(time.Millisecond)
				}
				mu.Lock()
				lag = append(lag, time.Since(written))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	stop.Store(true)
	projector.Wait()
	slices.Sort(lag)
	fmt.Printf("   customers who look at once and see the old balance: %d of %d. The new one is there after %.0f ms (p50), %.0f ms (p99)\n",
		old, all, lag[len(lag)/2].Seconds()*1000, lag[len(lag)*99/100].Seconds()*1000)
}

// project applies the next events to the table. The position is saved in the same
// transaction: a crash can't lose an event or count it twice. It reads only below the
// oldest open transaction, because of the gaps that outboxlab shows.
func project(limit int) (n int) {
	tx, err := db.Begin(ctx)
	check(err)
	defer tx.Rollback(ctx)
	check(tx.QueryRow(ctx, `WITH batch AS (
			SELECT tx, position, stream, CASE type WHEN 'deposited' THEN cents ELSE -cents END AS cents
			FROM es_events WHERE (tx, position) > (SELECT tx, position FROM es_position) AND tx < pg_snapshot_xmin(pg_current_snapshot())
			ORDER BY tx, position LIMIT $1),
		applied AS (
			INSERT INTO es_balances SELECT stream, sum(cents) FROM batch GROUP BY stream
			ON CONFLICT (stream) DO UPDATE SET cents = es_balances.cents + excluded.cents RETURNING 1),
		saved AS (
			UPDATE es_position p SET tx = l.tx, position = l.position
			FROM (SELECT tx, position FROM batch ORDER BY tx DESC, position DESC LIMIT 1) l RETURNING 1)
		SELECT count(*) FROM batch`, limit).Scan(&n))
	check(tx.Commit(ctx))
	return n
}
