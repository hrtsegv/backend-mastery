package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
)

// The server has worked and is gone. Whatever the last attempt says, the caller must not
// conclude that nothing has happened.
func TestRefusedRepetitionIsNotAProof(t *testing.T) {
	for _, key := range []string{"", "order-17"} {
		addr, executed := dyingServer()
		client := &http.Client{Transport: &http.Transport{}}
		resp, err := client.Get(addr + "/open")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		var sent atomic.Bool
		req, _ := http.NewRequestWithContext(watch(context.Background(), &sent), "POST", addr, nil)
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err = client.Do(req)
		if got := outcomeOf(resp, err, sent.Load()); got != unknown || executed.Load() != 1 {
			t.Errorf("key %q: executed %d times, error %v, conclusion %q, want %q", key, executed.Load(), err, got, unknown)
		}
	}
}

func TestNothingWasSent(t *testing.T) {
	addr, stop := blackHole()
	stop()
	var sent atomic.Bool
	req, _ := http.NewRequestWithContext(watch(context.Background(), &sent), "POST", "http://"+addr, nil)
	resp, err := http.DefaultClient.Do(req)
	if got := outcomeOf(resp, err, sent.Load()); got != notDone {
		t.Errorf("error %v, conclusion %q, want %q", err, got, notDone)
	}
}
