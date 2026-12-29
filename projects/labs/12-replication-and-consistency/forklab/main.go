// Command forklab makes a PostgreSQL primary and its replica disagree about the order of
// two transactions, without a race: one of them waits for a replica that doesn't exist.
//
// It changes synchronous_standby_names on the primary of Module 08 and resets it at the
// end, also after an error or Ctrl-C.
//
//	go run ./12-replication-and-consistency/forklab      # 3 s, needs primary and replica
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"backend-mastery/labs/12-replication-and-consistency/internal/pgpair"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func main() {
	ctx := context.Background()
	pgpair.Begin(ctx)
	admin, onReplica := pgpair.Connect(ctx, pgpair.Primary), pgpair.Connect(ctx, pgpair.Replica)
	defer admin.Close(ctx)
	defer onReplica.Close(ctx)

	pgpair.Exec(ctx, admin, "DROP TABLE IF EXISTS forklab")
	pgpair.Exec(ctx, admin, "CREATE TABLE forklab (who text)")
	defer pgpair.Exec(ctx, admin, "DROP TABLE forklab")
	pgpair.WaitFor(ctx, "a_replica_that_is_down")
	defer pgpair.WaitFor(ctx, "")

	// T1 commits. The commit is in the log, and now it waits for the missing replica.
	t1 := pgpair.Connect(ctx, pgpair.Primary)
	defer t1.Close(ctx)
	pgpair.Exec(ctx, t1, "SET synchronous_commit = on")
	pgpair.Exec(ctx, t1, "SET statement_timeout = '500ms'")
	var pid int
	pgpair.Check(t1.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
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
	pgpair.Exec(ctx, admin, "SET synchronous_commit = local")
	pgpair.Exec(ctx, admin, "INSERT INTO forklab VALUES ('T2')")
	fmt.Printf("  the primary shows  %s\n", read(ctx, admin))

	time.Sleep(1500 * time.Millisecond)
	select {
	case err := <-answer:
		fmt.Printf("\nT1 has ended after %.1f s: %v\n", time.Since(began).Seconds(), err)
	default:
		fmt.Printf("\nafter %.1f s, T1 is still waiting, in spite of statement_timeout = 500ms. Somebody cancels it:\n", time.Since(began).Seconds())
		pgpair.Exec(ctx, admin, fmt.Sprintf("SELECT pg_cancel_backend(%d)", pid))
		fmt.Printf("  the error that the client of T1 gets: %v\n", <-answer)
	}
	fmt.Printf("  the primary shows  %s\n", read(ctx, admin))

	fmt.Println("\na serializable transaction on the replica:")
	_, err := onReplica.Exec(ctx, "BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT * FROM forklab")
	fmt.Printf("  %v\n", err)
}

func read(ctx context.Context, c *pgx.Conn) (who string) {
	err := c.QueryRow(ctx, "SELECT coalesce(string_agg(who, ' and ' ORDER BY who), 'nothing') FROM forklab").Scan(&who)
	if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "42P01" {
		return "nothing" // the table isn't there yet
	}
	pgpair.Check(err)
	return who
}
