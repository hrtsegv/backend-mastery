// Command racelab shows how a cache keeps an old value after everything has
// finished, and which protocols prevent that. It needs Redis 8.4 or later for
// SET ... IFEQ.
//
//	go run ./09-caching/racelab       # about a minute
package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

var (
	ctx   = context.Background()
	check = cachelab.Check
	rdb   = redis.NewClient(&redis.Options{Addr: cachelab.Redis, PoolSize: 200})
	db    *pgxpool.Pool
)

func name(k int) string { return fmt.Sprintf("r:%d", k) }

func dbRead(k int) (v int64) {
	check(db.QueryRow(ctx, `SELECT v FROM race WHERE id = $1`, k).Scan(&v))
	return v
}

// dbWrite changes the row and returns its new version.
func dbWrite(k int) (v int64) {
	check(db.QueryRow(ctx, `UPDATE race SET v = v + 1 WHERE id = $1 RETURNING v`, k).Scan(&v))
	return v
}

// pause stands for everything that can delay a program between two steps: the
// scheduler, garbage collection, a retransmitted packet. One in 50 is long.
func pause() {
	if rand.IntN(50) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
}

// step carries out the writer's last step, which tells the cache, and records how long it
// takes. Setting the new value goes wrong much more often if that is slow. Deleting doesn't.
func step(f func()) {
	began := time.Now()
	f()
	took := time.Since(began)
	stepsMu.Lock()
	steps = append(steps, took)
	stepsMu.Unlock()
}

var (
	stepsMu sync.Mutex
	steps   []time.Duration
)

type protocol struct {
	name  string
	read  func(k int)
	write func(k int)
}

func readAndSet(k int) {
	if err := rdb.Get(ctx, name(k)).Err(); !errors.Is(err, redis.Nil) {
		check(err)
		return
	}
	v := dbRead(k)
	pause()
	check(rdb.Set(ctx, name(k), v, time.Hour).Err())
}

func del(k int) { check(rdb.Del(ctx, name(k)).Err()) }

var token atomic.Int64

// readWithLease: whoever misses puts a token in place of the value, and may store
// the value only if the token is still there. A delete removes the token too.
func readWithLease(k int) {
	mine := fmt.Sprintf("lease:%d", token.Add(1))
	switch old, err := rdb.SetArgs(ctx, name(k), mine, redis.SetArgs{Mode: "NX", Get: true, TTL: 2 * time.Second}).Result(); {
	case errors.Is(err, redis.Nil): // there was nothing: the lease is ours
	case err != nil:
		panic(err)
	case strings.HasPrefix(old, "lease:"): // somebody else is loading it
		dbRead(k) // answer this request without storing anything
		return
	default:
		return // a hit
	}
	v := dbRead(k)
	pause()
	// SET key value IFEQ token: compare and set, in one command
	if err := rdb.Do(ctx, "SET", name(k), v, "IFEQ", mine, "EX", 3600).Err(); !errors.Is(err, redis.Nil) {
		check(err)
	}
}

// newer stores a value only if its version is higher than the one in the cache.
var newer = redis.NewScript(`
local old = redis.call('GET', KEYS[1])
if old and tonumber(old) >= tonumber(ARGV[1]) then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', 3600)
return 1`)

func setIfNewer(k int, v int64) {
	check(newer.Run(ctx, rdb, []string{name(k)}, v).Err())
}

func main() {
	db = cachelab.Must(pgxpool.New(ctx, cachelab.DB+"?pool_max_conns=60"))
	_, err := db.Exec(ctx, `DROP TABLE IF EXISTS race`)
	check(err)
	_, err = db.Exec(ctx, `CREATE TABLE race AS SELECT i AS id, 100::bigint AS v FROM generate_series(0, 499) i`)
	check(err)
	_, err = db.Exec(ctx, `ALTER TABLE race ADD PRIMARY KEY (id)`)
	check(err)
	check(rdb.FlushAll(ctx).Err())

	fmt.Println("1. one unlucky order, step by step (write to the database, then delete the key)")
	old := dbRead(0)
	fmt.Printf("   reader: cache miss, reads version %d from the database\n", old)
	fmt.Printf("   writer: changes the row to version %d, deletes the key\n", dbWrite(0))
	del(0)
	check(rdb.Set(ctx, name(0), old, time.Hour).Err())
	fmt.Printf("   reader: stores version %d in the cache\n", old)
	fmt.Printf("   afterwards: database %d, cache %s, for the next hour\n\n", dbRead(0), rdb.Get(ctx, name(0)).Val())

	protocols := []protocol{
		{"write DB, then set the new value", readAndSet, func(k int) {
			v := dbWrite(k)
			pause()
			step(func() { check(rdb.Set(ctx, name(k), v, time.Hour).Err()) })
		}},
		{"delete the key, then write DB", readAndSet, func(k int) { step(func() { del(k) }); pause(); dbWrite(k) }},
		{"write DB, then delete the key", readAndSet, func(k int) { dbWrite(k); pause(); step(func() { del(k) }) }},
		{"the same, and delete again 50 ms later", readAndSet, func(k int) {
			dbWrite(k)
			pause()
			step(func() { del(k) })
			time.Sleep(50 * time.Millisecond)
			del(k)
		}},
		{"write DB, delete; readers need a lease", readWithLease, func(k int) { dbWrite(k); pause(); step(func() { del(k) }) }},
		{"everyone stores only newer versions", func(k int) {
			if err := rdb.Get(ctx, name(k)).Err(); errors.Is(err, redis.Nil) {
				v := dbRead(k)
				pause()
				setIfNewer(k, v)
			}
		}, func(k int) { v := dbWrite(k); pause(); step(func() { setIfNewer(k, v) }) }},
	}
	const keys, rounds = 500, 40
	fmt.Printf("2. %d times: a key has just expired, and 2 writers and 4 readers arrive within 2 ms\n", keys*rounds)
	fmt.Println("   keys whose cached value is still wrong when all of them have finished:")
	for _, p := range protocols {
		wrong := 0
		steps = steps[:0]
		for range rounds {
			check(rdb.FlushAll(ctx).Err())
			var wg sync.WaitGroup
			slots := make(chan struct{}, 25) // keys in progress
			for k := range keys {
				slots <- struct{}{}
				wg.Go(func() {
					defer func() { <-slots }()
					var one sync.WaitGroup
					for i := range 6 {
						one.Go(func() {
							time.Sleep(rand.N(2 * time.Millisecond))
							if i < 2 {
								p.write(k)
							} else {
								p.read(k)
							}
						})
					}
					one.Wait()
				})
			}
			wg.Wait()
			truth := map[int]int64{}
			rows, err := db.Query(ctx, `SELECT id, v FROM race`)
			check(err)
			for rows.Next() {
				var id int
				var v int64
				check(rows.Scan(&id, &v))
				truth[id] = v
			}
			check(rows.Err())
			names := make([]string, keys)
			for k := range names {
				names[k] = name(k)
			}
			for k, v := range cachelab.Must(rdb.MGet(ctx, names...).Result()) {
				if s, ok := v.(string); ok && !strings.HasPrefix(s, "lease:") && s != strconv.FormatInt(truth[k], 10) {
					wrong++
				}
			}
		}
		slices.Sort(steps)
		fmt.Printf("   %-42s %6d  (%5.2f%%)   the writer's SET or DEL takes %.1f ms\n",
			p.name, wrong, 100*float64(wrong)/(keys*rounds), float64(steps[len(steps)/2].Microseconds())/1000)
	}
	_, err = db.Exec(ctx, `DROP TABLE race`)
	check(err)
}
