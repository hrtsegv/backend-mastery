// Package load has what the labs of Module 16 share: load generators, a way to burn a
// known amount of CPU, and a server in a process of its own.
package load

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Result holds what a generator has measured, one value per request.
type Result struct {
	Intended []time.Duration // from the moment at which the request should have started
	Sent     []time.Duration // from the moment at which it did start
	Errors   int
	Took     time.Duration

	mu sync.Mutex
}

func (r *Result) add(intended, sent time.Duration, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.Errors++
	}
	r.Intended = append(r.Intended, intended)
	r.Sent = append(r.Sent, sent)
}

// Q returns a quantile of a list, 0 to 1, in milliseconds. It sorts the list.
func Q(v []time.Duration, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return Ms(v[min(int(p*float64(len(v))), len(v)-1)])
}

func Ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// Open starts requests at random times with a fixed average rate, whether the earlier ones
// have been answered or not. This is how independent users behave.
func Open(rate float64, d time.Duration, seed uint64, do func(i int) error) *Result {
	r, rng := &Result{}, rand.New(rand.NewPCG(seed, 16))
	var wg sync.WaitGroup
	start := time.Now()
	at := time.Duration(0)
	for i := 0; ; i++ {
		at += time.Duration(rng.ExpFloat64() / rate * float64(time.Second))
		if at > d {
			break
		}
		time.Sleep(time.Until(start.Add(at)))
		planned := start.Add(at)
		wg.Go(func() {
			sent := time.Now()
			err := do(i)
			r.add(time.Since(planned), time.Since(sent), err)
		})
	}
	wg.Wait()
	r.Took = time.Since(start)
	return r
}

// Closed runs a fixed number of clients, each of which waits for an answer before it sends the
// next request. If pace isn't 0, a client begins at most one request per pace, and Intended
// counts from the moment at which it should have begun.
func Closed(clients int, pace, d time.Duration, do func(i int) error) *Result {
	r := &Result{}
	var wg sync.WaitGroup
	start := time.Now()
	for c := range clients {
		wg.Go(func() {
			first := start.Add(pace * time.Duration(c) / time.Duration(clients))
			for i := 0; time.Since(start) < d; i++ {
				planned := time.Now()
				if pace > 0 {
					planned = first.Add(pace * time.Duration(i))
					time.Sleep(time.Until(planned))
				}
				sent := time.Now()
				err := do(c + i*clients)
				r.add(time.Since(planned), time.Since(sent), err)
			}
		})
	}
	wg.Wait()
	r.Took = time.Since(start)
	return r
}

// Client returns an HTTP client that keeps up to n connections open, and a function that gets a
// URL and reads the answer to its end.
func Client(n int) (*http.Client, func(url string) error) {
	c := &http.Client{Transport: &http.Transport{MaxIdleConns: n, MaxIdleConnsPerHost: n}}
	return c, func(url string) error {
		resp, err := c.Get(url)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			return err
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	}
}

// ---------------------------------------------------------------- CPU

var (
	rounds float64 // of spin per millisecond
	once   sync.Once
	Sink   uint64
)

//go:noinline
func spin(n int) uint64 {
	x := uint64(n) | 1
	for range n {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
	}
	return x
}

// CheckPower warns if the computer runs on battery. Many laptops then change their clock in the
// middle of a measurement, and the difference between two rows is the clock and not the program.
// Go benchmarks are affected in the same way, and they don't say so.
func CheckPower() {
	if os.Getenv(roundsKey) != "" {
		return // a server started by a lab that has already warned
	}
	supplies, _ := filepath.Glob("/sys/class/power_supply/*") // Linux only. Elsewhere, the list is empty
	for _, dir := range supplies {
		kind, _ := os.ReadFile(filepath.Join(dir, "type"))
		online, _ := os.ReadFile(filepath.Join(dir, "online"))
		if strings.TrimSpace(string(kind)) == "Mains" && strings.TrimSpace(string(online)) == "0" {
			fmt.Fprintln(os.Stderr, "WARNING: on battery. The clock may change during the run. Don't trust these numbers.")
		}
	}
}

const roundsKey = "LOAD_ROUNDS"

// Spin does n rounds of the same work that Burn does.
func Spin(n int) {
	if spin(n) == 42 {
		fmt.Fprint(io.Discard, "never")
	}
}

// Calibrate finds out how much work fits into a millisecond. Burn does it by itself, but a
// server should do it before it answers the first request. A server that was started by Start
// takes over the result of its parent, so that all the servers of a lab do the same work.
func Calibrate() {
	once.Do(func() {
		if r, err := strconv.ParseFloat(os.Getenv(roundsKey), 64); err == nil && r > 0 {
			rounds = r
			return
		}
		best := 0.0
		// A processor that was idle needs some time to reach its full speed.
		for end := time.Now().Add(250 * time.Millisecond); time.Now().Before(end); {
			began := time.Now()
			Sink += spin(1_000_000)
			best = max(best, 1_000_000/Ms(time.Since(began)))
		}
		rounds = best
	})
}

// Burn keeps the CPU busy with as much work as fits into d on a core that has nothing else to
// do. On a busy computer, the same work takes longer.
func Burn(d time.Duration) {
	Calibrate()
	if spin(int(rounds*Ms(d))) == 42 {
		fmt.Fprint(io.Discard, "never")
	}
}

// CPU returns the CPU time that a process has used so far (Linux only, in steps of 10 ms).
func CPU(pid int) time.Duration {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		log.Fatal(err)
	}
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+2:]))
	user, _ := strconv.Atoi(f[11])
	system, _ := strconv.Atoi(f[12])
	return time.Duration(user+system) * 10 * time.Millisecond
}

// ---------------------------------------------------------------- processes

// Server is this program, started a second time as a server.
type Server struct {
	URL string
	Pid int
	cmd *exec.Cmd
	in  io.WriteCloser
}

// Start runs the program again with the given arguments and waits until it reports its address.
// Generator and server then don't share a scheduler, a heap or a garbage collector.
func Start(procs int, args ...string) *Server { return StartEnv(procs, nil, args...) }

func StartEnv(procs int, env []string, args ...string) *Server {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	Calibrate()
	cmd := exec.Command(exe, args...)
	cmd.Env = append(append(os.Environ(), fmt.Sprintf("GOMAXPROCS=%d", procs), fmt.Sprintf("%s=%f", roundsKey, rounds)), env...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		log.Fatal(err)
	}
	in, err := cmd.StdinPipe() // when the parent ends, for whatever reason, the server sees the end of this
	if err != nil {
		log.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		log.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		log.Fatalf("the server didn't start: %v", err)
	}
	return &Server{URL: strings.TrimSpace(line), Pid: cmd.Process.Pid, cmd: cmd, in: in}
}

func (s *Server) CPU() time.Duration { return CPU(s.Pid) }

func (s *Server) Stop() {
	s.in.Close()
	s.cmd.Wait()
}

// Serve is the other side of Start. It returns when the parent has gone.
func Serve(h http.Handler) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(l, h)
	fmt.Printf("http://%s\n", l.Addr())
	io.Copy(io.Discard, os.Stdin)
}
