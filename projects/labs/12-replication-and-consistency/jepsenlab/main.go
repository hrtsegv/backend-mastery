// Command jepsenlab is a very small Jepsen test: clients read and write rows of a real
// PostgreSQL with a streaming replica, and Porcupine decides whether the history could
// come from a single copy.
//
// It changes synchronous_standby_names on the primary of Module 08 and resets it at the end.
//
//	go run ./12-replication-and-consistency/jepsenlab      # 45 s, needs primary and replica
package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"backend-mastery/labs/12-replication-and-consistency/internal/register"

	"github.com/anishathalye/porcupine"
	"github.com/jackc/pgx/v5"
)

const (
	primary = "postgres://postgres:lab@127.0.0.1:55432/lab"
	replica = "postgres://postgres:lab@127.0.0.1:55433/lab"
	clients = 8
	keys    = 250
	each    = 8 // operations per client and key
	loaders = 2 // clients that insert many rows, so that the replica has something to do
)

type setup struct {
	name   string
	commit string // synchronous_commit of the writers
	where  []string
}

var setups = []setup{
	{"asynchronous, read from the primary", "local", []string{primary}},
	{"asynchronous, read from the replica", "local", []string{replica}},
	{"replica has flushed it (on), read from the replica", "on", []string{replica}},
	{"replica has applied it (remote_apply), read from the replica", "remote_apply", []string{replica}},
	{"replica has applied it (remote_apply), read from both", "remote_apply", []string{replica, primary}},
}

func main() {
	ctx := context.Background()
	admin := connect(ctx, primary)
	defer admin.Close(ctx)
	exec(ctx, admin, "DROP TABLE IF EXISTS jepsenlab")
	exec(ctx, admin, "CREATE TABLE jepsenlab (k int PRIMARY KEY, v int NOT NULL)")
	defer exec(ctx, admin, "DROP TABLE jepsenlab")
	synchronous(ctx, admin, "*")
	defer synchronous(ctx, admin, "")

	exec(ctx, admin, "CREATE TABLE IF NOT EXISTS jepsenlab_load (id bigint GENERATED ALWAYS AS IDENTITY, pad text)")
	defer exec(ctx, admin, "DROP TABLE jepsenlab_load")
	stop := load(ctx)
	defer stop()

	fmt.Printf("%d rows, each used by %d clients at once for %d operations, while %d others insert rows\n\n", keys, clients, clients*each, loaders)
	fmt.Printf("%-62s %14s %12s %12s\n", "", "impossible for", "write p50", "read p50")
	fmt.Printf("%-62s %14s %12s %12s\n", "", "one copy", "", "")
	for i, s := range setups {
		exec(ctx, admin, "INSERT INTO jepsenlab SELECT g, 0 FROM generate_series($1::int, $2::int) g", i*keys, (i+1)*keys-1)
		time.Sleep(time.Second) // the replica has to see the new rows
		ops := s.run(ctx, i*keys)
		bad := 0
		var example []porcupine.Operation
		for _, part := range register.Model.Partition(ops) {
			if !porcupine.CheckOperations(register.Model, part) {
				bad++
				if bad <= 10 { // enough to find a short one
					if m := shrink(part); example == nil || len(m) < len(example) {
						example = m
					}
				}
			}
		}
		fmt.Printf("%-62s %9d rows %12v %12v\n", s.name, bad, median(ops, true), median(ops, false))
		if example != nil {
			fmt.Printf("    smallest example: %s\n", describe(example))
		}
	}
}

