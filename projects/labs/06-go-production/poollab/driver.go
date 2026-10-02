// A database/sql driver with no database behind it.
//
// Everything interesting about database/sql's pool is in database/sql, not in
// the driver: MaxOpenConns, MaxIdleConns, ConnMaxLifetime, the FIFO queue of
// waiters, and the rules about when a connection is returned. A driver that
// does nothing but count opens and sleep for a configurable time therefore
// measures the pool exactly, with no network, no server, and no fixtures.
package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"sync/atomic"
	"time"
)

type stats struct {
	opens     atomic.Int64 // connections the pool asked the driver to create
	closes    atomic.Int64
	queries   atomic.Int64
	liveConns atomic.Int64
	maxLive   atomic.Int64
}

type fakeDriver struct {
	st        *stats
	dialDelay time.Duration
	queryTime time.Duration
}

func (d *fakeDriver) Open(string) (driver.Conn, error) {
	time.Sleep(d.dialDelay)
	d.st.opens.Add(1)
	n := d.st.liveConns.Add(1)
	for {
		m := d.st.maxLive.Load()
		if n <= m || d.st.maxLive.CompareAndSwap(m, n) {
			break
		}
	}
	return &fakeConn{d: d}, nil
}

type fakeConn struct{ d *fakeDriver }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return &fakeStmt{d: c.d}, nil }

func (c *fakeConn) Close() error {
	c.d.st.closes.Add(1)
	c.d.st.liveConns.Add(-1)
	return nil
}

func (c *fakeConn) Begin() (driver.Tx, error) { return fakeTx{}, nil }

// QueryContext makes the driver honour cancellation, which is what lets the lab
// show a pool wait ending at a deadline rather than hanging.
func (c *fakeConn) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	select {
	case <-time.After(c.d.queryTime):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.d.st.queries.Add(1)
	return &fakeRows{n: 3}, nil
}

type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

type fakeStmt struct{ d *fakeDriver }

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }

func (s *fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	time.Sleep(s.d.queryTime)
	return driver.RowsAffected(1), nil
}

func (s *fakeStmt) Query([]driver.Value) (driver.Rows, error) {
	time.Sleep(s.d.queryTime)
	s.d.st.queries.Add(1)
	return &fakeRows{n: 3}, nil
}

type fakeRows struct{ n int }

func (r *fakeRows) Columns() []string { return []string{"id"} }
func (r *fakeRows) Close() error      { return nil }

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.n == 0 {
		return io.EOF
	}
	r.n--
	dest[0] = int64(r.n)
	return nil
}

// openPool registers a fresh driver under a unique name and returns the *sql.DB
// plus its counters.
var driverSeq atomic.Int64

func openPool(dialDelay, queryTime time.Duration) (*sql.DB, *stats) {
	st := &stats{}
	name := "fake-" + time.Now().Format("150405.000000000") + "-" + itoa(driverSeq.Add(1))
	sql.Register(name, &fakeDriver{st: st, dialDelay: dialDelay, queryTime: queryTime})
	db, err := sql.Open(name, "")
	if err != nil {
		panic(err)
	}
	return db, st
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
