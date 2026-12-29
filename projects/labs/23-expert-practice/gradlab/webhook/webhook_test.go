package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// answers is a customer's server that gives the statuses in this order, and
// 200 after that.
type answers struct {
	mu       sync.Mutex
	statuses []int
	calls    int
	headers  []http.Header
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.headers = append(a.headers, r.Header.Clone())
	status := http.StatusOK
	if len(a.statuses) > 0 {
		status, a.statuses = a.statuses[0], a.statuses[1:]
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func setup(t *testing.T, rt http.RoundTripper, cfg Config) (*Dispatcher, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	put(t, store, Endpoint{ID: "e1", Customer: "c1", URL: "https://shop.example/hook", Secret: []byte("s"), Events: []string{"order.paid"}})
	cfg.Client = &http.Client{Transport: rt}
	if cfg.FirstWait == 0 {
		cfg.FirstWait = time.Millisecond
	}
	d, err := NewDispatcher(store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d, store
}

func put(t *testing.T, s Store, e Endpoint) {
	t.Helper()
	if err := s.Put(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func paid(id string) Event {
	return Event{ID: id, Customer: "c1", Kind: "order.paid", At: time.Unix(1_700_000_000, 0).UTC(), Data: json.RawMessage(`{"order":7}`)}
}

func finish(t *testing.T, d *Dispatcher) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDelivers(t *testing.T) {
	rt := &answers{}
	d, _ := setup(t, rt, Config{})
	if err := d.Publish(context.Background(), paid("ev1")); err != nil {
		t.Fatal(err)
	}
	finish(t, d)
	if rt.calls != 1 {
		t.Fatalf("%d calls, want 1", rt.calls)
	}
	h := rt.headers[0]
	body, _ := json.Marshal(paid("ev1"))
	if want := Sign([]byte("s"), h.Get("X-Timestamp"), body); h.Get("X-Signature") != want {
		t.Errorf("signature %q, want %q", h.Get("X-Signature"), want)
	}
}

func TestRetriesUntilSuccess(t *testing.T) {
	rt := &answers{statuses: []int{500, 503}}
	d, store := setup(t, rt, Config{})
	if err := d.Publish(context.Background(), paid("ev1")); err != nil {
		t.Fatal(err)
	}
	finish(t, d)
	if rt.calls != 3 {
		t.Errorf("%d calls, want 3", rt.calls)
	}
	if e, _ := store.Get(context.Background(), "e1"); e.Failures != 0 {
		t.Errorf("%d failures, want 0", e.Failures)
	}
}

func TestDisablesAfterFailures(t *testing.T) {
	rt := &answers{statuses: []int{500, 500, 500, 500}}
	d, store := setup(t, rt, Config{Workers: 1, Attempts: 2, MaxFailures: 2})
	for _, id := range []string{"ev1", "ev2", "ev3"} {
		if err := d.Publish(context.Background(), paid(id)); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, d)
	if e, _ := store.Get(context.Background(), "e1"); !e.Disabled {
		t.Error("the endpoint should be disabled")
	}
	if rt.calls != 4 {
		t.Errorf("%d calls, want 4: nothing after it was disabled", rt.calls)
	}
}

func TestIgnoresOtherEvents(t *testing.T) {
	rt := &answers{}
	d, _ := setup(t, rt, Config{})
	ev := paid("ev1")
	ev.Kind = "order.created"
	if err := d.Publish(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	finish(t, d)
	if rt.calls != 0 {
		t.Errorf("%d calls, want 0", rt.calls)
	}
}

func TestClosed(t *testing.T) {
	d, _ := setup(t, &answers{}, Config{})
	finish(t, d)
	if err := d.Publish(context.Background(), paid("ev1")); !errors.Is(err, ErrClosed) {
		t.Errorf("got %v, want ErrClosed", err)
	}
}

func TestValidateURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://shop.example/hook":     true,
		"http://shop.example/hook":      false,
		"https://user:pw@shop.example/": false,
		"https:///hook":                 false,
	} {
		if err := ValidateURL(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
