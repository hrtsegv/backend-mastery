// Scalelab lets an autoscaler work, in a simulation. Part one: five signals in six situations, with
// the rules of Kubernetes' autoscaler. Part two: 600 new servers at once. Part three: what a day
// costs. Part four: what a month costs with ten times the requests.
//
//	go run ./21-production-engineering/scalelab
package main

import (
	"fmt"
	"math"
)

func main() {
	signals()
	servers()
	money()
	tenfold()
}

// world is what the service meets in one second.
type world struct {
	load    float64 // requests per second
	cpu     float64 // seconds of CPU for each
	latency float64 // of the database, in seconds
	room    float64 // requests per second that the database can do
	down    bool    // the database refuses everything, at once
}

const (
	cores   = 2.0
	workers = 16.0 // requests that an instance works on at the same time
	timeout = 2.0  // for the database, and for waiting in front of the service
	minimum = 3
	ready   = 90 // seconds until a new instance works
	minutes = 25
)

var normal = world{load: 600, cpu: 0.020, latency: 0.1, room: 3000}

// signal is a rule for the autoscaler.
type signal struct {
	name                    string
	cpu, workers, perServer float64 // targets, 0: not used
	maximum                 float64
	slowly                  bool // shrink by at most a tenth per minute
}

type outcome struct {
	failed, after float64 // share of requests: all, and those after the disturbance
	least, most   float64
}

// play runs the simulation second by second. The disturbance is from minute 5 to 15.
func play(s signal, at func(second int) world) outcome {
	n := 10.0
	starting := map[int]float64{} // second -> instances that are ready then
	var waiting float64           // seconds of extra work in front of the service
	cpus, busy, loads := []float64{}, []float64{}, []float64{}
	var recommended []float64
	o := outcome{least: n, most: n}
	var total, failed, totalAfter, failedAfter float64
	pending := 0.0
	for t := range minutes * 60 {
		w := at(t)
		n += starting[t]
		pending -= starting[t]
		demand := w.load + waiting
		var good, used, work float64
		if w.down {
			good, used, work = 0, w.load*0.002, w.load*0.005 // an error costs next to nothing
			waiting = 0
		} else {
			latency := w.latency
			rate := min(demand, n*workers/(w.cpu+latency), n*cores/w.cpu)
			if rate > w.room { // everybody waits at the database
				rate, latency = w.room, n*workers/w.room
			}
			good = rate
			if latency > timeout {
				good = 0 // all of them give up, and the database has worked for nothing
			}
			used, work = rate*w.cpu, min(n*workers, demand*(w.cpu+latency))
			waiting = min(demand-rate, rate*timeout)
		}
		lost := max(0, w.load-good)
		if waiting > 0 && good > 0 {
			lost = max(0, demand-good-waiting)
		}
		total, failed = total+w.load, failed+lost
		if t >= 15*60 {
			totalAfter, failedAfter = totalAfter+w.load, failedAfter+lost
		}
		cpus, busy, loads = append(cpus, used), append(busy, work), append(loads, w.load)
		o.least, o.most = min(o.least, n), max(o.most, n)
		if t%15 != 14 || t < 60 {
			continue
		}
		// The autoscaler, every 15 seconds. Instances that aren't ready yet count as idle.
		have := n + pending
		want := 0.0
		for _, m := range []struct {
			values []float64
			target float64
		}{{cpus, s.cpu * cores}, {busy, s.workers * workers}, {loads, s.perServer}} {
			if m.target > 0 {
				want = max(want, math.Ceil(average(m.values, 30)/m.target))
			}
		}
		if math.Abs(want/have-1) <= 0.1 { // the tolerance
			want = have
		}
		want = min(max(want, minimum), s.maximum)
		recommended = append(recommended, want)
		calm := 0.0 // the highest of the last five minutes
		for _, r := range recommended[max(0, len(recommended)-20):] {
			calm = max(calm, r)
		}
		switch {
		case want > have:
			more := min(want, max(2*have, have+4)) - have
			starting[t+ready] += more
			pending += more
		case calm < have:
			if s.slowly {
				calm = max(calm, have-max(0.25, have*0.1/4))
			}
			n = max(1, n-(have-calm))
		}
	}
	o.failed, o.after = failed/total, failedAfter/totalAfter
	return o
}

