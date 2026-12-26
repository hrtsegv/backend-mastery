//go:build linux

// Command fanlab sends updates to 10,000 connected watchers, first from one server
// directly, and then through ten relays. It measures what this costs the origin, and
// what a restart of the origin means. Origin, relays and watchers are separate
// processes that talk TCP over loopback.
//
//	go run ./10-scalability/fanlab      # about 25 s, 20,000 descriptors per process
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	role     = flag.String("role", "", "internal: origin, relay or watch")
	listen   = flag.String("listen", "", "internal")
	upstream = flag.String("upstream", "", "internal")
	watchers = flag.Int("watchers", 10_000, "connected watchers")
	relays   = flag.Int("relays", 10, "relays in the second run")
	size     = flag.Int("size", 2048, "bytes per update")
	updates  = flag.Int("updates", 50, "updates, ten per second")
)

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, *role, err)
		os.Exit(1)
	}
}

// hub keeps a goroutine and a short queue for each connection, as a service would.
type hub struct {
	mu    sync.Mutex
	conns map[net.Conn]chan []byte
}

func (h *hub) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		ch := make(chan []byte, 16)
		h.mu.Lock()
		h.conns[c] = ch
		h.mu.Unlock()
		go func() {
			for m := range ch {
				if _, err := c.Write(m); err != nil {
					return
				}
			}
		}()
	}
}

func (h *hub) send(m []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.conns {
		select {
		case ch <- m:
		default: // the watcher is too slow. A real service closes the connection.
		}
	}
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns)
}

func usage() time.Duration {
	var u syscall.Rusage
	check(syscall.Getrusage(syscall.RUSAGE_SELF, &u))
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func rss() int {
	b, _ := os.ReadFile("/proc/self/statm")
	pages, _ := strconv.Atoi(strings.Fields(string(b))[1])
	return pages * os.Getpagesize() >> 20
}

func newHub(addr string) *hub {
	l, err := net.Listen("tcp", addr)
	check(err)
	h := &hub{conns: map[net.Conn]chan []byte{}}
	go h.serve(l)
	return h
}

// origin publishes when it is told to on standard input: "wait n" or "publish n".
func origin() {
	h := newHub(*listen)
	fmt.Println("ready")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		cmd, arg, _ := strings.Cut(in.Text(), " ")
		n, _ := strconv.Atoi(arg)
		switch cmd {
		case "wait":
			for h.count() < n {
				time.Sleep(time.Millisecond)
			}
			fmt.Println("connected")
		case "publish":
			before := usage()
			for range n {
				m := make([]byte, *size)
				binary.LittleEndian.PutUint64(m, uint64(time.Now().UnixNano()))
				h.send(m)
				time.Sleep(100 * time.Millisecond)
			}
			fmt.Printf("%d %d %d\n", h.count(), rss(), (usage()-before).Microseconds()/int64(n))
		}
	}
}

