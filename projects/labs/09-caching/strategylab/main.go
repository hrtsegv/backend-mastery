// Command strategylab runs the same reads and writes through five caching
// strategies, with a real Redis and PostgreSQL. It counts the work that reaches
// the database, the outdated answers, and what is lost when Redis dies.
//
//	go run ./09-caching/strategylab   # 15 to 30 seconds
package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

const (
	keys    = 2_000
	workers = 16
	ops     = 48_000 // 10% of them are writes
	rounds  = 3      // the strategies take turns, since the clock speed of a processor varies
)

var (
	ctx   = context.Background()
	check = cachelab.Check
	rdb   = redis.NewClient(&redis.Options{Addr: cachelab.Redis, PoolSize: workers + 2})
	db    *pgxpool.Pool

	dbReads, dbWrites atomic.Int64 // statements
)

func name(k int) string { return fmt.Sprintf("s:%d", k) }

func dbRead(k int) (v int64) {
	dbReads.Add(1)
	check(db.QueryRow(ctx, `SELECT v FROM strat WHERE id = $1`, k).Scan(&v))
	return v
}

func dbWrite(k int, v int64) {
	dbWrites.Add(1)
	_, err := db.Exec(ctx, `UPDATE strat SET v = $2 WHERE id = $1`, k, v)
	check(err)
}

// readAside is the read path that most strategies share.
func readAside(ttl time.Duration) func(int) int64 {
	return func(k int) int64 {
		v, err := rdb.Get(ctx, name(k)).Int64()
		if errors.Is(err, redis.Nil) {
			v = dbRead(k)
			if ttl > 0 {
				err = rdb.Set(ctx, name(k), v, ttl).Err()
			} else {
				// Write-back: a write may have reached the cache in the meantime, and it
				// is not in the database yet. Only store v if there is still nothing (NX).
				// A plain SET would replace the only copy of that write.
				err = rdb.SetNX(ctx, name(k), v, 0).Err()
			}
		}
		check(err)
		return v
	}
}

type strategy struct {
	name  string
	read  func(int) int64
	write func(int, int64)
	flush func() // write-back: move the changed keys to the database
}

func strategies() []strategy {
	const long = time.Minute
	return []strategy{
		{name: "no cache", read: dbRead, write: dbWrite},
		{name: "cache-aside: write to DB, delete key", read: readAside(long), write: func(k int, v int64) {
			dbWrite(k, v)
			check(rdb.Del(ctx, name(k)).Err())
		}},
		{name: "write-through: write to DB and cache", read: readAside(long), write: func(k int, v int64) {
			dbWrite(k, v)
			check(rdb.Set(ctx, name(k), v, long).Err())
		}},
		{name: "write-around: write to DB only, TTL 1 s", read: readAside(time.Second), write: dbWrite},
		{name: "write-back: cache now, DB every 200 ms", read: readAside(0), write: func(k int, v int64) {
			_, err := rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
				p.Set(ctx, name(k), v, 0) // no TTL: this may be the only copy
				p.SAdd(ctx, "dirty", k)
				return nil
			})
			check(err)
		}, flush: func() {
			ids := cachelab.Must(rdb.SPopN(ctx, "dirty", keys).Result())
			if len(ids) == 0 {
				return
			}
			names := make([]string, len(ids))
			for i, id := range ids {
				names[i] = "s:" + id
			}
			vals := make([]string, len(ids))
			for i, v := range cachelab.Must(rdb.MGet(ctx, names...).Result()) {
				vals[i] = v.(string)
			}
			dbWrites.Add(1) // many keys, one statement and one commit
			_, err := db.Exec(ctx, `UPDATE strat SET v = u.v FROM unnest($1::text[]::int[], $2::text[]::bigint[]) AS u(id, v) WHERE strat.id = u.id`, ids, vals)
			check(err)
		}},
	}
}

