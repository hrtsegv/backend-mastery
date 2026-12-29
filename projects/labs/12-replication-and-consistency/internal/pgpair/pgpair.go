// Package pgpair has what the labs with a real primary and a real replica share: the
// addresses of the two servers of Module 08, and a way to change which replicas a commit
// waits for without leaving that setting behind.
package pgpair

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	Primary = "postgres://postgres:lab@127.0.0.1:55432/lab"
	Replica = "postgres://postgres:lab@127.0.0.1:55433/lab"
)

// Begin waits until the replica has everything that the primary has. If other labs ran
// while it was off, this can take a minute. From then on, Ctrl-C resets the setting too.
func Begin(ctx context.Context) {
	p, r := Connect(ctx, Primary), Connect(ctx, Replica)
	defer p.Close(ctx)
	defer r.Close(ctx)
	var goal string
	Check(p.QueryRow(ctx, "SELECT pg_current_wal_lsn()::text").Scan(&goal))
	began, told := time.Now(), time.Time{}
	for ; ; time.Sleep(200 * time.Millisecond) {
		var ready bool
		var missing string
		Check(r.QueryRow(ctx, `SELECT coalesce(pg_last_wal_replay_lsn() >= $1::pg_lsn, false),
			coalesce(pg_size_pretty($1::pg_lsn - pg_last_wal_replay_lsn()), 'everything')`, goal).Scan(&ready, &missing))
		if ready {
			break
		}
		if time.Since(began) > 5*time.Minute {
			log.Fatal("the replica doesn't catch up. Is it running, and is it connected to the primary?")
		}
		if time.Since(told) > 5*time.Second {
			fmt.Fprintf(os.Stderr, "waiting for the replica, it is %s behind\n", missing)
			told = time.Now()
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() { <-stop; Fatal("interrupted") }()
}

// WaitFor sets for which replicas a commit on the primary waits. An empty name resets it.
func WaitFor(ctx context.Context, names string) {
	if err := waitFor(ctx, names); err != nil {
		Fatal(err)
	}
}

func waitFor(ctx context.Context, names string) error {
	c, err := pgx.Connect(ctx, Primary)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	set := "ALTER SYSTEM RESET synchronous_standby_names"
	if names != "" {
		set = "ALTER SYSTEM SET synchronous_standby_names = '" + names + "'"
	}
	for _, sql := range []string{"SET synchronous_commit = local", set, "SELECT pg_reload_conf()"} {
		if _, err := c.Exec(ctx, sql); err != nil {
			return err
		}
	}
	time.Sleep(500 * time.Millisecond) // the other processes of the server read it, too
	return nil
}

// Fatal ends the program like log.Fatal, but resets the setting first. Otherwise, every
// later commit on the primary would wait for a replica that may never answer.
func Fatal(v ...any) {
	if err := waitFor(context.Background(), ""); err != nil {
		log.Print("synchronous_standby_names may still be set, see README.md: ", err)
	}
	log.Fatal(v...)
}

func Check(err error) {
	if err != nil {
		Fatal(err)
	}
}

// Connect opens a connection. Warnings of the server are printed: most programs drop them.
func Connect(ctx context.Context, url string) *pgx.Conn {
	cfg, err := pgx.ParseConfig(url)
	Check(err)
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		if n.Severity == "WARNING" {
			fmt.Printf("  %s: %s\n  detail: %s\n", n.Severity, n.Message, n.Detail)
		}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	Check(err)
	return c
}

func Exec(ctx context.Context, c *pgx.Conn, sql string, args ...any) {
	_, err := c.Exec(ctx, sql, args...)
	Check(err)
}
