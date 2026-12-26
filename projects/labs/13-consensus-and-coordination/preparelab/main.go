// Command preparelab runs two-phase commit on a real PostgreSQL: a transaction over two
// databases whose coordinator dies at the worst moment.
//
//	cd 13-consensus-and-coordination && docker compose up -d --wait postgres && cd ..
//	go run ./13-consensus-and-coordination/preparelab      # 5 s
//
// It restarts the container of this compose project once.
package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const url = "postgres://postgres:lab@127.0.0.1:55434/"

var ctx = context.Background()

func open(db string) *pgx.Conn {
	cfg, err := pgx.ParseConfig(url + db + "?connect_timeout=2")
	if err != nil {
		log.Fatal(err)
	}
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		for line := range strings.Lines(n.Message) {
			if strings.HasPrefix(line, "tuples:") {
				fmt.Printf("   VACUUM reports        %s", line)
			}
		}
	}
	for range 100 {
		c, err := pgx.ConnectConfig(ctx, cfg)
		if err == nil {
			return c
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Fatal("is the container running?")
	return nil
}

func do(c *pgx.Conn, sql string) {
	if _, err := c.Exec(ctx, sql); err != nil {
		log.Fatalf("%s: %v", sql, err)
	}
}

func show(c *pgx.Conn, what, sql string) {
	var s string
	if err := c.QueryRow(ctx, sql).Scan(&s); err != nil {
		s = "error: " + err.Error()
	}
	fmt.Printf("   %-21s %s\n", what, s)
}

func main() {
	orders := open("orders")
	var exists bool
	_ = orders.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = 'payments')").Scan(&exists)
	if !exists {
		do(orders, "CREATE DATABASE payments")
	}
	payments := open("payments")
	clean(orders)
	clean(payments)
	do(orders, `DROP TABLE IF EXISTS orders, decisions, busy;
		CREATE TABLE orders (id int PRIMARY KEY, status text NOT NULL);
		CREATE TABLE decisions (gid text PRIMARY KEY);
		INSERT INTO orders VALUES (1, 'open'), (2, 'open')`)
	do(payments, `DROP TABLE IF EXISTS accounts, busy;
		CREATE TABLE accounts (id int PRIMARY KEY, balance int NOT NULL);
		CREATE TABLE busy (id int PRIMARY KEY, n int NOT NULL);
		INSERT INTO accounts VALUES (1, 100), (2, 100);
		INSERT INTO busy SELECT i, 0 FROM generate_series(1, 10000) i`)

	fmt.Println("1. The price of two phases (300 transactions each, one client)")
	price(orders, payments)

	fmt.Println("\n2. The coordinator prepares both databases, and then it is gone")
	do(orders, "BEGIN; UPDATE orders SET status = 'paid' WHERE id = 1; PREPARE TRANSACTION 'order-1 orders'")
	do(payments, "BEGIN; UPDATE accounts SET balance = balance - 30 WHERE id = 1; PREPARE TRANSACTION 'order-1 payments'")
	orders.Close(ctx)
	payments.Close(ctx)
	payments = open("payments")
	show(payments, "someone reads", "SELECT 'balance ' || balance FROM accounts WHERE id = 1")
	do(payments, "SET lock_timeout = '1s'")
	show(payments, "someone writes", "UPDATE accounts SET balance = balance + 5 WHERE id = 1 RETURNING 'balance ' || balance")
	do(payments, "UPDATE busy SET n = n + 1")
	do(payments, "VACUUM (VERBOSE) busy")

	fmt.Println("\n3. PostgreSQL is restarted")
	payments.Close(ctx)
	if out, err := exec.Command("docker", "restart", "bem-consensus-postgres-1").CombinedOutput(); err != nil {
		log.Fatalf("%v: %s", err, out)
	}
	payments, orders = open("payments"), open("orders")
	show(payments, "still there", "SELECT string_agg(gid, ', ' ORDER BY gid) FROM pg_prepared_xacts")
	do(payments, "SET lock_timeout = '1s'")
	show(payments, "someone writes", "UPDATE accounts SET balance = balance + 5 WHERE id = 1 RETURNING 'balance ' || balance")

	fmt.Println("\n4. Two people clean up, each in one database")
	do(orders, "COMMIT PREPARED 'order-1 orders'")
	do(payments, "ROLLBACK PREPARED 'order-1 payments'")
	show(orders, "order 1", "SELECT status FROM orders WHERE id = 1")
	show(payments, "account 1", "SELECT 'balance ' || balance FROM accounts WHERE id = 1")

	fmt.Println("\n5. The same crash, but the decision is a row that commits together with the order")
	for _, committed := range []bool{false, true} {
		do(payments, "BEGIN; UPDATE accounts SET balance = balance - 30 WHERE id = 2; PREPARE TRANSACTION 'order-2'")
		if committed {
			do(orders, "BEGIN; UPDATE orders SET status = 'paid' WHERE id = 2; INSERT INTO decisions VALUES ('order-2'); COMMIT")
			fmt.Println("   the coordinator dies after its decision")
		} else {
			fmt.Println("   the coordinator dies before its decision")
		}
		recoverAll(orders, payments)
		show(orders, "order 2", "SELECT status FROM orders WHERE id = 2")
		show(payments, "account 2", "SELECT 'balance ' || balance FROM accounts WHERE id = 2")
	}
	orders.Close(ctx)
	payments.Close(ctx)
}

