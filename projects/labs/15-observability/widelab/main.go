// Command widelab searches for a fault that nobody expected. An hour of requests to a shop,
// and 70% of the payments fail for one combination: one provider, one version of the app and
// one feature flag. The lab shows what ordinary metrics say about it, and then what one wide
// event per request says, by the same simple question each time: which value is more common
// among the failures than among the rest?
//
//	go run ./15-observability/widelab      # 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
)

const requests = 1_000_000

var fields = []string{"region", "instance", "route", "build", "client", "provider", "plan", "flag_new_checkout", "db_shard", "cache", "customer"}

type event struct {
	v      [11]string
	failed bool
}

func main() {
	events := generate(rand.New(rand.NewPCG(1, 15)))
	bad := 0
	for _, e := range events {
		if e.failed {
			bad++
		}
	}
	fmt.Printf("%d requests in an hour, %d failed (%.2f%%). Before the fault it was 0.20%%\n\n", len(events), bad, 100*float64(bad)/float64(len(events)))

	fmt.Println("1. What the metric shows with the labels it has: for each, the value with the highest error ratio")
	fmt.Printf("   %-20s %8s   %-22s %8s\n", "label", "values", "worst value", "errors")
	for f, name := range fields {
		if name == "customer" {
			continue // 50,000 values
		}
		if name == "client" {
			fmt.Println("   ... and if somebody had also thought of these labels, before the fault:")
		}
		worst, ratio, n := worst(events, f)
		fmt.Printf("   %-20s %8d   %-22s %7.2f%%\n", name, n, worst, ratio*100)
	}

	fmt.Println("\n2. Wide events: which value is over-represented among the failures? Then look only at it, and ask again")
	rest := events
	for step := 1; step <= 4; step++ {
		f, value, inBad, inGood := compare(rest)
		if inBad-inGood < 0.10 {
			fmt.Printf("   step %d   nothing stands out any more (best: %s, %.0f%% of the failures, %.0f%% of the rest)\n", step, fields[f], inBad*100, inGood*100)
			break
		}
		rest = slices.Collect(func(yield func(event) bool) {
			for _, e := range rest {
				if e.v[f] == value && !yield(e) {
					return
				}
			}
		})
		b := 0
		for _, e := range rest {
			if e.failed {
				b++
			}
		}
		fmt.Printf("   step %d   %-18s = %-16s %3.0f%% of the failures, %3.0f%% of the rest → %6d events left, %4.1f%% of them failed\n",
			step, fields[f], value, inBad*100, inGood*100, len(rest), 100*float64(b)/float64(len(rest)))
	}
	customers := map[string]bool{}
	for _, e := range rest {
		if e.failed {
			customers[e.v[10]] = true
		}
	}
	fmt.Printf("   and who is affected: %d customers, by name\n", len(customers))

	fmt.Println("\n3. The same with a sample of the events (each kept with this probability)")
	fmt.Printf("   %8s %10s   %s\n", "kept", "failures", "found")
	for _, p := range []float64{0.1, 0.01, 0.001} {
		r := rand.New(rand.NewPCG(2, 15))
		var kept []event
		b := 0
		for _, e := range events {
			if r.Float64() < p {
				kept = append(kept, e)
				if e.failed {
					b++
				}
			}
		}
		found := ""
		if b < 10 {
			found = "too few failures to compare"
		}
		for step := 0; step < 4 && b >= 10; step++ {
			f, value, inBad, inGood := compare(kept)
			if inBad-inGood < 0.10 {
				break
			}
			found += fields[f] + "=" + value + "  "
			kept = slices.DeleteFunc(kept, func(e event) bool { return e.v[f] != value })
		}
		fmt.Printf("   %7.1f%% %10d   %s\n", p*100, b, found)
	}

	fmt.Println("\n4. Could the metric simply have all the labels?")
	product := 1.0
	for f, name := range fields {
		if name == "customer" {
			fmt.Printf("   without the customer: up to %.0f million series\n", product/1e6)
		}
		product *= float64(distinct(events, f))
	}
	seen := map[[11]string]bool{}
	for _, e := range events {
		seen[e.v] = true
	}
	fmt.Printf("   with the customer: up to %.0f trillion series, of which %d really occurred in %d requests\n", product/1e12, len(seen), len(events))
}

func generate(r *rand.Rand) []event {
	pick := func(prefix string, n int) string { return fmt.Sprintf("%s-%d", prefix, r.IntN(n)+1) }
	// Values that are not equally frequent, as in reality.
	weighted := func(values []string, w []float64) string {
		x := r.Float64()
		for i := range values {
			if x -= w[i]; x < 0 {
				return values[i]
			}
		}
		return values[len(values)-1]
	}
	out := make([]event, requests)
	for i := range out {
		e := &out[i]
		client := weighted([]string{"web", "ios-8.1", "android-8.1", "android-8.2", "ios-8.2", "partner-api"}, []float64{.45, .2, .15, .06, .1, .04})
		provider := weighted([]string{"cardco", "nordpay", "bankdirect", "wallet"}, []float64{.6, .12, .18, .1})
		flag := weighted([]string{"off", "on"}, []float64{.5, .5})
		e.failed = r.Float64() < 0.002
		if client == "android-8.2" && provider == "nordpay" && flag == "on" {
			e.failed = r.Float64() < 0.7
		}
		e.v = [11]string{
			weighted([]string{"eu-west", "eu-north", "us-east", "ap-south"}, []float64{.4, .2, .3, .1}),
			pick("i", 40), pick("route", 25), weighted([]string{"b771", "b772"}, []float64{.8, .2}), client, provider,
			weighted([]string{"free", "pro", "business"}, []float64{.8, .15, .05}), flag, pick("shard", 16),
			weighted([]string{"hit", "miss"}, []float64{.9, .1}), pick("c", 50_000),
		}
	}
	return out
}

func distinct(events []event, f int) int {
	m := map[string]bool{}
	for _, e := range events {
		m[e.v[f]] = true
	}
	return len(m)
}

func worst(events []event, f int) (string, float64, int) {
	n, b := map[string]int{}, map[string]int{}
	for _, e := range events {
		n[e.v[f]]++
		if e.failed {
			b[e.v[f]]++
		}
	}
	best, ratio := "", -1.0
	for v := range n {
		if r := float64(b[v]) / float64(n[v]); r > ratio {
			best, ratio = v, r
		}
	}
	return best, ratio, len(n)
}

// compare finds the field and value with the largest difference between its share among the
// failures and its share among the rest.
func compare(events []event) (field int, value string, inBad, inGood float64) {
	best := -1.0
	for f := range fields {
		bad, good := map[string]int{}, map[string]int{}
		nb, ng := 0, 0
		for _, e := range events {
			if e.failed {
				bad[e.v[f]]++
				nb++
			} else {
				good[e.v[f]]++
				ng++
			}
		}
		for v, c := range bad {
			b, g := float64(c)/float64(max(nb, 1)), float64(good[v])/float64(max(ng, 1))
			if b-g > best || b-g == best && v < value {
				best, field, value, inBad, inGood = b-g, f, v, b, g
			}
		}
	}
	return
}
