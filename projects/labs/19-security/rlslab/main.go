// Command rlslab lets PostgreSQL decide which rows somebody may see (row-level security),
// measures what this costs, and shows five ways around it.
//
//	go run ./19-security/rlslab    # 20 s, needs Docker
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend-mastery/labs/internal/pg"
)

const rows, customers = 1_000_000, 1000

const schema = `
CREATE TABLE invoices (
	id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	customer int NOT NULL,
	number   text NOT NULL,
	text     text NOT NULL,
	cents    int NOT NULL);
INSERT INTO invoices (customer, number, text, cents)
	SELECT i % 1000, 'R-' || i, 'chair number ' || i, i % 9973 FROM generate_series(1, 1000000) i;
CREATE INDEX ON invoices (customer, id);
CREATE UNIQUE INDEX ON invoices (number);
CREATE INDEX ON invoices (text text_pattern_ops);
CREATE TABLE members (login text, customer int, PRIMARY KEY (login, customer));
INSERT INTO members SELECT 'user' || i, i % 1000 FROM generate_series(1, 20000) i;
CREATE FUNCTION may_see(c int) RETURNS boolean LANGUAGE plpgsql STABLE AS
	$$ BEGIN RETURN EXISTS (SELECT 1 FROM members m WHERE m.login = current_setting('app.login') AND m.customer = c); END $$;
CREATE ROLE app LOGIN PASSWORD 'lab';
GRANT SELECT, INSERT ON invoices, members TO app;
VACUUM ANALYZE;`

var policies = []struct{ name, using string }{
	{"compared with a setting", "customer = current_setting('app.customer')::int"},
	{"membership as a subquery", "customer IN (SELECT m.customer FROM members m WHERE m.login = current_setting('app.login'))"},
	{"membership in a function", "may_see(customer)"},
}

