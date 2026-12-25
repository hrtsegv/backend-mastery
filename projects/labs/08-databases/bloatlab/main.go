// Command bloatlab updates a small, busy table while another session holds an
// old snapshot open. It prints how the table grows and how a one-row read slows
// down, then ends the old transaction and shows how much recovers.
// Run from projects/labs: go run ./08-databases/bloatlab
package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
)

const (
	counters = 200
	phase    = 12 * time.Second
)

func main() {
	ctx := context.Background()
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	pglab.Exec(ctx, c, fmt.Sprintf(`
		SET client_min_messages = warning;
		DROP TABLE IF EXISTS bl_counters;
		CREATE TABLE bl_counters (id int PRIMARY KEY, n bigint)
		  WITH (fillfactor = 50, autovacuum_vacuum_threshold = 50, autovacuum_vacuum_scale_factor = 0);
		INSERT INTO bl_counters SELECT i, 0 FROM generate_series(1, %d) i;
		VACUUM ANALYZE bl_counters;`, counters))
	defer pglab.Exec(ctx, c, "DROP TABLE bl_counters")

	stop := make(chan struct{})
	var updates atomic.Int64
	var wg sync.WaitGroup
	pool := pglab.Pool(ctx, pglab.Primary, 4)
	defer pool.Close()
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, err := pool.Exec(ctx, "UPDATE bl_counters SET n = n + 1 WHERE id = $1", 1+rand.IntN(counters))
				pglab.Check(err)
				updates.Add(1)
			}
		})
	}

	fmt.Printf("%-34s %9s %10s %8s %13s %13s\n", "phase", "updates/s", "dead rows", "size", "read one row", "count(*)")
	observe(ctx, c, "normal", &updates)

	old := pglab.Connect(ctx, pglab.Primary)
	tx, err := old.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	pglab.Check(err)
	var n int
	pglab.Check(tx.QueryRow(ctx, "SELECT count(*) FROM bl_counters").Scan(&n)) // takes the snapshot
	observe(ctx, c, "one idle transaction is open", &updates)
	observe(ctx, c, "still open", &updates)
	pglab.Check(tx.Rollback(ctx))
	pglab.Check(old.Close(ctx))
	observe(ctx, c, "transaction closed", &updates)

	close(stop)
	wg.Wait()
	pglab.Exec(ctx, c, "VACUUM FULL bl_counters")
	observe(ctx, c, "VACUUM FULL, no writers", &updates)
}

// observe waits for one phase and measures at the end of it.
func observe(ctx context.Context, c *pgx.Conn, name string, updates *atomic.Int64) {
	before, start := updates.Load(), time.Now()
	if name != "VACUUM FULL, no writers" {
		time.Sleep(phase)
	}
	rate := float64(updates.Load()-before) / time.Since(start).Seconds()
	one := median(func() {
		var n int64
		pglab.Check(c.QueryRow(ctx, "SELECT n FROM bl_counters WHERE id = $1", 1+rand.IntN(counters)).Scan(&n))
	})
	all := median(func() {
		var n int64
		pglab.Check(c.QueryRow(ctx, "SELECT count(*) FROM bl_counters").Scan(&n))
	})
	var dead int64
	var size string
	pglab.Check(c.QueryRow(ctx, `SELECT dead_tuple_count, pg_size_pretty(table_len) FROM pgstattuple('bl_counters')`).Scan(&dead, &size))
	fmt.Printf("%-34s %9.0f %10d %8s %13s %13s\n", name, rate, dead, size, one, all)
}

func median(f func()) time.Duration {
	d := make([]time.Duration, 51)
	for i := range d {
		t := time.Now()
		f()
		d[i] = time.Since(t)
	}
	return pglab.Pct(d, 0.5).Round(time.Microsecond)
}