func (s setup) run(ctx context.Context, first int) (all []porcupine.Operation) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	round := make([]sync.WaitGroup, keys+1) // all clients begin with a row together
	for i := range round {
		round[i].Add(clients)
	}
	start := time.Now()
	for c := range clients {
		wg.Go(func() {
			w := connect(ctx, primary)
			defer w.Close(ctx)
			exec(ctx, w, "SET synchronous_commit = "+s.commit)
			var readers []*pgx.Conn
			for _, url := range s.where {
				r := connect(ctx, url)
				defer r.Close(ctx)
				readers = append(readers, r)
			}
			var mine []porcupine.Operation
			for k := range keys {
				round[k].Done()
				round[k].Wait()
				for n := range each {
					call := int64(time.Since(start))
					if rand.IntN(5) == 0 {
						v := c*each + n + 1
						exec(ctx, w, "UPDATE jepsenlab SET v = $1 WHERE k = $2", v, first+k)
						mine = append(mine, register.Write(c, k, v, call, int64(time.Since(start))))
						continue
					}
					var v int
					r := readers[n%len(readers)] // takes turns if there are two
					if err := r.QueryRow(ctx, "SELECT v FROM jepsenlab WHERE k = $1", first+k).Scan(&v); err != nil {
						log.Fatal(err)
					}
					mine = append(mine, register.Read(c, k, v, call, int64(time.Since(start))))
				}
			}
			mu.Lock()
			defer mu.Unlock()
			all = append(all, mine...)
		})
	}
	wg.Wait()
	return all
}

// load keeps the replica busy until the returned function is called.
func load(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range loaders {
		wg.Go(func() {
			c := connect(ctx, primary)
			defer c.Close(context.WithoutCancel(ctx))
			exec(ctx, c, "SET synchronous_commit = local")
			for ctx.Err() == nil {
				c.Exec(ctx, "INSERT INTO jepsenlab_load (pad) SELECT repeat('x', 200) FROM generate_series(1, 1000)")
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	return func() { cancel(); wg.Wait() }
}

// shrink removes operations as long as the rest is still impossible. A read whose write
// was removed would be impossible for a silly reason, so such histories are skipped.
func shrink(ops []porcupine.Operation) []porcupine.Operation {
	for again := true; again; {
		again = false
		for i := range ops {
			rest := slices.Delete(slices.Clone(ops), i, i+1)
			if complete(rest) && !porcupine.CheckOperations(register.Model, rest) {
				ops, again = rest, true
				break
			}
		}
	}
	slices.SortFunc(ops, func(a, b porcupine.Operation) int { return int(a.Call - b.Call) })
	return ops
}

func complete(ops []porcupine.Operation) bool {
	written := map[int]bool{0: true}
	for _, o := range ops {
		if in := o.Input.(register.Input); in.Write {
			written[in.Value] = true
		}
	}
	for _, o := range ops {
		if !o.Input.(register.Input).Write && !written[o.Output.(int)] {
			return false
		}
	}
	return true
}

func describe(ops []porcupine.Operation) (s string) {
	for i, o := range ops {
		if i > 0 {
			s += ", "
		}
		us := func(t int64) float64 { return float64(t-ops[0].Call) / 1e6 }
		s += fmt.Sprintf("%s [%.2f-%.2f ms]", register.Model.DescribeOperation(o.Input, o.Output), us(o.Call), us(o.Return))
	}
	return s
}

func median(ops []porcupine.Operation, write bool) time.Duration {
	var d []time.Duration
	for _, o := range ops {
		if o.Input.(register.Input).Write == write {
			d = append(d, time.Duration(o.Return-o.Call))
		}
	}
	slices.Sort(d)
	return d[len(d)/2].Round(10 * time.Microsecond)
}

// synchronous sets which replicas a commit waits for. An empty name resets it.
func synchronous(ctx context.Context, c *pgx.Conn, names string) {
	if names == "" {
		exec(ctx, c, "ALTER SYSTEM RESET synchronous_standby_names")
	} else {
		exec(ctx, c, "ALTER SYSTEM SET synchronous_standby_names = '"+names+"'")
	}
	exec(ctx, c, "SELECT pg_reload_conf()")
	time.Sleep(500 * time.Millisecond)
}

func connect(ctx context.Context, url string) *pgx.Conn {
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	return c
}

func exec(ctx context.Context, c *pgx.Conn, sql string, args ...any) {
	if _, err := c.Exec(ctx, sql, args...); err != nil {
		log.Fatal(err)
	}
}
