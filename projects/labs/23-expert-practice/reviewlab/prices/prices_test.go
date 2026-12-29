package prices

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

// These tests pass BECAUSE the pull request is wrong: each one proves a finding.

// The test that came with the pull request. It's green, and it's a good test of what it tests.
func TestAnswersAtOnceAndRefreshes(t *testing.T) {
	now, cents := time.Unix(0, 0), int64(1000)
	c := New(func(_ context.Context, sku string) (Price, error) { return Price{sku, cents}, nil },
		time.Minute, func() time.Time { return now })
	c.Get(t.Context(), "cup")
	now, cents = now.Add(2*time.Minute), 1200
	if p, _ := c.Get(t.Context(), "cup"); p.Cents != 1000 {
		t.Fatal("it waited for the new price")
	}
	c.Wait()
	if p, _ := c.Get(t.Context(), "cup"); p.Cents != 1200 {
		t.Fatal("it didn't refresh")
	}
}

func TestProofAFailedRefreshMakesItFree(t *testing.T) {
	now, down := time.Unix(0, 0), false
	c := New(func(_ context.Context, sku string) (Price, error) {
		if down {
			return Price{}, errors.New("503")
		}
		return Price{sku, 1000}, nil
	}, time.Minute, func() time.Time { return now })
	c.Get(t.Context(), "cup")
	now, down = now.Add(2*time.Minute), true
	c.Get(t.Context(), "cup")
	c.Wait()
	p, err := c.Get(t.Context(), "cup")
	if p.Cents != 0 || err != nil {
		t.Fatalf("got %+v, %v. The finding isn't true any more", p, err)
	}
	t.Log("the pricing service fails once, and for a minute the cup costs", p.Cents, "cents, without an error")
}

func TestProofDiscountsAddUp(t *testing.T) {
	c := New(func(_ context.Context, sku string) (Price, error) { return Price{sku, 1000}, nil }, time.Minute, time.Now)
	var sums []int64
	for range 5 {
		sum, err := Total(t.Context(), c, []string{"cup"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		sums = append(sums, sum)
	}
	if sums[0] != 900 || sums[4] == 900 {
		t.Fatalf("got %v. The finding isn't true any more", sums)
	}
	t.Log("five customers with 10% discount pay", sums)
}

// The race detector stops the program here, so this one only runs when asked:
// RACE=1 go test -race -run Counter ./23-expert-practice/reviewlab/prices
func TestProofCounterIsARace(t *testing.T) {
	if os.Getenv("RACE") == "" {
		t.Skip("run it with RACE=1 and -race. It must FAIL")
	}
	c := New(func(_ context.Context, sku string) (Price, error) { return Price{sku, 1000}, nil }, time.Hour, time.Now)
	c.Get(t.Context(), "cup")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100_000 {
				c.Get(t.Context(), "cup")
			}
		})
	}
	wg.Wait()
	t.Log("800,000 hits, counted:", c.Hits())
}
