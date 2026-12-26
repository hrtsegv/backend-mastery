// Command billlab calculates what the same service costs per month at three sizes. Put in your
// own numbers: the design in the first block, the prices in the second one.
//
//	go run ./20-system-design/billlab    # calculation only
package main

import "fmt"

// ---- the service

const (
	answer    = 5e3  // bytes per answer to the internet
	reads     = 2.0  // rows of 1 KB per request
	writes    = 0.1  // rows of 1 KB per request
	perServer = 1000 // requests per second on a server with 2 CPUs, half busy
	zones     = 3
)

type size struct {
	name     string
	requests float64  // per second, on average all day
	stored   float64  // GB
	database []string // a pair with a standby first, then machines that only read
	cache    int      // nodes
}

var sizes = []size{
	{"small", 100, 50, []string{"m7g.large, standby"}, 0},
	{"medium", 5_000, 500, []string{"r7g.2xlarge, standby"}, 0},
	{"large", 100_000, 5_000, []string{"r7g.8xlarge, standby", "r7g.8xlarge", "r7g.8xlarge"}, 4},
}

// ---- list prices of AWS, us-east-1, December 2026, in dollars

const (
	hours       = 730.0
	server      = 0.0725 // per hour: c7g.large, 2 CPUs
	balancer    = 0.0225 // per hour
	balancerUse = 0.008  // per hour and GB in this hour (one of four measures; here the largest)
	cacheNode   = 0.1752 // per hour: ElastiCache for Valkey, r7g.large
	disk        = 0.115  // per GB and month, on each database machine
	betweenZone = 0.02   // per GB: 0.01 on each side
	dynamoRead  = 0.125  // per million units; 1 KB, possibly old: half a unit
	dynamoWrite = 0.625  // per million units; 1 KB: one unit
	dynamoDisk  = 0.25   // per GB and month
)

var databases = map[string]float64{ // per hour, RDS for PostgreSQL
	"m7g.large, standby":   0.337,
	"r7g.2xlarge, standby": 1.913,
	"r7g.8xlarge, standby": 7.65,
	"r7g.8xlarge":          3.825,
}

func internet(gb float64) float64 {
	total := 0.0
	for _, step := range []struct{ upTo, price float64 }{{10_240, .09}, {40_960, .085}, {102_400, .07}, {1e18, .05}} {
		part := min(gb, step.upTo)
		total += part * step.price
		gb -= part
	}
	return total
}

func main() {
	const secondsPerMonth = hours * 3600
	rows := []string{"balancer", "servers", "PostgreSQL", "its storage", "cache", "traffic between zones", "traffic to the internet"}
	costs := make([][]float64, len(rows))
	var sums, other []float64
	for _, s := range sizes {
		gbOut := s.requests * answer * secondsPerMonth / 1e9
		gbInside := s.requests * (reads + writes) * 1e3 * secondsPerMonth / 1e9
		servers := max(2, float64(int(s.requests/perServer+0.999)))
		db := 0.0
		for _, d := range s.database {
			db += databases[d] * hours
		}
		column := []float64{
			balancer*hours + balancerUse*gbOut,
			servers * server * hours,
			db,
			s.stored * disk * float64(len(s.database)+1),
			float64(s.cache) * cacheNode * hours,
			gbInside * (zones - 1) / zones * betweenZone,
			internet(gbOut),
		}
		sum := 0.0
		for i, c := range column {
			costs[i] = append(costs[i], c)
			sum += c
		}
		sums = append(sums, sum)
		million := s.requests * secondsPerMonth / 1e6
		other = append(other, million*reads*0.5*dynamoRead+million*writes*dynamoWrite+s.stored*dynamoDisk)
	}
	line := func(name string, format string, v []float64) {
		fmt.Printf("%-34s", name)
		for _, x := range v {
			fmt.Printf(format, x)
		}
		fmt.Println()
	}
	fmt.Println("Dollars per month")
	fmt.Printf("%-34s", "")
	for _, s := range sizes {
		fmt.Printf("%12s", s.name)
	}
	fmt.Printf("\n%-34s", "requests per second")
	for _, s := range sizes {
		fmt.Printf("%12.0f", s.requests)
	}
	fmt.Println()
	for i, r := range rows {
		line(r, "%12.0f", costs[i])
	}
	line("together", "%12.0f", sums)
	var per []float64
	for i, s := range sizes {
		per = append(per, sums[i]/(s.requests*secondsPerMonth/1e6))
	}
	line("per million requests", "%12.2f", per)
	fmt.Println()
	var pg []float64
	for i := range sizes {
		pg = append(pg, costs[2][i]+costs[3][i])
	}
	line("only the data: PostgreSQL", "%12.0f", pg)
	line("only the data: DynamoDB, on demand", "%12.0f", other)
}