func dial(addr string) net.Conn {
	for {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			return c
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func relay() {
	h := newHub(*listen)
	fmt.Println("ready")
	for {
		up := bufio.NewReader(dial(*upstream))
		for {
			m := make([]byte, *size)
			if _, err := io.ReadFull(up, m); err != nil {
				break // the origin is gone: connect again. The watchers don't notice.
			}
			h.send(m)
		}
	}
}

// watch opens all watcher connections in one process and reports delays.
func watch() {
	addrs := strings.Split(*upstream, ",")
	var mu sync.Mutex
	delays, last := []time.Duration{}, map[uint64]time.Duration{}
	var connected, lost atomic.Int64
	limit := make(chan struct{}, 256)
	for i := range *watchers {
		go func() {
			for {
				limit <- struct{}{}
				c := dial(addrs[i%len(addrs)])
				<-limit
				connected.Add(1)
				m := make([]byte, *size)
				for {
					if _, err := io.ReadFull(c, m); err != nil {
						lost.Add(1)
						break
					}
					at := binary.LittleEndian.Uint64(m)
					d := time.Duration(uint64(time.Now().UnixNano()) - at)
					mu.Lock()
					delays = append(delays, d)
					last[at] = max(last[at], d)
					mu.Unlock()
				}
			}
		}()
	}
	fmt.Println("ready")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		mu.Lock()
		if in.Text() == "report" {
			slices.Sort(delays)
			worst := []time.Duration{}
			for _, d := range last {
				worst = append(worst, d)
			}
			slices.Sort(worst)
			fmt.Printf("%d %d %d\n", len(delays), delays[len(delays)/2].Microseconds(), worst[len(worst)/2].Microseconds())
		} else { // "connections"
			fmt.Printf("%d %d\n", connected.Load(), lost.Load())
		}
		mu.Unlock()
	}
}

type proc struct {
	cmd *exec.Cmd
	in  io.Writer
	out *bufio.Scanner
}

func start(args ...string) *proc {
	args = append(args, "-watchers", strconv.Itoa(*watchers), "-size", strconv.Itoa(*size))
	c := exec.Command("/proc/self/exe", args...)
	c.Stderr = os.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // no leftovers
	in, err := c.StdinPipe()
	check(err)
	out, err := c.StdoutPipe()
	check(err)
	check(c.Start())
	p := &proc{c, in, bufio.NewScanner(out)}
	p.read()
	return p
}

func (p *proc) read(into ...any) {
	if !p.out.Scan() {
		check(fmt.Errorf("a child process ended early: %v", p.cmd.Args[1:]))
	}
	if len(into) > 0 {
		_, err := fmt.Sscan(p.out.Text(), into...)
		check(err)
	}
}

func (p *proc) ask(cmd string, into ...any) { fmt.Fprintln(p.in, cmd); p.read(into...) }
func (p *proc) kill()                       { p.cmd.Process.Kill(); p.cmd.Wait() }

// The ports are below the range from which the kernel picks ports for clients (32768
// and up). Otherwise a watcher that dials while the origin is down can get the
// origin's own port, connect to itself, and keep the origin from starting again.
func trial(relayCount int) {
	const originAddr = "127.0.0.1:27100"
	o := start("-role", "origin", "-listen", originAddr)
	addrs, tier, direct := []string{originAddr}, []*proc{}, *watchers
	if relayCount > 0 {
		addrs, direct = nil, relayCount
		for i := range relayCount {
			a := fmt.Sprintf("127.0.0.1:%d", 27101+i)
			tier = append(tier, start("-role", "relay", "-listen", a, "-upstream", originAddr))
			addrs = append(addrs, a)
		}
	}
	w := start("-role", "watch", "-upstream", strings.Join(addrs, ","))
	defer func() {
		w.kill()
		o.kill()
		for _, r := range tier {
			r.kill()
		}
	}()
	o.ask("wait " + strconv.Itoa(direct))
	for n, lost := 0, 0; n < *watchers; time.Sleep(20 * time.Millisecond) {
		w.ask("connections", &n, &lost)
	}
	time.Sleep(300 * time.Millisecond)
	var conns, mem, cpu, got, p50, last int
	o.ask(fmt.Sprintf("publish %d", *updates), &conns, &mem, &cpu)
	time.Sleep(200 * time.Millisecond)
	w.ask("report", &got, &p50, &last)

	// The origin restarts. How long until everybody who was connected to it is back?
	o.kill()
	begin := time.Now()
	o = start("-role", "origin", "-listen", originAddr)
	o.ask("wait " + strconv.Itoa(direct))
	back := time.Since(begin)
	var n, lost int
	w.ask("connections", &n, &lost)
	fmt.Printf("  %6d %12d %11d MiB %13.1f ms %11.0f KB %12.1f ms %12.1f ms %12d %12v   (%d of %d updates arrived)\n",
		relayCount, conns, mem, float64(cpu)/1000, float64(direct**size)/1e3, float64(p50)/1000, float64(last)/1000, lost, back.Round(time.Millisecond), got, *watchers**updates)
}

func main() {
	flag.Parse()
	switch *role {
	case "origin":
		origin()
	case "relay":
		relay()
	case "watch":
		watch()
	default:
		fmt.Printf("%d watchers, %d updates of %d bytes, ten per second\n\n", *watchers, *updates, *size)
		fmt.Printf("  %6s %12s %15s %16s %14s %15s %15s %12s %12s\n", "relays", "connections", "memory", "CPU", "sent", "delay p50", "last watcher", "reconnects", "all back")
		fmt.Printf("  %6s %12s %15s %16s %14s %15s %15s %12s %12s\n", "", "at origin", "of origin", "per update", "per update", "", "(median)", "of watchers", "at origin")
		trial(0)
		trial(*relays)
	}
}
