// Command rttlab moves a program away from its database, one millisecond at a time. A small proxy
// between them delays everything that passes, like a longer cable would. It measures a page with
// many queries, and orders that all need the same row.
//
//	cd 08-databases && docker compose up -d --wait primary && cd ..
//	go run ./16-performance/rttlab      # about 40 s
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend-mastery/labs/16-performance/internal/load"
)

const database = "127.0.0.1:55432"

// distant listens on a port of its own and passes everything on to the database, after half a
// round trip in each direction. Only the delay is simulated: bandwidth and packet loss aren't.
func distant(rtt time.Duration) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	there, back := cable(rtt/2), cable(rtt/2)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				time.Sleep(rtt) // the handshake of TCP
				d, err := net.Dial("tcp", database)
				if err != nil {
					c.Close()
					return
				}
				go carry(back, c, d)
				carry(there, d, c)
			}()
		}
	}()
	return l.Addr().String()
}

type packet struct {
	at time.Time
	to net.Conn
	b  []byte // nil: the connection is closed
}

func carry(ch chan<- packet, to, from net.Conn) {
	for {
		b := make([]byte, 32<<10)
		n, err := from.Read(b)
		if n > 0 {
			ch <- packet{time.Now(), to, b[:n]}
		}
		if err != nil {
			ch <- packet{time.Now(), to, nil}
			return
		}
	}
}

// cable delivers packets in their order, each of them d after it was sent. Timers are only
// accurate to about a millisecond when a program has nothing else to do, so the last part of the
// wait is spent looking at the clock. This keeps one core busy.
func cable(d time.Duration) chan<- packet {
	const inaccurate = 1500 * time.Microsecond
	ch := make(chan packet, 4096)
	go func() {
		for p := range ch {
			at := p.at.Add(d)
			if wait := time.Until(at); wait > inaccurate {
				time.Sleep(wait - inaccurate)
			}
			for time.Now().Before(at) {
			}
			if p.b == nil {
				p.to.Close()
			} else {
				p.to.Write(p.b)
			}
		}
	}()
	return ch
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func pool(addr string, n int32) *pgxpool.Pool {
	cfg, err := pgxpool.ParseConfig("postgres://postgres:lab@" + addr + "/lab")
	check(err)
	cfg.MaxConns, cfg.MinConns = n, n
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	check(err)
	check(p.Ping(context.Background()))
	return p
}

var ctx = context.Background()

// page: a session, a user, a list of 20 products, their 20 prices, and three independent boxes.
const (
	small  = "SELECT v FROM rtt_kv WHERE id = $1"
	list   = "SELECT id FROM rtt_kv WHERE id BETWEEN $1 AND $1 + 19"
	prices = "SELECT id, v FROM rtt_kv WHERE id = ANY($1)"
)

func one(q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int) {
	var v int
	check(q.QueryRow(ctx, small, id).Scan(&v))
}

func ids(p *pgxpool.Pool) []int {
	rows, err := p.Query(ctx, list, 100)
	check(err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[int])
	check(err)
	return out
}

func asFound(p *pgxpool.Pool) {
	one(p, 1)
	one(p, 2)
	for _, id := range ids(p) {
		one(p, id)
	}
	one(p, 3)
	one(p, 4)
	one(p, 5)
}

func grouped(p *pgxpool.Pool) {
	one(p, 1)
	one(p, 2)
	rows, err := p.Query(ctx, prices, ids(p))
	check(err)
	rows.Close()
	one(p, 3)
	one(p, 4)
	one(p, 5)
}

// twoSteps sends everything that doesn't depend on anything else at once. Only the prices need the
// result of the list, and that can be a join.
func twoSteps(p *pgxpool.Pool) {
	one(p, 1) // who is it? Without an answer, there must not be a page
	b := &pgx.Batch{}
	for _, id := range []int{2, 3, 4, 5} {
		b.Queue(small, id)
	}
	b.Queue("SELECT p.id, p.v FROM rtt_kv l JOIN rtt_kv p USING (id) WHERE l.id BETWEEN $1 AND $1 + 19", 100)
	check(p.SendBatch(ctx, b).Close())
}

func median(n int, f func()) float64 {
	v := make([]time.Duration, n)
	for i := range v {
		began := time.Now()
		f()
		v[i] = time.Since(began)
	}
	return load.Q(v, .5)
}

// order takes one piece out of the stock. All orders want the same product.
func talkative(p *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT v FROM rtt_kv WHERE id = 1000 FOR UPDATE").Scan(&n); err != nil {
			return err
		}
		if n <= 0 {
			return errors.New("sold out")
		}
		if _, err := tx.Exec(ctx, "UPDATE rtt_kv SET v = v - 1 WHERE id = 1000"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO rtt_orders (product) VALUES (1000)")
		return err
	})
}

