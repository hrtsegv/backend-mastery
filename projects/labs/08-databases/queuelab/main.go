// Command queuelab compares ways for many workers to take jobs from one table:
// a plain FOR UPDATE, FOR UPDATE SKIP LOCKED, and SKIP LOCKED in batches.
// Each job holds its row lock for 2 ms, standing in for real work.
// Run from projects/labs: go run ./08-databases/queuelab
package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	jobs = 200_000
	dur  = 3 * time.Second
	work = 2 * time.Millisecond
)

func main() {
	ctx := context.Background()
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	defer pglab.Exec(ctx, c, "DROP TABLE IF EXISTS ql_jobs")

	fmt.Printf("%-34s %8s %8s %10s\n", "claim", "workers", "jobs/s", "efficiency")
	for _, m := range []struct {
		name, lock string
		batch      int
	}{
		{"FOR UPDATE", "FOR UPDATE", 1},
		{"FOR UPDATE SKIP LOCKED", "FOR UPDATE SKIP LOCKED", 1},
		{"SKIP LOCKED, 10 jobs per claim", "FOR UPDATE SKIP LOCKED", 10},
	} {
		for _, workers := range []int{1, 8, 32} {
			pglab.Exec(ctx, c, fmt.Sprintf(`
				SET client_min_messages = warning;
				DROP TABLE IF EXISTS ql_jobs;
				CREATE TABLE ql_jobs (id bigint PRIMARY KEY, state text NOT NULL DEFAULT 'ready', payload text);
				INSERT INTO ql_jobs SELECT i, 'ready', 'x' FROM generate_series(1, %d) i;
				CREATE INDEX ql_ready ON ql_jobs (id) WHERE state = 'ready';
				VACUUM ANALYZE ql_jobs;`, jobs))
			done := run(ctx, m.lock, m.batch, workers)
			rate := float64(done) / dur.Seconds()
			ideal := float64(workers) / work.Seconds()
			fmt.Printf("%-34s %8d %8.0f %9.0f%%\n", m.name, workers, rate, 100*rate/ideal)
		}
	}
}

func run(ctx context.Context, lock string, batch, workers int) int64 {
	pool := pglab.Pool(ctx, pglab.Primary, workers)
	defer pool.Close()
	var done atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for range workers {
		wg.Go(func() {
			for time.Since(start) < dur {
				done.Add(int64(claim(ctx, pool, lock, batch)))
			}
		})
	}
	wg.Wait()
	return done.Load()
}

// claim takes jobs, works on them, marks them done and commits. If the worker
// dies before the commit, the lock is released and the jobs are ready again.
func claim(ctx context.Context, pool *pgxpool.Pool, lock string, batch int) (n int) {
	pglab.Check(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id FROM ql_jobs WHERE state = 'ready' ORDER BY id LIMIT $1 "+lock, batch)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(ids) == 0 {
			return err
		}
		time.Sleep(work * time.Duration(len(ids)))
		n = len(ids)
		_, err = tx.Exec(ctx, "UPDATE ql_jobs SET state = 'done' WHERE id = ANY($1)", ids)
		return err
	}))
	return n
}
