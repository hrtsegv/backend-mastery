// Command outboxlab moves events from the outbox table of a real PostgreSQL to a reader, in
// five ways. Which way loses events, which way changes their order, and what does the
// database pay for it? In the end, the reader is away for a while.
//
//	cd 14-messaging && docker compose up -d --wait postgres && cd ..
//	go run ./14-messaging/outboxlab      # 45 s
package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

const url = "postgres://postgres:lab@127.0.0.1:55435/shop"

var (
	ctx = context.Background()
	db  *pgxpool.Pool
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func exec(sql string, args ...any) {
	_, err := db.Exec(ctx, sql, args...)
	check(err)
}

func main() {
	cfg, err := pgxpool.ParseConfig(url)
	check(err)
	cfg.MaxConns = 40
	db, err = pgxpool.NewWithConfig(ctx, cfg)
	check(err)
	defer db.Close()
	dropSlots()

	gap()
	readers()
	stopped()
	dropSlots()
	exec("DROP TABLE IF EXISTS outbox, orders")
}

func dropSlots() {
	exec(`SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name LIKE 'outboxlab%'`)
	exec(`DROP PUBLICATION IF EXISTS outboxlab`)
}

func reset() {
	exec("DROP TABLE IF EXISTS outbox, orders")
	exec(`CREATE TABLE orders (id bigint PRIMARY KEY, version int NOT NULL)`)
	exec(`CREATE TABLE outbox (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		tx xid8 NOT NULL DEFAULT pg_current_xact_id(),
		order_id bigint NOT NULL,
		version int NOT NULL,
		created timestamptz NOT NULL DEFAULT clock_timestamp())`)
	exec(`INSERT INTO orders SELECT i, 0 FROM generate_series(1, 200) i`)
}

// gap shows the central problem with two transactions.
func gap() {
	fmt.Println("1. Two orders at the same time. The reader remembers the highest id that it has seen")
	reset()
	add := func(tx pgx.Tx) (id int64) {
		check(tx.QueryRow(ctx, `INSERT INTO outbox (order_id, version) VALUES (1, 1) RETURNING id`).Scan(&id))
		return id
	}
	last := int64(0)
	read := func(when string) {
		rows, err := db.Query(ctx, `SELECT id FROM outbox WHERE id > $1 ORDER BY id`, last)
		check(err)
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		check(err)
		fmt.Printf("   %-52s WHERE id > %d returns %v\n", when, last, ids)
		if len(ids) > 0 {
			last = ids[len(ids)-1]
		}
	}
	a, err := db.Begin(ctx)
	check(err)
	b, err := db.Begin(ctx)
	check(err)
	ida := add(a)
	idb := add(b)
	check(b.Commit(ctx))
	read(fmt.Sprintf("A has inserted id %d, B id %d. B has committed:", ida, idb))
	check(a.Commit(ctx))
	read("Now A has committed too:")
	var n int
	check(db.QueryRow(ctx, `SELECT count(*) FROM outbox`).Scan(&n))
	fmt.Printf("   rows in the table: %d\n", n)
}

// orders come from 16 clients for a while. Every transaction raises the version of one or
// two orders, and writes one event for each into the outbox.
type load struct {
	written atomic.Int64
	stop    atomic.Bool
	wg      sync.WaitGroup
}

func start() *load {
	l := &load{}
	for range 16 {
		l.wg.Go(func() {
			for !l.stop.Load() {
				tx, err := db.Begin(ctx)
				check(err)
				ids := []int{1 + rand.IntN(200)}
				if rand.IntN(4) == 0 {
					ids = append(ids, 1+rand.IntN(200))
				}
				slices.Sort(ids)
				ids = slices.Compact(ids)
				for _, id := range ids {
					_, err = tx.Exec(ctx, `WITH o AS (UPDATE orders SET version = version + 1 WHERE id = $1 RETURNING id, version)
						INSERT INTO outbox (order_id, version) SELECT id, version FROM o`, id)
					check(err)
				}
				if rand.IntN(50) == 0 {
					time.Sleep(time.Duration(rand.IntN(40)) * time.Millisecond) // some transactions take longer
				}
				check(tx.Commit(ctx))
				l.written.Add(int64(len(ids)))
				time.Sleep(time.Duration(rand.IntN(8)) * time.Millisecond)
			}
		})
	}
	return l
}

// sink is where the events arrive. It knows what an order's next event should be.
type sink struct {
	mu    sync.Mutex
	seen  map[[2]int64]int
	last  map[int64]int64
	wrong int
	lag   []time.Duration
}

func newSink() *sink { return &sink{seen: map[[2]int64]int{}, last: map[int64]int64{}} }

func (s *sink) get(order, version int64, created time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[[2]int64{order, version}]++
	if version < s.last[order] {
		s.wrong++
	}
	s.last[order] = max(s.last[order], version)
	s.lag = append(s.lag, time.Since(created))
}

type row struct {
	ID, OrderID, Version int64
	Created              time.Time
}

func (s *sink) rows(tx interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, sql string, args ...any) []row {
	r, err := tx.Query(ctx, sql, args...)
	check(err)
	rs, err := pgx.CollectRows(r, pgx.RowToStructByPos[row])
	check(err)
	for _, x := range rs {
		s.get(x.OrderID, x.Version, x.Created)
	}
	return rs
}

func readers() {
	fmt.Println("\n2. 16 clients place orders for 6 s, some transactions take up to 40 ms longer")
	fmt.Printf("   %-50s %8s %8s %12s %9s %9s\n", "the reader ...", "events", "missing", "wrong order", "p50", "p99")
	const cols = "id, order_id, version::bigint, created"
	for _, v := range []struct {
		name string
		run  func(s *sink, stop *atomic.Bool)
	}{
		{"remembers the highest id", func(s *sink, stop *atomic.Bool) {
			last := int64(0)
			loop(stop, func() int {
				rs := s.rows(db, `SELECT `+cols+` FROM outbox WHERE id > $1 ORDER BY id LIMIT 500`, last)
				if len(rs) > 0 {
					last = rs[len(rs)-1].ID
				}
				return len(rs)
			})
		}},
		{"deletes what it has read, 1 worker", func(s *sink, stop *atomic.Bool) { deleting(s, stop, 1, cols) }},
		{"deletes what it has read, 4 workers, SKIP LOCKED", func(s *sink, stop *atomic.Bool) { deleting(s, stop, 4, cols) }},
		{"reads only below the oldest open transaction", func(s *sink, stop *atomic.Bool) {
			lastTx, lastID := "0", int64(0)
			loop(stop, func() int {
				r, err := db.Query(ctx, `SELECT tx::text, `+cols+` FROM outbox
					WHERE (tx, id) > ($1::text::xid8, $2) AND tx < pg_snapshot_xmin(pg_current_snapshot()) ORDER BY tx, id LIMIT 500`, lastTx, lastID)
				check(err)
				n := 0
				var x row
				_, err = pgx.ForEachRow(r, []any{&lastTx, &x.ID, &x.OrderID, &x.Version, &x.Created}, func() error {
					n++
					lastID = x.ID
					s.get(x.OrderID, x.Version, x.Created)
					return nil
				})
				check(err)
				return n
			})
		}},
		{"reads the database's log (logical decoding)", logical},
	} {
		reset()
		s := newSink()
		var stop atomic.Bool
		var wg sync.WaitGroup
		ready := make(chan bool)
		wg.Go(func() { close(ready); v.run(s, &stop) })
		<-ready
		time.Sleep(300 * time.Millisecond)
		l := start()
		time.Sleep(6 * time.Second)
		l.stop.Store(true)
		l.wg.Wait()
		time.Sleep(500 * time.Millisecond)
		stop.Store(true)
		wg.Wait()
		slices.Sort(s.lag)
		q := func(p float64) string {
			return fmt.Sprintf("%.1f ms", float64(s.lag[int(p*float64(len(s.lag)-1))].Microseconds())/1000)
		}
		fmt.Printf("   %-50s %8d %8d %12d %9s %9s\n", v.name, l.written.Load(), int(l.written.Load())-len(s.seen), s.wrong, q(0.5), q(0.99))
	}
}

// loop asks every 5 ms, or at once if there was something.
func loop(stop *atomic.Bool, f func() int) {
	for !stop.Load() {
		if f() == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	f()
}

func deleting(s *sink, stop *atomic.Bool, workers int, cols string) {
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			loop(stop, func() int {
				tx, err := db.Begin(ctx)
				check(err)
				defer tx.Rollback(ctx)
				r, err := tx.Query(ctx, `SELECT `+cols+` FROM outbox ORDER BY id LIMIT 20 FOR UPDATE SKIP LOCKED`)
				check(err)
				rs, err := pgx.CollectRows(r, pgx.RowToStructByPos[row])
				check(err)
				if len(rs) == 0 {
					return 0
				}
				time.Sleep(time.Duration(1+rand.IntN(3)) * time.Millisecond) // send them to the broker
				ids := make([]int64, len(rs))
				for i, x := range rs {
					ids[i] = x.ID
					s.get(x.OrderID, x.Version, x.Created)
				}
				_, err = tx.Exec(ctx, `DELETE FROM outbox WHERE id = ANY($1)`, ids)
				check(err)
				check(tx.Commit(ctx))
				return len(rs)
			})
		})
	}
	wg.Wait()
}

