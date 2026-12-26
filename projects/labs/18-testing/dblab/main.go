// Command dblab measures what it costs to give every test a clean PostgreSQL, shows what a
// test can't see if it runs in a transaction that's rolled back, and asks a fake and the real
// database the same nine questions.
//
//	go run ./18-testing/dblab    # 30 s, needs Docker
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"backend-mastery/labs/18-testing/internal/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ctx = context.Background()

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func connect(url string) *pgx.Conn {
	c, err := pgx.Connect(ctx, url)
	must(err)
	return c
}

func exec(c interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, sql string, args ...any) {
	_, err := c.Exec(ctx, sql, args...)
	must(err)
}

const tables = 30

// migrate creates 30 tables with an index each, one statement at a time like a real tool.
func migrate(c *pgx.Conn) {
	for i := range tables {
		exec(c, fmt.Sprintf("CREATE TABLE t%d (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL UNIQUE, n int, at timestamptz DEFAULT now())", i))
		exec(c, fmt.Sprintf("CREATE INDEX ON t%d (n)", i))
	}
}

// body is what a small test does.
func body(c interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	for i := range 5 {
		exec(c, fmt.Sprintf("INSERT INTO t%d (name, n) VALUES ('x', 1)", i))
	}
}

type way struct {
	name  string
	times int
	run   func(s *pg.Server, i int)
}

func ways(admin, shared *pgx.Conn) []way {
	all := make([]string, tables)
	for i := range all {
		all[i] = fmt.Sprint("t", i)
	}
	return []way{
		{"a new database, 60 migrations", 9, func(s *pg.Server, i int) {
			name := fmt.Sprint("fresh", i)
			exec(admin, "CREATE DATABASE "+name)
			c := connect(s.URL(name))
			migrate(c)
			body(c)
			c.Close(ctx)
			exec(admin, "DROP DATABASE "+name)
		}},
		{"a copy of a finished database", 21, func(s *pg.Server, i int) {
			name := fmt.Sprint("copy", i)
			exec(admin, "CREATE DATABASE "+name+" TEMPLATE finished")
			c := connect(s.URL(name))
			body(c)
			c.Close(ctx)
			exec(admin, "DROP DATABASE "+name)
		}},
		{"empty all 30 tables (TRUNCATE)", 21, func(*pg.Server, int) {
			body(shared)
			exec(shared, "TRUNCATE "+strings.Join(all, ", "))
		}},
		{"delete from the 5 tables used", 21, func(*pg.Server, int) {
			body(shared)
			for i := range 5 {
				exec(shared, fmt.Sprintf("DELETE FROM t%d", i))
			}
		}},
		{"a transaction and a rollback", 21, func(*pg.Server, int) {
			tx, err := shared.Begin(ctx)
			must(err)
			body(tx)
			must(tx.Rollback(ctx))
		}},
	}
}

func cost() {
	setups := []struct {
		name     string
		memory   bool
		settings []string
	}{
		{"as installed", false, nil},
		{"fsync off", false, pg.Fast},
		{"fsync off, in memory", true, pg.Fast},
	}
	table := map[string][]string{}
	var order []string
	add := func(name, value string) {
		if table[name] == nil {
			order = append(order, name)
		}
		table[name] = append(table[name], value)
	}
	for _, setup := range setups {
		var starts []time.Duration
		var server *pg.Server
		for range 3 {
			if server != nil {
				server.Stop()
			}
			start := time.Now()
			var err error
			server, err = pg.Start(ctx, setup.memory, setup.settings...)
			if err != nil {
				log.Fatal(err)
			}
			c := connect(server.URL("postgres"))
			migrate(c)
			body(c)
			c.Close(ctx)
			starts = append(starts, time.Since(start))
		}
		slices.Sort(starts)
		add("a container for each test", starts[1].Round(10*time.Millisecond).String())

		admin := connect(server.URL("template1"))
		exec(admin, "CREATE DATABASE finished")
		c := connect(server.URL("finished"))
		migrate(c)
		c.Close(ctx) // a template must not have any connections
		exec(admin, "CREATE DATABASE shared TEMPLATE finished")
		shared := connect(server.URL("shared"))
		for _, w := range ways(admin, shared) {
			var took []time.Duration
			for i := range w.times {
				start := time.Now()
				w.run(server, i)
				took = append(took, time.Since(start))
			}
			slices.Sort(took)
			add(w.name, took[len(took)/2].Round(100*time.Microsecond).String())
		}
		shared.Close(ctx)
		admin.Close(ctx)
		server.Stop()
	}
	fmt.Printf("1. One test with 5 inserts, cleaning up included (median)\n\n%-34s", "")
	for _, s := range setups {
		fmt.Printf("%22s", s.name)
	}
	fmt.Println()
	for _, name := range order {
		fmt.Printf("%-34s", name)
		for _, v := range table[name] {
			fmt.Printf("%22s", v)
		}
		fmt.Println()
	}
}

