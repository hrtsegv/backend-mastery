package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/internal/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// people is the number of customers: fewer for the comparison of the jobs, more for the whole plan.
var people int

const (
	rate      = 800   // requests per second: half of them read, the rest changes a number
	hot       = 5_000 // customers with two thirds of the requests
	instances = 8
	patience  = time.Second
	piece     = 5000
)

// What a version of the program does.
const (
	onlyOld    = iota // customers.phone
	writesBoth        // reads customers.phone, writes both
	readsNew          // reads phones, writes both
	onlyNew           // phones
)

// The new table is empty when its rules are made, so they cost nothing.
const newTable = `
CREATE TABLE phones (
	id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	customer bigint NOT NULL REFERENCES customers,
	number   text NOT NULL,
	main     boolean NOT NULL
);
CREATE UNIQUE INDEX one_main_number ON phones (customer) WHERE main;
CREATE INDEX ON phones (customer)`

const setMain = `
INSERT INTO phones (customer, number, main) VALUES ($1, $2, true)
ON CONFLICT (customer) WHERE main DO UPDATE SET number = excluded.number`

type shop struct {
	db      *pgxpool.Pool
	version func(instance int) int
	stop    atomic.Bool
	wg      sync.WaitGroup
	mu      sync.Mutex
	waits   []time.Duration
	failed  int
	why     map[string]int
}

func (s *shop) open(ctx context.Context) {
	s.why = map[string]int{}
	s.wg.Go(func() {
		start := time.Now()
		for i := 0; !s.stop.Load(); i++ {
			at := start.Add(time.Duration(i) * time.Second / rate)
			time.Sleep(time.Until(at))
			v := s.version(rand.IntN(instances))
			s.wg.Go(func() {
				c, cancel := context.WithDeadline(ctx, at.Add(patience))
				defer cancel()
				err := s.request(c, v)
				s.mu.Lock()
				defer s.mu.Unlock()
				s.waits = append(s.waits, time.Since(at))
				if err != nil {
					s.failed++
					s.why[err.Error()]++
				}
			})
		}
	})
}

func (s *shop) request(ctx context.Context, version int) error {
	id := 1 + rand.IntN(people)
	if rand.IntN(3) > 0 {
		id = people - rand.IntN(hot)
	}
	if rand.IntN(2) == 0 {
		sql := "SELECT phone FROM customers WHERE id = $1"
		if version >= readsNew {
			sql = "SELECT number FROM phones WHERE customer = $1 AND main"
		}
		err := s.db.QueryRow(ctx, sql, id).Scan(new(*string))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // a customer without a number
		}
		return err
	}
	var number *string // one of ten removes it
	if rand.IntN(10) > 0 {
		n := fmt.Sprintf("+49 30 %07d", rand.IntN(10_000_000))
		number = &n
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if version != onlyNew {
			if _, err := tx.Exec(ctx, "UPDATE customers SET phone = $2 WHERE id = $1", id, number); err != nil {
				return err
			}
		}
		if version == onlyOld {
			return nil
		}
		var err error
		if number == nil {
			_, err = tx.Exec(ctx, "DELETE FROM phones WHERE customer = $1 AND main", id)
		} else {
			_, err = tx.Exec(ctx, setMain, id, *number)
		}
		return err
	})
}

func (s *shop) close() { s.stop.Store(true); s.wg.Wait() }

func (s *shop) look() (failed int, p99, longest time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slices.Sort(s.waits)
	if n := len(s.waits); n > 0 {
		p99, longest = s.waits[n*99/100], s.waits[n-1]
	}
	for err, n := range s.why {
		fmt.Printf("    %d: %s\n", n, err)
	}
	failed = s.failed
	s.waits, s.failed, s.why = nil, 0, map[string]int{}
	return failed, p99, longest
}

var cleanup = func() {}

func check(err error) {
	if err != nil {
		fmt.Println(err)
		cleanup()
		os.Exit(1)
	}
}

func do(ctx context.Context, db *pgxpool.Pool, sql string, args ...any) {
	_, err := db.Exec(ctx, sql, args...)
	if err != nil {
		fmt.Println(sql)
	}
	check(err)
}

// carefully waits at most 100 ms for a lock, and tries again later.
func carefully(ctx context.Context, db *pgxpool.Pool, sql string) {
	for {
		tx, err := db.Begin(ctx)
		check(err)
		_, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '100ms'")
		check(err)
		if _, err = tx.Exec(ctx, sql); err == nil {
			check(tx.Commit(ctx))
			return
		}
		tx.Rollback(ctx)
		time.Sleep(200 * time.Millisecond)
	}
}

func fresh(ctx context.Context, db *pgxpool.Pool) {
	db.Reset()
	do(ctx, db, "DROP TABLE IF EXISTS phones; DROP TABLE IF EXISTS customers")
	do(ctx, db, "CREATE TABLE customers (id bigint PRIMARY KEY, name text NOT NULL, phone text)")
	do(ctx, db, `INSERT INTO customers SELECT i, 'customer ' || i, CASE WHEN i % 10 > 0 THEN '+49 40 ' || i END
		FROM generate_series(1, $1) i`, people)
	do(ctx, db, "VACUUM ANALYZE customers")
}

// The job, in four versions. Each closes the hole of the one before.
const (
	ifMissing  = iota // insert what isn't there yet
	overwrite         // ... and correct what differs
	withLock          // ... while nobody can change these customers
	withRemove        // ... and delete what an old version has removed
)