// logical is a small relay: it reads the inserts into the outbox from the write-ahead log.
func logical(s *sink, stop *atomic.Bool) {
	exec(`CREATE PUBLICATION outboxlab FOR TABLE outbox WITH (publish = 'insert')`)
	c, err := pgconn.Connect(ctx, url+"?replication=database")
	check(err)
	defer c.Close(ctx)
	_, err = pglogrepl.CreateReplicationSlot(ctx, c, "outboxlab_relay", "pgoutput", pglogrepl.CreateReplicationSlotOptions{Temporary: true})
	check(err)
	check(pglogrepl.StartReplication(ctx, c, "outboxlab_relay", 0, pglogrepl.StartReplicationOptions{PluginArgs: []string{"proto_version '1'", "publication_names 'outboxlab'"}}))
	var done pglogrepl.LSN
	reported := time.Now()
	columns := map[string]int{}
	for !stop.Load() {
		if time.Since(reported) > 200*time.Millisecond {
			check(pglogrepl.SendStandbyStatusUpdate(ctx, c, pglogrepl.StandbyStatusUpdate{WALWritePosition: done}))
			reported = time.Now()
		}
		limit, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		m, err := c.ReceiveMessage(limit)
		cancel()
		if pgconn.Timeout(err) {
			continue
		}
		check(err)
		d, ok := m.(*pgproto3.CopyData)
		if !ok || d.Data[0] != pglogrepl.XLogDataByteID {
			continue
		}
		x, err := pglogrepl.ParseXLogData(d.Data[1:])
		check(err)
		msg, err := pglogrepl.Parse(x.WALData)
		check(err)
		switch m := msg.(type) {
		case *pglogrepl.RelationMessage:
			for i, col := range m.Columns {
				columns[col.Name] = i
			}
		case *pglogrepl.InsertMessage:
			text := func(name string) string { return string(m.Tuple.Columns[columns[name]].Data) }
			var order, version int64
			fmt.Sscan(text("order_id"), &order)
			fmt.Sscan(text("version"), &version)
			created, err := time.Parse("2006-01-02 15:04:05.999999-07", text("created"))
			check(err)
			s.get(order, version, created)
		case *pglogrepl.CommitMessage:
			done = m.TransactionEndLSN // everything up to here has arrived
		}
	}
}

