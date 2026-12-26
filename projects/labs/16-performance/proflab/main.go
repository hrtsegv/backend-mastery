// Command proflab asks two questions about CPU profiles. How exact is a share of 5%, if the
// profile has 100 samples, or 1,000? And who pays for garbage: is the cost of a function that
// allocates really the number next to its name?
//
//	go run ./16-performance/proflab      # about 45 s, no server needed
package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

//go:noinline
func discount() { load.Burn(50 * time.Microsecond) }

//go:noinline
func everythingElse() { load.Burn(950 * time.Microsecond) }

// ---------------------------------------------------------------- reading a profile

type profile struct {
	samples float64
	cum     map[string]float64 // share of the samples in which the function was on the stack
}

var topLine = regexp.MustCompile(`^\s*\S+\s+\S+%\s+\S+%\s+(\S+?)s?\s+([\d.]+)%\s+(\S+)`)

// record profiles f and lets `go tool pprof` read the result.
func record(f func()) profile {
	file := filepath.Join(os.TempDir(), fmt.Sprintf("proflab-%d.pprof", os.Getpid()))
	defer os.Remove(file)
	w, err := os.Create(file)
	if err != nil {
		log.Fatal(err)
	}
	if err := pprof.StartCPUProfile(w); err != nil {
		log.Fatal(err)
	}
	f()
	pprof.StopCPUProfile()
	w.Close()
	out, err := exec.Command("go", "tool", "pprof", "-top", "-cum", "-nodecount=100000", "-nodefraction=0", "-sample_index=samples", file).Output()
	if err != nil {
		log.Fatalf("go tool pprof: %v", err)
	}
	p := profile{cum: map[string]float64{}}
	for _, l := range strings.Split(string(out), "\n") {
		if _, after, ok := strings.Cut(l, "% of "); ok && strings.HasPrefix(l, "Showing") {
			p.samples, _ = strconv.ParseFloat(strings.Fields(after)[0], 64)
		}
		if m := topLine.FindStringSubmatch(l); m != nil {
			p.cum[m[3]], _ = strconv.ParseFloat(m[2], 64)
		}
	}
	return p
}

func (p profile) of(name string) float64 {
	for k, v := range p.cum {
		if strings.HasSuffix(k, name) {
			return v
		}
	}
	return 0
}

func onCores(n int, d time.Duration, f func()) {
	var wg sync.WaitGroup
	end := time.Now().Add(d)
	for range n {
		wg.Go(func() {
			for time.Now().Before(end) {
				f()
			}
		})
	}
	wg.Wait()
}

func precision() {
	fmt.Println("1. A function that uses exactly 5% of the CPU, in 12 profiles each")
	fmt.Printf("   %-34s %10s   %-22s %s\n", "", "samples", "measured share", "expected (±2 standard deviations)")
	for _, c := range []struct {
		name  string
		cores int
		d     time.Duration
	}{
		{"30 s of a service that uses 3%", 1, 900 * time.Millisecond},
		{"10 s of a busy core", 8, 1250 * time.Millisecond},
	} {
		var shares []float64
		n := 0.0
		for range 12 {
			p := record(func() { onCores(c.cores, c.d, func() { discount(); everythingElse() }) })
			shares = append(shares, p.of("main.discount"))
			n += p.samples / 12
		}
		slices.Sort(shares)
		sd := 100 * math.Sqrt(0.05*0.95/n)
		fmt.Printf("   %-34s %10.0f   %4.1f%% to %4.1f%%         %4.1f%% to %4.1f%%\n", c.name, n, shares[0], shares[len(shares)-1], max(0, 5-2*sd), 5+2*sd)
	}
}

// ---------------------------------------------------------------- who pays for garbage

type entry struct {
	name  string
	tags  []string
	price *int
	next  *entry
}

var (
	cache  []*entry // what the service keeps in memory anyway
	result atomic.Int64
)

// export builds a small tree of objects, looks at them, and throws them away.
//
//go:noinline
func export() {
	var head *entry
	for i := range 400 {
		p := i
		head = &entry{name: strconv.Itoa(i + 100_000), tags: []string{"a", "b"}, price: &p, next: head}
	}
	n := 0
	for e := head; e != nil; e = e.next {
		n += *e.price + len(e.name) + len(e.tags)
	}
	result.Add(int64(n))
}

// exportLean gives the same answer without keeping anything.
//
//go:noinline
func exportLean() {
	n := 0
	var b [20]byte
	for i := range 400 {
		n += i + len(strconv.AppendInt(b[:0], int64(i+100_000), 10)) + 2
	}
	result.Add(int64(n))
}

//go:noinline
func search() { load.Burn(60 * time.Microsecond) }

func cpuSeconds() (total, gc float64) {
	s := []metrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}, {Name: "/cpu/classes/gc/total:cpu-seconds"}}
	metrics.Read(s)
	return s[0].Value.Float64() + s[1].Value.Float64(), s[1].Value.Float64()
}

func garbage() {
	const requests = 120_000
	for i := range 1_500_000 { // about 150 MB of small objects that stay
		p := i
		cache = append(cache, &entry{name: strconv.Itoa(i), tags: []string{"x"}, price: &p})
	}
	runtime.GC()
	do := func(exp func()) (profile, float64, float64) {
		runtime.GC()
		before, gcBefore := cpuSeconds()
		p := record(func() {
			var wg sync.WaitGroup
			var next atomic.Int64
			for range 4 {
				wg.Go(func() {
					for next.Add(1) <= requests {
						search()
						exp()
					}
				})
			}
			wg.Wait()
		})
		runtime.GC() // brings the metrics up to date
		after, gcAfter := cpuSeconds()
		return p, after - before, gcAfter - gcBefore
	}
	p, total, gc := do(export)
	q, lean, leanGC := do(exportLean)
	runtime.KeepAlive(cache)

	fmt.Printf("\n2. %d requests, each with a search and an export. The export allocates\n", requests)
	fmt.Printf("   in the profile (with everything that is called):  search %.0f%%, export %.0f%%\n", p.of("main.search"), p.of("main.export"))
	fmt.Printf("     inside export: malloc %.0f%%, of which helping the collector %.0f%%\n", p.of("runtime.mallocgc"), p.of("runtime.gcAssistAlloc"))
	fmt.Printf("     under nobody's name: the collector in the background %.0f%%\n", p.of("runtime.gcBgMarkWorker"))
	fmt.Printf("   CPU used: %.1f s, of it %.1f s for the collector\n", total, gc)
	fmt.Printf("   without the garbage: %.1f s, of it %.1f s for the collector. Saved: %.0f%%\n", lean, leanGC, 100*(1-lean/total))
	fmt.Printf("     search is now %.0f%% of the profile, although nobody touched it\n", q.of("main.search"))
}

func main() {
	load.CheckPower()
	load.Calibrate()
	debug.SetGCPercent(100)
	precision()
	garbage()
}
