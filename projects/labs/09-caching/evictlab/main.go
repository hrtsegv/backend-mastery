// Command evictlab compares eviction policies by hit ratio, on synthetic
// workloads and on recorded traces.
//
//	go run ./09-caching/evictlab                    # synthetic, 25 seconds
//	./09-caching/traces.sh /tmp/traces              # downloads about 1 MB
//	go run ./09-caching/evictlab -traces /tmp/traces
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

type workload struct {
	name string
	size int
	reqs []uint32
}

var policies = []struct {
	name string
	make func(int) policy
}{
	{"FIFO", newFIFO}, {"LRU", newLRU}, {"LRU, 5 samples", newSampled(5)}, {"LFU", newLFU},
	{"SIEVE", newSieve}, {"ARC", newARC}, {"W-TinyLFU", newTinyLFU},
}

func ratio(p policy, reqs []uint32) float64 {
	hits := 0
	for _, k := range reqs {
		if p.access(k) {
			hits++
		}
	}
	return 100 * float64(hits) / float64(len(reqs))
}

func synthetic() []workload {
	const keys, n = 100_000, 2_000_000
	z, r := cachelab.NewZipf(keys, 0.9), cachelab.Rand(3)
	steady, scans, shift, loop := make([]uint32, n), make([]uint32, 0, n), make([]uint32, n), make([]uint32, n)
	for i := range n {
		steady[i] = uint32(z.Next(r))
		// Every 100,000 requests, other keys become popular.
		shift[i] = uint32((z.Next(r) + i/100_000*7_919) % keys)
		loop[i] = uint32(i % 12_000)
	}
	// A report reads 20,000 keys that nobody else needs, after each 80,000 requests.
	for next := uint32(keys); len(scans) < n; {
		for range 80_000 {
			scans = append(scans, uint32(z.Next(r)))
		}
		for range 20_000 {
			scans = append(scans, next)
			next++
		}
	}
	return []workload{
		{"steady popularity (Zipf 0.9)", 10_000, steady}, {"the same, with scans", 10_000, scans},
		{"popularity shifts", 10_000, shift}, {"loop over 12,000 keys", 10_000, loop},
	}
}

// load reads a trace: one number per line (.txt), or 32-bit integers (.bin).
func load(path string) (reqs []uint32) {
	if strings.HasSuffix(path, ".bin") {
		b := cachelab.Must(os.ReadFile(path))
		for ; len(b) >= 4 && len(reqs) < 5_000_000; b = b[4:] {
			reqs = append(reqs, binary.BigEndian.Uint32(b))
		}
		return reqs
	}
	f := cachelab.Must(os.Open(path))
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		if v, err := strconv.ParseUint(strings.TrimSpace(s.Text()), 10, 32); err == nil {
			reqs = append(reqs, uint32(v))
		}
	}
	return reqs
}

func main() {
	dir := flag.String("traces", "", "directory with traces from traces.sh")
	flag.Parse()
	loads := synthetic()
	if *dir != "" {
		loads = nil
		for _, name := range []string{"web12.bin", "orm-busy.bin", "w106.bin", "multi3.txt", "loop.txt"} {
			reqs := load(filepath.Join(*dir, name))
			different := map[uint32]bool{}
			for _, k := range reqs {
				different[k] = true
			}
			for _, part := range []int{100, 10} { // a cache for 1% and for 10% of the keys
				loads = append(loads, workload{fmt.Sprintf("%s (%d of %d keys fit)", strings.TrimSuffix(name, filepath.Ext(name)), len(different)/part, len(different)), len(different) / part, reqs})
			}
		}
	}
	results, wg := make([][]float64, len(loads)), sync.WaitGroup{}
	slots := make(chan struct{}, 8)
	for i, w := range loads {
		results[i] = make([]float64, len(policies)+1)
		for j := range len(policies) + 1 {
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				if j == len(policies) {
					results[i][j] = 100 * float64(optimum(w.reqs, w.size)) / float64(len(w.reqs))
				} else {
					results[i][j] = ratio(policies[j].make(w.size), w.reqs)
				}
			})
		}
	}
	wg.Wait()
	fmt.Printf("hit ratio in %%\n%-36s", "")
	for _, p := range policies {
		fmt.Printf(" %14s", p.name)
	}
	fmt.Printf(" %14s\n", "(optimum)")
	for i, w := range loads {
		fmt.Printf("%-36s", w.name)
		for _, r := range results[i] {
			fmt.Printf(" %14.1f", r)
		}
		fmt.Println()
	}
	if *dir == "" {
		fmt.Println("\nhow close sampling comes to LRU (steady popularity, 10,000 of 100,000 keys)")
		for _, n := range []int{1, 3, 5, 10} {
			fmt.Printf("  %2d samples: %.1f%%\n", n, ratio(newSampled(n)(10_000), loads[0].reqs))
		}
	}
}
