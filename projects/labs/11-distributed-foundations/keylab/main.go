// Command keylab sends every payment several times at once to four implementations of an
// idempotency key in PostgreSQL, lets some of them crash, and counts the charges. It then
// compares two ways to call a payment provider. It needs the server of Module 08:
//
//	(cd 08-databases && docker compose up -d --wait primary)
//	go run ./11-distributed-foundations/keylab      # about 15 s
//
// It creates the schema keylab and drops it at the end.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
DROP SCHEMA IF EXISTS keylab CASCADE;
CREATE SCHEMA keylab;
CREATE TABLE keylab.charges (id bigserial PRIMARY KEY, customer int NOT NULL, ref text NOT NULL, amount int NOT NULL);
CREATE TABLE keylab.keys (
	customer   int  NOT NULL,
	key        text NOT NULL,
	amount     int  NOT NULL,  -- stands for a hash of the whole request
	answer     text,           -- NULL: started, not finished
	started_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (customer, key)
)`

var (
	errCrash    = errors.New("the server died")
	errMismatch = errors.New("422: this key was used for a different request")
	errRunning  = errors.New("409: the first attempt is still running")
)

type payment struct {
	customer int
	key      string
	amount   int
	crash    bool // this attempt dies between its steps
}

type handler func(ctx context.Context, db *pgxpool.Pool, p payment) (string, error)

func charge(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, p payment) (string, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO keylab.charges (customer, ref, amount) VALUES ($1, $2, $3) RETURNING id`, p.customer, p.key, p.amount).Scan(&id)
	return fmt.Sprintf("charge %d", id), err
}

func noKey(ctx context.Context, db *pgxpool.Pool, p payment) (string, error) {
	answer, err := charge(ctx, db, p)
	if p.crash {
		return "", errCrash
	}
	return answer, err
}

