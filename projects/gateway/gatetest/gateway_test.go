package gatetest

// DON'T READ THIS FILE before your own gateway passes. It contains a correct one, built on
// net/http, and shows how somebody else has divided the problem. The bench is tested with it:
// it has to pass all levels, and with each of the errors in plant, it has to fail.

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// plant names one error that's built in on purpose.
type plant string

type refGateway struct {
	cfg    Config
	plant  plant
	srv    *http.Server
	state  atomic.Pointer[refState]
	mu     sync.Mutex
	known  map[string]refToken
	bucket map[string]*refBucket
	open   map[string]int             // requests by service, over all tables
	trans  map[string]*http.Transport // by instance
	out    map[string]time.Time       // instances that can't be reached aren't asked until then
	budget map[string]*refBucket      // by service: how many requests may be repeated
	turn   atomic.Uint64
}

// mayRepeat: one request in five, and always 10 per second, with a stock of 50. Without the second part, a service with
// little traffic would never get a second attempt.
func (g *refGateway) mayRepeat(service string, n float64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	b := g.budget[service]
	if b == nil {
		b = &refBucket{50, now}
		if g.plant == "a budget without a minimum" {
			b.tokens = 0
		}
		g.budget[service] = b
	}
	if g.plant != "a budget without a minimum" {
		b.tokens = min(50, b.tokens+10*now.Sub(b.at).Seconds())
	}
	b.at = now
	if n == 0 { // a new request
		b.tokens = min(50, b.tokens+0.2)
		return true
	}
	if b.tokens < n {
		return false
	}
	b.tokens -= n
	return true
}

type refState struct {
	table    Table
	routes   map[string]*Route
	services map[string]*Service
}

type refToken struct {
	customer     string
	until, again time.Time
}

type refBucket struct {
	tokens float64
	at     time.Time
}

func refNew(p plant) New {
	return func(cfg Config) (Gateway, error) {
		g := &refGateway{cfg: cfg, plant: p, known: map[string]refToken{}, bucket: map[string]*refBucket{}, open: map[string]int{}, trans: map[string]*http.Transport{},
			out: map[string]time.Time{}, budget: map[string]*refBucket{}}
		if err := g.Load(cfg.Table); err != nil {
			return nil, err
		}
		g.srv = &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 75 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
		return g, nil
	}
}

func (g *refGateway) Serve(l net.Listener) error { return g.srv.Serve(l) }

func (g *refGateway) Load(t Table) error {
	if err := Wrong(t); err != nil && g.plant != "accepts wrong tables" {
		return err
	}
	if g.plant != "keeps the caller's table" {
		t = copyTable(t)
	}
	s := &refState{table: t, routes: map[string]*Route{}, services: map[string]*Service{}}
	for i := range t.Services {
		s.services[t.Services[i].Name] = &t.Services[i]
	}
	for i := range t.Routes {
		s.routes[t.Routes[i].Prefix] = &t.Routes[i]
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	used := map[string]bool{}
	for _, x := range t.Services {
		for _, i := range x.Instances {
			used[i] = true
			if g.trans[i] == nil {
				g.trans[i] = g.transport(i)
			}
		}
	}
	g.state.Store(s)
	if g.plant != "keeps old connections" {
		for i, tr := range g.trans {
			if !used[i] {
				tr.CloseIdleConnections()
				delete(g.trans, i)
			}
		}
	}
	return nil
}

func (g *refGateway) transport(instance string) *http.Transport {
	limit := time.Second
	if g.plant == "no limit for connecting" {
		limit = time.Minute
	}
	idle := 30 * time.Second
	if g.plant == "keeps old connections" {
		idle = time.Hour
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			return g.cfg.Dial(ctx, instance)
		},
		MaxIdleConnsPerHost: 100,
		IdleConnTimeout:     idle,
		DisableCompression:  g.plant != "unpacks answers",
	}
}

