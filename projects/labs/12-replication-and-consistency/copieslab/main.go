// Command copieslab calculates what more copies buy: reads, availability, durability.
// And it shows where the calculation stops being true.
//
//	go run ./12-replication-and-consistency/copieslab      # 1 s, no server needed
package main

import (
	"fmt"
	"math"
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
	for _, random := range []bool{true, false} {
		events, blocks := powerFailures(random)
		name := "servers in fixed groups of three"
		if random {
			name = "each block on three random servers"
		}
		fmt.Printf("%-36s something is lost in %7.3f%% of the failures, on average %.1f blocks per failure\n", name, events*100, blocks)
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
// number of lost blocks. Three given servers are all among the dead ones with the
// probability p.
func powerFailures(random bool) (events, blocks float64) {
	const servers, perServer, down = 1002, 10_000, 10
	const p = float64(down*(down-1)*(down-2)) / (servers * (servers - 1) * (servers - 2))
	if random { // every block has its own trio: many blocks, each with a small chance
		blocks = servers * perServer / 3 * p
		return 1 - math.Exp(-blocks), blocks
	}
	groups := servers / 3 * p // two complete groups at once are one case in 100 million
	return groups, groups * perServer
}
