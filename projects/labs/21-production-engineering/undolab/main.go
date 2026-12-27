// Undolab tries every way back, at every moment of a change. A column moves from amount to
// amount_cents, in four plans. After each step the shop works for a while, and then the program goes
// back by one or two releases. What's broken? And what if you go forward again afterwards?
// Needs Docker: every statement runs in a real PostgreSQL.
//
//	go run ./21-production-engineering/undolab
package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"backend-mastery/labs/internal/pg"

	"github.com/jackc/pgx/v5"
)

// release is one version of the program: three statements.
type release struct{ name, read, insert, update string }

var (
	onlyOld = release{"only the old one", "SELECT amount FROM orders WHERE id = $1",
		"INSERT INTO orders (id, amount) VALUES ($1, $2)", "UPDATE orders SET amount = $2 WHERE id = $1"}
	both = release{"writes both", "SELECT amount FROM orders WHERE id = $1",
		"INSERT INTO orders (id, amount, amount_cents) VALUES ($1, $2::int, $2::int)",
		"UPDATE orders SET amount = $2::int, amount_cents = $2::int WHERE id = $1"}
	readsNew = release{"reads the new one", "SELECT amount_cents FROM orders WHERE id = $1", both.insert, both.update}
	onlyNew  = release{"only the new one", "SELECT amount_cents FROM orders WHERE id = $1",
		"INSERT INTO orders (id, amount_cents) VALUES ($1, $2)", "UPDATE orders SET amount_cents = $2 WHERE id = $1"}
	either = release{"reads whatever is there", "SELECT coalesce(amount_cents, amount) FROM orders WHERE id = $1",
		onlyNew.insert, onlyNew.update}
)

// step changes the database, or it brings out a release.
type step struct {
	name string
	sql  string
	to   *release
}

const (
	add     = "ALTER TABLE orders ADD COLUMN amount_cents bigint"
	fill    = "UPDATE orders SET amount_cents = amount WHERE amount_cents IS DISTINCT FROM amount"
	newMust = "ALTER TABLE orders ALTER COLUMN amount_cents SET NOT NULL"
	oldMay  = "ALTER TABLE orders ALTER COLUMN amount DROP NOT NULL"
	drop    = "ALTER TABLE orders DROP COLUMN amount"
)

var plans = []struct {
	name  string
	steps []step
}{
	{"In one go", []step{
		{"RENAME, and the release for it", "ALTER TABLE orders RENAME COLUMN amount TO amount_cents", &onlyNew},
	}},
	{"Without filling in: the program reads whatever is there", []step{
		{"ADD COLUMN, the old one may be empty", add + "; " + oldMay, nil},
		{"release: writes only the new one", "", &either},
	}},
	{"Step by step, NOT NULL as soon as the rows are filled in", []step{
		{"ADD COLUMN", add, nil},
		{"release: writes both", "", &both},
		{"fill in", fill, nil},
		{"NOT NULL on the new one", newMust, nil},
		{"release: reads the new one", "", &readsNew},
		{"the old one may be empty", oldMay, nil},
		{"release: only the new one", "", &onlyNew},
		{"DROP COLUMN amount", drop, nil},
	}},
	{"Step by step, NOT NULL one release later", []step{
		{"ADD COLUMN", add, nil},
		{"release: writes both", "", &both},
		{"fill in", fill, nil},
		{"release: reads the new one", "", &readsNew},
		{"NOT NULL moves to the new one", newMust + "; " + oldMay, nil},
		{"release: only the new one", "", &onlyNew},
		{"DROP COLUMN amount", drop, nil},
	}},
}

type shop struct {
	ctx  context.Context
	db   *pgx.Conn
	want map[int]int // what the customers have been told
	rng  *rand.Rand
}

const start = 300 // orders at the beginning

func (s *shop) must(sql string, args ...any) {
	if _, err := s.db.Exec(s.ctx, sql, args...); err != nil {
		fmt.Println(sql, err)
		cleanup()
		os.Exit(1)
	}
}

func (s *shop) open() {
	s.want, s.rng = map[int]int{}, rand.New(rand.NewPCG(1, 2))
	s.must("DROP TABLE IF EXISTS orders")
	s.must("CREATE TABLE orders (id int PRIMARY KEY, amount int NOT NULL)")
	s.must("INSERT INTO orders SELECT i, i FROM generate_series(1, $1) i", start)
	for i := 1; i <= start; i++ {
		s.want[i] = i
	}
}

