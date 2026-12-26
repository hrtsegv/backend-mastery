// Command suitelab has a small service for orders, five test suites for it, and 24 planted
// errors. It switches on one error after the other and notes which suites turn red.
//
//	go run ./18-testing/suitelab    # 15 s, needs Docker
package main

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/18-testing/internal/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	start := time.Now()
	server, err := pg.Start(ctx, true, pg.Fast...)
	if err != nil {
		return err
	}
	defer server.Stop()
	config, err := pgxpool.ParseConfig(server.URL("postgres"))
	if err != nil {
		return err
	}
	config.MaxConns = 20
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return err
	}
	defer db.Close()
	fmt.Printf("starting PostgreSQL took %.1f s\n\n%-10s%-52s", time.Since(start).Seconds(), "", "planted error")
	for _, s := range suites {
		fmt.Printf("%12s", s.name)
	}
	fmt.Println()

	found, alone := make([]int, len(suites)), make([]int, len(suites))
	took, checks := make([]time.Duration, len(suites)), make([]int, len(suites))
	missed := 0
	var messages []string
	for bug, f := range faults {
		name := f.what
		if bug == 0 {
			name = "(none)"
		}
		fmt.Printf("%-10s%-52s", f.where, name)
		hits, last := 0, 0
		for i, s := range suites {
			if s.name == "database" || s.name == "end-to-end" {
				if _, err := db.Exec(ctx, "DROP TABLE IF EXISTS lines, orders;"+migrations(bug)); err != nil {
					return err
				}
				db.Reset() // so that no connection remembers the old tables
			}
			c := &checker{}
			start := time.Now()
			s.run(c, db, bug)
			took[i] += time.Since(start)
			checks[i] = c.n
			mark := "·"
			if len(c.fails) > 0 {
				mark = "FOUND"
				found[i]++
				hits++
				last = i
				if bug == 0 {
					return fmt.Errorf("%s fails without an error: %v", s.name, c.fails)
				}
				if bug == 15 || bug == 24 || bug == 23 {
					messages = append(messages, fmt.Sprintf("%-46s %-11s %s", name, s.name, c.fails[0]))
				}
			}
			fmt.Printf("%*s", 12+len(mark)-len([]rune(mark)), mark)
		}
		fmt.Println()
		if hits == 1 {
			alone[last]++
		}
		if hits == 0 && bug > 0 {
			missed++
		}
	}
	row := func(name string, cell func(i int) string) {
		fmt.Printf("%-62s", name)
		for i := range suites {
			fmt.Printf("%12s", cell(i))
		}
		fmt.Println()
	}
	fmt.Println(strings.Repeat("-", 62+12*len(suites)))
	row(fmt.Sprintf("found, of %d (found by none: %d)", len(faults)-1, missed), func(i int) string { return fmt.Sprint(found[i]) })
	row("found by nobody else", func(i int) string { return fmt.Sprint(alone[i]) })
	row("checks", func(i int) string { return fmt.Sprint(checks[i]) })
	row("time for one run", func(i int) string {
		return (took[i] / time.Duration(len(faults))).Round(10 * time.Microsecond).String()
	})
	fmt.Println("\nWhat the first message says")
	for _, m := range messages {
		fmt.Println("  " + m)
	}
	return atOnce(db)
}

// atOnce repeats the check for "two payments at once" in three ways, with the error (17) in
// the code. How often does it notice?
func atOnce(db *pgxpool.Pool) error {
	const times = 200
	fmt.Printf("\nThe check for two payments at once, %d times with the error in the code\n", times)
	if _, err := db.Exec(ctx, "DROP TABLE lines, orders;"+migrations(0)); err != nil {
		return err
	}
	s := &store{db, 17}
	for _, way := range []string{"one connection is open, as in the suite", "all connections are open", "one is open, and the row is locked"} {
		noticed := 0
		for i := range times {
			id := fmt.Sprint(way, i)
			if err := s.create(ctx, order{Customer: "c", ID: id, Status: "open", Lines: []line{{"a", 1, 1}}}); err != nil {
				return err
			}
			if strings.HasPrefix(way, "one") {
				db.Reset()
				if err := db.Ping(ctx); err != nil {
					return err
				}
			}
			var lock pgx.Tx
			if strings.HasSuffix(way, "locked") {
				var err error
				if lock, err = db.Begin(ctx); err != nil {
					return err
				}
				lock.Exec(ctx, "SELECT FROM orders WHERE id = $1 FOR UPDATE", id)
			}
			var started atomic.Int32
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					if _, err := s.begin(ctx, "c", id); err == nil {
						started.Add(1)
					}
				})
			}
			if lock != nil {
				// Reading isn't blocked, writing is. When all 8 are waiting for the lock, all
				// of them have read "open". (Ask on another connection: within a transaction,
				// this view doesn't change.)
				for waiting := 0; waiting < 8; {
					if err := db.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'").Scan(&waiting); err != nil {
						return err
					}
				}
				lock.Commit(ctx)
			}
			wg.Wait()
			if started.Load() > 1 {
				noticed++
			}
		}
		fmt.Printf("  %-42s%4d of %d\n", way, noticed, times)
	}
	return nil
}
