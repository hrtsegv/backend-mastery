// rescuelab checks what the source of River v0.51.3 (a job queue on
// PostgreSQL) says about workers that die, with the real library.
//
// Question: a worker gets kill -9 in the middle of a job. Who notices, when,
// and what happens to the job?
//
// Four cases run at the same time, each in its own schema:
//
//	killed   the worker dies, and another one knows the same kind of job
//	partial  the worker dies, but the leader doesn't know this kind of job
//	late     the worker isn't dead, only slow, and reports success after its
//	         job was rescued
//	lateerr  the same, but it reports an error
//
// It needs PostgreSQL. DATABASE_URL names it.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

const (
	jobTimeout  = 1 * time.Second
	rescueAfter = 3 * time.Second // the default is one hour
	limit       = 100 * time.Second
)

type invoice struct{}

func (invoice) Kind() string { return "invoice" }

type mail struct{}

func (mail) Kind() string { return "mail" }

func main() {
	log.SetFlags(0)
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("set DATABASE_URL, see the README")
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	check(err)
	defer pool.Close()

	if len(os.Args) == 3 && os.Args[1] == "victim" {
		victim(ctx, pool, os.Args[2])
		return
	}

	cases := []struct {
		name string
		run  func(context.Context, *pgxpool.Pool, string, io.Writer)
	}{{"killed", killed}, {"partial", partial}, {"late", late}, {"lateerr", lateErr}}
	out := make([]strings.Builder, len(cases))
	var wg sync.WaitGroup
	for i, c := range cases {
		wg.Go(func() {
			schema := "rescuelab_" + c.name
			prepare(ctx, pool, schema)
			c.run(ctx, pool, schema, &out[i])
		})
	}
	wg.Wait()
	for i, c := range cases {
		fmt.Printf("== %s\n%s\n", c.name, out[i].String())
	}
}

// killed: the ordinary case. Another process knows the job.
func killed(ctx context.Context, pool *pgxpool.Pool, schema string, w io.Writer) {
	died := killVictim(ctx, pool, schema)
	fmt.Fprintln(w, "after kill -9:   ", row(ctx, pool, schema))

	again := make(chan time.Time, 1)
	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(func(context.Context, *river.Job[invoice]) error {
		again <- time.Now()
		return nil
	}))
	c := start(ctx, pool, schema, "second", workers, false)
	defer stop(c)
	select {
	case t := <-again:
		fmt.Fprintf(w, "second attempt:   %.0f s after the death\n", t.Sub(died).Seconds())
	case <-ctx.Done():
		log.Fatal("killed: no second attempt within the limit")
	}
	waitState(ctx, pool, schema, "completed")
	fmt.Fprintln(w, "in the end:      ", row(ctx, pool, schema))
}

// partial: the only process left, and so the leader, sends mails.
func partial(ctx context.Context, pool *pgxpool.Pool, schema string, w io.Writer) {
	killVictim(ctx, pool, schema)
	fmt.Fprintln(w, "after kill -9:   ", row(ctx, pool, schema))

	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(func(context.Context, *river.Job[mail]) error { return nil }))
	c := start(ctx, pool, schema, "mailer", workers, false)
	defer stop(c)
	waitState(ctx, pool, schema, "discarded")
	fmt.Fprintln(w, "in the end:      ", row(ctx, pool, schema))
}

// late: the first attempt ignores its timeout. It reports success while the
// second one is still running, and then the second one fails.
func late(ctx context.Context, pool *pgxpool.Pool, schema string, w io.Writer) {
	second := make(chan struct{})
	reported := make(chan struct{})
	failed := make(chan struct{})
	var once sync.Once
	var attempts atomic.Int32

	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(func(_ context.Context, job *river.Job[invoice]) error {
		attempts.Add(1)
		switch job.Attempt {
		case 1:
			<-second // deliberately without looking at the context
			return nil
		case 2:
			close(second)
			<-reported
			once.Do(func() { close(failed) })
			return errors.New("attempt 2 failed")
		}
		return nil
	}))
	c := start(ctx, pool, schema, "slow", workers, true)
	defer stop(c)

	waitState(ctx, pool, schema, "completed")
	fmt.Fprintln(w, "attempt 1 reports:", row(ctx, pool, schema), "(attempt 2 is still running)")
	close(reported)
	<-failed
	time.Sleep(5 * time.Second) // longer than the first retry would take
	fmt.Fprintln(w, "attempt 2 failed: ", row(ctx, pool, schema))
	fmt.Fprintln(w, "attempts started: ", attempts.Load())
}

