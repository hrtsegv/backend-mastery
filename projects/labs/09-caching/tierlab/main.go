// Command tierlab measures the same lookup in each place where a cache can be:
// in the process, in Redis, in Memcached, and in the database itself.
//
//	go run ./09-caching/tierlab       # 20 to 25 seconds
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

var check = cachelab.Check

type product struct {
	ID       int               `json:"id"`
	Name     string            `json:"name"`
	Price    int               `json:"price"`
	Tags     []string          `json:"tags"`
	Attrs    map[string]string `json:"attrs"`
	Describe string            `json:"describe"`
}

// A row is one line of a table. Calls that are too short for the clock are timed in
// groups. before runs ahead of each group and is not timed.
type row struct {
	name   string
	group  int
	f      func()
	before func()
}

// measure takes turns: every row runs for 50 ms, again and again. The clock speed of
// a processor changes while a program runs, on a laptop by a factor of two. Rows that
// are measured one after another would each get a different processor.
func measure(rows ...row) {
	took := make([][]time.Duration, len(rows))
	for range 20 {
		for i, r := range rows {
			for start := time.Now(); time.Since(start) < 50*time.Millisecond; {
				if r.before != nil {
					r.before()
				}
				t := time.Now()
				for range max(1, r.group) {
					r.f()
				}
				took[i] = append(took[i], time.Since(t)/time.Duration(max(1, r.group)))
			}
		}
	}
	for i, r := range rows {
		fmt.Printf("  %-52s %10s %10s\n", r.name, short(cachelab.Pct(took[i], 0.5)), short(cachelab.Pct(took[i], 0.99)))
	}
}

func short(d time.Duration) string {
	if d < time.Microsecond {
		return fmt.Sprintf("%d ns", d.Nanoseconds())
	}
	return fmt.Sprintf("%.1f µs", float64(d.Nanoseconds())/1000)
}

func main() {
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: cachelab.Redis, PoolSize: 1})
	check(rdb.FlushAll(ctx).Err())
	db := cachelab.Must(pgx.Connect(ctx, cachelab.DB))
	mc := cachelab.Must(net.Dial("tcp", cachelab.Memcached))
	mr := bufio.NewReader(mc)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS products, sales`,
		`CREATE TABLE products (id int PRIMARY KEY, doc text)`,
		`CREATE TABLE sales (product int, day date, amount int)`,
		`INSERT INTO sales SELECT i % 1000, date '2026-01-01' + i % 300, i % 97 FROM generate_series(1, 1000000) i`,
		`CREATE INDEX ON sales (product)`,
	} {
		_, err := db.Exec(ctx, sql)
		check(err)
	}
	p := product{ID: 7, Name: "Lamp", Price: 4900, Tags: []string{"home", "light", "sale"}, Attrs: map[string]string{}, Describe: strings.Repeat("A very bright lamp. ", 80)}
	for i := range 10 {
		p.Attrs[fmt.Sprintf("attribute-%d", i)] = "value"
	}
	doc := string(cachelab.Must(json.Marshal(p)))
	_, err := db.Exec(ctx, `INSERT INTO products SELECT i, $1 FROM generate_series(1, 10000) i`, doc)
	check(err)
	_, err = db.Exec(ctx, `VACUUM ANALYZE`)
	check(err)
	check(rdb.Set(ctx, "p:7", doc, 0).Err())
	fmt.Fprintf(mc, "set p:7 0 0 %d\r\n%s\r\n", len(doc), doc)
	cachelab.Must(mr.ReadString('\n'))

	fmt.Printf("one product of %d bytes, one request at a time      %10s %10s\n", len(doc), "median", "p99")
	objects, texts := map[int]*product{7: &p}, map[int]string{7: doc}
	var sink *product
	decode := func(b []byte) {
		var q product
		check(json.Unmarshal(b, &q))
		sink = &q
	}
	buf := make([]byte, len(doc)+2+5)
	measure(
		row{name: "in the process, as a Go value", group: 1000, f: func() { sink = objects[7] }},
		row{name: "in the process, as JSON that must be decoded", f: func() { decode([]byte(texts[7])) }},
		// As if the program had waited for a network answer before it decodes.
		row{name: "the same decoding, each after a pause of 0.1 ms", f: func() { decode([]byte(texts[7])) }, before: func() { time.Sleep(100 * time.Microsecond) }},
		row{name: "Redis, PING: only the round trip", f: func() { check(rdb.Ping(ctx).Err()) }},
		row{name: "Redis, GET", f: func() { check(rdb.Get(ctx, "p:7").Err()) }},
		// The server also waits during the pause, and its processor core falls asleep.
		row{name: "Redis, GET, each after a pause of 0.1 ms", f: func() { check(rdb.Get(ctx, "p:7").Err()) }, before: func() { time.Sleep(100 * time.Microsecond) }},
		row{name: "Redis, GET, each after a pause of 5 ms", f: func() { check(rdb.Get(ctx, "p:7").Err()) }, before: func() { time.Sleep(5 * time.Millisecond) }},
		row{name: "Redis, GET and decode", f: func() { decode(cachelab.Must(rdb.Get(ctx, "p:7").Bytes())) }},
		row{name: "Memcached, get", f: func() {
			_, err := io.WriteString(mc, "get p:7\r\n")
			check(err)
			cachelab.Must(mr.ReadString('\n'))
			cachelab.Must(io.ReadFull(mr, buf))
		}},
		row{name: "PostgreSQL, lookup by primary key", f: func() {
			var s string
			check(db.QueryRow(ctx, `SELECT doc FROM products WHERE id = $1`, 7).Scan(&s))
		}},
		row{name: "PostgreSQL, lookup and decode", f: func() {
			var s []byte
			check(db.QueryRow(ctx, `SELECT doc FROM products WHERE id = $1`, 7).Scan(&s))
			decode(s)
		}},
		row{name: "PostgreSQL, sum over 1,000 rows of this product", f: func() {
			var n int
			check(db.QueryRow(ctx, `SELECT sum(amount) FROM sales WHERE product = $1`, 7).Scan(&n))
		}},
	)
	_ = sink

	fmt.Println("\nvalues of different sizes from Redis")
	var sizes []row
	for _, n := range []int{100, 10_000, 100_000, 1_000_000} {
		k := fmt.Sprintf("big:%d", n)
		check(rdb.Set(ctx, k, strings.Repeat("x", n), 0).Err())
		sizes = append(sizes, row{name: fmt.Sprintf("GET, %d bytes", n), f: func() { check(rdb.Get(ctx, k).Err()) }})
	}
	measure(sizes...)

	fmt.Println("\n100 different values from Redis")
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("k:%d", i)
		check(rdb.Set(ctx, names[i], "some small value", 0).Err())
	}
	measure(
		row{name: "100 GETs, one after another", f: func() {
			for _, k := range names {
				check(rdb.Get(ctx, k).Err())
			}
		}},
		row{name: "one MGET", f: func() { check(rdb.MGet(ctx, names...).Err()) }},
	)
	_, err = db.Exec(ctx, `DROP TABLE products, sales`)
	check(err)
}
