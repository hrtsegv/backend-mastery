package gatetest

import (
	"flag"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	seeds = flag.Int("seeds", 100, "runs for each level")
	only  = flag.String("only", "", "only the planted errors with this in their name")
	most  = flag.Int("find", 300, "at most so many runs until a planted error has to be found")
)

func TestLevels(t *testing.T) {
	for _, level := range Levels {
		t.Run(level, func(t *testing.T) {
			rep := Suite(t, level, *seeds, refNew(""))
			t.Logf("%d runs: %+v", *seeds, rep)
			if rep.Answered == 0 || rep.Visits == 0 {
				t.Fatal("nothing has happened")
			}
		})
	}
}

var plants = []struct {
	level string
	plant plant
}{
	{"forward", "unpacks answers"},
	{"forward", "writes the path anew"},
	{"forward", "loses strange questions"},
	{"forward", "takes the shortest prefix"},
	{"forward", "forgets the log for refusals"},
	{"forward", "sets its header too early"},
	{"readers", "decides by the decoded path"},
	{"identity", "believes X-Customer on public routes"},
	{"identity", "believes the forwarded address"},
	{"identity", "removes connection headers too late"},
	{"identity", "remembers dead tokens"},
	{"identity", "remembers for an hour"},
	{"identity", "checks every time"},
	{"faults", "repeats everything"},
	{"faults", "lets the Transport repeat"},
	{"faults", "never repeats"},
	{"faults", "always says no"},
	{"faults", "gives up after one instance"},
	{"faults", "tries again after a timeout"},
	{"faults", "no limit for connecting"},
	{"faults", "hides that something is missing"},
	{"faults", "goes on without the customer"},
	{"faults", "leaves nobody to ask"},
	{"faults", "a budget without a minimum"},
	{"limits", "counts by connection"},
	{"limits", "no limit for a service"},
	{"limits", "lets them wait"},
	{"limits", "loses places"},
	{"changes", "looks at the table twice"},
	{"changes", "keeps the caller's table"},
	{"changes", "accepts wrong tables"},
	{"changes", "keeps old connections"},
	{"stopping", "stops at once"},
	{"stopping", "leaves connections behind"},
}

func TestPlantedErrors(t *testing.T) {
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for _, p := range plants {
		if !strings.Contains(string(p.plant), *only) || raceOn && p.plant == "keeps the caller's table" { // that one is a race
			continue
		}
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			for seed := 1; seed <= *most; seed++ {
				if _, err := one(t, Options{Seed: uint64(seed), Level: p.level}, refNew(p.plant)); err != nil {
					text := err.Error()
					if i := strings.LastIndex(text, "=> "); i >= 0 {
						text = text[i:]
					}
					t.Logf("%-9s %-38s %3d  %s", p.level, p.plant, seed, strings.SplitN(text, "\n", 2)[0])
					return
				}
			}
			t.Errorf("%s: %q wasn't found in %d runs", p.level, p.plant, *most)
		})
	}
	wg.Wait()
}
