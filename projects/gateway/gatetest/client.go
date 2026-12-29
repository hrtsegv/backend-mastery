package gatetest

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// call is one request of a customer, and what has become of it.
type call struct {
	trace   string
	method  string
	path    string // as it's sent
	query   string
	header  []field
	body    string
	chunked bool
	token   *token // nil: none
	plan    string // what the service does with it
	leaves  time.Duration
	ip      string

	began, ended time.Time
	oldest       int // the tables between these two were in use in the meantime
	newest       int
	stopping     bool // the gateway was asked to stop before the end

	status  int // 0: no answer
	got     http.Header
	content string
	cut     error // the answer has ended too early
	why     error // why there's no answer
}

type token struct {
	text     string
	customer string
	until    time.Time
	revoked  time.Time
	wrong    bool
}

func (c *call) raw() (head, body string) {
	var b strings.Builder
	target := c.path
	if c.query != "" {
		target += "?" + c.query
	}
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: api.example\r\nX-Trace: %s\r\nX-Plan: %s\r\n", c.method, target, c.trace, c.plan)
	if c.token != nil {
		fmt.Fprintf(&b, "Authorization: Bearer %s\r\n", c.token.text)
	}
	for _, f := range c.header {
		fmt.Fprintf(&b, "%s: %s\r\n", f.name, f.value)
	}
	switch {
	case c.chunked:
		b.WriteString("Transfer-Encoding: chunked\r\n\r\n")
		var s strings.Builder
		for rest := c.body; rest != ""; {
			n := min(len(rest), 700)
			fmt.Fprintf(&s, "%x\r\n%s\r\n", n, rest[:n])
			rest = rest[n:]
		}
		s.WriteString("0\r\n\r\n")
		return b.String(), s.String()
	case c.body != "":
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(c.body))
	}
	b.WriteString("\r\n")
	return b.String(), c.body
}

// client is a customer with one connection at a time.
type client struct {
	w  *world
	ip string
	n  int
	c  *conn
	br *bufio.Reader
}

func (k *client) close() {
	if k.c != nil {
		k.c.Close()
		k.c = nil
	}
}

func (k *client) open() error {
	if k.c != nil {
		return nil
	}
	k.n++
	c, err := k.w.knock(fmt.Sprintf("%s:%d", k.ip, 10000+k.n))
	if err != nil {
		return err
	}
	k.c, k.br = c, bufio.NewReader(c)
	return nil
}

// do sends the request, reads the answer, and remembers both for the judge.
func (k *client) do(c *call) {
	c.ip = k.ip
	k.w.begin(c)
	k.exchange(c)
	k.w.end(c)
}

func (k *client) exchange(c *call) {
	if c.why = k.open(); c.why != nil {
		return
	}
	conn := k.c
	conn.SetDeadline(time.Now().Add(2 * time.Minute))
	var wg sync.WaitGroup
	head, body := c.raw()
	wg.Go(func() {
		if _, err := io.WriteString(conn, head); err == nil {
			io.WriteString(conn, body)
		}
	})
	if c.leaves > 0 {
		time.Sleep(c.leaves)
		k.close()
		wg.Wait()
		return
	}
	defer wg.Wait()
	for {
		r, err := http.ReadResponse(k.br, &http.Request{Method: c.method})
		if err != nil {
			c.why = err
			k.close()
			return
		}
		if r.StatusCode < 200 {
			continue
		}
		b, err := io.ReadAll(r.Body)
		c.status, c.got, c.content, c.cut = r.StatusCode, r.Header, string(b), err
		if err != nil || r.Close {
			k.close()
		}
		return
	}
}

// shout sends bytes that aren't a proper request, and counts the answers.
func (k *client) shout(raw string) (answers []*http.Response, err error) {
	if err := k.open(); err != nil {
		return nil, err
	}
	defer k.close()
	k.c.SetDeadline(time.Now().Add(20 * time.Second))
	c := k.c
	var wg sync.WaitGroup
	wg.Go(func() { io.WriteString(c, raw) })
	defer wg.Wait()
	defer c.Close()
	for {
		r, err := http.ReadResponse(k.br, nil)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || len(answers) > 0 {
				err = nil // closed, or it waits for the next request
			}
			return answers, err
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return answers, err
		}
		if r.StatusCode >= 200 {
			answers = append(answers, r)
		}
		if r.Close {
			return answers, nil
		}
	}
}
