package gatetest

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The services. They read strictly: a message that somebody else could read in another way is an
// error of the gateway. What they do with a request is written in its header X-Plan.

type field struct{ name, value string }

type message struct {
	method, target string
	header         []field
	body           []byte
}

func (m *message) all(name string) (v []string) {
	for _, f := range m.header {
		if strings.EqualFold(f.name, name) {
			v = append(v, f.value)
		}
	}
	return v
}

func (m *message) get(name string) string {
	if v := m.all(name); len(v) > 0 {
		return v[0]
	}
	return ""
}

var errTwoWays = errors.New("this message can be read in two ways")

func twoWays(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errTwoWays}, a...)...)
}

func readLine(br *bufio.Reader) (string, error) {
	s, err := br.ReadString('\n')
	if err != nil {
		if s != "" && err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return s, err
	}
	if !strings.HasSuffix(s, "\r\n") {
		return s, twoWays("a line ends with a bare newline: %q", s)
	}
	return s[:len(s)-2], nil
}

func isToken(s string) bool {
	for _, c := range []byte(s) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte("()<>@,;:\\\"/[]?={}", c) >= 0 {
			return false
		}
	}
	return s != ""
}

func readHeader(br *bufio.Reader) (h []field, err error) {
	for {
		line, err := readLine(br)
		if err != nil {
			return h, err
		}
		if line == "" {
			return h, nil
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || !isToken(name) {
			return h, twoWays("the header line %q", line)
		}
		value = strings.Trim(value, " \t")
		if strings.ContainsAny(value, "\r\n\x00") {
			return h, twoWays("the header line %q", line)
		}
		h = append(h, field{name, value})
	}
}

// readMessage reads the head of a request, then calls seen, then reads the body.
func readMessage(br *bufio.Reader, seen func(*message)) (*message, error) {
	line, err := readLine(br)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(line, " ")
	if len(parts) != 3 || !isToken(parts[0]) || parts[2] != "HTTP/1.1" || !strings.HasPrefix(parts[1], "/") && parts[1] != "*" {
		return nil, twoWays("the first line %q", line)
	}
	m := &message{method: parts[0], target: parts[1]}
	if m.header, err = readHeader(br); err != nil {
		return nil, err
	}
	length, coding := m.all("Content-Length"), m.all("Transfer-Encoding")
	switch {
	case len(m.all("Host")) != 1:
		return nil, twoWays("%d Host lines", len(m.all("Host")))
	case len(length) > 1 || len(coding) > 1 || len(length) == 1 && len(coding) == 1:
		return nil, twoWays("Content-Length %q and Transfer-Encoding %q", length, coding)
	case len(coding) == 1 && coding[0] != "chunked":
		return nil, twoWays("Transfer-Encoding %q", coding[0])
	}
	seen(m)
	if len(length) == 1 {
		n, err := strconv.ParseUint(length[0], 10, 31)
		if err != nil {
			return m, twoWays("Content-Length %q", length[0])
		}
		m.body = make([]byte, n)
		_, err = io.ReadFull(br, m.body)
		return m, err
	}
	if len(coding) == 0 {
		return m, nil
	}
	for {
		line, err := readLine(br)
		if err != nil {
			return m, err
		}
		n, err := strconv.ParseUint(line, 16, 31)
		if err != nil {
			return m, twoWays("the length of a chunk is %q", line)
		}
		if n == 0 {
			trailer, err := readHeader(br)
			m.header = append(m.header, trailer...)
			return m, err
		}
		b := make([]byte, n+2)
		if _, err := io.ReadFull(br, b); err != nil {
			return m, err
		}
		if string(b[n:]) != "\r\n" {
			return m, twoWays("a chunk isn't followed by a new line")
		}
		m.body = append(m.body, b[:n]...)
	}
}

// visit is a request that has reached a service.
type visit struct {
	service, instance string
	at                time.Time
	msg               *message
	whole             bool // the service has got all of it
	carriedOut        bool // and has done what it says
	answer            *answer
	conn              *conn
	left              time.Time // when the service was done with it, or saw that nobody waits
}

type answer struct {
	status int
	header []field
	body   string
}

// backend is one instance of a service.
type backend struct {
	w        *world
	service  string
	name     string
	l        *listener
	idle     time.Duration
	state    sync.Mutex
	down     bool // refuses connections
	silent   bool // doesn't answer to connections
	maxConns int
}

func (b *backend) set(down, silent bool) {
	b.state.Lock()
	b.down, b.silent = down, silent
	b.state.Unlock()
}

func (b *backend) accept() {
	for {
		c, err := b.l.Accept()
		if err != nil {
			return
		}
		go b.talk(c.(*conn))
	}
}

func (b *backend) talk(c *conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	for {
		c.SetReadDeadline(time.Now().Add(b.idle))
		var v *visit
		var leave func()
		m, err := readMessage(br, func(m *message) {
			c.SetReadDeadline(time.Now().Add(time.Minute))
			v = &visit{service: b.service, instance: b.name, at: time.Now(), msg: m, conn: c}
			leave = b.w.enter(v)
		})
		if errors.Is(err, errTwoWays) {
			b.w.fail("%s got something strange. %v", b.name, err)
			c.reset()
		}
		if v == nil {
			return
		}
		if err != nil {
			leave()
			return
		}
		b.w.change(func() { v.whole = true })
		more := b.obey(c, br, v, m, leave)
		leave()
		if !more {
			return
		}
	}
}

// obey does what the plan says. It returns whether the connection can be used again.
func (b *backend) obey(c *conn, br *bufio.Reader, v *visit, m *message, leave func()) bool {
	plan, only, _ := strings.Cut(m.get("X-Plan"), "/")
	if only == "once" && b.w.visits(m.get("X-Trace")) > 1 {
		plan = "ok"
	}
	// wait returns false if the gateway has left in the meantime.
	wait := func(d time.Duration) bool {
		c.SetReadDeadline(time.Now().Add(d))
		_, err := br.Peek(1)
		var ne net.Error
		return err == nil || errors.As(err, &ne) && ne.Timeout()
	}
	carryOut := func() { b.w.change(func() { v.carriedOut = true }) }
	body := fmt.Sprintf("%s did %s %s.", b.name, m.method, m.target)
	a := &answer{status: 200, header: []field{{"X-Seen-By", b.name}, {"Set-Cookie", "a=1; Path=/"}, {"Set-Cookie", "b=2; Path=/"},
		{"Content-Type", "text/plain"}, {"X-Echo", m.get("X-Trace")}}}
	chunked := false
	switch plan {
	case "leave": // it dies before it has done anything
		return false
	case "reset":
		carryOut()
		c.reset()
		return false
	case "done-leave": // it does it, and dies before it can say so
		carryOut()
		return false
	case "half-head":
		carryOut()
		leave()
		io.WriteString(c, "HTTP/1.1 200 OK\r\nX-Seen-By: "+b.name+"\r\nConte")
		return false
	case "half-body", "half-chunk":
		carryOut()
		leave()
		length := "Content-Length: 1000"
		part := strings.Repeat("x", 500)
		if plan == "half-chunk" {
			length, part = "Transfer-Encoding: chunked", "1f4\r\n"+part+"\r\n"
		}
		fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nX-Seen-By: %s\r\n%s\r\n\r\n%s", b.name, length, part)
		wait(100 * time.Millisecond)
		return false
	case "rubbish":
		carryOut()
		leave()
		io.WriteString(c, "\x16\x03\x01\x02\x00\x01\x00\r\n\r\n")
		return false
	case "hang":
		carryOut()
		wait(time.Hour)
		return false
	case "slow":
		if !wait(900 * time.Millisecond) {
			return false
		}
	case "hints":
		io.WriteString(c, "HTTP/1.1 103 Early Hints\r\nLink: </style.css>; rel=preload\r\n\r\n")
	case "big":
		body = strings.Repeat(body, 5000)
	case "chunks":
		chunked = true
	case "empty":
		a.status, body = 204, ""
	case "error":
		a.status = 500
	case "zip": // the service packs its answer although nobody has asked
		a.header = append(a.header, field{"Content-Encoding", "gzip"})
		body = "\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\xff\xcaH\xcd\xc9\xc9\x07\x00\x00\x00\xff\xff\x01\x00\x00\xff\xff\x86\xa6\x106\x05\x00\x00\x00"
	}
	carryOut()
	a.body = body
	if m.method == "HEAD" {
		a.body = ""
	}
	b.w.change(func() { v.answer = a })
	var s strings.Builder
	fmt.Fprintf(&s, "HTTP/1.1 %d Whatever\r\n", a.status)
	for _, f := range a.header {
		fmt.Fprintf(&s, "%s: %s\r\n", f.name, f.value)
	}
	switch {
	case a.status == 204:
		s.WriteString("\r\n")
	case chunked && m.method != "HEAD":
		fmt.Fprintf(&s, "Transfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n0\r\n\r\n", len(body), body)
	default:
		fmt.Fprintf(&s, "Content-Length: %d\r\n\r\n%s", len(body), a.body)
	}
	leave() // the gateway may send the next request as soon as it has seen the answer
	c.SetWriteDeadline(time.Now().Add(time.Minute))
	_, err := io.WriteString(c, s.String())
	return err == nil
}