// recoverAll finishes what a dead coordinator has left behind. It must be certain that the
// coordinator is dead, or that it can't decide any more.
func recoverAll(orders, payments *pgx.Conn) {
	rows, _ := payments.Query(ctx, "SELECT gid FROM pg_prepared_xacts WHERE database = 'payments'")
	gids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		log.Fatal(err)
	}
	for _, gid := range gids {
		var decided bool
		if err := orders.QueryRow(ctx, "SELECT EXISTS (SELECT FROM decisions WHERE gid = $1)", gid).Scan(&decided); err != nil {
			log.Fatal(err)
		}
		if decided {
			do(payments, "COMMIT PREPARED '"+gid+"'")
		} else {
			do(payments, "ROLLBACK PREPARED '"+gid+"'")
		}
	}
}

func clean(c *pgx.Conn) {
	rows, _ := c.Query(ctx, "SELECT gid FROM pg_prepared_xacts WHERE database = current_database()")
	gids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, gid := range gids {
		do(c, "ROLLBACK PREPARED '"+gid+"'")
	}
}

func price(orders, payments *pgx.Conn) {
	for _, t := range []struct {
		name string
		f    func(i int)
	}{
		{"one database", func(int) { do(payments, "UPDATE accounts SET balance = balance WHERE id = 1") }},
		{"two, without any protection", func(int) {
			do(orders, "UPDATE orders SET status = status WHERE id = 1")
			do(payments, "UPDATE accounts SET balance = balance WHERE id = 1")
		}},
		{"two-phase commit", func(i int) {
			// The names have to be unique in the whole server, not only in one database.
			a, b := fmt.Sprintf("'price-%d orders'", i), fmt.Sprintf("'price-%d payments'", i)
			do(orders, "BEGIN; UPDATE orders SET status = status WHERE id = 1; PREPARE TRANSACTION "+a)
			do(payments, "BEGIN; UPDATE accounts SET balance = balance WHERE id = 1; PREPARE TRANSACTION "+b)
			do(orders, "COMMIT PREPARED "+a)
			do(payments, "COMMIT PREPARED "+b)
		}},
	} {
		var all []time.Duration
		for i := range 300 {
			start := time.Now()
			t.f(i)
			all = append(all, time.Since(start))
		}
		slices.Sort(all)
		fmt.Printf("   %-30s p50 %5.2f ms   p99 %5.2f ms\n", t.name, float64(all[150].Microseconds())/1000, float64(all[297].Microseconds())/1000)
	}
}