// lateErr: the first attempt reports an error while the second one is still
// running, and the second one waits to see whether a third one begins.
func lateErr(ctx context.Context, pool *pgxpool.Pool, schema string, w io.Writer) {
	second, third := make(chan struct{}), make(chan struct{})
	var running, most atomic.Int32
	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(func(_ context.Context, job *river.Job[invoice]) error {
		switch job.Attempt {
		case 1:
			<-second
			return errors.New("attempt 1 failed, late")
		case 2:
			running.Add(1)
			defer running.Add(-1)
			close(second)
			select {
			case <-third:
			case <-time.After(40 * time.Second):
			}
			return nil
		case 3:
			most.Store(running.Add(1))
			defer running.Add(-1)
			close(third)
		}
		return nil
	}))
	c := start(ctx, pool, schema, "slow", workers, true)
	defer stop(c)
	waitState(ctx, pool, schema, "retryable")
	<-second
	waitState(ctx, pool, schema, "completed")
	fmt.Fprintln(w, "in the end:       ", row(ctx, pool, schema))
	fmt.Fprintln(w, "attempts 2 and 3 running at once:", most.Load() == 2)
}

// victim is the process that gets killed. It takes one job and never ends.
func victim(ctx context.Context, pool *pgxpool.Pool, schema string) {
	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(func(context.Context, *river.Job[invoice]) error {
		fmt.Println("working")
		select {}
	}))
	// It doesn't become the leader, so the test needn't wait for its lease.
	c, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		ID: "victim", Schema: schema, Workers: workers, Logger: quiet(),
		Queues:                 map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}},
		LeaderElectionDisabled: true,
	})
	check(err)
	_, err = c.Insert(ctx, invoice{}, nil)
	check(err)
	check(c.Start(ctx))
	<-ctx.Done()
}

func killVictim(ctx context.Context, pool *pgxpool.Pool, schema string) time.Time {
	cmd := exec.CommandContext(ctx, os.Args[0], "victim", schema)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	check(err)
	check(cmd.Start())
	_, err = io.ReadFull(pipe, make([]byte, len("working")))
	check(err)
	check(cmd.Process.Kill()) // SIGKILL
	_ = cmd.Wait()
	return time.Now()
}

func start(ctx context.Context, pool *pgxpool.Pool, schema, id string, workers *river.Workers, insert bool) *river.Client[pgx.Tx] {
	c, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		ID: id, Schema: schema, Workers: workers, Logger: quiet(),
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
		JobTimeout:           jobTimeout,
		RescueStuckJobsAfter: rescueAfter,
	})
	check(err)
	if insert {
		_, err = c.Insert(ctx, invoice{}, nil)
		check(err)
	}
	check(c.Start(ctx))
	return c
}

func stop(c *river.Client[pgx.Tx]) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.StopAndCancel(ctx)
}

func prepare(ctx context.Context, pool *pgxpool.Pool, schema string) {
	name := pgx.Identifier{schema}.Sanitize()
	_, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE")
	check(err)
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+name)
	check(err)
	m, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: schema, Logger: quiet()})
	check(err)
	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	check(err)
}

func row(ctx context.Context, pool *pgxpool.Pool, schema string) string {
	var state string
	var attempt, most, errs int
	check(pool.QueryRow(ctx, "SELECT state::text, attempt, max_attempts, coalesce(array_length(errors, 1), 0) FROM "+
		pgx.Identifier{schema, "river_job"}.Sanitize()).Scan(&state, &attempt, &most, &errs))
	return fmt.Sprintf("%s, attempt %d of %d, %d error(s) recorded", state, attempt, most, errs)
}

func waitState(ctx context.Context, pool *pgxpool.Pool, schema, want string) {
	for {
		if strings.HasPrefix(row(ctx, pool, schema), want+",") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