func fill(ctx context.Context, db *pgxpool.Pool, how int) {
	for id := 0; id < people; id += piece {
		check(pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if how >= withLock {
				if _, err := tx.Exec(ctx, `SELECT FROM customers WHERE id > $1 AND id <= $2
					ORDER BY id FOR NO KEY UPDATE`, id, id+piece); err != nil {
					return err
				}
			}
			insert := `INSERT INTO phones (customer, number, main)
				SELECT id, phone, true FROM customers WHERE id > $1 AND id <= $2 AND phone IS NOT NULL
				ON CONFLICT (customer) WHERE main `
			if how == ifMissing {
				_, err := tx.Exec(ctx, insert+"DO NOTHING", id, id+piece)
				return err
			}
			if _, err := tx.Exec(ctx, insert+`DO UPDATE SET number = excluded.number
				WHERE phones.number IS DISTINCT FROM excluded.number`, id, id+piece); err != nil || how < withRemove {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM phones p USING customers c
				WHERE c.id = p.customer AND p.main AND c.phone IS NULL AND c.id > $1 AND c.id <= $2`, id, id+piece)
			return err
		}))
		time.Sleep(5 * time.Millisecond)
	}
}

func different(ctx context.Context, db *pgxpool.Pool) (n int) {
	check(db.QueryRow(ctx, `SELECT count(*) FROM customers c
		LEFT JOIN phones p ON p.customer = c.id AND p.main
		WHERE c.phone IS DISTINCT FROM p.number`).Scan(&n))
	return n
}

func plan() {
	ctx := context.Background()
	server, err := pg.Start(ctx, false, "-c", "shared_buffers=1GB", "-c", "max_wal_size=4GB")
	check(err)
	cleanup = server.Stop
	defer cleanup()
	db, err := pgxpool.New(ctx, server.URL("postgres")+"&pool_max_conns=24")
	check(err)
	defer db.Close()

	// roll brings a version to one instance after the other.
	var now [instances]atomic.Int32
	roll := func(v int32, during time.Duration) {
		for i := range now {
			now[i].Store(v)
			time.Sleep(during / instances)
		}
		time.Sleep(200 * time.Millisecond) // the last requests of the old version
	}
	begin := func() *shop {
		fresh(ctx, db)
		for i := range now {
			now[i].Store(onlyOld)
		}
		s := &shop{db: db, version: func(i int) int { return int(now[i].Load()) }}
		s.open(ctx)
		time.Sleep(500 * time.Millisecond)
		return s
	}
	ms := func(d time.Duration) string { return fmt.Sprintf("%d ms", d.Milliseconds()) }

	people = 100_000
	fmt.Printf("%d requests/s, half of them change a number\n\n", rate)
	fmt.Printf("%-60s %8s %8s %8s\n", fmt.Sprintf("Four jobs, %d customers, a rollout of 6 s", people), "takes", "failed", "wrong")
	for how, name := range []string{"a  insert what's missing", "b  insert, and correct what differs",
		"c  lock these customers first, then b", "d  c, and delete what was removed"} {
		s := begin()
		carefully(ctx, db, newTable)
		roll(writesBoth, 6*time.Second)
		start := time.Now()
		fill(ctx, db, how)
		took := time.Since(start)
		time.Sleep(200 * time.Millisecond)
		s.close()
		failed, _, _ := s.look()
		fmt.Printf("%-60s %6.1f s %8d %8d\n", name, took.Seconds(), failed, different(ctx, db))
	}

	people = 300_000
	s := begin()
	s.look()
	fmt.Printf("\n%-60s %8s %8s %8s %8s\n", fmt.Sprintf("The whole plan, %d customers", people), "takes", "failed", "p99", "longest")
	step := func(name string, f func()) {
		start := time.Now()
		f()
		took := time.Since(start)
		time.Sleep(300 * time.Millisecond)
		failed, p99, longest := s.look()
		fmt.Printf("%-60s %8s %8d %8s %8s\n", name, ms(took), failed, ms(p99), ms(longest))
	}
	step("1  create the new table, with all its rules", func() { carefully(ctx, db, newTable) })
	step("2  release A: writes both, reads the old column", func() { roll(writesBoth, 1500*time.Millisecond) })
	size := func() (table, log int) {
		check(db.QueryRow(ctx, "SELECT pg_total_relation_size('phones'), pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0')::bigint").Scan(&table, &log))
		return table, log
	}
	_, before := size()
	step("3  the job, version d", func() { fill(ctx, db, withRemove) })
	table, after := size()
	step("4  compare all customers", func() {
		if n := different(ctx, db); n > 0 {
			fmt.Println(n, "differ")
		}
	})
	step("5  release B: reads the new table, writes both", func() { roll(readsNew, 1500*time.Millisecond) })
	step("6  release C: only the new table", func() { roll(onlyNew, 1500*time.Millisecond) })
	time.Sleep(3 * time.Second)
	stale := different(ctx, db)
	step("7  rename the old column, for a week", func() { carefully(ctx, db, "ALTER TABLE customers RENAME COLUMN phone TO phone_unused") })
	step("8  drop it", func() { carefully(ctx, db, "ALTER TABLE customers DROP COLUMN phone_unused") })
	s.close()
	fmt.Printf("\nThe new table and its indexes take %d bytes per customer, and step 3 wrote %d bytes of WAL for each\n", table/people, (after-before)/people)
	fmt.Printf("Three seconds after step 6, the old column was wrong for %d customers: the way back to A has ended\n", stale)
}
