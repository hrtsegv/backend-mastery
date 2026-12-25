// Package pglab holds the few helpers that the Module 08 labs share: where the
// databases are, and how to stop on an unexpected error.
package pglab

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Addresses of the servers in compose.yaml.
var (
	Primary   = env("PGLAB_PRIMARY", "postgres://postgres:lab@127.0.0.1:55432/lab")
	Replica   = env("PGLAB_REPLICA", "postgres://postgres:lab@127.0.0.1:55433/lab")
	PgBouncer = env("PGLAB_PGBOUNCER", "postgres://postgres:lab@127.0.0.1:56432/lab")
)

// Check stops the lab on an error that the experiment does not expect.
func Check(err error) {
	if err != nil {
		panic(err)
	}
}

// Connect opens one connection.
func Connect(ctx context.Context, dsn string) *pgx.Conn {
	c, err := pgx.Connect(ctx, dsn)
	Check(err)
	return c
}

// Pool opens a pool with exactly n connections, all of them ready.
func Pool(ctx context.Context, dsn string, n int) *pgxpool.Pool {
	cfg, err := pgxpool.ParseConfig(dsn)
	Check(err)
	cfg.MaxConns, cfg.MinConns = int32(n), int32(n)
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	Check(err)
	conns := make([]*pgxpool.Conn, n)
	for i := range conns {
		conns[i], err = p.Acquire(ctx)
		Check(err)
	}
	for _, c := range conns {
		c.Release()
	}
	return p
}

// Exec runs statements separated by semicolons, one at a time. Sent as a single
// string they would share one implicit transaction, and VACUUM refuses that.
// It splits on every semicolon, so do not put one inside a literal.
func Exec(ctx context.Context, c *pgx.Conn, sql string) {
	for stmt := range strings.SplitSeq(sql, ";") {
		_, err := c.PgConn().Exec(ctx, stmt).ReadAll()
		Check(err)
	}
}

// Pct returns the p-th quantile (0..1) of d. It sorts d.
func Pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	slices.Sort(d)
	return d[min(int(p*float64(len(d))), len(d)-1)]
}
