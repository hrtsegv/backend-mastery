// Command flakelab runs nine flaky tests under eight conditions. Each cause has a condition
// that brings it out, and that's how you find it. Then it calculates what repeating does.
//
//	go run ./18-testing/flakelab    # 15 s
package main

import (
	"bytes"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sync"
	"time"
)

const runs = 50

var names = []string{"A", "C", "D", "E", "F", "G", "H", "I"}

var why = map[string]string{
	"A": "waits for a fixed time", "C": "needs another test", "D": "order of a map", "E": "fixed port",
	"F": "date and time zone", "G": "chance", "H": "data race in the code", "I": "never gives back",
}

type condition struct {
	name string
	race bool
	args []string
	env  string
	load bool
	two  bool // two processes at the same time
	each bool // every test in a process of its own
	runs int  // 0: as many as usual
}

var conditions = []condition{
	{name: "as usual"},
	{name: "alone", each: true},
	{name: "-shuffle", args: []string{"-test.shuffle=on"}},
	{name: "-count=110", args: []string{"-test.count=110"}, runs: 10},
	{name: "-race", race: true},
	{name: "busy CPU", load: true},
	{name: "two at once", two: true},
	{name: "UTC+14/-12", env: "zones"},
}

var failed = regexp.MustCompile(`(?m)^--- FAIL: Test(\w)`)

// run returns the tests that failed at least once.
func run(bin string, args []string, env ...string) map[string]bool {
	cmd := exec.Command(bin, append([]string{"-test.v=false"}, args...)...)
	cmd.Env = append(append(os.Environ(), "FLAKY=1"), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Run()
	bad := map[string]bool{}
	for _, m := range failed.FindAllStringSubmatch(out.String(), -1) {
		bad[m[1]] = true
	}
	return bad
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "burn" {
		spin()
		return
	}
	dir, err := os.MkdirTemp("", "flakelab")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var wg sync.WaitGroup
	for _, race := range []bool{false, true} {
		wg.Go(func() {
			args := []string{"test", "-c", "-o", fmt.Sprint(dir, "/", race)}
			if race {
				args = append(args, "-race")
			}
			if out, err := exec.Command("go", append(args, "backend-mastery/labs/18-testing/flakelab/flaky")...).CombinedOutput(); err != nil {
				log.Fatalf("%v: %s", err, out)
			}
		})
	}
	wg.Wait()

	table := map[string][]int{}
	for _, c := range conditions {
		bin := fmt.Sprint(dir, "/", c.race)
		count := map[string]int{}
		add := func(bad map[string]bool) {
			for n := range bad {
				count[n]++
			}
		}
		stop := func() {}
		if c.load {
			stop = burn()
		}
		n := runs
		if c.runs > 0 {
			n = c.runs
		}
		for i := range n {
			switch {
			case c.each:
				for _, n := range names {
					add(run(bin, []string{"-test.run", "^Test" + n + "$"}))
				}
			case c.two:
				var other sync.WaitGroup
				other.Go(func() { run(bin, nil) })
				add(run(bin, nil))
				other.Wait()
			case c.env == "zones":
				add(run(bin, nil, "TZ="+[]string{"Pacific/Kiritimati", "Etc/GMT+12"}[i%2]))
			default:
				add(run(bin, c.args))
			}
		}
		stop()
		for _, name := range names {
			table[name] = append(table[name], 100*count[name]/n)
		}
	}
	fmt.Printf("1. In how many percent of the runs does the test fail? (%d runs, 10 with -count)\n\n%-28s", runs, "")
	for _, c := range conditions {
		fmt.Printf("%13s", c.name)
	}
	fmt.Println()
	for _, n := range names {
		fmt.Printf("%s  %-25s", n, why[n])
		for _, x := range table[n] {
			if x == 0 {
				fmt.Printf("%14s", "·")
				continue
			}
			fmt.Printf("%12d%%", x)
		}
		fmt.Println()
	}
	statistics()
}

// burn starts this program again, with four threads per processor that only calculate. It
// returns a function that ends it.
func burn() func() {
	self, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	cmd := exec.Command(self, "burn")
	if err := cmd.Start(); err != nil {
		log.Fatal(err)
	}
	return func() { cmd.Process.Kill(); cmd.Wait() }
}

func spin() {
	n := 4 * runtime.NumCPU()
	runtime.GOMAXPROCS(n)
	for range n {
		go func() {
			for {
			}
		}()
	}
	time.Sleep(2 * time.Minute) // if nobody ends it
}

func statistics() {
	const tests, flakes, p = 1000, 20, 0.01
	fmt.Printf("\n2. %d tests, %d of them fail in 1%% of the runs without a reason.\n   And one real error in the code shows itself in 10%% of the runs.\n", tests, flakes)
	fmt.Printf("   %-26s%22s%26s\n", "", "red without a reason", "the real error is seen")
	for _, k := range []int{1, 2, 3} {
		red := 1 - math.Pow(1-math.Pow(p, float64(k)), flakes)
		fmt.Printf("   %-26s%21.3g%%%25.3g%%\n", fmt.Sprintf("red after %d failures", k), 100*red, 100*math.Pow(0.1, float64(k)))
	}

	fmt.Println("\n3. How often must it pass before you may believe that it's repaired? (95%)")
	for _, p := range []float64{0.5, 0.1, 0.01, 0.001} {
		fmt.Printf("   it failed in %5.1f%% of the runs: %5.0f times\n", 100*p, math.Ceil(math.Log(0.05)/math.Log(1-p)))
	}
	// In a search over 10 steps, the commit in the middle contains the error in half of the
	// steps. There, the test has to notice it. So the search is right with ((1+q)/2)^10, where
	// q is the probability that at least one of the runs fails.
	fmt.Println("\n4. Searching the guilty one of 1,000 commits (10 steps)")
	for _, p := range []float64{1, 0.5, 0.1, 0.02} {
		n := 1.0
		if p < 1 {
			q := 2*math.Pow(0.95, 0.1) - 1
			n = math.Ceil(math.Log(1-q) / math.Log(1-p))
		}
		fmt.Printf("   the test fails in %3.0f%% of the runs: right with one run per step: %5.1f%%. For 95%%: %3.0f runs per step\n", 100*p, 100*math.Pow((1+p)/2, 10), n)
	}
}