// stopped: the reader of a permanent slot goes away, while the shop keeps working.
func stopped() {
	fmt.Println("\n3. The relay is switched off, and the shop goes on. What does the database keep for it?")
	reset()
	exec(`SELECT pg_create_logical_replication_slot('outboxlab_away', 'pgoutput')`)
	exec(`CREATE TABLE IF NOT EXISTS outboxlab_other (id int, payload text)`)
	defer exec(`DROP TABLE outboxlab_other`)
	show := func(when string) {
		var kept, all string
		check(db.QueryRow(ctx, `SELECT pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)), (SELECT pg_size_pretty(sum(size)) FROM pg_ls_waldir())
			FROM pg_replication_slots WHERE slot_name = 'outboxlab_away'`).Scan(&kept, &all))
		fmt.Printf("   %-58s kept for the relay: %8s   pg_wal: %8s\n", when, kept, all)
	}
	show("at the start")
	for i := range 3 {
		// This table has nothing to do with the outbox.
		exec(`INSERT INTO outboxlab_other SELECT i, repeat(md5(i::text), 32) FROM generate_series(1, 200000) i`)
		exec(`CHECKPOINT`)
		show(fmt.Sprintf("after %d00,000 rows in another table, and a checkpoint", 2*(i+1)))
	}
	exec(`SELECT pg_drop_replication_slot('outboxlab_away')`)
	exec(`CHECKPOINT`)
	var all string
	check(db.QueryRow(ctx, `SELECT pg_size_pretty(sum(size)) FROM pg_ls_waldir()`).Scan(&all))
	fmt.Printf("   %-58s %29s   pg_wal: %8s\n", "the slot is dropped, and a checkpoint", "", all)
}