var questions = []struct{ name, sql string }{
	{"50 newest", "SELECT id, number, cents FROM invoices %s ORDER BY id DESC LIMIT 50"},
	{"sum", "SELECT sum(cents) FROM invoices %s"},
	{"text starts with", "SELECT id FROM invoices %s text LIKE 'chair number 77%%'"},
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	ctx := context.Background()
	server, err := pg.Start(ctx, true, append(pg.Fast, "-c", "max_parallel_workers_per_gather=0", "-c", "jit=off")...)
	must(err)
	defer server.Stop()
	fail := func(err error) {
		if err != nil {
			server.Stop()
			must(err)
		}
	}
	admin, err := pgx.Connect(ctx, server.URL("postgres"))
	fail(err)
	_, err = admin.Exec(ctx, strings.Replace(schema, "VACUUM ANALYZE;", "", 1))
	fail(err)
	_, err = admin.Exec(ctx, "VACUUM ANALYZE")
	fail(err)
	url := strings.Replace(server.URL("postgres"), "postgres:lab@", "app:lab@", 1)
	app, err := pgx.Connect(ctx, url)
	fail(err)
	_, err = app.Exec(ctx, "SET app.customer = '7'; SET app.login = 'user7'")
	fail(err)

	fmt.Printf("1. What does it cost? %d invoices, %d customers, median of up to 15\n\n%-34s", rows, customers, "")
	for _, q := range questions {
		fmt.Printf("%18s", q.name)
	}
	fmt.Println()
	measure := func(c *pgx.Conn, where, and string) {
		for _, q := range questions {
			w := where
			if strings.Contains(q.sql, "LIKE") {
				w = and
			}
			sql := fmt.Sprintf(q.sql, w)
			var took []time.Duration
			n := 0
			for begin := time.Now(); len(took) == 0 || len(took) < 15 && time.Since(begin) < 2*time.Second; {
				start := time.Now()
				r, err := c.Query(ctx, sql)
				fail(err)
				n = 0
				for r.Next() {
					n++
				}
				fail(r.Err())
				took = append(took, time.Since(start))
			}
			slices.Sort(took)
			fmt.Printf("%18s", took[len(took)/2].Round(10*time.Microsecond))
		}
		fmt.Println()
	}
	fmt.Printf("%-34s", "WHERE customer = 7, no policy")
	measure(app, "WHERE customer = 7", "WHERE customer = 7 AND")
	policy := func(using string) {
		_, err := admin.Exec(ctx, "DROP POLICY IF EXISTS p ON invoices; CREATE POLICY p ON invoices USING ("+using+") WITH CHECK (true); ALTER TABLE invoices ENABLE ROW LEVEL SECURITY")
		fail(err)
	}
	for _, p := range policies {
		policy(p.using)
		fmt.Printf("%-34s", p.name)
		measure(app, "", "WHERE")
	}
	policy(policies[2].using)
	fmt.Printf("%-34s", "function, and WHERE customer = 7")
	measure(app, "WHERE customer = 7", "WHERE customer = 7 AND")
	policy(policies[0].using)

	fmt.Print("\n2. Who sees how many invoices of customer 8, although only 7 is allowed?\n\n")
	see := func(what string, c interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, sql string) {
		var n int
		err := c.QueryRow(ctx, sql).Scan(&n)
		s := fmt.Sprint(n)
		if err != nil {
			s = message(err)
		}
		fmt.Printf("  %-64s %s\n", what, s)
	}
	const eight = "SELECT count(*) FROM invoices WHERE customer = 8"
	see("the service's role", app, eight)
	_, err = admin.Exec(ctx, "SET app.customer = '7'")
	fail(err)
	see("a superuser", admin, eight)
	_, err = admin.Exec(ctx, "CREATE ROLE owner LOGIN PASSWORD 'lab'; GRANT ALL ON SCHEMA public TO owner; ALTER TABLE invoices OWNER TO owner")
	fail(err)
	owner, err := pgx.Connect(ctx, strings.Replace(url, "app:lab@", "owner:lab@", 1))
	fail(err)
	_, err = owner.Exec(ctx, "SET app.customer = '7'")
	fail(err)
	see("the owner of the table (often the service itself)", owner, eight)
	_, err = owner.Exec(ctx, "ALTER TABLE invoices FORCE ROW LEVEL SECURITY")
	fail(err)
	see("the owner, after FORCE ROW LEVEL SECURITY", owner, eight)
	_, err = admin.Exec(ctx, "CREATE VIEW report AS SELECT * FROM invoices; GRANT SELECT ON report TO app")
	fail(err)
	see("through a view that a superuser has created", app, "SELECT count(*) FROM report WHERE customer = 8")
	_, err = admin.Exec(ctx, "ALTER VIEW report SET (security_invoker = true)")
	fail(err)
	see("the same view with security_invoker", app, "SELECT count(*) FROM report WHERE customer = 8")

	fmt.Print("\n3. The setting and the connection pool: one connection, two requests\n\n")
	cfg, err := pgxpool.ParseConfig(url)
	fail(err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	fail(err)
	const mine = "SELECT count(DISTINCT customer) * 1000 + min(customer) FROM invoices"
	see("nobody has set anything", pool, eight)
	_, err = pool.Exec(ctx, "SET app.customer = '8'") // the request of customer 8
	fail(err)
	see("SET by customer 8; the next request forgets it, and reads (8)", pool, eight)
	_, err = pool.Exec(ctx, "RESET app.customer")
	fail(err)
	tx, err := pool.Begin(ctx)
	fail(err)
	_, err = tx.Exec(ctx, "SELECT set_config('app.customer', '8', true)")
	fail(err)
	fail(tx.Commit(ctx))
	see("set_config(..., true) in a transaction; the next one forgets it", pool, eight)
	pool.Close()

	fmt.Print("\n4. What the policy doesn't hide\n\n")
	_, err = app.Exec(ctx, "INSERT INTO invoices (customer, number, text, cents) VALUES (7, 'R-8', 'x', 1)")
	fmt.Printf("  %-64s %s\n", "customer 7 adds the number R-8, which customer 8 has", message(err))
	_, err = app.Exec(ctx, "INSERT INTO invoices (customer, number, text, cents) VALUES (8, 'R-new', 'x', 1)")
	fmt.Printf("  %-64s %s\n", "customer 7 writes a row for customer 8, WITH CHECK (true)", message(err))
	_, err = admin.Exec(ctx, "DROP POLICY p ON invoices; CREATE POLICY p ON invoices USING ("+policies[0].using+")")
	fail(err)
	_, err = app.Exec(ctx, "INSERT INTO invoices (customer, number, text, cents) VALUES (8, 'R-new2', 'x', 1)")
	fmt.Printf("  %-64s %s\n", "the same without WITH CHECK: USING counts for both", message(err))
}

func message(err error) string {
	var e *pgconn.PgError
	switch {
	case err == nil:
		return "works"
	case errors.As(err, &e):
		return e.Code + " " + e.Message
	}
	return err.Error()
}
