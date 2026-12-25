// Command connlab measures what a PostgreSQL connection costs: the time to open
// one, directly and through PgBouncer, and what happens to session state when
// PgBouncer shares server connections between clients.
// Run from projects/labs: go run ./08-databases/connlab
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
)

func main() {
	ctx := context.Background()
	fmt.Printf("%-52s %9s %9s\n", "open a connection, SELECT 1, close it", "p50", "p99")
	connect(ctx, "directly", pglab.Primary)
	connect(ctx, "through PgBouncer (transaction mode)", pglab.PgBouncer)
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	measure("SELECT 1 on a connection that is already open", 1000, func() {
		var n int
		pglab.Check(c.QueryRow(ctx, "SELECT 1").Scan(&n))
	})

	for _, m := range []struct{ name, dsn string }{
		{"direct", pglab.Primary},
		{"PgBouncer, session mode", strings.Replace(pglab.PgBouncer, "/lab", "/lab_session", 1)},
		{"PgBouncer, transaction mode", pglab.PgBouncer},
	} {
		fmt.Printf("\n%s\n", m.name)
		state(ctx, m.dsn)
	}
}

func connect(ctx context.Context, name, dsn string) {
	measure(name, 200, func() {
		c := pglab.Connect(ctx, dsn)
		var n int
		pglab.Check(c.QueryRow(ctx, "SELECT 1").Scan(&n))
		pglab.Check(c.Close(ctx))
	})
}

func measure(name string, n int, f func()) {
	d := make([]time.Duration, n)
	for i := range d {
		t := time.Now()
		f()
		d[i] = time.Since(t)
	}
	fmt.Printf("%-52s %9v %9v\n", name, pglab.Pct(d, 0.5).Round(10*time.Microsecond), pglab.Pct(d, 0.99).Round(10*time.Microsecond))
}

// state runs two clients, a and b, and checks whether a's session survives.
func state(ctx context.Context, dsn string) {
	a, b := pglab.Connect(ctx, dsn), pglab.Connect(ctx, dsn)
	defer a.Close(ctx)
	defer b.Close(ctx)
	one := func(c *pgx.Conn, sql string) (s string) {
		pglab.Check(c.QueryRow(ctx, sql, pgx.QueryExecModeSimpleProtocol).Scan(&s))
		return s
	}
	const pid = "SELECT pg_backend_pid()::text"

	// b holds a server connection in a transaction, so a has to use another one.
	_, err := a.Exec(ctx, "SET statement_timeout = '1234ms'", pgx.QueryExecModeSimpleProtocol)
	pglab.Check(err)
	before := one(a, pid)
	tx, err := b.Begin(ctx)
	pglab.Check(err)
	other := one(b, pid)
	after := one(a, pid)
	fmt.Printf("  a's server process: %s, later %s; b's: %s\n", before, after, other)
	fmt.Printf("  a SET statement_timeout = 1234ms and now sees: %s\n", one(a, "SHOW statement_timeout"))
	fmt.Printf("  b never set it and sees: %s\n", one(b, "SHOW statement_timeout"))
	pglab.Check(tx.Rollback(ctx))

	// A session advisory lock taken by a, while b keeps a server connection busy.
	one(a, "SELECT pg_advisory_lock(42)::text")
	tx, err = b.Begin(ctx)
	pglab.Check(err)
	one(b, pid)
	fmt.Printf("  a takes advisory lock 42; a's unlock succeeds: %s\n", one(a, "SELECT pg_advisory_unlock(42)::text"))
	pglab.Check(tx.Rollback(ctx))

	// Prepared statements at protocol level (what pgx uses by default).
	ok := "yes"
	for range 3 {
		var n int
		if err := a.QueryRow(ctx, "SELECT $1::int + 1", 1).Scan(&n); err != nil {
			ok = err.Error()
		}
		tx, err := b.Begin(ctx)
		pglab.Check(err)
		if err := a.QueryRow(ctx, "SELECT $1::int + 1", 1).Scan(&n); err != nil {
			ok = err.Error()
		}
		pglab.Check(tx.Rollback(ctx))
	}
	fmt.Printf("  protocol-level prepared statements work: %s\n", ok)

	// Clean up whatever leaked, so that the next run starts fresh.
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	pglab.Exec(ctx, c, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = 'lab' AND pid IN (SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND objid = 42)`)
}
