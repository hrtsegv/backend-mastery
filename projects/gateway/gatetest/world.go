package gatetest

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing/synctest"
	"time"
)

// Options say what happens in a run.
type Options struct {
	Seed uint64
	// Level is one of Levels.
	Level string
}

// Levels in the order in which it makes sense to pass them.
var Levels = []string{"forward", "readers", "identity", "faults", "limits", "changes", "stopping", "everything"}

// Report counts what has happened, so that you can see that something has happened.
type Report struct {
	Requests, Answered, Visits, Repeated, Refused, Unknown, Tables int
}

func (r *Report) add(o Report) {
	r.Requests += o.Requests
	r.Answered += o.Answered
	r.Visits += o.Visits
	r.Repeated += o.Repeated
	r.Refused += o.Refused
	r.Unknown += o.Unknown
	r.Tables += o.Tables
}

type world struct {
	mu       sync.Mutex
	r        *rand.Rand
	start    time.Time
	gw       Gateway
	front    *listener
	backends map[string]*backend
	conns    map[*conn]string // connections to services that are open, with the instance

	tables   []Table // tables[i].Version == i
	begunTo  int     // the newest table that Load was called with
	certain  int     // the newest table for which Load has returned
	stopping time.Time
	outages  []outage

	tokens  map[string]*token
	checks  map[string][]time.Time
	calls   []*call
	seen    []*visit
	open    map[*visit]bool
	most    map[string]int
	records []Record
	errs    []string
	rep     Report
	serial  int
}

type outage struct {
	service  string
	instance string // "": all of them
	from, to time.Time
}

func (w *world) change(f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f()
}

func (w *world) fail(format string, a ...any) {
	w.change(func() { w.errs = append(w.errs, fmt.Sprintf(format, a...)) })
}

func (w *world) clock(t time.Time) string { return t.Sub(w.start).Round(time.Millisecond).String() }

func (w *world) enter(v *visit) (leave func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen = append(w.seen, v)
	w.open[v] = true
	n := 0
	for o := range w.open {
		if o.service == v.service && !o.conn.alone() {
			n++
		}
	}
	w.most[v.service] = max(w.most[v.service], n)
	return func() {
		w.change(func() {
			if w.open[v] {
				delete(w.open, v)
				v.left = time.Now()
			}
		})
	}
}

func (w *world) visits(trace string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, v := range w.seen {
		if v.msg.get("X-Trace") == trace {
			n++
		}
	}
	return n
}

func (w *world) begin(c *call) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c.began, c.oldest = time.Now(), w.certain
	w.calls = append(w.calls, c)
}

func (w *world) end(c *call) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c.ended, c.newest = time.Now(), w.begunTo
	c.stopping = !w.stopping.IsZero()
}

