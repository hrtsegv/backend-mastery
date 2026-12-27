//go:build linux

// Command gatelab measures what each step of an API gateway costs, with real processes and real HTTP.
// Then forty teams change the routes, twelve of these changes are wrong, and four checks look at them.
//
//	go run ./20-system-design/gatelab             # 45 s, Linux
//	go run ./20-system-design/gatelab -changes    # 2 s, only the second part
package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	teams     = 40
	perTeam   = 30 // routes
	customers = 1000
	clients   = 64
)

func main() {
	role := flag.String("role", "", "internal: this process is the service or the gateway")
	steps := flag.Int("steps", 0, "internal: what the gateway does")
	to := flag.String("to", "", "internal: the address of the service")
	changes := flag.Bool("changes", false, "only the second part")
	flag.Parse()
	switch *role {
	case "service":
		serve(service())
	case "gateway":
		serve(gateway(*to, *steps))
	default:
		if !*changes {
			costs()
		}
		mistakes()
	}
}

// ---- the routes. Both parts use the same function to find one

type route struct {
	Prefix  string `json:"prefix"`
	Service string `json:"service"`
	Public  bool   `json:"public"`   // no token needed
	PerSec  int    `json:"per_sec"`  // requests, for all customers together
	Timeout string `json:"timeout"`  // "2s"
	MaxBody int    `json:"max_body"` // bytes
	Strip   string `json:"strip"`    // what's cut off before the service sees the path

	team string
}

type table map[string]*route

// find looks for the longest prefix that ends at a slash.
func (t table) find(path string) *route {
	for {
		if r, ok := t[path]; ok {
			return r
		}
		i := strings.LastIndexByte(strings.TrimSuffix(path, "/"), '/')
		if i < 0 {
			return nil
		}
		path = path[:i+1]
	}
}

func team(i int) string { return fmt.Sprintf("team%02d", i) }

func routes() map[string][]route {
	all := map[string][]route{}
	for i := range teams {
		for k := range perTeam {
			all[team(i)] = append(all[team(i)], route{
				Prefix: fmt.Sprintf("/%s/v1/part%02d/", team(i), k), Service: fmt.Sprintf("%s-%d", team(i), k%3),
				PerSec: 2000, Timeout: "2s", MaxBody: 20 << 20, Strip: "/" + team(i),
			})
		}
	}
	return all
}

func build(all map[string][]route) table {
	t := table{}
	for name, list := range all {
		for i := range list {
			list[i].team = name
			t[list[i].Prefix] = &list[i]
		}
	}
	return t
}

// ---- 1. what a request costs

func serve(h http.Handler) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	fmt.Println(l.Addr()) // for the process that has started us
	check(http.Serve(l, h))
}

func service() http.Handler {
	body := []byte(strings.Repeat("x", 1024))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
}

var secret = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)) // only for this experiment!

type claims struct {
	Customer int   `json:"sub"`
	Until    int64 `json:"exp"`
}

func token(customer int) string {
	b, err := json.Marshal(claims{customer, time.Now().Add(time.Hour).Unix()})
	check(err)
	text := base64.RawURLEncoding.EncodeToString(b)
	return text + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(secret, []byte(text)))
}

func verify(s string) (c claims, err error) {
	text, signature, _ := strings.Cut(s, ".")
	sig, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !ed25519.Verify(secret.Public().(ed25519.PublicKey), []byte(text), sig) {
		return c, errors.New("wrong signature")
	}
	b, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if time.Now().Unix() > c.Until {
		return c, errors.New("expired")
	}
	return c, nil
}

// The steps build on each other.
const (
	forward  = iota + 1 // Go's proxy, with the settings that it has if you don't change any
	reuse               // keep enough connections to the services open
	findOne             // one of 1,200 routes
	signed              // check the signature of the token
	remember            // the same, but a token that has been checked is good for a minute
	limited             // count per customer, and write a line into the log
	rarer               // the heap is tiny, so Go collects garbage all the time. Allow it eight times as much
)

