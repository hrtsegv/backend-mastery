// Command flaglab switches a flag off on 60,000 simulated servers and watches who notices. Then
// it follows requests through four services, and hands out 20 flags to 5% of the customers.
//
//	go run ./20-system-design/flaglab    # 2 s
package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	servers = 60_000
	day     = 86_400.0 // seconds
	// So many streams die without a word until a process is one day old: something between
	// the server and the relay has forgotten the connection, and nobody has been told.
	silentPerDay = 0.02
)

// ---- 1. how does a change get there?

type way struct {
	name      string
	poll      float64 // ask every ... seconds; 0: never
	stream    bool
	heartbeat float64 // the relay sends a sign of life every ... seconds; 0: never
	patience  float64 // after so long without one, the client connects again
}

var ways = []way{
	{"asks every 60 s", 60, false, 0, 0},
	{"asks every 10 s", 10, false, 0, 0},
	{"stream", 0, true, 0, 0},
	{"stream, asks every 5 min", 300, true, 0, 0},
	{"stream with a heartbeat", 0, true, 15, 40},
	{"stream, heartbeat, asks", 300, true, 15, 40},
}

// delays returns for each server when it knows about the change (Inf: never, in this life).
func (w way) delays(seed uint64) []float64 {
	r := rand.New(rand.NewPCG(20, seed))
	// origin -> 6 regions -> 60 relays -> 60,000 servers
	hop := func(median float64) float64 { return median * math.Exp(0.4*r.NormFloat64()) }
	var relay [60]float64
	region := [6]float64{}
	for i := range region {
		region[i] = hop(0.08)
	}
	for i := range relay {
		relay[i] = region[i%6] + hop(0.01)
	}
	out := make([]float64, servers)
	for i := range out {
		at := math.Inf(1)
		if w.poll > 0 {
			at = r.Float64()*w.poll + hop(0.03)
		}
		if w.stream {
			age := r.Float64() * day
			// The last silent death before the change, if there was one.
			dead := r.Float64() < silentPerDay*age/day
			since := r.Float64() * age
			switch {
			case !dead, w.patience > 0 && since > w.patience:
				// alive, or long repaired
				at = min(at, relay[i%60]+0.02*r.Float64()+hop(0.004))
			case w.patience > 0:
				at = min(at, w.patience-since+hop(0.05))
			}
		}
		out[i] = at
	}
	return out
}

func quantile(sorted []float64, q float64) float64 {
	return sorted[min(len(sorted)-1, int(q*float64(len(sorted))))]
}

func seconds(x float64) string {
	switch {
	case math.IsInf(x, 1):
		return "never"
	case x < 10:
		return fmt.Sprintf("%.2f s", x)
	}
	return fmt.Sprintf("%.0f s", x)
}

func spread() {
	fmt.Printf("1. A flag is switched off. When do %s servers know?\n", group(servers))
	fmt.Printf("   %-26s %8s %8s %8s %8s %11s %14s\n", "", "half", "99%", "99.9%", "the last", "wrong after", "messages/s if")
	fmt.Printf("   %-26s %8s %8s %8s %8s %11s %14s\n", "", "", "", "", "", "10 seconds", "nothing changes")
	for i, w := range ways {
		d := w.delays(uint64(i) + 1)
		slices.Sort(d)
		late := 0
		for _, x := range d {
			if x > 10 {
				late++
			}
		}
		idle := 0.0
		if w.poll > 0 {
			idle += servers / w.poll
		}
		if w.heartbeat > 0 {
			idle += servers / w.heartbeat
		}
		fmt.Printf("   %-26s %8s %8s %8s %8s %11s %14s\n", w.name, seconds(quantile(d, .5)), seconds(quantile(d, .99)),
			seconds(quantile(d, .999)), seconds(d[len(d)-1]), group(late), group(int(idle)))
	}
}

// ---- 2. one request, four services

func mixed() {
	const perSecond, span = 8000, 600
	fmt.Printf("\n2. Each of %s requests per second passes four services, and each looks at its own copy.\n", group(perSecond))
	fmt.Println("   How many saw both, on and off, in the ten minutes after the change?")
	for _, i := range []int{0, 2, 4} {
		d := ways[i].delays(uint64(i) + 1)
		r := rand.New(rand.NewPCG(20, 50))
		both := 0
		for n := range perSecond * span {
			at := float64(n) / perSecond
			off := 0
			for s := range 4 { // 15,000 servers per service
				if d[s*servers/4+r.IntN(servers/4)] <= at {
					off++
				}
			}
			if off > 0 && off < 4 {
				both++
			}
		}
		fmt.Printf("   %-26s %9s\n", ways[i].name, group(both))
	}
	fmt.Printf("   %-26s %9d\n", "decided once, passed on", 0)
}

// ---- 3. who gets the new thing?

func hash(parts ...string) int { // 0 to 9,999
	h := fnv.New64a()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	x := h.Sum64()
	x ^= x >> 32 // FNV's lower bits alone are too regular for a modulo
	x *= 0xD6E8FEB86659FD93
	x ^= x >> 32
	return int(x % 10_000)
}

func percentages() {
	const customers, flags = 100_000, 20
	fmt.Printf("\n3. %d flags are on for 5%% each. %s customers.\n", flags, group(customers))
	fmt.Printf("   %-30s %10s %11s %13s\n", "", "have none", "have 5 or", "the most for")
	fmt.Printf("   %-30s %10s %11s %13s\n", "", "", "more", "one customer")
	for _, m := range []struct {
		name string
		on   func(flag, customer string) bool
	}{
		{"hash(customer)", func(_, c string) bool { return hash(c) < 500 }},
		{"hash(flag, customer)", func(f, c string) bool { return hash(f, c) < 500 }},
	} {
		none, many, most := 0, 0, 0
		for c := range customers {
			n := 0
			for f := range flags {
				if m.on(fmt.Sprint("flag-", f), fmt.Sprint("customer-", c)) {
					n++
				}
			}
			most = max(most, n)
			if n == 0 {
				none++
			}
			if n >= 5 {
				many++
			}
		}
		fmt.Printf("   %-30s %9.0f%% %10.2f%% %13d\n", m.name, 100*float64(none)/customers, 100*float64(many)/customers, most)
	}

	fmt.Println("\n   One flag goes from 5% to 10%. What happens to those who had it already,")
	fmt.Println("   and how many see it come and go within 20 requests at 5%?")
	r := rand.New(rand.NewPCG(20, 60))
	for _, m := range []struct {
		name string
		on   func(customer string, percent int) bool
	}{
		{"dice for each request", func(_ string, p int) bool { return r.IntN(10_000) < p*100 }},
		{"hash(flag, percent, customer)", func(c string, p int) bool { return hash("new-search", fmt.Sprint(p), c) < p*100 }},
		{"hash(flag, customer)", func(c string, p int) bool { return hash("new-search", c) < p*100 }},
	} {
		had, lost, flips := 0, 0, 0
		for i := range customers {
			c := fmt.Sprint("customer-", i)
			if m.on(c, 5) {
				had++
				if !m.on(c, 10) {
					lost++
				}
			}
			on := 0
			for range 20 {
				if m.on(c, 5) {
					on++
				}
			}
			if on > 0 && on < 20 {
				flips++
			}
		}
		fmt.Printf("   %-30s lose it again: %3.0f%%   come and go: %3.0f%%\n", m.name, 100*float64(lost)/float64(had), 100*float64(flips)/customers)
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func main() {
	spread()
	mixed()
	percentages()
}