var names = map[string]string{"23503": "no such parent", "25P02": "transaction is aborted", "25001": "not in a transaction"}

// code returns the SQLSTATE of an error, or "fine".
func code(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code + " " + names[pe.Code]
	}
	if err != nil {
		return err.Error()
	}
	return "fine"
}

// hidden asks what a test notices if everything runs in one transaction that's never
// committed, and what happens in real life.
func hidden(url string) {
	fmt.Println("\n2. The same code, in a transaction that's rolled back, and with real commits")
	line := func(what, inside, real string) { fmt.Printf("   %-44s%-34s%s\n", what, inside, real) }
	line("", "rolled back", "real")
	c := connect(url)
	defer c.Close(ctx)
	exec(c, `CREATE TABLE parent (id int PRIMARY KEY);
		CREATE TABLE child (id int PRIMARY KEY, parent int REFERENCES parent DEFERRABLE INITIALLY DEFERRED, at timestamptz DEFAULT now());
		CREATE TABLE seq (id bigint GENERATED ALWAYS AS IDENTITY, x int)`)
	begin := func() pgx.Tx {
		tx, err := c.Begin(ctx)
		must(err)
		return tx
	}

	tx := begin()
	_, err := tx.Exec(ctx, "INSERT INTO child (id, parent) VALUES (1, 99)")
	inside := code(err)
	tx.Rollback(ctx)
	_, err = c.Exec(ctx, "INSERT INTO child (id, parent) VALUES (1, 99)")
	line("a child without a parent (deferred check)", inside, code(err))

	same := func(db pgx.Tx, commit bool) string {
		var a, b time.Time
		q := func(at *time.Time) {
			if commit {
				must(c.QueryRow(ctx, "SELECT now()").Scan(at))
			} else {
				must(db.QueryRow(ctx, "SELECT now()").Scan(at))
			}
		}
		q(&a)
		time.Sleep(20 * time.Millisecond)
		q(&b)
		return fmt.Sprint(b.Sub(a).Round(time.Millisecond) >= 20*time.Millisecond)
	}
	tx = begin()
	inside = same(tx, false)
	tx.Rollback(ctx)
	line("now() moves on between two statements", inside, same(nil, true))

	other := connect(url)
	defer other.Close(ctx)
	count := func() string {
		var n int
		must(other.QueryRow(ctx, "SELECT count(*) FROM parent").Scan(&n))
		return fmt.Sprint(n)
	}
	tx = begin()
	exec(tx, "INSERT INTO parent VALUES (1)")
	inside = count()
	tx.Rollback(ctx)
	exec(c, "INSERT INTO parent VALUES (1)")
	line("rows that another connection sees", inside, count())

	tx = begin()
	tx.Exec(ctx, "INSERT INTO parent VALUES (1)")
	_, err = tx.Exec(ctx, "SELECT 1")
	inside = code(err)
	tx.Rollback(ctx)
	c.Exec(ctx, "INSERT INTO parent VALUES (1)")
	_, err = c.Exec(ctx, "SELECT 1")
	line("the next query after a duplicate key", inside, code(err))

	tx = begin()
	_, err = tx.Exec(ctx, "CREATE INDEX CONCURRENTLY ON child (parent)")
	inside = code(err)
	tx.Rollback(ctx)
	_, err = c.Exec(ctx, "CREATE INDEX CONCURRENTLY ON child (parent)")
	line("CREATE INDEX CONCURRENTLY", inside, code(err))

	for range 3 {
		tx = begin()
		exec(tx, "INSERT INTO seq (x) VALUES (1)")
		tx.Rollback(ctx)
	}
	var id int
	must(c.QueryRow(ctx, "INSERT INTO seq (x) VALUES (1) RETURNING id").Scan(&id))
	fmt.Printf("   and something stays: after three tests that were rolled back, the next ID is %d\n", id)
}

