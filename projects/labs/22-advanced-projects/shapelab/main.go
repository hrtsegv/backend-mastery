// Command shapelab asks which of yesterday's requests a gateway has to keep, so that a new table can
// be tried out on them. A sample of a million misses customers that only ask a few times. One example
// of each shape misses nobody, and needs less room.
//
//	go run ./22-advanced-projects/shapelab    # 1 s, always the same result (except the times)
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"time"
)

const (
	teams     = 40
	routes    = 1200
	customers = 1000
	perDay    = 2_500_000_000 // requests: 60,000 per second at the peak
)

// shape is everything of a request that a table can decide by, and how often it came.
type shape struct {
	route    int32
	customer int32
	kind     uint8 // method, token or none, size of the body in steps: 6 kinds matter
	count    int64
}

func main() {
	r := rand.New(rand.NewPCG(22, 10))
	shapes := yesterday(r)
	total := int64(0)
	for _, s := range shapes {
		total += s.count
	}
	fmt.Printf("1. Yesterday: %d million requests of %d customers on %d routes. They have %d different shapes.\n", total/1e6, customers, routes, len(shapes))
	fmt.Printf("   (shape: route, customer, method, with or without a token, size of the body in steps)\n")
	fmt.Printf("   %-34s %14s %18s %14s\n", "what's kept", "routes missing", "customers missing", "room")
	fmt.Printf("   %-34s %14s %18s %14s\n", "", "completely", "on a route", "")
	perRoute := map[int32]int64{}
	perPair := map[[2]int32]int64{}
	for _, s := range shapes {
		perRoute[s.route] += s.count
		perPair[[2]int32{s.route, s.customer}] += s.count
	}
	for _, n := range []float64{100_000, 1_000_000, 10_000_000} {
		miss := func(count int64) float64 { return math.Pow(1-float64(count)/float64(total), n) }
		a, b := 0.0, 0.0
		for _, c := range perRoute {
			a += miss(c)
		}
		for _, c := range perPair {
			b += miss(c)
		}
		fmt.Printf("   %-34s %8.0f of %d %10.0f of %d %11.0f MB\n", fmt.Sprintf("a sample of %.1f million", n/1e6), a, len(perRoute), b, len(perPair), n*200/1e6)
	}
	fmt.Printf("   %-34s %8d of %d %10d of %d %11.0f MB\n", "one example of each shape", 0, len(perRoute), 0, len(perPair), float64(len(shapes))*200/1e6)

	fmt.Println("\n2. Somebody removes a route. What does the review see?")
	fmt.Printf("   %-34s %16s %22s %22s\n", "the route has", "requests", "sample of a million", "shapes")
	for _, want := range []int64{40, 2_000, 100_000, 5_000_000} {
		best, near := int32(0), math.Inf(1)
		for k, c := range perRoute {
			if d := math.Abs(math.Log(float64(c) / float64(want))); d < near || d == near && k < best {
				best, near = k, d
			}
		}
		who := 0
		for p := range perPair {
			if p[0] == best {
				who++
			}
		}
		c := perRoute[best]
		seen := 100 * (1 - math.Pow(1-float64(c)/float64(total), 1e6))
		fmt.Printf("   %-34s %16d %22s %22s\n", fmt.Sprintf("%d customers", who), c, fmt.Sprintf("noticed in %.0f%%", seen), fmt.Sprintf("%d, %d customers", c, who))
	}

	// Deciding all shapes with two tables: a route is an index here, a real table looks for a prefix.
	public, limit := make([]bool, routes), make([]uint8, routes)
	took := time.Hour
	for range 5 {
		start := time.Now()
		differ := int64(0)
		for i := range shapes {
			s := &shapes[i]
			old := decide(public[s.route], limit[s.route], s.kind)
			if decide(s.route == 7 || public[s.route], limit[s.route], s.kind) != old {
				differ += s.count
			}
		}
		took = min(took, time.Since(start))
		runtime.KeepAlive(differ)
	}
	fmt.Printf("\n   Going through all shapes takes %v, without looking for the route.\n", took.Round(100*time.Microsecond))
}

func decide(public bool, limit, kind uint8) uint8 {
	switch {
	case !public && kind == 5:
		return 1
	case kind < limit:
		return 2
	}
	return 0
}

// yesterday invents a day. A few routes and a few customers have most of the requests, each customer
// uses only some of the routes, and some pairs meet only a few times a day.
func yesterday(r *rand.Rand) (shapes []shape) {
	route, customer := make([]float64, routes), make([]float64, customers)
	for i, k := range r.Perm(routes) {
		route[k] = math.Pow(float64(i+1), -1.6)
	}
	for i, k := range r.Perm(customers) {
		customer[k] = math.Pow(float64(i+1), -1.2)
	}
	type pair struct {
		route, customer int32
		weight          float64
	}
	var pairs []pair
	sum := 0.0
	for a := range routes {
		share := math.Pow(r.Float64(), 3) // some routes are for everybody, most for a few
		for b := range customers {
			if r.Float64() < share {
				w := route[a] * customer[b] * math.Exp(2*r.NormFloat64())
				pairs = append(pairs, pair{int32(a), int32(b), w})
				sum += w
			}
		}
	}
	for _, p := range pairs {
		n := p.weight / sum * perDay
		for kind, part := range []float64{0.7, 0.2, 0.06, 0.03, 0.009, 0.001} {
			c := int64(n * part)
			if rest := n*part - float64(c); r.Float64() < rest {
				c++
			}
			if c > 0 {
				shapes = append(shapes, shape{p.route, p.customer, uint8(kind), c})
			}
		}
	}
	return shapes
}
