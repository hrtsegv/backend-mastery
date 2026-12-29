//go:build solution

package webhook

// The proofs of the five planted problems. The TestProof… tests pass BECAUSE the code is
// wrong. Don't read on before you have written your review.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A customer moves their site, and the old address answers with 301. The
// client follows it, and turns the POST into a GET without a body. The page
// there says 200, and the event counts as delivered.
func TestProofRedirectLosesTheEvent(t *testing.T) {
	var method, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
			return
		}
		b, _ := io.ReadAll(r.Body)
		method, body = r.Method, string(b)
	}))
	defer srv.Close()
	d, store := setup(t, http.DefaultTransport, Config{})
	put(t, store, Endpoint{ID: "e1", Customer: "c1", URL: srv.URL + "/old", Events: []string{"order.paid"}})
	if err := d.Publish(context.Background(), paid("ev1")); err != nil {
		t.Fatal(err)
	}
	finish(t, d)
	e, _ := store.Get(context.Background(), "e1")
	t.Logf("arrived: %s with %d bytes, failures counted: %d", method, len(body), e.Failures)
	if method != "GET" || body != "" || e.Failures != 0 {
		t.Error("the bug is gone")
	}
}

// attempts returns how many bytes arrived with each attempt.
func attempts(t *testing.T, http2 bool) []int {
	t.Helper()
	var mu sync.Mutex
	var sizes []int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		sizes = append(sizes, len(b))
		if len(sizes) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	if srv.EnableHTTP2 = http2; http2 {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	defer srv.Close()
	d, store := setup(t, srv.Client().Transport, Config{})
	put(t, store, Endpoint{ID: "e1", Customer: "c1", URL: srv.URL, Events: []string{"order.paid"}})
	if err := d.Publish(context.Background(), paid("ev1")); err != nil {
		t.Fatal(err)
	}
	finish(t, d)
	return sizes
}

// The request is used again for the second attempt, after the first one has
// read its body. Over HTTP/2, the second attempt is empty, and a customer
// who doesn't look at the length answers with 200.
func TestProofSecondAttemptIsEmpty(t *testing.T) {
	sizes := attempts(t, true)
	t.Logf("HTTP/2, bytes per attempt: %v", sizes)
	if len(sizes) != 2 || sizes[0] == 0 || sizes[1] != 0 {
		t.Error("the bug is gone")
	}
}

// A quick check doesn't find it: with HTTP/1.1 and a connection that's used
// again, Go's transport notices the problem and repairs it.
func TestQuickCheckMissesTheEmptyBody(t *testing.T) {
	sizes := attempts(t, false)
	t.Logf("HTTP/1.1, bytes per attempt: %v", sizes)
	if len(sizes) != 2 || sizes[0] == 0 || sizes[1] != sizes[0] {
		t.Error("the quick check finds it now")
	}
}

// "In a row" isn't true: a success never sets the number back.
func TestProofFailuresAreNotInARow(t *testing.T) {
	rt := &answers{statuses: []int{500, 200, 500, 200, 500}}
	d, store := setup(t, rt, Config{Workers: 1, Attempts: 1, MaxFailures: 3})
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		if err := d.Publish(context.Background(), paid(id)); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, d)
	e, _ := store.Get(context.Background(), "e1")
	t.Logf("never two failures in a row, disabled: %v", e.Disabled)
	if !e.Disabled {
		t.Error("the bug is gone")
	}
}

// The worker writes back the endpoint that it read before the delivery. What
// the customer changed in the meantime is lost. The race detector is silent.
func TestProofCustomersChangeIsLost(t *testing.T) {
	arrived, answer := make(chan struct{}), make(chan struct{})
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		close(arrived)
		<-answer
		return &http.Response{StatusCode: 500, Body: http.NoBody, Request: r}, nil
	})
	d, store := setup(t, rt, Config{Attempts: 1})
	if err := d.Publish(context.Background(), paid("ev1")); err != nil {
		t.Fatal(err)
	}
	<-arrived
	e, _ := store.Get(context.Background(), "e1")
	e.URL = "https://new.example/hook"
	e.Secret = []byte("new secret")
	put(t, store, e)
	close(answer)
	finish(t, d)
	e, _ = store.Get(context.Background(), "e1")
	t.Logf("URL afterwards: %s, secret: %s", e.URL, e.Secret)
	if e.URL == "https://new.example/hook" {
		t.Error("the bug is gone")
	}
}

// One customer whose server hangs occupies all the workers, also while they
// only wait for the next attempt. Nobody else gets anything.
func TestProofOneCustomerStopsAll(t *testing.T) {
	var others atomic.Int32
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "other.example" {
			others.Add(1)
			return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	d, store := setup(t, rt, Config{Workers: 4, Attempts: 5, Timeout: 100 * time.Millisecond, FirstWait: 100 * time.Millisecond})
	put(t, store, Endpoint{ID: "e2", Customer: "c2", URL: "https://other.example/", Events: []string{"order.paid"}})
	for range 4 {
		if err := d.Publish(context.Background(), paid("ev")); err != nil {
			t.Fatal(err)
		}
	}
	ev := paid("ev")
	ev.Customer = "c2"
	begin := time.Now()
	if err := d.Publish(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	for others.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waited := time.Since(begin)
	finish(t, d)
	t.Logf("the healthy customer waited %.1f s", waited.Seconds())
	if waited < 1500*time.Millisecond {
		t.Error("the problem is gone")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