// lockLast does the same, but it touches the contested row at the end, in the same message as COMMIT.
func lockLast(p *pgxpool.Pool) error {
	c, err := p.Acquire(ctx)
	if err != nil {
		return err
	}
	defer c.Release()
	b := &pgx.Batch{}
	b.Queue("BEGIN")
	b.Queue("INSERT INTO rtt_orders (product) VALUES (1000)")
	b.Queue("UPDATE rtt_kv SET v = v - 1 WHERE id = 1000") // a CHECK (v >= 0) would refuse the last one
	b.Queue("COMMIT")
	return c.SendBatch(ctx, b).Close()
}

func perSecond(p *pgxpool.Pool, f func(*pgxpool.Pool) error) (float64, float64) {
	var n atomic.Int64
	var wg sync.WaitGroup
	var mu sync.Mutex
	var all []time.Duration
	const d = 1500 * time.Millisecond
	began := time.Now()
	for range 16 {
		wg.Go(func() {
			for time.Since(began) < d {
				at := time.Now()
				check(f(p))
				n.Add(1)
				mu.Lock()
				all = append(all, time.Since(at))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return float64(n.Load()) / time.Since(began).Seconds(), load.Q(all, .5)
}

func main() {
	load.CheckPower()
	direct := pool(database, 4)
	defer direct.Close()
	for _, q := range []string{
		"DROP TABLE IF EXISTS rtt_kv, rtt_orders",
		"CREATE TABLE rtt_kv (id int PRIMARY KEY, v int NOT NULL)",
		"INSERT INTO rtt_kv SELECT i, 1000000 FROM generate_series(1, 10000) i",
		"CREATE TABLE rtt_orders (id bigint GENERATED ALWAYS AS IDENTITY, product int)",
	} {
		_, err := direct.Exec(ctx, q)
		check(err)
	}
	defer direct.Exec(ctx, "DROP TABLE rtt_kv, rtt_orders")

	places := []struct {
		name string
		rtt  time.Duration
	}{{"same machine", 0}, {"same zone", 500 * time.Microsecond}, {"other zone", 1500 * time.Microsecond}, {"other region", 20 * time.Millisecond}}

	fmt.Println("1. One page: 26 queries, 7 queries, or 2 messages. Median")
	fmt.Printf("   %-14s %9s %14s %14s %14s\n", "database in", "RTT", "26 queries", "7 queries", "2 messages")
	pools := make([]*pgxpool.Pool, len(places))
	for i, l := range places {
		addr := database
		if l.rtt > 0 {
			addr = distant(l.rtt)
		}
		pools[i] = pool(addr, 16)
		defer pools[i].Close()
		n := 60
		if l.rtt > 10*time.Millisecond {
			n = 7
		}
		for _, f := range []func(*pgxpool.Pool){asFound, grouped, twoSteps} { // prepare the statements
			for range 3 {
				f(pools[i])
			}
		}
		fmt.Printf("   %-14s %6.1f ms %11.1f ms %11.1f ms %11.1f ms\n", l.name, load.Ms(l.rtt), median(n, func() { asFound(pools[i]) }), median(n, func() { grouped(pools[i]) }), median(n, func() { twoSteps(pools[i]) }))
	}

	fmt.Println("\n2. Orders for the same product, 16 at a time. All of them need the lock on one row")
	fmt.Printf("   %-14s %9s | %28s | %28s\n", "database in", "RTT", "5 round trips, lock first", "1 message, lock last")
	for i, l := range places {
		a, x := perSecond(pools[i], talkative)
		b, y := perSecond(pools[i], lockLast)
		fmt.Printf("   %-14s %6.1f ms | %10.0f/s, p50 %6.1f ms | %10.0f/s, p50 %6.1f ms\n", l.name, load.Ms(l.rtt), a, x, b, y)
	}

	fmt.Println("\n3. What a new connection costs: TCP, the login, the first query. Median")
	for i, l := range places {
		addr := database
		if l.rtt > 0 {
			addr = distant(l.rtt)
		}
		var v []time.Duration
		for range 9 {
			began := time.Now()
			c, err := pgx.Connect(ctx, "postgres://postgres:lab@"+addr+"/lab")
			check(err)
			var x int
			check(c.QueryRow(ctx, small, 1).Scan(&x))
			v = append(v, time.Since(began))
			c.Close(ctx)
		}
		slices.Sort(v)
		fmt.Printf("   %-14s %6.1f ms: %7.1f ms, and with an open one %5.1f ms\n", l.name, load.Ms(l.rtt), load.Ms(v[4]), median(9, func() { one(pools[i], 1) }))
	}
}