func (g *refGateway) Shutdown(ctx context.Context) error {
	var err error
	if g.plant == "stops at once" {
		err = g.srv.Close()
	} else {
		err = g.srv.Shutdown(ctx)
	}
	if g.plant != "leaves connections behind" {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, t := range g.trans {
			t.CloseIdleConnections()
		}
	}
	return err
}

// writer remembers the status.
type refWriter struct {
	http.ResponseWriter
	status int
}

func (w *refWriter) WriteHeader(s int) {
	if s >= 200 {
		w.status = s
	}
	w.ResponseWriter.WriteHeader(s)
}

func (w *refWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (g *refGateway) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	s := g.state.Load()
	w := &refWriter{ResponseWriter: rw}
	rec := Record{ID: rand.Text(), Table: s.table.Version}
	name := func(h http.Header) { h.Set("X-Request-Id", rec.ID) }
	defer func() {
		rec.Status = w.status
		if g.plant != "forgets the log for refusals" || w.Header().Get(SentHeader) != "no" {
			g.cfg.Log(rec)
		}
	}()
	refuse := func(status int, sent string) {
		name(w.Header())
		w.Header().Set(SentHeader, sent)
		http.Error(w, http.StatusText(status), status)
	}

	raw, _, _ := strings.Cut(r.RequestURI, "?")
	if !strings.HasPrefix(raw, "/") {
		raw = r.URL.EscapedPath()
	}
	if !cleanPath(raw) && g.plant != "decides by the decoded path" {
		refuse(400, "no")
		return
	}
	path := raw
	if g.plant == "decides by the decoded path" {
		path = r.URL.Path
	}
	route := s.find(path, g.plant)
	if route == nil {
		refuse(404, "no")
		return
	}
	if !route.Public {
		var ok bool
		if rec.Customer, ok = g.who(r.Header.Get("Authorization")); !ok {
			refuse(401, "no")
			return
		}
	}
	if r.ContentLength > route.MaxBody {
		refuse(413, "no")
		return
	}
	key := rec.Customer
	if g.plant == "counts by connection" {
		key = r.RemoteAddr
	}
	if key != "" && !g.allow(key, s.table.Limit) {
		w.Header().Set("Retry-After", "1")
		refuse(429, "no")
		return
	}
	leave, ok := g.enter(s.services[route.Service])
	if !ok {
		refuse(503, "no")
		return
	}
	defer func() { leave(rec.Attempts > 0 && w.status == 504) }()

	if g.plant == "looks at the table twice" {
		time.Sleep(time.Millisecond)
		s = g.state.Load()
		if x := s.find(path, ""); x != nil {
			route = x
		}
	}
	parent := r.Context()
	if g.plant == "goes on without the customer" {
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	limit := route.Timeout
	timer := time.AfterFunc(limit, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	r = r.WithContext(ctx)
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, route.MaxBody)
	}
	at := &attempts{g: g, service: s.services[route.Service], timer: timer}
	proxy := &httputil.ReverseProxy{
		Transport: at,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite:   func(p *httputil.ProxyRequest) { g.rewrite(p, raw, route, &rec) },
		ErrorHandler: func(_ http.ResponseWriter, _ *http.Request, err error) {
			sent := "no"
			if at.n.Load() > 0 && g.plant != "always says no" {
				sent = "maybe"
			}
			var large *http.MaxBytesError
			switch {
			case errors.As(err, &large):
				refuse(413, sent)
			case errors.Is(context.Cause(ctx), context.DeadlineExceeded):
				refuse(504, sent)
			default:
				refuse(502, sent)
			}
		},
	}
	proxy.ModifyResponse = func(r *http.Response) error {
		if g.plant != "sets its header too early" {
			name(r.Header)
		}
		return nil
	}
	if g.plant == "sets its header too early" {
		name(w.Header()) // a 103 from the service clears what's set here
	}
	if g.plant == "hides that something is missing" {
		proxy.ModifyResponse = func(r *http.Response) error {
			name(r.Header)
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(b)))
			r.ContentLength = int64(len(b))
			r.Header.Set("Content-Length", strconv.Itoa(len(b)))
			r.TransferEncoding = nil
			return nil
		}
	}
	defer func() { rec.Attempts = int(at.n.Load()) }()
	proxy.ServeHTTP(w, r)
}

