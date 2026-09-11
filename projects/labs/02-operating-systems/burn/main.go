//go:build linux

// burn spins on one CPU for a fixed time and reports how much work it got
// done. Run two copies pinned to the same CPU with different nice values
// to see how the scheduler divides the CPU:
//
//	taskset -c 0 nice -n 0  go run ./02-operating-systems/burn -label nice0 &
//	taskset -c 0 nice -n 19 go run ./02-operating-systems/burn -label nice19 &
//	wait
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	label := flag.String("label", "burn", "label for the output line")
	secs := flag.Int("seconds", 5, "how long to spin")
	flag.Parse()

	deadline := time.Now().Add(time.Duration(*secs) * time.Second)
	var iters uint64
	x := uint64(1)
	for time.Now().Before(deadline) {
		for range 1_000_000 {
			x = x*6364136223846793005 + 1442695040888963407 // keep the CPU honest
		}
		iters++
	}
	_ = x
	fmt.Printf("%-8s %6d million iterations in %ds   %s\n", *label, iters, *secs, ctxSwitches())
}

// ctxSwitches reports voluntary/involuntary context switches from /proc.
func ctxSwitches() string {
	b, _ := os.ReadFile("/proc/self/status")
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "ctxt_switches") {
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
	}
	return strings.Join(out, "  ")
}
