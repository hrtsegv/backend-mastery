// Command replicalab writes to the primary and immediately reads from the
// streaming replica. It counts stale reads, measures how long a write takes to
// become visible, and then waits for the write's own log position instead.
// Run from projects/labs: go run ./08-databases/replicalab
package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
)

const (
	maxTries = 2000
	budget   = 12 * time.Second
)

func main() {
	ctx := context.Background()
	p, r := pglab.Connect(ctx, pglab.Primary), pglab.Connect(ctx, pglab.Replica)
	defer p.Close(ctx)
	defer r.Close(ctx)
	pglab.Exec(ctx, p, `
		SET client_min_messages = warning;
		DROP TABLE IF EXISTS rl_profile, rl_load;
		CREATE TABLE rl_profile (id int PRIMARY KEY, version bigint);
		INSERT INTO rl_profile VALUES (1, 0);
		CREATE TABLE rl_load (id bigint GENERATED ALWAYS AS IDENTITY, pad text);`)
	defer pglab.Exec(ctx, p, "DROP TABLE rl_profile, rl_load")
	waitForReplica(ctx, p, r)

	version := int64(0)
	write := func() {
		version++
		_, err := p.Exec(ctx, "UPDATE rl_profile SET version = $1 WHERE id = 1", version)
		pglab.Check(err)
	}

	fmt.Printf("%-44s %6s %8s %12s %12s %12s\n", "write on the primary, then", "tries", "stale", "visible p50", "p99", "max")
	naive := func() (stale bool) {
		write()
		stale = read(ctx, r) != version
		for read(ctx, r) != version { // keep asking until the write arrives
		}
		return stale
	}
	trial("read the replica at once, quiet system", naive)
	stop := load(ctx, 4)
	trial("the same, while 4 clients bulk-insert", naive)
	trial("wait for the write's LSN, then read", func() (stale bool) {
		write()
		var lsn string
		pglab.Check(p.QueryRow(ctx, "SELECT pg_current_wal_insert_lsn()::text").Scan(&lsn))
		for ok := false; !ok; {
			pglab.Check(r.QueryRow(ctx, "SELECT pg_last_wal_replay_lsn() >= $1::pg_lsn", lsn).Scan(&ok))
		}
		return read(ctx, r) != version
	})
	stop()
}

// trial repeats one write and one read for a while. "Visible" is the time from
// before the write until the replica shows it.
func trial(name string, f func() (stale bool)) {
	stale := 0
	var d []time.Duration
	for start := time.Now(); len(d) < maxTries && time.Since(start) < budget; time.Sleep(time.Millisecond) {
		t := time.Now()
		if f() {
			stale++
		}
		d = append(d, time.Since(t))
	}
	round := func(p float64) time.Duration { return pglab.Pct(d, p).Round(10 * time.Microsecond) }
	fmt.Printf("%-44s %6d %7.1f%% %12v %12v %12v\n", name, len(d), 100*float64(stale)/float64(len(d)), round(0.5), round(0.99), round(1))
}

func read(ctx context.Context, r *pgx.Conn) (v int64) {
	pglab.Check(r.QueryRow(ctx, "SELECT version FROM rl_profile WHERE id = 1").Scan(&v))
	return v
}

// waitForReplica returns when the replica has replayed everything so far.
func waitForReplica(ctx context.Context, p, r *pgx.Conn) {
	var lsn string
	pglab.Check(p.QueryRow(ctx, "SELECT pg_current_wal_insert_lsn()::text").Scan(&lsn))
	for ok := false; !ok; time.Sleep(5 * time.Millisecond) {
		pglab.Check(r.QueryRow(ctx, "SELECT coalesce(pg_last_wal_replay_lsn() >= $1::pg_lsn, false)", lsn).Scan(&ok))
	}
}

// load bulk-inserts from n clients until the returned function is called.
func load(ctx context.Context, n int) (stop func()) {
	var done atomic.Bool
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			c := pglab.Connect(ctx, pglab.Primary)
			defer c.Close(ctx)
			for !done.Load() {
				_, err := c.Exec(ctx, "INSERT INTO rl_load (pad) SELECT repeat('x', 200) FROM generate_series(1, 5000)")
				pglab.Check(err)
			}
		})
	}
	return func() { done.Store(true); wg.Wait() }
}