// work lets the shop run: 50 new orders and 50 changes. It returns how many of each failed.
func (s *shop) work(r release) (inserts, updates int) {
	for range 50 {
		id, amount := len(s.want)+1, s.rng.IntN(10_000)
		if _, err := s.db.Exec(s.ctx, r.insert, id, amount); err != nil {
			inserts++
		} else {
			s.want[id] = amount
		}
		id, amount = 1+s.rng.IntN(start), s.rng.IntN(10_000)
		if _, err := s.db.Exec(s.ctx, r.update, id, amount); err != nil {
			updates++
		} else {
			s.want[id] = amount
		}
	}
	return inserts, updates
}

// look reads every order. How many can't be read, and how many aren't what the customer was told?
func (s *shop) look(r release) (failed, wrong int) {
	for id, want := range s.want {
		var got int
		if err := s.db.QueryRow(s.ctx, r.read, id).Scan(&got); err != nil {
			failed++
		} else if got != want {
			wrong++
		}
	}
	return failed, wrong
}

// at brings a new shop to the moment after step n. History lists the releases until then.
func (s *shop) at(steps []step, n int) (history []release) {
	s.open()
	history = []release{onlyOld}
	for _, st := range steps[:n+1] {
		if !s.take(st, &history) {
			panic("a plan has to work if nobody goes back")
		}
	}
	return history
}

// take does one step and lets the shop work afterwards. False: the database has refused.
func (s *shop) take(st step, history *[]release) bool {
	for _, sql := range strings.Split(st.sql, ";") {
		if sql != "" {
			if _, err := s.db.Exec(s.ctx, sql); err != nil {
				return false
			}
		}
	}
	if st.to != nil {
		*history = append(*history, *st.to)
	}
	s.work((*history)[len(*history)-1])
	return true
}

func verdict(total, failed, wrong, inserts, updates int) string {
	var all []string
	if failed == total {
		return "nothing works"
	}
	for _, x := range []struct {
		n    int
		what string
	}{{failed, "unreadable"}, {wrong, "wrong"}} {
		if x.n > 0 {
			all = append(all, fmt.Sprintf("%.0f%% %s", 100*float64(x.n)/float64(total), x.what))
		}
	}
	if inserts > 0 {
		all = append(all, "no new orders")
	}
	if updates > 0 {
		all = append(all, "no changes")
	}
	if len(all) == 0 {
		return "fine"
	}
	return strings.Join(all, ", ")
}

func (s *shop) back(steps []step, n, releases int) string {
	history := s.at(steps, n)
	if len(history) <= releases {
		return "–"
	}
	old := history[len(history)-1-releases]
	failed, wrong := s.look(old)
	total := len(s.want)
	inserts, updates := s.work(old)
	return verdict(total, failed, wrong, inserts, updates)
}

// again goes back by one release, works for a while, and continues with the plan where it was.
func (s *shop) again(steps []step, n int, repeat bool) string {
	history := s.at(steps, n)
	if len(history) < 2 {
		return "–"
	}
	s.work(history[len(history)-2])
	s.work(history[len(history)-1])
	if repeat {
		for i, st := range steps[:n+1] {
			if st.name == "fill in" {
				s.take(steps[i], &history)
			}
		}
	}
	for i, st := range steps[n+1:] {
		if st.name == "DROP COLUMN amount" {
			break
		}
		if !s.take(st, &history) {
			return fmt.Sprintf("step %d is refused", n+2+i)
		}
	}
	failed, wrong := s.look(history[len(history)-1])
	return verdict(len(s.want), failed, wrong, 0, 0)
}

var cleanup = func() {}

func main() {
	begin := time.Now()
	ctx := context.Background()
	server, err := pg.Start(ctx, true)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	cleanup = server.Stop
	defer cleanup()
	db, err := pgx.Connect(ctx, server.URL("postgres")+"&default_query_exec_mode=exec")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer db.Close(ctx)
	s := &shop{ctx: ctx, db: db}
	fmt.Printf("The program goes back. The database stays as it is\n")
	for _, p := range plans {
		fmt.Printf("\n%s\n%-40s %-28s %-28s %s\n", p.name, "", "one release back", "two releases back", "back, and on with the plan")
		for n, st := range p.steps {
			fmt.Printf("%d  %-37s %-28s %-28s %s\n", n+1, st.name, s.back(p.steps, n, 1), s.back(p.steps, n, 2), s.again(p.steps, n, false))
		}
	}
	fmt.Printf("\nThe last plan after step 3: back, forward, and the rows are filled in once more: %s\n",
		s.again(plans[3].steps, 2, true))
	fmt.Printf("\n%.0f s\n", time.Since(begin).Seconds())
}
