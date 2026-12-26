//go:build linux

// grandlab reproduces the incident of the Stage 2 grand checkpoint: a catalog
// service that merges concurrent fetches of the same product, one very popular
// product, and one malformed answer from the backend after ten seconds. The
// service runs as a process of its own with 4 Ps and a memory limit, so that its
// numbers do not include the load generator's.
//
//	go run ./06-go-production/grandlab                 # the incident, 60 s, needs about 4 GiB
//	go run ./06-go-production/grandlab -impl fixed     # the same load and the same bad answer
//	go run ./06-go-production/grandlab -forget 25s     # remove the stuck key by hand after 25 s
//	go run ./06-go-production/grandlab -impl pr -fail 0.002 # the pull request, 1 backend error in 500
//
// It leaves the goroutine profile, the heap profile and the GC trace in the
// directory it prints.
// Built with GOEXPERIMENT=goroutineleakprofile, it also asks for that profile.
//
// SPOILER: package flight holds the fix and the pull request of the review. Keep
// all of this closed until Part 5 of the checkpoint.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"backend-mastery/labs/06-go-production/grandlab/flight"
)

var (
	impl     = flag.String("impl", "flawed", "flight version: flawed, pr or fixed")
	hot      = flag.Int("hot", 2000, "requests per second for the popular product")
	cold     = flag.Int("cold", 1000, "requests per second for the 10,000 other products")
	badAt    = flag.Duration("bad", 10*time.Second, "when the backend sends one malformed answer for the popular product")
	fail     = flag.Float64("fail", 0, "share of backend calls that return an error")
	forget   = flag.Duration("forget", 0, "remove the popular key from the flight group at this time")
	memlimit = flag.String("memlimit", "3GiB", "GOMEMLIMIT of the service")
	seconds  = flag.Int("seconds", 60, "length of the run")
	patience = flag.Duration("patience", 2*time.Second, "clients give up after this")
	serve    = flag.Bool("serve", false, "internal: be the service")
)

func main() {
	flag.Parse()
	if *serve {
		service()
		return
	}
	drive()
}

// ---- the service ----

const hosts = 8 // loopback addresses to listen on: one has too few ports for 80,000 connections

// product is what the backend stores: a 4-byte length and that many bytes.
func backend(ctx context.Context, id string, malformed bool) ([]byte, error) {
	select {
	case <-time.After(20 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	b := make([]byte, 4+2048)
	binary.BigEndian.PutUint32(b, 2048)
	copy(b[4:], id)
	if rand.Float64() < *fail {
		return nil, errors.New("backend: status 503")
	}
	if malformed {
		// Cut off on the way. The capacity must shrink too, as it would in a buffer
		// read from the network: Go lets a slice expression reach past the length,
		// up to the capacity, and decode would return stale bytes and not panic.
		b = b[:1000:1000]
	}
	return b, nil
}

func decode(b []byte) []byte {
	n := binary.BigEndian.Uint32(b)
	return b[4 : 4+n] // panics when b is shorter than it claims
}

func service() {
	var group flight.Group
	flawed := flight.NewFlawed()
	switch *impl {
	case "flawed":
		group = flawed
	case "pr":
		group = flight.NewPR(64)
	default:
		group = flight.NewFixed(64, time.Second)
	}
	// The service's ordinary live heap: 200 MiB of static catalog data.
	static := make([][]byte, 100_000)
	for i := range static {
		static[i] = make([]byte, 2<<10)
	}
	session := bytes.Repeat([]byte("s"), 12<<10) // read from a session store in real life
	var malformed atomic.Bool
	time.AfterFunc(*badAt, func() { malformed.Store(true) })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /products/{id}", func(w http.ResponseWriter, r *http.Request) {
		// What a request carries while it waits: the session and the page so far.
		page := make([]byte, 0, 16<<10)
		page = append(page, `{"session":"`...)
		page = append(page, session...)
		page = append(page, `","product":"`...)
		id := r.PathValue("id")
		v, err := group.Do(r.Context(), id, func(ctx context.Context) ([]byte, error) {
			b, err := backend(ctx, id, id == "p-1" && malformed.CompareAndSwap(true, false))
			if err != nil {
				return nil, err
			}
			return decode(b), nil
		})
		if err != nil {
			http.Error(w, "product unavailable", http.StatusServiceUnavailable)
			return
		}
		page = append(page, v...)
		page = append(page, static[rand.IntN(len(static))][:64]...)
		w.Write(append(page, `"}`...))
	})
	srv := &http.Server{Handler: mux, ErrorLog: log.New(os.Stderr, "", log.LstdFlags)}

	admin := http.DefaultServeMux // has /debug/pprof
	admin.HandleFunc("POST /forget", func(w http.ResponseWriter, r *http.Request) { flawed.Forget("p-1") })
	admin.HandleFunc("GET /runtime", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(sample()) })

	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go srv.Serve(first)
	_, port, _ := net.SplitHostPort(first.Addr().String())
	for i := 2; i <= hosts; i++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.%d:%s", i, port))
		if err != nil {
			panic(err)
		}
		go srv.Serve(ln)
	}
	fmt.Println(port, adminLn.Addr())
	http.Serve(adminLn, admin)
}

