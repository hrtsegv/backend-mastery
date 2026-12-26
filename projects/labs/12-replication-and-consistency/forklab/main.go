// Command forklab makes a PostgreSQL primary and its replica disagree about the order of
// two transactions, without a race: one of them waits for a replica that doesn't exist.
//
// It changes synchronous_standby_names on the primary of Module 08 and resets it at the end.
//
//	go run ./12-replication-and-consistency/forklab      # 3 s, needs primary and replica
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	primary = "postgres://postgres:lab@127.0.0.1:55432/lab"
	replica = "postgres://postgres:lab@127.0.0.1:55433/lab"
)

func main() {
	ctx := context.Background()
	admin, onReplica := connect(ctx, primary), connect(ctx, replica)
	defer admin.Close(ctx)
	defer onReplica.Close(ctx)

	exec(ctx, admin, "DROP TABLE IF EXISTS forklab")
	exec(ctx, admin, "CREATE TABLE forklab (who text)")
	defer exec(ctx, admin, "DROP TABLE forklab")
	setNames(ctx, admin, "ALTER SYSTEM SET synchronous_standby_names = 'a_replica_that_is_down'")
	defer setNames(ctx, admin, "ALTER SYSTEM RESET synchronous_standby_names")

	// T1 commits. The commit is in the log, and now it waits for the missing replica.
	t1 := connect(ctx, primary)
	defer t1.Close(ctx)
	exec(ctx, t1, "SET synchronous_commit = on")
	exec(ctx, t1, "SET statement_timeout = '500ms'")
	var pid int
	if err := t1.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		log.Fatal(err)
	}
	answer := make(chan error, 1)
	began := time.Now()
	go func() {
		_, err := t1.Exec(ctx, "INSERT INTO forklab VALUES ('T1')")
		answer <- err
	}()
	for read(ctx, onReplica) == "nothing" {
		time.Sleep(time.Millisecond)
	}
	fmt.Println("T1 is waiting for its confirmation. Then T2 commits and doesn't wait.")
	fmt.Printf("  the replica shows  %s\n", read(ctx, onReplica)) // before T2
	exec(ctx, admin, "SET synchronous_commit = local")
	exec(ctx, admin, "INSERT INTO forklab VALUES ('T2')")
	fmt.Printf("  the primary shows  %s\n", read(ctx, admin))

	time.Sleep(1500 * time.Millisecond)
	select {
	case err := <-answer:
		fmt.Printf("\nT1 has ended after %.1f s: %v\n", time.Since(began).Seconds(), err)
	default:
		fmt.Printf("\nafter %.1f s, T1 is still waiting, in spite of statement_timeout = 500ms. Somebody cancels it:\n", time.Since(began).Seconds())
		exec(ctx, admin, fmt.Sprintf("SELECT pg_cancel_backend(%d)", pid))
		fmt.Printf("  the error that the client of T1 gets: %v\n", <-answer)
	}
	fmt.Printf("  the primary shows  %s\n", read(ctx, admin))

	fmt.Println("\na serializable transaction on the replica:")
	_, err := onReplica.Exec(ctx, "BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT * FROM forklab")
	fmt.Printf("  %v\n", err)
}

func read(ctx context.Context, c *pgx.Conn) (who string) {
	err := c.QueryRow(ctx, "SELECT coalesce(string_agg(who, ' and ' ORDER BY who), 'nothing') FROM forklab").Scan(&who)
	if err != nil {
		if pg, ok := err.(*pgconn.PgError); ok && pg.Code == "42P01" { // the table isn't there yet
			return "nothing"
		}
		log.Fatal(err)
	}
	return who
}

func setNames(ctx context.Context, c *pgx.Conn, sql string) {
	exec(ctx, c, "SET synchronous_commit = local")
	exec(ctx, c, sql)
	exec(ctx, c, "SELECT pg_reload_conf()")
	time.Sleep(300 * time.Millisecond)
}

func connect(ctx context.Context, url string) *pgx.Conn {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		log.Fatal(err)
	}
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		if n.Severity == "WARNING" {
			fmt.Printf("  %s: %s\n  detail: %s\n", n.Severity, n.Message, n.Detail)
		}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	return c
}

func exec(ctx context.Context, c *pgx.Conn, sql string) {
	if _, err := c.Exec(ctx, sql); err != nil {
		log.Fatal(err)
	}
}
