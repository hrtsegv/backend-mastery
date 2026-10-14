// Command amplab counts record I/O for two deliberately simplified merge
// policies. Unique inserts only, no compression, no WAL, no physical device I/O.
package main

import "fmt"

func main() {
	const batches, size = 64, 1000
	for _, eager := range []bool{true, false} {
		writes, reads, peakRuns := 0, 0, 0
		var runs []int
		for range batches {
			writes += size // new sorted run
			if eager {
				if len(runs) == 0 {
					runs = []int{size}
				} else {
					total := runs[0] + size
					reads += total
					writes += total
					runs[0] = total
				}
			} else {
				runs = append(runs, size)
				for len(runs) >= 2 && runs[len(runs)-1] == runs[len(runs)-2] {
					total := runs[len(runs)-1] * 2
					reads += total
					writes += total
					runs = append(runs[:len(runs)-2], total)
				}
			}
			peakRuns = max(peakRuns, len(runs))
		}
		logical := batches * size
		fmt.Printf("eager=%-5t logical=%d table-writes=%d compaction-reads=%d write-amp=%.2f final-runs=%d peak-runs=%d\n", eager, logical, writes, reads, float64(writes)/float64(logical), len(runs), peakRuns)
	}
	for _, capacity := range []int{100, 200} {
		const ingress, amplification = 20, 8
		growth := max(0, ingress*amplification-capacity)
		fmt.Printf("budget model: ingress=%d MiB/s work=%d MiB/s capacity=%d MiB/s debt-after-60s=%d MiB\n", ingress, ingress*amplification, capacity, growth*60)
	}
}
