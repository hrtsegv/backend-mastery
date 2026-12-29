package gatetest

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync/atomic"
	"testing"
)

// simple is the gateway that most articles describe: httputil.ReverseProxy with the settings that
// it has, a loop for the route, a call for the token. It even writes IDs and a log.
type simple struct {
	cfg   Config
	table atomic.Pointer[Table]
	srv   http.Server
	tr    *http.Transport
	n     atomic.Uint64
}

func simpleNew(cfg Config) (Gateway, error) {
	g := &simple{cfg: cfg, tr: &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		return cfg.Dial(ctx, address)
	}}}
	g.srv.Handler = g
	g.srv.ErrorLog = log.New(io.Discard, "", 0)
	return g, g.Load(cfg.Table)
}

func (g *simple) Serve(l net.Listener) error { return g.srv.Serve(l) }
func (g *simple) Shutdown(ctx context.Context) error {
	defer g.tr.CloseIdleConnections()
	return g.srv.Shutdown(ctx)
}
func (g *simple) Load(t Table) error {
	if err := Wrong(t); err != nil {
		return err
	}
	t = copyTable(t)
	g.table.Store(&t)
	return nil
}

func (g *simple) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	t := g.table.Load()
	w := &refWriter{ResponseWriter: rw}
	rec := Record{ID: rand.Text(), Table: t.Version}
	defer func() { rec.Status = w.status; g.cfg.Log(rec) }()
	w.Header().Set("X-Request-Id", rec.ID)
	refuse := func(status int, sent string) {
		w.Header().Set(SentHeader, sent)
		http.Error(w, http.StatusText(status), status)
	}
	route := find(t, r.URL.Path)
	if route == nil {
		refuse(404, "no")
		return
	}
	if !route.Public {
		customer, _, err := g.cfg.Check(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if err != nil {
			refuse(401, "no")
			return
		}
		rec.Customer = customer
	}
	list := service(t, route.Service).Instances
	(&httputil.ReverseProxy{
		Transport: g.tr,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", list[g.n.Add(1)%uint64(len(list))], p.In.Host
			p.Out.URL.Path = strings.TrimPrefix(p.Out.URL.Path, route.Strip)
			ip, _, _ := net.SplitHostPort(p.In.RemoteAddr)
			p.Out.Header.Set("X-Forwarded-For", ip)
			p.Out.Header.Set("X-Request-Id", rec.ID)
			p.Out.Header.Del("Authorization")
			p.Out.Header.Del("X-Customer")
			if rec.Customer != "" {
				p.Out.Header.Set("X-Customer", rec.Customer)
			}
		},
		ErrorHandler:   func(_ http.ResponseWriter, _ *http.Request, err error) { rec.Attempts = 1; refuse(502, "maybe") },
		ModifyResponse: func(*http.Response) error { rec.Attempts = 1; return nil },
	}).ServeHTTP(w, r)
}

// TestSimple shows that every level finds something in it.
func TestSimple(t *testing.T) {
	for _, level := range Levels {
		found := false
		for seed := 1; seed <= 20 && !found; seed++ {
			_, err := one(t, Options{Seed: uint64(seed), Level: level}, simpleNew)
			if found = err != nil; found {
				text := err.Error()
				if i := strings.LastIndex(text, "=> "); i >= 0 {
					text = text[i+3:]
				}
				t.Logf("%-10s seed %d: %s", level, seed, strings.SplitN(text, "\n", 2)[0])
			}
		}
		if !found {
			t.Errorf("%s: 20 runs, and no error was found", level)
		}
	}
}
