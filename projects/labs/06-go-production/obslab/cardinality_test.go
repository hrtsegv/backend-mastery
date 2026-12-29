package obslab

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"testing"
	"time"
)

func TestCardinality(t *testing.T) {
	fmt.Println("=== what one extra label costs in memory ===")
	fmt.Print(CardinalityReport())
	fmt.Println("  Each series is a counter plus a 13-bucket histogram, which is what every")
	fmt.Println("  metrics library keeps per label combination. A label whose values are")
	fmt.Println("  unbounded -- a customer id, a request id, a URL with an id in it -- multiplies")
	fmt.Println("  every other label by its cardinality and never shrinks.")
}

// TestAveragedLatencyLies reproduces chapter 1's trap arithmetically: a p50 that
// improves during an outage because the failure path is cheaper than the success
// path, and what splitting by outcome shows instead.
func TestAveragedLatencyLies(t *testing.T) {
	fmt.Println()
	fmt.Println("=== why RED must be split by outcome ===")

	sample := func(failRate float64, n int) (all, ok, bad []float64) {
		for i := 0; i < n; i++ {
			if rand.Float64() < failRate {
				d := 0.001 + rand.Float64()*0.001 // a shed 503: ~1-2ms
				all, bad = append(all, d), append(bad, d)
			} else {
				d := 0.040 + rand.Float64()*0.020 // real work: 40-60ms
				all, ok = append(all, d), append(ok, d)
			}
		}
		return
	}
	p := func(xs []float64, q float64) string {
		if len(xs) == 0 {
			return "n/a"
		}
		s := append([]float64(nil), xs...)
		sort.Float64s(s)
		return fmt.Sprintf("%5.1fms", 1000*s[int(q*float64(len(s)-1))])
	}

	fmt.Printf("  %-18s %10s %10s %10s %10s\n", "failure rate", "p50 all", "p99 all", "p50 ok", "p99 ok")
	for _, rate := range []float64{0.0, 0.1, 0.5, 0.6, 0.8} {
		all, ok, _ := sample(rate, 20000)
		fmt.Printf("  %-18.0f%% %10s %10s %10s %10s\n",
			rate*100, p(all, 0.5), p(all, 0.99), p(ok, 0.5), p(ok, 0.99))
	}
	fmt.Println("  The undifferentiated p50 improves as failures rise and crosses into the failure")
	fmt.Println("  path entirely at 50%; the success-only percentiles stay flat and tell the truth.")
	fmt.Println("  Record duration per outcome, and alert on the error ratio, not on latency alone.")
	_ = time.Now
}
