// Command fliplab calculates for ten classic decisions at which number the answer changes, and how
// far this number moves if all our guesses are wrong by up to a factor of two. Then it places the
// systems of this module: which decisions were easy, and which weren't?
//
//	go run ./20-system-design/fliplab    # 1 s
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
)

// List prices of AWS, us-east-1, December 2026, in dollars per month.
const (
	month      = 730 * 3600.0 // seconds
	twoServers = 2 * 0.0725 * 730
	perCPU     = 0.0725 * 730 / 2 // of a server that only computes
	perGB      = 0.1071 * 730 / 16
	smallDB    = 0.337*730 + 50*0.115 // PostgreSQL with a standby, 50 GB
	dbCPU      = 1.913 * 730 / 8      // the same, larger, for each CPU
	twoCaches  = 2 * 0.1752 * 730
)

// dice returns a guess as it is, or multiplied by something between 0.5 and 2.
type dice struct{ r *rand.Rand }

func (d dice) guess(x float64) float64 {
	if d.r == nil {
		return x
	}
	return x * math.Pow(2, 2*d.r.Float64()-1)
}

type decision struct {
	simple, other string // the second one is better above the number
	unit          string
	number        func(dice) float64
	systems       []system
}

type system struct {
	name  string
	value float64
}

var decisions = []decision{
	{"a function per request", "two servers", "requests per second", func(d dice) float64 {
		perRequest := 0.20e-6 + d.guess(0.05)*d.guess(0.5)*0.0000166667 // 50 ms with 512 MB
		return twoServers / perRequest / month
	}, []system{{"holidays for 300 people", 0.1}, {"parcels", 5500}, {"API gateway", 30_000}}},

	{"a database per request", "a database of your own", "requests per second", func(d dice) float64 {
		perRequest := d.guess(2)*0.5*0.125e-6 + d.guess(0.1)*0.625e-6 // two rows read, 0.1 written
		return d.guess(smallDB) / perRequest / month
	}, []system{{"holidays for 300 people", 0.1}, {"parcels", 925}, {"short links", 12_000}}},

	{"only the database", "a cache in front of it", "reads per second", func(d dice) float64 {
		cpus := d.guess(90e-6) / 0.5 // per read, if they're half busy
		return d.guess(twoCaches) / (cpus * d.guess(dbCPU) * 0.9)
	}, []system{{"parcels", 2200}, {"short links", 12_000}, {"the shared cache", 10e6}}},

	{"collect when somebody reads", "a copy for every reader", "looks per message", func(d dice) float64 {
		return d.guess(38) / d.guess(90) // µs to write a row, and to look into one source
	}, []system{{"a channel with 5,000 messages a day", 6.0 / 5000}, {"news about your own posts", 1.2}, {"family group", 1.5}}},

	{"read through the logs", "an index", "searches per day", func(d dice) float64 {
		return d.guess(25_359-815) / 30 / d.guess(0.1612) // both from needlelab
	}, []system{{"one log line in 30 days", 100}, {"documents of companies", 43e6}}},

	{"ask again and again", "keep a connection open", "times per hour that you'd ask", func(d dice) float64 {
		perSecond := perCPU / 0.5 / month // one second of CPU time
		connection := d.guess(20e-6)*perGB + month/60*d.guess(20e-6)*perSecond
		return connection / (d.guess(100e-6) * perSecond) / 730
	}, []system{{"page of a parcel", 60}, {"flags", 3600 / 5}, {"chat", 3600}}},

	{"jobs in a table", "a queue or a log", "jobs per second", func(d dice) float64 {
		return d.guess(38_400) / 3 / 2 // three commits per job, half busy
	}, []system{{"nightly jobs", 0.3}, {"clicks", 1150}, {"jobs with one owner each", 5000}}},

	{"one machine", "a cluster", "events that must be counted again within an hour", func(d dice) float64 {
		return d.guess(12e6) * 3600
	}, []system{{"clicks of a month", 3e9}, {"clicks of a year", 36e9}}},

	{"buy it", "run it yourself", "GB of logs per day", func(d dice) float64 {
		return d.guess(4000) / d.guess(0.50) / 30 // a quarter of an engineer
	}, []system{{"a small company", 10}, {"1,000 services", 10_000}}},

	{"one region", "a second one", "dollars that an hour without it costs", func(d dice) float64 {
		return 12 * (d.guess(5000) + d.guess(4000)) / d.guess(3) // more machines and people; three hours a year
	}, []system{{"parcels", 5000}, {"payments", 117_000}}},
}

func main() {
	fmt.Println("1. At which number does the answer change?")
	fmt.Printf("   %-30s %-26s %14s   %-26s %s\n", "the simple way", "until", "", "nine of ten times between", "")
	for _, d := range decisions {
		low, high := d.between()
		fmt.Printf("   %-30s %14s %-49s %s to %s\n", d.simple, short(d.number(dice{})), d.unit, short(low), short(high))
	}

	fmt.Println("\n2. The systems of this module, and how far they are from this number")
	far, near := 0, 0
	for _, d := range decisions {
		low, high := d.between()
		for _, s := range d.systems {
			answer := d.simple
			if s.value > d.number(dice{}) {
				answer = d.other
			}
			factor := max(s.value/d.number(dice{}), d.number(dice{})/s.value)
			sure := ""
			if s.value > low && s.value < high {
				near++
				sure = "  <- can't be decided by numbers"
			} else {
				far++
			}
			fmt.Printf("   %-38s %-30s %10s x away%s\n", s.name, answer, short(factor), sure)
		}
	}
	fmt.Printf("   Clear: %d. Not clear: %d.\n", far, near)
}

// between returns the range in which the number lies in nine of ten cases.
func (d decision) between() (low, high float64) {
	all := make([]float64, 10_000)
	r := dice{rand.New(rand.NewPCG(20, 22))}
	for i := range all {
		all[i] = d.number(r)
	}
	slices.Sort(all)
	return all[len(all)/20], all[len(all)*19/20]
}

// short rounds to two digits: these are guesses.
func short(x float64) string {
	if x == 0 {
		return "0"
	}
	p := math.Pow(10, math.Floor(math.Log10(x))-1)
	x = math.Round(x/p) * p
	switch {
	case x >= 1e9:
		return strconv.FormatFloat(x/1e9, 'g', 3, 64) + " billion"
	case x >= 1e6:
		return strconv.FormatFloat(x/1e6, 'g', 3, 64) + " million"
	case x >= 1000:
		s := strconv.Itoa(int(x + 0.5))
		return s[:len(s)-3] + "," + s[len(s)-3:]
	}
	return strconv.FormatFloat(x, 'g', 3, 64)
}
