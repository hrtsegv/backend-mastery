// Command copieslab calculates what more copies buy: reads, availability, durability.
// And it shows where the calculation stops being true.
//
//	go run ./12-replication-and-consistency/copieslab      # 2 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
)

func main() {
	fmt.Println("1. throughput compared with one server, if every copy applies every write")
	fmt.Printf("%-18s", "share of writes")
	copies := []int{1, 2, 3, 5, 10, 100}
	for _, n := range copies {
		fmt.Printf("%8d", n)
	}
	fmt.Println("   copies")
	for _, w := range []float64{0, 0.01, 0.1, 0.3, 0.5} {
		fmt.Printf("%-18s", fmt.Sprintf("%.0f%%", w*100))
		for _, n := range copies {
			fmt.Printf("%8.1f", 1/(w+(1-w)/float64(n)))
		}
		fmt.Println()
	}

	fmt.Println("\n2. availability, if each server is up 99% of the time, independently")
	fmt.Printf("%-8s %14s %14s %14s\n", "copies", "any one", "majority", "all")
	for _, n := range []int{1, 2, 3, 4, 5} {
		fmt.Printf("%-8d %13.6f%% %13.4f%% %13.2f%%\n", n, 100*atLeast(n, 1, 0.99), 100*atLeast(n, n/2+1, 0.99), 100*atLeast(n, n, 0.99))
	}

	fmt.Println("\n3. chance per year to lose a record: disks fail with 1.5% per year, a lost copy is replaced in 10 h")
	const fail, repair = 0.015, 365.0 * 24 / 10
	fmt.Printf("one copy    %.1e\n", fail)
	fmt.Printf("two copies  %.1e\n", 2*fail*fail/repair)
	fmt.Printf("three       %.1e\n", 6*fail*fail*fail/repair/repair)

	fmt.Println("\n4. 1,002 servers, 3 copies, 10,000 blocks per server. A power failure destroys 10 servers")
	r := rand.New(rand.NewPCG(12, 1))
	for _, random := range []bool{true, false} {
		events, blocks := powerFailures(r, random)
		name := "servers in fixed groups of three"
		if random {
			name = "each block on three random servers"
		}
		fmt.Printf("%-36s something is lost in %6.2f%% of the failures, on average %.1f blocks per failure\n", name, events*100, blocks)
	}
}

// atLeast is the probability that at least k of n servers are up.
func atLeast(n, k int, up float64) (p float64) {
	choose := 1.0
	for i := 0; i <= n; i++ {
		if i >= k {
			p += choose * math.Pow(up, float64(i)) * math.Pow(1-up, float64(n-i))
		}
		choose = choose * float64(n-i) / float64(i+1)
	}
	return p
}

// powerFailures returns the share of failures that lose at least one block, and the mean
// number of lost blocks.
func powerFailures(r *rand.Rand, random bool) (events, blocks float64) {
	const servers, perServer, down, trials = 1002, 10_000, 10, 200_000
	const total = servers * perServer / 3
	// All three copies of a random block are among the 10 dead servers with probability p.
	p := float64(down*(down-1)*(down-2)) / (servers * (servers - 1) * (servers - 2))
	for range trials {
		lost := 0
		if random {
			lost = poisson(r, total*p)
		} else {
			dead := map[int]int{} // group -> dead servers
			for _, s := range r.Perm(servers)[:down] {
				if dead[s/3]++; dead[s/3] == 3 {
					lost += perServer
				}
			}
		}
		if lost > 0 {
			events++
		}
		blocks += float64(lost)
	}
	return events / trials, blocks / trials
}

func poisson(r *rand.Rand, mean float64) (n int) {
	for t := r.ExpFloat64(); t < mean; t += r.ExpFloat64() {
		n++
	}
	return n
}
