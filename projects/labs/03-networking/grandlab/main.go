//go:build linux

// grandlab reproduces the incident of the Stage 1 grand checkpoint, 75 times
// faster than in the story: a rates service, the quote service that calls it
// through a pool of 64 connections, and a load balancer that gives up after a
// while. The three run as separate processes, so that the quote service can be
// examined from outside like any other.
//
//	go run ./03-networking/grandlab                # the incident, 70 s
//	go run ./03-networking/grandlab -impl fixed    # the same load on the fixed client
//	go run ./03-networking/grandlab -one           # the life of one connection, 85 s
//
// While it runs, in another shell:
//
//	ss -tanp | grep quoted
//
// SPOILER: read the source and its output only after Part 1 of the checkpoint.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"backend-mastery/labs/03-networking/grandlab/quote"
)

var (
	impl     = flag.String("impl", "flawed", "quote service to run: flawed or fixed")
	rate     = flag.Float64("rate", 400, "requests per second")
	pool     = flag.Int("pool", 64, "connections that the quote service may open to rates")
	latency  = flag.Duration("latency", 40*time.Millisecond, "mean latency of rates")
	unknown  = flag.Duration("unknown", time.Second, "time between requests for an unknown currency")
	patience = flag.Duration("patience", 2*time.Second, "the load balancer gives up after this")
	seconds  = flag.Int("seconds", 70, "length of the run")
	one      = flag.Bool("one", false, "follow a single connection instead")
	role     = flag.String("role", "", "internal: rates or quoted")
	upstream = flag.String("upstream", "", "internal: address of rates")
)

func main() {
	flag.Parse()
	if *role != "" {
		// The name that ss shows is the kernel's and not Args[0], and only the
		// process itself may change it.
		os.WriteFile("/proc/self/comm", []byte(*role), 0)
	}
	switch *role {
	case "rates":
		runRates()
	case "quoted":
		runQuoted()
	default:
		if *one {
			followOne()
			return
		}
		incident()
	}
}

// ---- the two services ----

func listen() net.Listener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Println(ln.Addr()) // the parent reads the address from our standard output
	return ln
}

func runRates() {
	var mu sync.Mutex
	var took []time.Duration
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rates/{cur}", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Between 0.6 and 1.4 times the mean.
		time.Sleep(time.Duration((0.6 + 0.8*rand.Float64()) * float64(*latency)))
		if r.PathValue("cur") == "XXX" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":"unknown currency"}`)
		} else {
			io.WriteString(w, `{"rate":1.08}`)
		}
		mu.Lock()
		took = append(took, time.Since(start))
		mu.Unlock()
	})
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		t := took
		took = nil
		mu.Unlock()
		json.NewEncoder(w).Encode(stats{len(t), percentile(t, 0.99)})
	})
	srv := &http.Server{Handler: mux, IdleTimeout: 3 * time.Second}
	srv.Serve(listen())
}

type stats struct {
	Requests int
	P99      time.Duration
}

func runQuoted() {
	client := quote.NewClient(*pool)
	var rates quote.Rates = &quote.Flawed{Base: "http://" + *upstream, HTTP: client}
	if *impl == "fixed" {
		rates = &quote.Fixed{Base: "http://" + *upstream, HTTP: client, Timeout: *patience / 2}
	}
	(&http.Server{Handler: quote.Handler(rates)}).Serve(listen())
}

// start runs this program again in another role and returns its address.
func start(name string, args ...string) (addr string, pid int, stop func()) {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	cmd := exec.Command(exe, append([]string{"-role", name}, args...)...)
	cmd.Args[0] = name
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.StdoutPipe()
	if err != nil {
		panic(err)
	}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(line), cmd.Process.Pid, func() { cmd.Process.Kill(); cmd.Wait() }
}

// ---- the incident ----

