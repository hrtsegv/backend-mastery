package fault

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFaults(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer s.Close()
	p := New(s.Listener.Addr().String())
	defer p.Close()
	get := func(limit time.Duration) (time.Duration, error) {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+p.Addr, nil)
		start := time.Now()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return time.Since(start), err
		}
		defer resp.Body.Close()
		_, err = io.Copy(io.Discard, resp.Body)
		return time.Since(start), err
	}

	if _, err := get(time.Second); err != nil {
		t.Fatal("healthy:", err)
	}
	p.Set(Fault{Delay: 60 * time.Millisecond})
	if d, err := get(time.Second); err != nil || d < 60*time.Millisecond {
		t.Fatal("delay:", d, err)
	}
	p.Set(Fault{Silent: true})
	if d, err := get(100 * time.Millisecond); err == nil || d < 100*time.Millisecond {
		t.Fatal("silent: want a timeout, got", d, err)
	}
	p.Set(Fault{Refuse: true})
	if d, err := get(time.Second); err == nil || d > 500*time.Millisecond {
		t.Fatal("refuse: want a quick error, got", d, err)
	}
	p.Set(Fault{})
	if _, err := get(time.Second); err != nil {
		t.Fatal("healthy again:", err)
	}
}