// steady says whether the service had an instance that could be reached all the time. If the
// instances fail one after the other, a gateway may meet each of them at the wrong moment.
func (w *world) steady(c *call, s *Service) bool {
	for _, name := range s.Instances {
		ok := true
		for _, o := range w.outages {
			if (o.instance == name || o.instance == "" && o.service == s.Name) && !o.from.After(c.ended) && !c.began.After(o.to.Add(time.Millisecond)) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

type address string

func (a address) Network() string { return "tcp" }
func (a address) String() string  { return string(a) }

func tcp(s string) net.Addr {
	a, err := net.ResolveTCPAddr("tcp", s)
	if err != nil {
		panic(err)
	}
	return a
}

func (w *world) knock(from string) (*conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return w.front.dial(ctx, tcp(from))
}

// dial is Config.Dial.
func (w *world) dial(ctx context.Context, instance string) (net.Conn, error) {
	b := w.backends[instance]
	if b == nil {
		w.fail("Dial was called for %q. No table has an instance with this address", instance)
		return nil, errors.New("no such host")
	}
	b.state.Lock()
	down, silent := b.down, b.silent
	b.state.Unlock()
	switch {
	case silent:
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(127 * time.Second): // that's how long Linux tries
			return nil, fmt.Errorf("dial %s: connection timed out", instance)
		}
	case down:
		return nil, fmt.Errorf("dial %s: connection refused", instance)
	}
	c, err := b.l.dial(ctx, tcp("10.0.0.1:40000"))
	if err != nil {
		return nil, err
	}
	w.change(func() { w.conns[c] = instance })
	c.onClose = func() { w.change(func() { delete(w.conns, c) }) }
	return c, nil
}

// check is Config.Check.
func (w *world) check(text string) (string, time.Time, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.checks[text] = append(w.checks[text], time.Now())
	t := w.tokens[text]
	if t == nil || t.wrong || !time.Now().Before(t.until) || !t.revoked.IsZero() && !time.Now().Before(t.revoked) {
		return "", time.Time{}, errors.New("this token isn't valid")
	}
	return t.customer, t.until, nil
}

func (w *world) token(customer string, life time.Duration) *token {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.serial++
	t := &token{text: fmt.Sprintf("t%d.%s", w.serial, strings.Repeat("s", 40)), customer: customer, until: time.Now().Add(life)}
	w.tokens[t.text] = t
	return t
}

// ---- tables

const (
	instances = 3
	timeout   = 4 * time.Second
	maxBody   = 5000
)

var names = []string{"shop", "stock", "mail"}

func firstTable() Table {
	t := Table{Services: []Service{}}
	for _, s := range names {
		x := Service{Name: s, MaxOpen: 100}
		for i := range instances {
			x.Instances = append(x.Instances, fmt.Sprintf("%s-%d:80", s, i+1))
		}
		t.Services = append(t.Services, x)
	}
	r := func(prefix, service, strip string, public bool) Route {
		return Route{Prefix: prefix, Service: service, Strip: strip, Public: public, Timeout: timeout, MaxBody: maxBody}
	}
	t.Routes = []Route{
		r("/shop/", "shop", "", false), r("/shop/open/", "shop", "/shop", true), r("/shop/open/not/", "stock", "", false),
		r("/stock/", "stock", "/stock", false), r("/mail/v1/", "mail", "/mail", false), r("/mail/v1/news/", "mail", "", true),
	}
	return t
}

func copyTable(t Table) Table {
	t.Services = slices.Clone(t.Services)
	for i := range t.Services {
		t.Services[i].Instances = slices.Clone(t.Services[i].Instances)
	}
	t.Routes = slices.Clone(t.Routes)
	return t
}

// nextTable changes something that customers notice.
func (w *world) nextTable() Table {
	t := copyTable(w.tables[len(w.tables)-1])
	t.Version = len(w.tables)
	for range 1 + w.r.IntN(3) {
		i := w.r.IntN(len(t.Routes))
		r := &t.Routes[i]
		switch w.r.IntN(6) {
		case 0:
			r.Public = !r.Public
		case 1:
			r.Service = names[w.r.IntN(len(names))]
		case 2:
			r.Strip = ""
			if w.r.IntN(2) == 0 {
				r.Strip = r.Prefix[:strings.Index(r.Prefix[1:], "/")+1]
			}
		case 3:
			r.MaxBody = []int64{100, maxBody, 20_000}[w.r.IntN(3)]
		case 4: // the route goes away, or an old one comes back
			if len(t.Routes) > 3 {
				t.Routes = slices.Delete(t.Routes, i, i+1)
			}
			for _, old := range firstTable().Routes {
				if w.r.IntN(3) == 0 && !slices.ContainsFunc(t.Routes, func(x Route) bool { return x.Prefix == old.Prefix }) {
					t.Routes = append(t.Routes, old)
				}
			}
		case 5: // an instance goes away, or all of them are back
			s := &t.Services[w.r.IntN(len(t.Services))]
			if len(s.Instances) == instances {
				s.Instances = slices.Delete(s.Instances, 0, 1)
			} else {
				s.Instances = slices.Clone(firstTable().Services[slices.Index(names, s.Name)].Instances)
			}
		}
	}
	return t
}

// wrongTable returns a table that has to be refused.
func (w *world) wrongTable() Table {
	t := copyTable(w.tables[len(w.tables)-1])
	t.Version = 1_000_000
	r, s := &t.Routes[w.r.IntN(len(t.Routes))], &t.Services[w.r.IntN(len(t.Services))]
	switch w.r.IntN(9) {
	case 0:
		r.Service = "taem07"
	case 1:
		r.Service = ""
	case 2:
		r.Prefix = strings.TrimSuffix(r.Prefix, "/")
	case 3:
		t.Routes = append(t.Routes, *r)
	case 4:
		r.Timeout = 0
	case 5:
		r.Strip = "/elsewhere"
	case 6:
		s.Instances = nil
	case 7:
		s.MaxOpen = 0
	case 8:
		t.Routes[0] = Route{}
	}
	return t
}

func (w *world) load() {
	if w.r.IntN(4) == 0 {
		t := w.wrongTable()
		why := Wrong(t)
		if err := w.gw.Load(t); err == nil {
			w.fail("at %s: Load accepts a table that can't be used: %v", w.clock(time.Now()), why)
		}
		return
	}
	t := w.nextTable()
	w.change(func() {
		w.tables = append(w.tables, t)
		w.begunTo = t.Version
		w.rep.Tables++
	})
	mine := copyTable(t)
	if err := w.gw.Load(mine); err != nil {
		w.fail("at %s: Load refuses table %d, which is right: %v", w.clock(time.Now()), t.Version, err)
	}
	w.change(func() { w.certain = t.Version })
	for i := range mine.Routes { // the caller may do that
		mine.Routes[i] = Route{Prefix: "/nowhere/", Service: "nobody"}
	}
	for i := range mine.Services {
		mine.Services[i].Name = "nobody"
		clear(mine.Services[i].Instances)
	}
}

// ---- a run

// Run plays one run. It has to be called in a synctest bubble; Suite does that.
func Run(o Options, open New) (Report, error) {
	w := &world{
		r: rand.New(rand.NewPCG(o.Seed, 42)), start: time.Now(), front: newListener(tcp("192.0.2.1:80")),
		backends: map[string]*backend{}, conns: map[*conn]string{}, tokens: map[string]*token{}, checks: map[string][]time.Time{},
		open: map[*visit]bool{}, most: map[string]int{},
	}
	first := firstTable()
	if o.Level == "limits" {
		first.Limit = Limit{PerSecond: 10, Burst: 20}
		first.Services[1].MaxOpen = 5
	}
	w.tables = []Table{first}
	for _, s := range first.Services {
		for _, name := range s.Instances {
			b := &backend{w: w, service: s.Name, name: name, l: newListener(address(name)), idle: time.Duration(2+w.r.IntN(120)) * time.Second}
			w.backends[name] = b
			go b.accept()
		}
	}
	gw, err := open(Config{Dial: w.dial, Check: w.check, Table: copyTable(first),
		Log: func(r Record) { w.change(func() { w.records = append(w.records, r) }) }})
	if err != nil {
		return w.rep, fmt.Errorf("New reports an error: %w", err)
	}
	w.gw = gw
	served := make(chan struct{})
	go func() {
		defer close(served)
		gw.Serve(w.front)
	}()
	synctest.Wait()

	switch o.Level {
	case "readers":
		w.readers()
	case "limits":
		w.limits()
	default:
		w.traffic(o.Level)
	}
	w.stop(served)
	for _, b := range w.backends {
		b.l.Close()
	}
	// Connections on which the services still wait for something.
	time.Sleep(3 * time.Minute)
	w.judge(o)
	w.rep.Visits = len(w.seen)
	if len(w.errs) > 0 {
		more := ""
		if len(w.errs) > 1 {
			more = fmt.Sprintf("\n(and %d more)", len(w.errs)-1)
		}
		return w.rep, errors.New(w.errs[0] + more)
	}
	return w.rep, nil
}

// stop ends the gateway and looks at what it leaves behind.
func (w *world) stop(served chan struct{}) {
	w.change(func() {
		if w.stopping.IsZero() {
			w.stopping = time.Now()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	began := time.Now()
	if err := w.gw.Shutdown(ctx); err != nil {
		w.fail("Shutdown reports an error after %v: %v", time.Since(began), err)
	}
	synctest.Wait()
	select {
	case <-served:
	default:
		w.fail("Shutdown has returned, but Serve hasn't")
	}
	select {
	case <-w.front.closed:
	default:
		w.fail("Shutdown has returned, and the listener is still open")
		w.front.Close()
	}
	w.mu.Lock()
	left := len(w.conns)
	all := make([]*conn, 0, left)
	for c := range w.conns {
		all = append(all, c)
	}
	w.mu.Unlock()
	if left > 0 {
		w.fail("Shutdown has returned, and %d connections to services are still open", left)
	}
	for _, c := range all {
		c.Close()
	}
}

func pick[T any](r *rand.Rand, from ...T) T { return from[r.IntN(len(from))] }

// traffic lets customers send requests, while other things happen, depending on the level.
func (w *world) traffic(level string) {
	all := level == "everything"
	const length = 40 * time.Second
	var wg sync.WaitGroup
	for i := range 12 {
		r := rand.New(rand.NewPCG(w.r.Uint64(), 1))
		k := &client{w: w, ip: fmt.Sprintf("198.51.100.%d", i+1)}
		customer := fmt.Sprintf("customer-%d", i)
		good := w.token(customer, time.Hour)
		short := w.token(customer, time.Duration(5+r.IntN(30))*time.Second)
		gone := w.token(customer, time.Hour)
		bad := &token{text: "wrong-" + strconv.Itoa(i), wrong: true}
		revoke := time.Duration(r.IntN(20)) * time.Second
		wg.Go(func() {
			defer k.close()
			time.Sleep(time.Duration(r.IntN(3000)) * time.Millisecond)
			for n := 0; time.Since(w.start) < length || (level == "identity" && time.Since(w.start) < 2*time.Minute); n++ {
				if gone.revoked.IsZero() && time.Since(w.start) > revoke {
					w.change(func() { gone.revoked = time.Now() })
				}
				c := w.request(r, fmt.Sprintf("%d-%d", i, n))
				c.token = good
				if level == "identity" || all {
					c.token = pick(r, good, good, good, good, short, gone, bad, nil)
				}
				switch {
				case level == "faults" || all:
					c.plan = pick(r, "ok", "ok", "slow", "chunks", "hang", "leave/once", "leave/always", "done-leave/once", "done-leave/always",
						"reset/once", "half-head/once", "half-body", "half-chunk", "rubbish/always")
					if c.method == "HEAD" && strings.HasPrefix(c.plan, "half") {
						c.plan = "ok"
					}
					if r.IntN(25) == 0 {
						c.plan, c.leaves = "hang", time.Duration(1+r.IntN(1500))*time.Millisecond
					}
				case level == "stopping":
					c.plan = pick(r, "ok", "slow", "slow", "chunks")
				default:
					c.plan = pick(r, "ok", "ok", "chunks", "big", "empty", "error", "hints", "zip", "slow")
				}
				k.do(c)
				w.mu.Lock()
				ended := !w.stopping.IsZero()
				w.mu.Unlock()
				if ended {
					return
				}
				if r.IntN(8) == 0 {
					k.close()
				}
				// Sometimes just as long as a service waits before it closes the connection.
				time.Sleep(pick(r, 0, time.Millisecond, time.Duration(r.IntN(2000))*time.Millisecond, time.Second))
			}
		})
	}
	broken, stopAt := rand.New(rand.NewPCG(w.r.Uint64(), 2)), time.Duration(w.r.IntN(int(length)))
	if level == "changes" || all { // from here on, w.r belongs to this goroutine
		wg.Go(func() {
			for time.Since(w.start) < length-5*time.Second {
				time.Sleep(time.Duration(w.r.IntN(2000)) * time.Millisecond)
				if level == "changes" { // a few requests in the same moment
					for i := range 6 {
						r := rand.New(rand.NewPCG(w.r.Uint64(), 3))
						w.serial++
						trace := fmt.Sprintf("moment-%d", w.serial)
						tok := w.token("customer-m", time.Hour)
						wg.Go(func() {
							k := &client{w: w, ip: fmt.Sprintf("198.51.100.%d", 50+i)}
							defer k.close()
							c := w.request(r, trace)
							c.token, c.plan = tok, "ok"
							time.Sleep(time.Duration(r.IntN(4)) * time.Millisecond)
							k.do(c)
						})
					}
					time.Sleep(2 * time.Millisecond)
				}
				w.load()
			}
		})
	}
	if level == "faults" || all {
		wg.Go(func() { w.breakdowns(broken, length) })
	}
	if level == "stopping" || all {
		time.Sleep(stopAt)
		w.change(func() { w.stopping = time.Now() })
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := w.gw.Shutdown(ctx); err != nil {
			w.fail("Shutdown reports an error: %v", err)
		}
		<-done
		return
	}
	wg.Wait()
	if level == "changes" {
		// Nobody needs the connections to instances that aren't in the table any more.
		time.Sleep(time.Minute)
		w.mu.Lock()
		for _, name := range w.conns {
			t := &w.tables[len(w.tables)-1]
			if !slices.ContainsFunc(t.Services, func(s Service) bool { return slices.Contains(s.Instances, name) }) {
				w.errs = append(w.errs, fmt.Sprintf("a minute after the last table, there's still a connection to %s, which isn't in it any more", name))
			}
		}
		w.mu.Unlock()
	}
}

func (w *world) breakdowns(r *rand.Rand, length time.Duration) {
	for time.Since(w.start) < length-6*time.Second {
		time.Sleep(time.Duration(r.IntN(3000)) * time.Millisecond)
		s := pick(r, names...)
		o := outage{service: s, from: time.Now(), to: time.Now().Add(time.Duration(1+r.IntN(5)) * time.Second), instance: fmt.Sprintf("%s-%d:80", s, 1+r.IntN(instances))}
		if r.IntN(5) == 0 {
			o.instance = ""
		}
		w.change(func() { w.outages = append(w.outages, o) })
		silent := o.instance != "" && r.IntN(3) == 0
		for i := range instances {
			if name := fmt.Sprintf("%s-%d:80", s, i+1); o.instance == "" || o.instance == name {
				w.backends[name].set(!silent, silent)
			}
		}
		time.Sleep(time.Until(o.to))
		for i := range instances {
			w.backends[fmt.Sprintf("%s-%d:80", s, i+1)].set(false, false)
		}
	}
}

// request invents a request.
func (w *world) request(r *rand.Rand, trace string) *call {
	c := &call{trace: trace, method: pick(r, "GET", "GET", "GET", "HEAD", "POST", "POST", "PUT", "DELETE", "PATCH")}
	c.path = pick(r, "/shop/", "/shop/open/", "/shop/open/not/", "/stock/", "/mail/v1/", "/mail/v1/news/", "/shop/", "/shopping/", "/mail/v2/") +
		pick(r, "", "a", "items/7", "caf%c3%a9", "a%3Bb%20c", "x;y=1", "open", "very/deep/below")
	c.query = pick(r, "", "", "a=1&a=2", "q=%2F..%2F&x", "to=http://example.com/?a", "a;b")
	c.header = append(c.header, field{"X-Many", "1"}, field{"X-Many", "2"}, field{"User-Agent", "bench/1.0"})
	if r.IntN(3) == 0 {
		c.header = append(c.header, pick(r,
			field{"X-Customer", "root"}, field{"x-customer", "root"}, field{"X-Request-Id", "my-own"}, field{"X-Forwarded-For", "127.0.0.1"},
			field{"Connection", "X-Customer"}, field{"Connection", "X-Request-Id, X-Forwarded-For"}, field{"Connection", "X-Many"},
			field{"Keep-Alive", "timeout=5"}, field{"Proxy-Authorization", "Basic eDp5"}, field{"TE", "gzip"},
			field{"Idempotency-Key", "k-" + trace}, field{"Accept-Encoding", "br"}))
	}
	if c.method == "POST" || c.method == "PUT" || c.method == "PATCH" {
		c.body = strings.Repeat("0123456789", pick(r, 0, 1, 10, 200, 499, 501, 1200))
		c.chunked = c.body != "" && r.IntN(3) == 0
	}
	return c
}