// 3. The fake that everybody writes, and the questions.

type user struct {
	name string
	at   time.Time
}

type users interface {
	add(u user) error
	get(name string) (user, error)
	names() []string // sorted
}

type fake map[string]user

func (f fake) add(u user) error {
	if _, ok := f[u.name]; ok {
		return errors.New("exists")
	}
	f[u.name] = u
	return nil
}
func (f fake) get(name string) (user, error) {
	u, ok := f[name]
	if !ok {
		return u, errors.New("not found")
	}
	return u, nil
}
func (f fake) names() (all []string) {
	for n := range f {
		all = append(all, n)
	}
	slices.Sort(all)
	return all
}

type real struct{ c *pgx.Conn }

func (r real) add(u user) error {
	_, err := r.c.Exec(ctx, "INSERT INTO users VALUES ($1, $2)", u.name, u.at)
	return err
}
func (r real) get(name string) (u user, err error) {
	return u, r.c.QueryRow(ctx, "SELECT name, at FROM users WHERE name = $1", name).Scan(&u.name, &u.at)
}
func (r real) names() []string {
	rows, err := r.c.Query(ctx, "SELECT name FROM users ORDER BY name")
	must(err)
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(err)
	return all
}

func result(err error) string {
	if err != nil {
		return "error"
	}
	return "fine"
}

var at = time.Date(2026, 12, 26, 12, 0, 0, 123456789, time.UTC)

var questions = []struct {
	name string
	ask  func(u users) string
}{
	{"add a name twice", func(u users) string { u.add(user{"a", at}); return result(u.add(user{"a", at})) }},
	{"read an unknown name", func(u users) string { _, err := u.get("?"); return result(err) }},
	{"read what was written", func(u users) string {
		u.add(user{"b", at})
		got, _ := u.get("b")
		return fmt.Sprint(got.at.Equal(at))
	}},
	{"sort: B, a, Z, ä", func(u users) string {
		for _, n := range []string{"B", "a", "Z", "ä"} {
			u.add(user{n, at})
		}
		var short []string
		for _, n := range u.names() {
			if n != "b" {
				short = append(short, n)
			}
		}
		return strings.Join(short, " ")
	}},
	{"a name with 41 characters", func(u users) string { return result(u.add(user{strings.Repeat("x", 41), at})) }},
	{"a name with 40 umlauts (80 bytes)", func(u users) string { return result(u.add(user{strings.Repeat("ä", 40), at})) }},
	{"a zero byte in the name", func(u users) string { return result(u.add(user{"a\x00b", at})) }},
	{"bytes that aren't UTF-8", func(u users) string { return result(u.add(user{"\xff", at})) }},
	{"an empty name", func(u users) string { return result(u.add(user{"", at})) }},
}

func compare(url string) {
	c := connect(url)
	defer c.Close(ctx)
	exec(c, "CREATE TABLE users (name varchar(40) PRIMARY KEY CHECK (name <> ''), at timestamptz NOT NULL)")
	f, r := fake{}, real{c}
	fmt.Printf("\n3. The same question to both\n   %-36s%-14s%-14s\n", "", "fake", "PostgreSQL")
	differ := 0
	for _, q := range questions {
		a, b := q.ask(f), q.ask(r)
		mark := ""
		if a != b {
			mark = "  ← different"
			differ++
		}
		fmt.Printf("   %-36s%-14s%-14s%s\n", q.name, a, b, mark)
	}
	fmt.Printf("   %d of %d answers are different\n", differ, len(questions))
}

func main() {
	cost()
	server, err := pg.Start(ctx, true, pg.Fast...)
	if err != nil {
		log.Fatal(err)
	}
	defer server.Stop()
	hidden(server.URL("postgres"))
	compare(server.URL("postgres"))
}