// FLAWED: do not copy. Two attempts can both find nothing, and a crash between the two
// writes loses the key.
func lookFirst(ctx context.Context, db *pgxpool.Pool, p payment) (string, error) {
	var answer string
	err := db.QueryRow(ctx, `SELECT answer FROM keylab.keys WHERE customer = $1 AND key = $2`, p.customer, p.key).Scan(&answer)
	if err == nil {
		return answer, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if answer, err = charge(ctx, db, p); err != nil {
		return "", err
	}
	if p.crash {
		return "", errCrash
	}
	_, err = db.Exec(ctx, `INSERT INTO keylab.keys (customer, key, amount, answer) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, p.customer, p.key, p.amount, answer)
	return answer, err
}

// FLAWED: do not copy. After a crash between the two writes, the key says "done" and
// nothing has been charged.
func keyFirst(ctx context.Context, db *pgxpool.Pool, p payment) (string, error) {
	tag, err := db.Exec(ctx, `INSERT INTO keylab.keys (customer, key, amount, answer) VALUES ($1, $2, $3, 'accepted') ON CONFLICT DO NOTHING`, p.customer, p.key, p.amount)
	if err != nil || tag.RowsAffected() == 0 {
		return "accepted", err
	}
	if p.crash {
		return "", errCrash
	}
	_, err = charge(ctx, db, p)
	return "accepted", err
}

// oneTransaction claims the key, charges, and stores the answer together. A second attempt
// waits at the INSERT until the first one has committed or rolled back.
func oneTransaction(ctx context.Context, db *pgxpool.Pool, p payment) (answer string, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO keylab.keys (customer, key, amount) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, p.customer, p.key, p.amount)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 { // somebody was here before
			var amount int
			if err := tx.QueryRow(ctx, `SELECT amount, answer FROM keylab.keys WHERE customer = $1 AND key = $2`, p.customer, p.key).Scan(&amount, &answer); err != nil {
				return err
			}
			if amount != p.amount {
				return errMismatch
			}
			return nil
		}
		if answer, err = charge(ctx, tx, p); err != nil {
			return err
		}
		if p.crash {
			return errCrash // the transaction is rolled back, as after a real crash
		}
		_, err = tx.Exec(ctx, `UPDATE keylab.keys SET answer = $3 WHERE customer = $1 AND key = $2`, p.customer, p.key, answer)
		return err
	})
	return answer, err
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func compare(ctx context.Context, db *pgxpool.Pool) {
	const payments, together = 1000, 3
	fmt.Printf("1. %d payments. Each is sent %d times at once, then again until an answer arrives. 10%% of the first attempts crash\n", payments, together)
	fmt.Printf("   %-46s %14s %14s %14s %10s\n", "", "never charged", "charged once", "repeatedly", "p50")
	for _, h := range []struct {
		name string
		f    handler
	}{{"no key", noKey}, {"look for the key, charge, store the key", lookFirst}, {"store the key, charge", keyFirst}, {"everything in one transaction", oneTransaction}} {
		_, err := db.Exec(ctx, `TRUNCATE keylab.charges, keylab.keys`)
		must(err)
		var mu sync.Mutex
		var times []time.Duration
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8) // payments at the same time
		for i := range payments {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				p := payment{customer: i % 50, key: fmt.Sprintf("order-%d", i), amount: 100}
				var attempts sync.WaitGroup
				answered := false
				for k := range together {
					q := p
					q.crash = k == 0 && i%10 == 0
					attempts.Go(func() {
						start := time.Now()
						_, err := h.f(ctx, db, q)
						mu.Lock()
						defer mu.Unlock()
						times = append(times, time.Since(start))
						answered = answered || err == nil
						if err != nil && !errors.Is(err, errCrash) {
							must(err)
						}
					})
				}
				attempts.Wait()
				if !answered {
					_, err := h.f(ctx, db, p)
					must(err)
				}
			})
		}
		wg.Wait()
		var never, once, more int
		must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE n = 0), count(*) FILTER (WHERE n = 1), count(*) FILTER (WHERE n > 1)
			FROM (SELECT count(c.id) AS n FROM generate_series(0, $1::int - 1) i LEFT JOIN keylab.charges c ON c.ref = 'order-' || i GROUP BY i) t`, payments).Scan(&never, &once, &more))
		slices.Sort(times)
		fmt.Printf("   %-46s %14d %14d %14d %7.1f ms\n", h.name, never, once, more, float64(times[len(times)/2].Microseconds())/1000)
	}
	_, err := oneTransaction(ctx, db, payment{customer: 1, key: "order-1", amount: 999})
	fmt.Printf("   the same key with another amount: %v\n", err)
}

// provider is another company. It takes a while, and it executes each key once.
type provider struct {
	mu    sync.Mutex
	done  map[string]string
	calls int
}

func (p *provider) charge(key string, takes time.Duration) string {
	time.Sleep(takes)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if _, ok := p.done[key]; !ok {
		p.done[key] = fmt.Sprintf("provider charge %d", len(p.done)+1)
	}
	return p.done[key]
}

const takeOver = 500 * time.Millisecond // must be longer than the provider ever takes

// threeSteps never keeps a transaction open while it waits for the provider: claim the
// key, call the provider with the same key, store the answer. If the first attempt has
// died, a later one takes over, and the provider recognizes the key.
func threeSteps(ctx context.Context, db *pgxpool.Pool, out *provider, takes time.Duration, p payment, crash int) (string, error) {
	var mine bool
	err := db.QueryRow(ctx, `
		INSERT INTO keylab.keys AS k (customer, key, amount) VALUES ($1, $2, $3)
		ON CONFLICT (customer, key) DO UPDATE SET started_at = now()
			WHERE k.answer IS NULL AND k.amount = excluded.amount AND k.started_at < now() - make_interval(secs => $4)
		RETURNING true`, p.customer, p.key, p.amount, takeOver.Seconds()).Scan(&mine)
	if errors.Is(err, pgx.ErrNoRows) { // finished, or somebody is working on it
		var amount int
		var answer *string
		if err := db.QueryRow(ctx, `SELECT amount, answer FROM keylab.keys WHERE customer = $1 AND key = $2`, p.customer, p.key).Scan(&amount, &answer); err != nil {
			return "", err
		}
		switch {
		case amount != p.amount:
			return "", errMismatch
		case answer == nil:
			return "", errRunning
		}
		return *answer, nil
	}
	if err != nil {
		return "", err
	}
	if crash == 1 {
		return "", errCrash
	}
	answer := out.charge(fmt.Sprintf("%d/%s", p.customer, p.key), takes)
	if crash == 2 {
		return "", errCrash
	}
	_, err = db.Exec(ctx, `UPDATE keylab.keys SET answer = $3 WHERE customer = $1 AND key = $2`, p.customer, p.key, answer)
	return answer, err
}