func gateway(to string, steps int) http.Handler {
	if steps >= rarer {
		debug.SetGCPercent(800)
	}
	t := build(routes())
	target, err := url.Parse("http://" + to)
	check(err)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if steps >= reuse {
		transport.MaxIdleConnsPerHost, transport.MaxIdleConns = 256, 0
	}
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.SetXForwarded()
	}}
	type good struct {
		claims
		until time.Time
	}
	var checked sync.Map // from the hash of a token
	var counts [customers]atomic.Int64
	out := bufio.NewWriterSize(io.Discard, 64<<10)
	var lock sync.Mutex
	logger := slog.New(slog.NewJSONHandler(writer(func(b []byte) (int, error) {
		lock.Lock()
		defer lock.Unlock()
		return out.Write(b)
	}), nil))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		begin := time.Now()
		var found *route
		if steps >= findOne {
			if found = t.find(r.URL.Path); found == nil {
				http.NotFound(w, r)
				return
			}
		}
		var c claims
		if steps >= signed {
			text := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			key := sha256.Sum256([]byte(text))
			g, ok := checked.Load(key)
			if steps >= remember && ok && begin.Before(g.(good).until) {
				c = g.(good).claims
			} else {
				var err error
				if c, err = verify(text); err != nil {
					http.Error(w, "please log in", http.StatusUnauthorized)
					return
				}
				checked.Store(key, good{c, begin.Add(time.Minute)})
			}
			r.Header.Del("Authorization")
			r.Header.Set("X-Customer", strconv.Itoa(c.Customer))
		}
		if steps >= limited && counts[c.Customer].Add(1) > 1<<40 {
			http.Error(w, "too many", http.StatusTooManyRequests)
			return
		}
		proxy.ServeHTTP(w, r)
		if steps >= limited {
			logger.LogAttrs(r.Context(), slog.LevelInfo, "request", slog.String("team", found.team), slog.String("route", found.Prefix),
				slog.Int("customer", c.Customer), slog.String("method", r.Method), slog.Duration("took", time.Since(begin)))
		}
	})
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }

func costs() {
	warm := time.Now() // this laptop is slow for the first seconds
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for x := 1.0; time.Since(warm) < 6*time.Second; {
				x *= 1.0000001
			}
		})
	}
	wg.Wait()

	service, _, stop := child("-role", "service")
	defer stop()
	fmt.Printf("1. A service answers with 1 KB. %d clients ask as fast as they can.\n", clients)
	fmt.Printf("   %-46s %14s %14s %12s %20s\n", "", "one client,", fmt.Sprint(clients, " clients,"), "", "CPU of the gateway")
	fmt.Printf("   %-46s %14s %14s %12s %20s\n", "", "median", "per second", "p99", "for each")
	var before time.Duration
	for steps, name := range []string{"without a gateway", "a gateway that only forwards, Go's defaults", "... keeps its connections to the service",
		"... finds one of 1,200 routes", "... checks the signature of the token", "... remembers checked tokens for a minute", "... counts, and writes a line into the log",
		"... collects garbage less often: GOGC=800"} {
		at, cpu, end := service, func() time.Duration { return 0 }, func() {}
		if steps > 0 {
			at, cpu, end = child("-role", "gateway", "-to", service, "-steps", strconv.Itoa(steps))
		}
		load(at, clients, 700*time.Millisecond) // connections, caches
		_, median, _ := load(at, 1, 700*time.Millisecond)
		c := cpu()
		n, _, p99 := load(at, clients, 3*time.Second)
		each := (cpu() - c) / time.Duration(n)
		text := "-"
		if steps > 0 {
			text = fmt.Sprintf("%d µs", each.Microseconds())
			if steps > 1 {
				text += fmt.Sprintf(" (%+d)", (each - before).Microseconds())
			}
		}
		before = each
		fmt.Printf("   %-46s %11d µs %14s %9.1f ms %20s\n", name, median.Microseconds(), group(n/3), ms(p99), text)
		end()
	}
}

// child starts this program again in another role.
func child(args ...string) (address string, cpu func() time.Duration, stop func()) {
	c := exec.Command(os.Args[0], args...)
	out, err := c.StdoutPipe()
	check(err)
	c.Stderr = os.Stderr
	check(c.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	check(err)
	cpu = func() time.Duration {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", c.Process.Pid))
		check(err)
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		user, _ := strconv.Atoi(f[11])
		system, _ := strconv.Atoi(f[12])
		return time.Duration(user+system) * 10 * time.Millisecond
	}
	return strings.TrimSpace(line), cpu, func() { c.Process.Kill(); c.Wait() }
}

func load(address string, clients int, long time.Duration) (n int, median, p99 time.Duration) {
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: clients}}
	defer client.CloseIdleConnections()
	took := make([][]time.Duration, clients)
	begin := time.Now()
	var wg sync.WaitGroup
	for i := range clients {
		wg.Go(func() {
			for k := i; time.Since(begin) < long; k += clients {
				path := fmt.Sprintf("http://%s/%s/v1/part%02d/items/%d", address, team(k%teams), k/7%perTeam, k)
				r, err := http.NewRequest("GET", path, nil)
				check(err)
				r.Header.Set("Authorization", "Bearer "+tokens()[k%customers])
				t := time.Now()
				resp, err := client.Do(r)
				check(err)
				_, err = io.Copy(io.Discard, resp.Body)
				check(err)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					log.Fatal(resp.Status)
				}
				took[i] = append(took[i], time.Since(t))
			}
		})
	}
	wg.Wait()
	all := slices.Concat(took...)
	slices.Sort(all)
	return len(all), all[len(all)/2], all[len(all)*99/100]
}

var tokens = sync.OnceValue(func() (out []string) {
	for i := range customers {
		out = append(out, token(i))
	}
	return out
})

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
