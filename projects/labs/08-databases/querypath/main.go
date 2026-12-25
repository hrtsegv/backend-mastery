// Command querypath splits the latency of one small query into its parts:
// the round trip, parsing, planning and execution. Then it fetches 100 rows in
// three ways and inserts 1,000 rows in five, to show what round trips and
// commits cost.
// Run from projects/labs: go run ./08-databases/querypath
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"backend-mastery/labs/08-databases/internal/pglab"

	"github.com/jackc/pgx/v5"
)

const (
	rows  = 1_000_000
	tries = 2000
)

func main() {
	ctx := context.Background()
	c := pglab.Connect(ctx, pglab.Primary)
	defer c.Close(ctx)
	pglab.Exec(ctx, c, fmt.Sprintf(`
		SET client_min_messages = warning;
		DROP TABLE IF EXISTS qp_accounts;
		CREATE TABLE qp_accounts (id int PRIMARY KEY, owner text, balance int);
		INSERT INTO qp_accounts SELECT i, md5(i::text), i FROM generate_series(1, %d) i;
		VACUUM ANALYZE qp_accounts;`, rows))
	defer pglab.Exec(ctx, c, "DROP TABLE qp_accounts")

	const lookup = "SELECT owner FROM qp_accounts WHERE id = $1"
	key := func(i int) int { return 1 + (i*7919)%rows }
	var owner string

	fmt.Printf("%-52s %8s %8s\n", "one query at a time", "p50", "p99")
	report("empty statement (round trip only)", func(int) {
		_, err := c.Exec(ctx, ";", pgx.QueryExecModeSimpleProtocol)
		pglab.Check(err)
	})
	report("SELECT 1, prepared", func(int) {
		var n int
		pglab.Check(c.QueryRow(ctx, "SELECT 1").Scan(&n))
	})
	report("lookup by primary key, prepared once", func(i int) {
		pglab.Check(c.QueryRow(ctx, lookup, key(i)).Scan(&owner))
	})
	report("the same lookup, parsed and planned every time", func(i int) {
		pglab.Check(c.QueryRow(ctx, lookup, pgx.QueryExecModeSimpleProtocol, key(i)).Scan(&owner))
	})
	report("the same lookup, Parse + Bind in two round trips", func(i int) {
		pglab.Check(c.QueryRow(ctx, lookup, pgx.QueryExecModeDescribeExec, key(i)).Scan(&owner))
	})

	planning, execution := serverSide(ctx, c)
	fmt.Printf("\ninside the server (EXPLAIN ANALYZE, median of 500): planning %v, execution %v\n", planning, execution)

	fmt.Println("\nthe pages one lookup touches:")
	plan, err := c.Query(ctx, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF) SELECT owner FROM qp_accounts WHERE id = 500000", pgx.QueryExecModeSimpleProtocol)
	pglab.Check(err)
	lines, err := pgx.CollectRows(plan, pgx.RowTo[string])
	pglab.Check(err)
	fmt.Println("  " + strings.Join(lines, "\n  "))

	keys := make([]int, 100)
	fmt.Printf("\n%-52s %8s %8s\n", "100 rows by primary key", "p50", "p99")
	fill := func(i int) {
		for j := range keys {
			keys[j] = key(i*100 + j)
		}
	}
	report100("100 queries, one after another", func(i int) {
		fill(i)
		for _, k := range keys {
			pglab.Check(c.QueryRow(ctx, lookup, k).Scan(&owner))
		}
	})
	report100("100 queries in one pipelined batch", func(i int) {
		fill(i)
		b := &pgx.Batch{}
		for _, k := range keys {
			b.Queue(lookup, k)
		}
		res := c.SendBatch(ctx, b)
		for range keys {
			pglab.Check(res.QueryRow().Scan(&owner))
		}
		pglab.Check(res.Close())
	})
	report100("one query with id = ANY($1)", func(i int) {
		fill(i)
		r, err := c.Query(ctx, "SELECT owner FROM qp_accounts WHERE id = ANY($1)", keys)
		pglab.Check(err)
		got, err := pgx.CollectRows(r, pgx.RowTo[string])
		pglab.Check(err)
		if len(got) != len(keys) {
			panic(fmt.Sprintf("got %d rows", len(got)))
		}
	})
	inserts(ctx, c)
}

