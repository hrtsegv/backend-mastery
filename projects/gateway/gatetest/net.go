package gatetest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// A network in memory. Everything waits on channels and timers, so it works in a synctest bubble.

var errReset = errors.New("connection reset by peer")

const window = 64 << 10 // bytes that are on their way before a writer has to wait

// pipe is one direction of a connection.
type pipe struct {
	mu      sync.Mutex
	changed chan struct{} // closed and replaced whenever something happens
	buf     []byte
	ended   bool  // the writer has closed
	gone    bool  // the reader has closed
	broken  error // the connection was reset
}

func newPipe() *pipe { return &pipe{changed: make(chan struct{})} }

func (p *pipe) wake() {
	close(p.changed)
	p.changed = make(chan struct{})
}

type deadline struct {
	mu      sync.Mutex
	at      time.Time
	changed chan struct{}
}

func (d *deadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.at = t
	close(d.changed)
	d.changed = make(chan struct{})
}

// wait returns when something has changed, or with an error when the time is over.
func (d *deadline) wait(changed <-chan struct{}) error {
	d.mu.Lock()
	at, moved := d.at, d.changed
	d.mu.Unlock()
	if at.IsZero() {
		select {
		case <-changed:
		case <-moved:
		}
		return nil
	}
	left := time.Until(at)
	if left <= 0 {
		return os.ErrDeadlineExceeded
	}
	t := time.NewTimer(left)
	defer t.Stop()
	select {
	case <-changed:
	case <-moved:
	case <-t.C:
	}
	return nil
}

func (d *deadline) over() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.at.IsZero() && !time.Now().Before(d.at)
}

type conn struct {
	in, out       *pipe
	read, write   deadline
	local, remote net.Addr
	once          sync.Once
	closed        chan struct{}
	onClose       func()
}

func connect(client, server net.Addr) (*conn, *conn) {
	a, b := newPipe(), newPipe()
	mk := func(in, out *pipe, l, r net.Addr) *conn {
		return &conn{in: in, out: out, local: l, remote: r, closed: make(chan struct{}),
			read: deadline{changed: make(chan struct{})}, write: deadline{changed: make(chan struct{})}}
	}
	return mk(a, b, client, server), mk(b, a, server, client)
}

func (c *conn) Read(b []byte) (int, error) {
	for {
		p := c.in
		p.mu.Lock()
		switch {
		case p.gone:
			p.mu.Unlock()
			return 0, net.ErrClosed
		case c.read.over():
			p.mu.Unlock()
			return 0, os.ErrDeadlineExceeded
		case len(p.buf) > 0:
			n := copy(b, p.buf)
			p.buf = p.buf[n:]
			p.wake()
			p.mu.Unlock()
			return n, nil
		case p.broken != nil:
			p.mu.Unlock()
			return 0, p.broken
		case p.ended:
			p.mu.Unlock()
			return 0, io.EOF
		case len(b) == 0:
			p.mu.Unlock()
			return 0, nil
		}
		changed := p.changed
		p.mu.Unlock()
		if err := c.read.wait(changed); err != nil {
			return 0, err
		}
	}
}

func (c *conn) Write(b []byte) (n int, err error) {
	for {
		p := c.out
		p.mu.Lock()
		switch {
		case p.ended:
			p.mu.Unlock()
			return n, net.ErrClosed
		case p.broken != nil || p.gone:
			p.mu.Unlock()
			return n, errReset
		case c.write.over():
			p.mu.Unlock()
			return n, os.ErrDeadlineExceeded
		}
		if k := min(len(b), window-len(p.buf)); k > 0 {
			p.buf = append(p.buf, b[:k]...)
			b, n = b[k:], n+k
			p.wake()
		}
		changed := p.changed
		p.mu.Unlock()
		if len(b) == 0 {
			return n, nil
		}
		if err := c.write.wait(changed); err != nil {
			return n, err
		}
	}
}

func (c *conn) Close() error {
	c.once.Do(func() {
		for _, p := range []*pipe{c.in, c.out} {
			p.mu.Lock()
			if p == c.in {
				p.gone = true
				p.buf = nil
			} else {
				p.ended = true
			}
			p.wake()
			p.mu.Unlock()
		}
		close(c.closed)
		if c.onClose != nil {
			c.onClose()
		}
	})
	return nil
}

// reset ends the connection like a crash: the other side loses what it hasn't read yet.
func (c *conn) reset() {
	for _, p := range []*pipe{c.in, c.out} {
		p.mu.Lock()
		p.broken, p.buf = errReset, nil
		p.wake()
		p.mu.Unlock()
	}
	c.Close()
}

// alone says whether the other side has left.
func (c *conn) alone() bool {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	return c.in.ended || c.in.broken != nil || c.in.gone
}

func (c *conn) LocalAddr() net.Addr                { return c.local }
func (c *conn) RemoteAddr() net.Addr               { return c.remote }
func (c *conn) SetReadDeadline(t time.Time) error  { c.read.set(t); return nil }
func (c *conn) SetWriteDeadline(t time.Time) error { c.write.set(t); return nil }
func (c *conn) SetDeadline(t time.Time) error {
	c.read.set(t)
	c.write.set(t)
	return nil
}

// listener is where the customers knock.
type listener struct {
	addr   net.Addr
	queue  chan net.Conn
	once   sync.Once
	closed chan struct{}
}

func newListener(addr net.Addr) *listener {
	return &listener{addr: addr, queue: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.queue:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *listener) Addr() net.Addr { return l.addr }

func (l *listener) dial(ctx context.Context, from net.Addr) (*conn, error) {
	mine, theirs := connect(from, l.addr)
	select {
	case l.queue <- theirs:
		return mine, nil
	case <-l.closed:
		return nil, fmt.Errorf("dial %s: connection refused", l.addr)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