func (s *refState) find(path string, p plant) *Route {
	if p == "takes the shortest prefix" {
		for i := range len(path) {
			if path[i] == '/' && s.routes[path[:i+1]] != nil {
				return s.routes[path[:i+1]]
			}
		}
		return nil
	}
	for i := len(path); i > 0; i-- {
		if path[i-1] == '/' {
			if r := s.routes[path[:i]]; r != nil {
				return r
			}
		}
	}
	return nil
}

func (g *refGateway) who(header string) (string, bool) {
	text, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return "", false
	}
	now := time.Now()
	g.mu.Lock()
	t, ok := g.known[text]
	g.mu.Unlock()
	if ok && now.Before(t.again) && (now.Before(t.until) || g.plant == "remembers dead tokens") && g.plant != "checks every time" {
		return t.customer, true
	}
	customer, until, err := g.cfg.Check(text)
	if err != nil {
		return "", false
	}
	keep := 50 * time.Second
	if g.plant == "remembers for an hour" {
		keep = time.Hour
	}
	g.mu.Lock()
	g.known[text] = refToken{customer, until, now.Add(keep)}
	g.mu.Unlock()
	return customer, true
}

func (g *refGateway) allow(customer string, l Limit) bool {
	if l.PerSecond == 0 {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	b := g.bucket[customer]
	if b == nil {
		b = &refBucket{float64(l.Burst), now}
		g.bucket[customer] = b
	}
	b.tokens = min(float64(l.Burst), b.tokens+now.Sub(b.at).Seconds()*l.PerSecond)
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (g *refGateway) enter(s *Service) (leave func(timeout bool), ok bool) {
	if s == nil {
		return nil, false
	}
	for {
		g.mu.Lock()
		if g.open[s.Name] < s.MaxOpen || g.plant == "no limit for a service" {
			break
		}
		g.mu.Unlock()
		if g.plant != "lets them wait" {
			return nil, false
		}
		time.Sleep(10 * time.Millisecond)
	}
	g.open[s.Name]++
	g.mu.Unlock()
	return func(timeout bool) {
		if timeout && g.plant == "loses places" {
			return
		}
		g.mu.Lock()
		g.open[s.Name]--
		g.mu.Unlock()
	}, true
}

func (g *refGateway) rewrite(p *httputil.ProxyRequest, raw string, route *Route, rec *Record) {
	out := p.Out
	target := strings.TrimPrefix(raw, route.Strip)
	out.URL.Scheme = "http"
	out.URL.Path, _ = url.PathUnescape(target)
	out.URL.RawPath = target
	if g.plant == "writes the path anew" {
		out.URL.RawPath = ""
	}
	if g.plant != "loses strange questions" {
		out.URL.RawQuery = p.In.URL.RawQuery // Rewrite has thrown away what it couldn't parse
	}
	out.Host = p.In.Host
	h := out.Header
	h.Del("Upgrade")
	h.Del("Connection")
	h.Del("Te")
	h.Del("Authorization")
	if ip, _, err := net.SplitHostPort(p.In.RemoteAddr); err == nil {
		h.Set("X-Forwarded-For", ip)
		if g.plant == "believes the forwarded address" {
			if v := p.In.Header.Get("X-Forwarded-For"); v != "" {
				h.Set("X-Forwarded-For", v+", "+ip)
			}
		}
	}
	h.Set("X-Request-Id", rec.ID)
	if g.plant != "believes X-Customer on public routes" || rec.Customer != "" {
		h.Del("X-Customer")
	}
	if rec.Customer != "" {
		h.Set("X-Customer", rec.Customer)
	}
	if g.plant == "removes connection headers too late" {
		for _, v := range p.In.Header.Values("Connection") {
			for name := range strings.SplitSeq(v, ",") {
				h.Del(strings.TrimSpace(name))
			}
		}
	}
	out.Trailer = nil
	if _, ok := h["User-Agent"]; !ok {
		h.Set("User-Agent", "") // otherwise, Go writes its own
	}
}

// attempts is the RoundTripper: which instance, and once more or not.
type attempts struct {
	g       *refGateway
	service *Service
	timer   *time.Timer
	n       atomic.Int32 // connections on which something was sent, or could have been
}

func (a *attempts) RoundTrip(r *http.Request) (*http.Response, error) {
	const most = 2
	again := (r.Method == "GET" || r.Method == "HEAD") && (r.Body == nil || r.Body == http.NoBody)
	if a.g.plant == "repeats everything" {
		again = r.Body == nil || r.Body == http.NoBody
	}
	if a.g.plant == "never repeats" {
		again = false
	}
	if (r.Body == nil || r.Body == http.NoBody) && a.g.plant != "lets the Transport repeat" {
		// Go's Transport repeats a request by itself if the connection was used before, and if the
		// request has no body and is a GET, or has an Idempotency-Key. Nobody would count that.
		// With a body that it can't read twice, it leaves the decision to us.
		switch r.Method {
		case "POST", "PUT", "PATCH": // for these, Go would write an empty body in chunks
			if r.Header.Get("Idempotency-Key") == "" && r.Header.Get("X-Idempotency-Key") == "" {
				break
			}
			fallthrough
		default:
			r = r.Clone(r.Context())
			r.Body = io.NopCloser(strings.NewReader(""))
		}
	}
	body := r.Body
	r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		a.n.Add(1)
	}}))
	a.g.mayRepeat(a.service.Name, 0)
	start := int(a.g.turn.Add(1))
	list := a.service.Instances
	var err error
	for k := range 3 * len(list) { // the second round may end with a first attempt, so there has to be a third one
		instance := list[(start+k)%len(list)]
		a.g.mu.Lock()
		tr, out := a.g.trans[instance], time.Now().Before(a.g.out[instance])
		a.g.mu.Unlock()
		if out && (k < len(list) || a.g.plant == "leaves nobody to ask") {
			continue // but in the second round, everybody is asked
		}
		if tr == nil { // a new table has removed it in the meantime
			tr = a.g.transport(instance)
			defer tr.CloseIdleConnections()
		}
		before := a.n.Load()
		q := r.Clone(r.Context())
		q.URL.Host = instance
		if body != nil {
			q.Body = io.NopCloser(body)
		}
		var resp *http.Response
		resp, err = tr.RoundTrip(q)
		if err == nil {
			a.timer.Stop()
			return resp, nil
		}
		if r.Context().Err() != nil && a.g.plant != "tries again after a timeout" {
			return nil, err
		}
		if a.g.plant == "tries again after a timeout" && r.Context().Err() != nil {
			r = r.WithContext(context.WithoutCancel(r.Context()))
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			defer cancel()
			r = r.WithContext(ctx)
			if a.n.Load() >= 2 {
				return nil, err
			}
			continue
		}
		sent := a.n.Load() > before
		switch {
		case !sent && a.g.plant == "gives up after one instance":
			return nil, err
		case !sent: // no connection: anybody may try the next instance
			a.g.mu.Lock()
			a.g.out[instance] = time.Now().Add(2 * time.Second)
			a.g.mu.Unlock()
		case !again || a.n.Load() >= most || !a.g.mayRepeat(a.service.Name, 1):
			return nil, err
		}
	}
	if err == nil {
		err = errors.New("nobody is left to ask")
	}
	return nil, err
}