// inserts writes 1,000 rows in five ways. The median of five runs is printed.
func inserts(ctx context.Context, c *pgx.Conn) {
	const n = 1000
	pglab.Exec(ctx, c, "CREATE TABLE IF NOT EXISTS qp_events (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, n int, body text)")
	defer pglab.Exec(ctx, c, "DROP TABLE qp_events")
	const insert = "INSERT INTO qp_events (n, body) VALUES ($1, $2)"
	body := strings.Repeat("x", 100)
	fmt.Printf("\n%-52s %8s %14s\n", "insert 1,000 rows", "total", "per row")
	show := func(name string, f func()) {
		d := make([]time.Duration, 5)
		for i := range d {
			t := time.Now()
			f()
			d[i] = time.Since(t)
		}
		mid := pglab.Pct(d, 0.5)
		fmt.Printf("%-52s %8v %14v\n", name, mid.Round(time.Millisecond/10), (mid / n).Round(time.Microsecond/10))
	}
	show("one INSERT per row, one commit per row", func() {
		for i := range n {
			_, err := c.Exec(ctx, insert, i, body)
			pglab.Check(err)
		}
	})
	show("one INSERT per row, one transaction", func() {
		pglab.Check(pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
			for i := range n {
				if _, err := tx.Exec(ctx, insert, i, body); err != nil {
					return err
				}
			}
			return nil
		}))
	})
	show("the same INSERTs in one pipelined batch", func() {
		b := &pgx.Batch{}
		for i := range n {
			b.Queue(insert, i, body)
		}
		pglab.Check(c.SendBatch(ctx, b).Close())
	})
	show("one INSERT ... SELECT unnest($1, $2)", func() {
		ns, bodies := make([]int, n), make([]string, n)
		for i := range n {
			ns[i], bodies[i] = i, body
		}
		_, err := c.Exec(ctx, "INSERT INTO qp_events (n, body) SELECT * FROM unnest($1::int[], $2::text[])", ns, bodies)
		pglab.Check(err)
	})
	show("COPY", func() {
		_, err := c.CopyFrom(ctx, pgx.Identifier{"qp_events"}, []string{"n", "body"},
			pgx.CopyFromSlice(n, func(i int) ([]any, error) { return []any{i, body}, nil }))
		pglab.Check(err)
	})
}

func report(name string, f func(i int))    { measure(name, tries, f) }
func report100(name string, f func(i int)) { measure(name, 200, f) }

func measure(name string, n int, f func(i int)) {
	for i := range n / 10 { // warm up: caches, prepared statements
		f(i)
	}
	d := make([]time.Duration, n)
	for i := range d {
		t := time.Now()
		f(i + n)
		d[i] = time.Since(t)
	}
	fmt.Printf("%-52s %8s %8s\n", name, pglab.Pct(d, 0.50).Round(time.Microsecond), pglab.Pct(d, 0.99).Round(time.Microsecond))
}

func serverSide(ctx context.Context, c *pgx.Conn) (plan, exec time.Duration) {
	var ps, es []time.Duration
	for i := range 500 {
		var raw []byte
		q := fmt.Sprintf("EXPLAIN (ANALYZE, FORMAT JSON) SELECT owner FROM qp_accounts WHERE id = %d", 1+i*1999)
		pglab.Check(c.QueryRow(ctx, q, pgx.QueryExecModeSimpleProtocol).Scan(&raw))
		var out []struct {
			Planning  float64 `json:"Planning Time"`
			Execution float64 `json:"Execution Time"`
		}
		pglab.Check(json.Unmarshal(raw, &out))
		ps = append(ps, time.Duration(out[0].Planning*1e6))
		es = append(es, time.Duration(out[0].Execution*1e6))
	}
	return pglab.Pct(ps, 0.5).Round(time.Microsecond), pglab.Pct(es, 0.5).Round(time.Microsecond)
}
