// Command fuzzlab lets Go's fuzzer loose on a small parser with four planted errors, with
// four different targets, and measures how long each one needs for each error.
//
//	go run ./18-testing/fuzzlab    # about a minute, on all processors
//
// It needs a shell, because it limits the memory: one of the errors asks for 100 GB.
package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	limit    = 20 // seconds
	parallel = 4  // targets at the same time, with 4 processes each
)

var (
	targets = []string{"FuzzNothing", "FuzzExamples", "FuzzBody", "FuzzSame"}
	errors  = []string{"1: memory", "2: length", "3: overflow", "4: two forms"}
)

type result struct {
	found bool
	time  time.Duration
	execs string
	input string
}

var falseAlarms atomic.Int32

var execs = regexp.MustCompile(`execs: (\d+)`)

func fuzz(test, target, errs string) result {
	dir, err := os.MkdirTemp("", "fuzzlab")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command("sh", "-c", fmt.Sprintf("ulimit -v 16000000; exec %s -test.run '^$' -test.fuzz '^%s$' -test.fuzztime %ds -test.parallel 4 -test.fuzzcachedir cache", test, target, limit))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "FRAME_ERRORS="+errs)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	r := result{time: time.Since(start), found: err != nil}
	if m := execs.FindAllStringSubmatch(string(out), -1); m != nil {
		r.execs = m[len(m)-1][1]
	}
	if files, _ := filepath.Glob(dir + "/testdata/fuzz/*/*"); len(files) > 0 {
		b, _ := os.ReadFile(files[0])
		r.input = strings.Join(strings.Split(strings.TrimSpace(string(b)), "\n")[1:], " ")
	} else if r.found && strings.Contains(string(out), "context deadline exceeded") {
		// The fuzzer is flaky itself: now and then, the end of -fuzztime counts as a failure,
		// and there's no input. That's no error in the parser.
		r.found = false
		falseAlarms.Add(1)
	} else if r.found {
		log.Fatalf("%s: no input, but: %s", target, out)
	}
	return r
}

func main() {
	dir, err := os.MkdirTemp("", "fuzzlab")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	test := dir + "/frame.test"
	if out, err := exec.Command("go", "test", "-c", "-fuzz=Fuzz", "-o", test, "backend-mastery/labs/18-testing/fuzzlab/frame").CombinedOutput(); err != nil {
		log.Fatalf("%v: %s", err, out)
	}

	var mu sync.Mutex
	table := map[string][]result{}
	var wg sync.WaitGroup
	free := make(chan struct{}, parallel)
	for _, target := range targets {
		for i := range errors {
			wg.Go(func() {
				for range 5 {
					free <- struct{}{}
					r := fuzz(test, target, fmt.Sprint(i+1))
					<-free
					mu.Lock()
					key := fmt.Sprint(target, i)
					table[key] = append(table[key], r)
					mu.Unlock()
					if !r.found {
						return // once is enough
					}
				}
			})
		}
	}
	wg.Wait()

	fmt.Printf("Time until the error is found, median of 5, or the number of attempts within %d s\n\n%-14s", limit, "")
	for _, e := range errors {
		fmt.Printf("%22s", e)
	}
	fmt.Println()
	for _, target := range targets {
		fmt.Printf("%-14s", target)
		for i := range errors {
			rs := table[fmt.Sprint(target, i)]
			last := rs[len(rs)-1]
			if !last.found {
				fmt.Printf("%22s", "- ("+last.execs+")")
				continue
			}
			slices.SortFunc(rs, func(a, b result) int { return int(a.time - b.time) })
			fmt.Printf("%22s", rs[len(rs)/2].time.Round(10*time.Millisecond))
		}
		fmt.Println()
	}
	if n := falseAlarms.Load(); n > 0 {
		fmt.Printf("\n%d runs ended with FAIL and \"context deadline exceeded\", without an input. Not counted.\n", n)
	}
	fmt.Println("\nWhat it found")
	for i, e := range errors {
		fmt.Printf("  %-14s%s\n", e, table[fmt.Sprint("FuzzSame", i)][0].input)
	}
}