func incident() {
	ratesAddr, _, stopRates := start("rates", "-latency", latency.String())
	defer stopRates()
	quoteAddr, pid, stopQuoted := start("quoted", "-impl", *impl, "-upstream", ratesAddr,
		"-pool", strconv.Itoa(*pool), "-patience", patience.String())
	defer stopQuoted()

	fmt.Printf("%s client, pool %d, %g requests/s, rates answers in %v on average,\n", *impl, *pool, *rate, *latency)
	fmt.Printf("one unknown currency every %v, the balancer gives up after %v; quoted is process %d\n\n", *unknown, *patience, pid)
	fmt.Printf("%4s | %7s %7s %8s | %15s | %15s | %14s | %12s\n", "", "p50", "p99", "gave up",
		"from balancer", "to rates", "quoted holds", "rates sees")
	fmt.Printf("%4s | %7s %7s %8s | %7s %7s | %7s %7s | %6s %7s | %5s %6s\n", "s", "ms", "ms", "/s",
		"ESTAB", "CL-WAIT", "ESTAB", "CL-WAIT", "socks", "no ss", "req/s", "p99 ms")

	const every = 5
	lb := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4096}, Timeout: *patience}
	var mu sync.Mutex
	var took []time.Duration
	gaveUp := 0
	send := func(cur string) {
		start := time.Now()
		resp, err := lb.Get("http://" + quoteAddr + "/quote?cur=" + cur)
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		mu.Lock()
		took = append(took, time.Since(start))
		if err != nil {
			gaveUp++
		}
		mu.Unlock()
	}
	begin := time.Now()
	go func() { // an open system: arrivals do not wait for answers
		next := begin
		for {
			next = next.Add(time.Duration(rand.ExpFloat64() / *rate * float64(time.Second)))
			time.Sleep(time.Until(next))
			go send("EUR")
		}
	}()
	go func() {
		for range time.Tick(*unknown) {
			go send("XXX")
		}
	}()
	for t := every; t <= *seconds; t += every {
		time.Sleep(time.Until(begin.Add(time.Duration(t) * time.Second)))
		mu.Lock()
		window, lost := took, gaveUp
		took, gaveUp = nil, 0
		mu.Unlock()
		var up stats
		if resp, err := http.Get("http://" + ratesAddr + "/stats"); err == nil {
			json.NewDecoder(resp.Body).Decode(&up)
			resp.Body.Close()
		}
		in, out, socks, unseen := look(pid, port(quoteAddr), port(ratesAddr))
		ms := func(d time.Duration) float64 { return float64(d) / 1e6 }
		fmt.Printf("%4d | %7.0f %7.0f %8.0f | %7d %7d | %7d %7d | %6d %7d | %5d %6.0f\n", t,
			ms(percentile(window, 0.5)), ms(percentile(window, 0.99)), float64(lost)/every,
			in["ESTAB"], in["CLOSE-WAIT"], out["ESTAB"], out["CLOSE-WAIT"], socks, unseen,
			up.Requests/every, ms(up.P99))
	}
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	d = slices.Clone(d)
	slices.Sort(d)
	return d[int(p*float64(len(d)-1))]
}

func port(addr string) int {
	_, p, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(p)
	return n
}

// ---- looking at a process from outside, as ss and ls -l /proc/PID/fd do ----

var tcpStates = map[string]string{"01": "ESTAB", "04": "FIN-WAIT-1", "05": "FIN-WAIT-2", "06": "TIME-WAIT",
	"07": "CLOSE", "08": "CLOSE-WAIT", "09": "LAST-ACK", "0A": "LISTEN", "0B": "CLOSING"}

type socket struct {
	local, remote int
	state, inode  string
}

func tcpSockets() []socket {
	b, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		panic(err)
	}
	var s []socket
	for _, l := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) < 10 {
			continue
		}
		p := func(a string) int {
			n, _ := strconv.ParseInt(a[strings.IndexByte(a, ':')+1:], 16, 32)
			return int(n)
		}
		s = append(s, socket{p(f[1]), p(f[2]), tcpStates[f[3]], f[9]})
	}
	return s
}

// look counts the process's sockets by state: those accepted on the port in, those
// connected to the port out, all socket descriptors, and the descriptors whose
// socket the kernel no longer lists.
func look(pid, in, out int) (accepted, dialled map[string]int, socks, unseen int) {
	held := map[string]bool{}
	dir := fmt.Sprintf("/proc/%d/fd/", pid)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if l, err := os.Readlink(dir + e.Name()); err == nil && strings.HasPrefix(l, "socket:[") {
			held[strings.Trim(l, "socket:[]")] = true
		}
	}
	socks = len(held)
	accepted, dialled = map[string]int{}, map[string]int{}
	for _, s := range tcpSockets() {
		if !held[s.inode] {
			continue
		}
		delete(held, s.inode)
		if s.local == in {
			accepted[s.state]++
		} else if s.remote == out {
			dialled[s.state]++
		}
	}
	return accepted, dialled, socks, len(held)
}

// ---- one connection ----

// followOne leaks a single connection and prints both of its ends whenever one of
// them changes. The server's idle timeout is 3 s; the other times are the kernel's.
func followOne() {
	ratesAddr, _, stop := start("rates", "-latency", "1ms")
	defer stop()
	client := quote.NewClient(1)
	begin := time.Now()
	resp, err := client.Get("http://" + ratesAddr + "/rates/XXX")
	if err != nil {
		panic(err)
	}
	p := port(ratesAddr)
	fmt.Printf("status %d, body neither read nor closed; server's idle timeout 3 s\n\n", resp.StatusCode)
	fmt.Printf("%7s  %-12s %-12s %s\n", "", "our end", "their end", "our descriptor")
	last := ""
	for time.Since(begin) < 85*time.Second {
		ours, theirs := "not listed", "not listed"
		for _, s := range tcpSockets() {
			if s.state == "LISTEN" {
				continue
			}
			if s.remote == p {
				ours = s.state
			} else if s.local == p {
				theirs = s.state
			}
		}
		_, _, socks, _ := look(os.Getpid(), 0, p)
		now := fmt.Sprintf("%-12s %-12s %s", ours, theirs, map[bool]string{true: "open", false: "closed"}[socks > 0])
		if now != last {
			fmt.Printf("%6.1fs  %s\n", time.Since(begin).Seconds(), now)
			last = now
		}
		time.Sleep(100 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+ratesAddr+"/rates/EUR", nil)
	_, err = client.Do(req)
	fmt.Printf("\nthe next request, through a pool of 1: %v\n", err)
	resp.Body.Close()
}