// numbers are the runtime metrics that tell this story.
type numbers struct {
	Goroutines, GCs                   uint64
	Live, Stacks, Total               uint64
	CPUTotal, CPUIdle, CPUGC, CPUHelp float64
}

func sample() numbers {
	s := []metrics.Sample{
		{Name: "/sched/goroutines:goroutines"}, {Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"},
		{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"},
		{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"},
		{Name: "/cpu/classes/gc/total:cpu-seconds"}, {Name: "/cpu/classes/gc/mark/assist:cpu-seconds"},
	}
	metrics.Read(s)
	u := func(i int) uint64 { return s[i].Value.Uint64() }
	f := func(i int) float64 { return s[i].Value.Float64() }
	return numbers{u(0), u(1), u(2), u(3), u(4) - u(5), f(6), f(7), f(8), f(9)}
}

// ---- the load and the report ----

func drive() {
	dir, err := os.MkdirTemp("", "grandlab")
	if err != nil {
		panic(err)
	}
	trace, err := os.Create(filepath.Join(dir, "stderr.txt"))
	if err != nil {
		panic(err)
	}
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	cmd := exec.Command(exe, "-serve", "-impl", *impl, "-bad", badAt.String(), "-fail", fmt.Sprint(*fail))
	cmd.Env = append(os.Environ(), "GOMAXPROCS=4", "GOMEMLIMIT="+*memlimit, "GODEBUG=gctrace=1")
	cmd.Stderr = trace
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.StdoutPipe()
	if err != nil {
		panic(err)
	}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	var port, admin string
	if _, err := fmt.Fscan(bufio.NewReader(out), &port, &admin); err != nil {
		panic(err)
	}

	fmt.Printf("%s: %d requests/s for one product, %d for 10,000 others; 4 Ps, GOMEMLIMIT=%s\n", *impl, *hot, *cold, *memlimit)
	fmt.Printf("one malformed answer at %v; clients give up after %v; files in %s\n\n", *badAt, *patience, dir)
	fmt.Printf("%3s | %10s %8s %8s %8s | %5s %6s %6s %6s | %7s %7s %8s | %8s\n", "", "", "live", "stacks", "", "", "CPUs", "GC's", "of it", "others", "others", "others", "popular")
	fmt.Printf("%3s | %10s %8s %8s %8s | %5s %6s %6s %6s | %7s %7s %8s | %8s\n", "s", "goroutines", "MiB", "MiB", "RSS MiB", "GC/s", "used", "share", "assist", "p50 ms", "p99 ms", "failed/s", "failed/s")

	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 1000}, Timeout: *patience}
	var mu sync.Mutex
	var took []time.Duration
	var failed, othersFailed atomic.Int64
	send := func(id string, popular bool) {
		start := time.Now()
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.%d:%s/products/%s", 1+rand.IntN(hosts), port, id))
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		bad := err != nil || resp.StatusCode != http.StatusOK
		if popular {
			if bad {
				failed.Add(1)
			}
			return
		}
		if bad {
			othersFailed.Add(1)
		}
		mu.Lock()
		took = append(took, time.Since(start))
		mu.Unlock()
	}
	begin := time.Now()
	arrive := func(rate int, f func()) {
		next := begin
		for {
			next = next.Add(time.Duration(rand.ExpFloat64() / float64(rate) * float64(time.Second)))
			time.Sleep(time.Until(next))
			go f()
		}
	}
	go arrive(*hot, func() { send("p-1", true) })
	go arrive(*cold, func() { send("p-"+strconv.Itoa(2+rand.IntN(10000)), false) })
	if *forget > 0 {
		time.AfterFunc(*forget, func() {
			if resp, err := http.Post("http://"+admin+"/forget", "", nil); err == nil {
				resp.Body.Close()
			}
		})
	}

	const every = 5
	var last numbers
	for t := every; t <= *seconds; t += every {
		time.Sleep(time.Until(begin.Add(time.Duration(t) * time.Second)))
		var n numbers
		if resp, err := http.Get("http://" + admin + "/runtime"); err == nil {
			json.NewDecoder(resp.Body).Decode(&n)
			resp.Body.Close()
		}
		mu.Lock()
		window := took
		took = nil
		mu.Unlock()
		// The runtime updates its CPU metrics at the end of each cycle, so a row
		// without a finished cycle has none.
		cpu := fmt.Sprintf("%6s %6s %6s", "-", "-", "-")
		if n.GCs > last.GCs {
			used := (n.CPUTotal - n.CPUIdle) - (last.CPUTotal - last.CPUIdle)
			gc := n.CPUGC - last.CPUGC
			cpu = fmt.Sprintf("%6.1f %5.0f%% %5.0f%%", 4*used/(n.CPUTotal-last.CPUTotal), 100*gc/used, 100*(n.CPUHelp-last.CPUHelp)/gc)
		}
		fmt.Printf("%3d | %10d %8d %8d %8d | %5.1f %s | %7.0f %7.0f %8d | %8d\n", t, n.Goroutines, n.Live>>20, n.Stacks>>20, rss(cmd.Process.Pid)>>20,
			float64(n.GCs-last.GCs)/every, cpu,
			float64(percentile(window, 0.5))/1e6, float64(percentile(window, 0.99))/1e6, othersFailed.Swap(0)/every, failed.Swap(0)/every)
		last = n
	}

	fmt.Println()
	profile := fetch(admin, "goroutine?debug=1", filepath.Join(dir, "goroutine.txt"))
	summarize("goroutine profile", profile)
	fetch(admin, "heap", filepath.Join(dir, "heap.pb.gz"))
	if leak := fetch(admin, "goroutineleak?debug=1", filepath.Join(dir, "goroutineleak.txt")); strings.Contains(leak, "total") {
		summarize("goroutine leak profile", leak)
	}
	lines, _ := os.ReadFile(trace.Name())
	for _, l := range regexp.MustCompile(`(?m)^.*http: panic serving.*$`).FindAllString(string(lines), 3) {
		fmt.Println(l)
	}
}

func fetch(admin, name, file string) string {
	resp, err := http.Get("http://" + admin + "/debug/pprof/" + name)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	os.WriteFile(file, b, 0o644)
	return string(b)
}

// summarize prints the head of a goroutine profile and its largest group.
func summarize(title, p string) {
	parts := strings.SplitN(p, "\n\n", 2)
	fmt.Printf("%s\n%s\n\n", title, parts[0])
}

func rss(pid int) int {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n * os.Getpagesize()
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	slices.Sort(d)
	return d[int(p*float64(len(d)-1))]
}