func average(v []float64, last int) float64 {
	v = v[max(0, len(v)-last):]
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

func signals() {
	during := func(change func(w *world, t int)) func(int) world {
		return func(t int) world {
			w := normal
			if t >= 5*60 && t < 15*60 {
				change(&w, t)
			}
			return w
		}
	}
	situations := []struct {
		name string
		at   func(int) world
	}{
		{"3 x the load, over 20 min", func(t int) world {
			w := normal
			w.load *= 1 + 2*min(1, max(0, float64(t-300)/1200))
			return w
		}},
		{"2 x the load in a minute", func(t int) world {
			w := normal
			w.load *= 1 + min(1, max(0, float64(t-300)/60))
			return w
		}},
		{"network slow: 0.1 s to 1 s", during(func(w *world, _ int) { w.latency = 1 })},
		{"database can do half", during(func(w *world, _ int) { w.room = 300 })},
		{"database is gone (only what fails after it is back)", during(func(w *world, _ int) { w.down = true })},
		{"release: 2 x the CPU", func(t int) world {
			w := normal
			if t >= 300 {
				w.cpu *= 2
			}
			return w
		}},
	}
	rules := []signal{
		{name: "no autoscaler, 10 instances", perServer: 60, maximum: 10},
		{name: "CPU 60%", cpu: 0.6, maximum: 60},
		{name: "CPU 60% or workers 60%", cpu: 0.6, workers: 0.6, maximum: 60},
		{name: "60 requests/s for each", perServer: 60, maximum: 60},
		{name: "CPU or requests", cpu: 0.6, perServer: 60, maximum: 60},
		{name: "all three, at most 30, shrinks slowly", cpu: 0.6, workers: 0.6, perServer: 60, maximum: 30, slowly: true},
	}
	fmt.Printf("A disturbance from minute 5 to 15 of 25. Requests that fail, and the number of instances\n\n%-40s", "")
	for i := range situations {
		fmt.Printf(" %11s", fmt.Sprintf("(%d)", i+1))
	}
	fmt.Println()
	for _, r := range rules {
		first, second := fmt.Sprintf("%-40s", r.name), fmt.Sprintf("%-40s", "")
		for i, s := range situations {
			o := play(r, s.at)
			f := o.failed
			if i == 4 {
				f = o.after // nothing helps while the database is gone
			}
			first += fmt.Sprintf(" %10.1f%%", 100*f)
			second += fmt.Sprintf(" %11s", fmt.Sprintf("%.0f to %.0f", o.least, o.most))
		}
		fmt.Println(first + "\n" + second)
	}
	fmt.Println()
	for i, s := range situations {
		fmt.Printf("(%d) %s\n", i+1, s.name)
	}
}

// servers orders 600 new servers. Each one is set up by a service that can do 60 at the same time in
// a minute each. If more come, everybody gets a smaller part of it, and after five minutes a server
// gives up. It isn't ready then, but it counts.
func servers() {
	const need, room, limit, most = 600, 60.0, 300.0, 800
	fmt.Printf("\n%d new servers are needed, at most %d are allowed\n\n%-28s %18s %18s %10s\n", need, most, "", "ready in 10 min", "ready in 20 min", "broken")
	for _, w := range []struct {
		name   string
		perMin int
	}{{"all at once", need}, {"200 per minute", 200}, {"60 per minute", 60}} {
		type server struct{ done, age float64 }
		var work []*server
		ordered, good, broken := 0, 0, 0
		at := map[int]int{}
		for t := range 20*60 + 1 {
			if t%60 == 0 {
				// The autoscaler orders until enough are ready or on their way.
				n := min(w.perMin, need-good-len(work), most-good-broken-len(work))
				for range max(0, n) {
					work = append(work, &server{})
					ordered++
				}
			}
			share := min(1, room/float64(max(1, len(work))))
			var left []*server
			for _, s := range work {
				s.done += share
				s.age++
				switch {
				case s.done >= 60:
					good++
				case s.age >= limit:
					broken++
				default:
					left = append(left, s)
				}
			}
			work = left
			at[t] = good
		}
		fmt.Printf("%-28s %18d %18d %10d\n", w.name, at[600], at[1200], broken)
	}
}

// money: a day that needs between 20 and 100 servers.
func money() {
	need := make([]float64, 24)
	for h := range need {
		need[h] = 60 - 40*math.Cos(2*math.Pi*(float64(h)-4)/24)
	}
	const demand, contract, spot = 0.10, 0.065, 0.035 // dollars per hour
	bill := func(base float64, scaled bool, spots float64) float64 {
		sum := base * contract * 24
		for _, n := range need {
			if !scaled {
				n = 100
			}
			rest := max(0, n/0.7-base) // 70% busy at most
			sum += rest * ((1-spots)*demand + spots*spot)
		}
		return sum
	}
	fmt.Printf("\nA day needs between 20 and 100 servers' worth of work. On demand %.3f $/h, with a contract %.3f, spot %.3f\n\n", demand, contract, spot)
	print := func(name string, x float64) { fmt.Printf("%-62s %6.0f $ per day\n", name, x) }
	print("as many as the peak needs, on demand", bill(0, false, 0))
	print("as many as the peak needs, all with a contract", bill(100/0.7, false, 0))
	print("autoscaled, on demand", bill(0, true, 0))
	best, at := math.Inf(1), 0.0
	for base := 0.0; base <= 143; base++ {
		if b := bill(base, true, 0); b < best {
			best, at = b, base
		}
	}
	hours := 0
	for _, n := range need {
		if n/0.7 >= at {
			hours++
		}
	}
	print(fmt.Sprintf("a contract for %.0f, the rest autoscaled (needed %d h a day)", at, hours), best)
	print("... and half of the rest is spot", bill(at, true, 0.5))
}

// tenfold: the bill of a small system, line by line. Prices as in 20-system-design/billlab: list
// prices of AWS, us-east-1, December 2026. The rest are assumptions: put in your own.
func tenfold() {
	const (
		hours    = 730.0
		calls    = 6.0    // to other services, for each request
		size     = 4e3    // bytes for such a call and its answer
		logs     = 1.2e3  // bytes for each request: three lines
		kept     = 0.1e3  // bytes for each request that are kept forever: an event of 1 KB in every tenth
		server   = 0.0725 // per hour, for 1,000 requests per second
		disk     = 0.115  // per GB and month, on each machine of the pair
		archive  = 0.023  // per GB and month, object storage
		zones    = 0.02   // per GB from one zone to another
		log      = 0.50   // per GB
		tests    = 2 * (2*server + 0.337) * hours
		perMonth = hours * 3600.0
	)
	type column struct {
		name     string
		requests float64 // per second
		stored   float64 // GB of events
		database float64 // per hour, for the pair
		saved    bool
	}
	month := func(requests float64) float64 { return requests * perMonth * kept / 1e9 }
	columns := []column{
		{name: "today", requests: 1000, stored: 12 * month(1000), database: 1.913},
		{name: "10 x", requests: 10_000, stored: 12 * month(1000), database: 7.65},
		{name: "... in 3 years", requests: 10_000, stored: 12*month(1000) + 36*month(10_000), database: 7.65},
		{name: "... and changed", requests: 10_000, stored: 12*month(1000) + 36*month(10_000), database: 7.65, saved: true},
	}
	rows := []string{"servers (7 services, at least 2 of each)", "database, a pair", "two test environments", "events, kept forever", "traffic between zones", "logs"}
	cells := make([][]float64, len(rows))
	var sums, each []float64
	for _, c := range columns {
		gb := func(bytes float64) float64 { return c.requests * perMonth * bytes / 1e9 }
		events := c.stored * disk * 2
		between, written := gb(calls*size)*2/3*zones, gb(logs)*log
		if c.saved {
			near := 3 * month(c.requests)
			events = near*disk*2 + (c.stored-near)*archive // only three months in the database
			between /= 10                                  // calls stay in their zone
			written /= 10                                  // one of ten requests that went well
		}
		sum := 0.0
		for i, x := range []float64{(calls + 1) * max(2, c.requests/1000) * server * hours, c.database * hours, tests, events, between, written} {
			cells[i] = append(cells[i], x)
			sum += x
		}
		sums, each = append(sums, sum), append(each, sum/(c.requests*perMonth/1e6))
	}
	fmt.Printf("\n%-42s", "Dollars per month")
	for _, c := range columns {
		fmt.Printf(" %15s", c.name)
	}
	fmt.Println()
	line := func(name, format string, v []float64) {
		fmt.Printf("%-42s", name)
		for _, x := range v {
			fmt.Printf(format, x)
		}
		fmt.Println()
	}
	for i, r := range rows {
		line(r, " %15.0f", cells[i])
	}
	line("together", " %15.0f", sums)
	line("per million requests", " %15.2f", each)
}
