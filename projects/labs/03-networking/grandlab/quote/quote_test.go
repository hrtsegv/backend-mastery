package quote

import (
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The same tests run against both versions, so that each can be seen to fail
// on the code that caused the incident:
//
//	go test ./03-networking/grandlab/quote              # the fixed client: passes
//	go test ./03-networking/grandlab/quote -impl flawed # fails, on purpose
var impl = flag.String("impl", "fixed", "client under test: fixed or flawed")

func newRates(base string, client *http.Client) Rates {
	if *impl == "flawed" {
		return &Flawed{Base: base, HTTP: client}
	}
	return &Fixed{Base: base, HTTP: client, Timeout: 5 * time.Second}
}

// TestUnknownCurrency is the test that existed. It passes on both versions: one
// leaked connection out of 64 has no visible effect.
func TestUnknownCurrency(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.CloseClientConnections()
	if _, err := newRates(srv.URL, NewClient(64)).Rate(t.Context(), "XXX"); !errors.Is(err, ErrUnknownCurrency) {
		t.Fatalf("err = %v, want ErrUnknownCurrency", err)
	}
}

// trackedBody records whether its owner closed it.
type trackedBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *trackedBody) Close() error { b.closed.Store(true); return nil }

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestBodyClosedOnEveryPath checks the contract of http.Client.Do directly: when
// err is nil, the caller closes the body, whatever the status. It needs no
// network and no time, and names the path that leaks.
func TestBodyClosedOnEveryPath(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"200", 200, `{"rate":1.08}`},
		{"200 with a truncated body", 200, `{"rate":`},
		{"404 unknown currency", 404, `{"error":"unknown currency"}`},
		{"429", 429, ``},
		{"500", 500, `oops`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedBody{Reader: strings.NewReader(tc.body)}
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: body, Header: http.Header{}, Request: r}, nil
			})}
			newRates("http://rates", client).Rate(t.Context(), "EUR")
			if !body.closed.Load() {
				t.Error("response body was never closed")
			}
		})
	}
}

// TestPoolSurvivesUnknownCurrencies checks the effect that took the service down:
// after more 404s than the pool has connections, a good request still gets one.
// The deadline is long, and only a leak ever reaches it.
func TestPoolSurvivesUnknownCurrencies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/EUR") {
			io.WriteString(w, `{"rate":1.08}`)
			return
		}
		http.Error(w, `{"error":"unknown currency"}`, http.StatusNotFound)
	}))
	defer srv.CloseClientConnections()
	const pool = 2
	rates := newRates(srv.URL, NewClient(pool))
	done := make(chan error, 1)
	go func() {
		for range pool {
			rates.Rate(context.Background(), "XXX")
		}
		_, err := rates.Rate(context.Background(), "EUR")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a good request after %d unknown currencies: %v", pool, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("a good request after %d unknown currencies got no connection", pool)
	}
}

// TestCallerGoneStopsTheWait checks the second defect. The only connection is
// busy, a second caller waits for it and gives up; its call must return.
func TestCallerGoneStopsTheWait(t *testing.T) {
	busy, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(busy) // panics if a second request ever arrives: only one connection is allowed
		<-release
	}))
	defer srv.Close()
	defer close(release)
	rates := newRates(srv.URL, NewClient(1))
	go rates.Rate(context.Background(), "EUR")
	<-busy

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := rates.Rate(ctx, "USD")
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the call is still waiting for a connection after its caller left")
	}
}