func external(ctx context.Context, db *pgxpool.Pool) {
	const payments, takes = 400, 100 * time.Millisecond
	fmt.Printf("\n2. The money is moved by a provider that takes %v. %d payments at once, %d database connections\n", takes, payments, db.Config().MaxConns)
	for _, open := range []bool{true, false} {
		_, err := db.Exec(ctx, `TRUNCATE keylab.charges, keylab.keys`)
		must(err)
		out := &provider{done: map[string]string{}}
		start := time.Now()
		var wg sync.WaitGroup
		for i := range payments {
			wg.Go(func() {
				p := payment{customer: 1, key: fmt.Sprintf("order-%d", i), amount: 100}
				if open {
					must(pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
						if _, err := tx.Exec(ctx, `INSERT INTO keylab.keys (customer, key, amount) VALUES ($1, $2, $3)`, p.customer, p.key, p.amount); err != nil {
							return err
						}
						_, err := tx.Exec(ctx, `UPDATE keylab.keys SET answer = $3 WHERE customer = $1 AND key = $2`, p.customer, p.key, out.charge(p.key, takes))
						return err
					}))
					return
				}
				_, err := threeSteps(ctx, db, out, takes, p, 0)
				must(err)
			})
		}
		wg.Wait()
		name := "claim, call, store: three short steps"
		if open {
			name = "transaction open during the call"
		}
		fmt.Printf("   %-46s all finished after %4.0f ms\n", name, float64(time.Since(start).Milliseconds()))
	}

	_, err := db.Exec(ctx, `TRUNCATE keylab.charges, keylab.keys`)
	must(err)
	out := &provider{done: map[string]string{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	conflicts := 0
	for i := range payments {
		wg.Go(func() {
			p := payment{customer: 1, key: fmt.Sprintf("order-%d", i), amount: 100}
			crash := i % 4 // 1: dies before the call, 2: dies after it
			for {
				_, err := threeSteps(ctx, db, out, takes, p, crash)
				if err == nil {
					return
				}
				if errors.Is(err, errRunning) {
					mu.Lock()
					conflicts++
					mu.Unlock()
				} else if !errors.Is(err, errCrash) {
					must(err)
				}
				crash = 0
				time.Sleep(time.Duration(50+rand.IntN(100)) * time.Millisecond)
			}
		})
	}
	wg.Wait()
	fmt.Printf("   with crashes in half of the first attempts: %d payments, %d calls to the provider, %d charges, %d answers \"still running\"\n", payments, out.calls, len(out.done), conflicts)
}

func main() {
	dsn := flag.String("dsn", "postgres://postgres:lab@127.0.0.1:55432/lab", "PostgreSQL server")
	flag.Parse()
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(*dsn)
	must(err)
	cfg.MaxConns = 24
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	must(err)
	defer db.Close()
	_, err = db.Exec(ctx, schema)
	must(err)
	defer func() { _, _ = db.Exec(ctx, `DROP SCHEMA keylab CASCADE`) }()
	compare(ctx, db)

	small := cfg.Copy()
	small.MaxConns = 10
	few, err := pgxpool.NewWithConfig(ctx, small)
	must(err)
	defer few.Close()
	external(ctx, few)
}