// run lets the clients work with one strategy, starting with an empty cache, and
// then takes Redis away. It returns the statements that reached the database, the
// outdated answers, the rows that lost a confirmed write, and all latencies.
func run(s strategy) (reads, writes, outdated, lost int64, rd, wr []time.Duration) {
	check(rdb.FlushAll(ctx).Err())
	_, err := db.Exec(ctx, `DROP TABLE IF EXISTS strat`)
	check(err)
	_, err = db.Exec(ctx, `CREATE TABLE strat AS SELECT i AS id, 0::bigint AS v FROM generate_series(0, 1999) i`)
	check(err)
	_, err = db.Exec(ctx, `ALTER TABLE strat ADD PRIMARY KEY (id)`)
	check(err)
	_, err = db.Exec(ctx, `ANALYZE strat`)
	check(err)
	dbReads.Store(0)
	dbWrites.Store(0)

	var (
		confirmed [keys]atomic.Int64 // the newest value whose write has returned
		writing   [keys]sync.Mutex   // one writer per key: races between writers are racelab's subject
		stale     atomic.Int64
		mu        sync.Mutex
		wg, bg    sync.WaitGroup
		stop      = make(chan struct{})
	)
	if s.flush != nil {
		bg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(200 * time.Millisecond):
					s.flush()
				}
			}
		})
	}
	z := cachelab.NewZipf(keys, 0.9)
	write := func(k int) {
		writing[k].Lock()
		defer writing[k].Unlock()
		v := confirmed[k].Load() + 1
		s.write(k, v)
		confirmed[k].Store(v)
	}
	for w := range workers {
		wg.Go(func() {
			r := cachelab.Rand(uint64(w))
			var myRd, myWr []time.Duration
			for range ops / workers {
				k := z.Next(r)
				if r.IntN(10) == 0 {
					t := time.Now()
					write(k)
					myWr = append(myWr, time.Since(t))
					continue
				}
				want, t := confirmed[k].Load(), time.Now()
				got := s.read(k)
				myRd = append(myRd, time.Since(t))
				if got < want {
					stale.Add(1)
				}
			}
			mu.Lock()
			rd, wr = append(rd, myRd...), append(wr, myWr...)
			mu.Unlock()
		})
	}
	wg.Wait()
	reads, writes = dbReads.Load(), dbWrites.Load()
	close(stop)
	bg.Wait()

	// The end: 500 more confirmed writes, and then Redis loses everything.
	for k := range 500 {
		write(k)
	}
	check(rdb.FlushAll(ctx).Err())
	for k := range keys {
		if dbRead(k) < confirmed[k].Load() {
			lost++
		}
	}
	return reads, writes, stale.Load(), lost, rd, wr
}

func main() {
	db = cachelab.Must(pgxpool.New(ctx, cachelab.DB+"?pool_max_conns=18"))
	type total struct {
		reads, writes, outdated, lost int64
		rd, wr                        []time.Duration
	}
	all := strategies()
	totals := make([]total, len(all))
	for range rounds {
		for i, s := range all {
			reads, writes, outdated, lost, rd, wr := run(s)
			t := &totals[i]
			t.reads, t.writes, t.outdated, t.lost = t.reads+reads, t.writes+writes, t.outdated+outdated, t.lost+lost
			t.rd, t.wr = append(t.rd, rd...), append(t.wr, wr...)
		}
	}
	fmt.Printf("%d operations (10%% writes) by %d clients on %d keys, Zipf 0.9; average of %d rounds\n\n", ops, workers, keys, rounds)
	fmt.Printf("%-42s %8s %8s %9s %9s %9s %9s %9s %6s\n", "", "DB reads", "DB writes", "read p50", "read p99", "write p50", "write p99", "outdated", "lost")
	ms := func(d []time.Duration, p float64) string {
		return fmt.Sprintf("%.2f ms", float64(cachelab.Pct(d, p).Microseconds())/1000)
	}
	for i, t := range totals {
		fmt.Printf("%-42s %8d %8d %9s %9s %9s %9s %8.2f%% %6d\n", all[i].name, t.reads/rounds, t.writes/rounds, ms(t.rd, .5), ms(t.rd, .99), ms(t.wr, .5), ms(t.wr, .99),
			100*float64(t.outdated)/float64(len(t.rd)), t.lost/rounds)
	}
	_, err := db.Exec(ctx, `DROP TABLE strat`)
	check(err)
}
