//go:build linux

// Command crowdlab counts what customers cost who do nothing: connections that are open and quiet.
// Then all of them lose their connection at once and come back. How long is a gateway busy only with
// greeting them?
//
//	go run ./22-advanced-projects/crowdlab    # 25 s, Linux
package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	crowd   = 10_000
	callers = 4 // at the same time
)

func main() {
	role := flag.String("role", "", "internal: this process is the gateway")
	flag.Parse()
	if *role == "" {
		warm()
	}
	log.SetOutput(io.Discard)
	if *role != "" {
		serve(*role == "tls")
		return
	}
	fmt.Printf("%d customers with one connection each, after one request. The gateway is a process of its own (net/http, Go %s).\n", crowd, runtime.Version()[2:])
	fmt.Printf("%-34s %14s %14s %14s %16s\n", "", "memory of the", "goroutines", "memory of the", "CPU time to")
	fmt.Printf("%-34s %14s %14s %14s %16s\n", "", "process", "", "kernel", "greet them")
	var full time.Duration
	for _, c := range []struct {
		name string
		tls  bool
		back bool
	}{{"HTTP", false, false}, {"HTTPS, strangers", true, false}, {"HTTPS, they've been here before", true, true}} {
		per, goroutines, kernel, cpu := measure(c.tls, c.back)
		if c.name == "HTTPS, strangers" {
			full = cpu
		}
		fmt.Printf("%-34s %11.1f KB %14.1f %11.1f KB %13.0f µs\n", c.name, per/1024, goroutines, kernel/1024, float64(cpu.Nanoseconds())/1000)
	}
	fmt.Printf("\n100,000 customers lose their connection at the same time. With %d µs each, that's %.0f s of CPU time:\n", full.Microseconds(), full.Seconds()*1e5)
	fmt.Printf("%-30s %20s\n", "everybody comes back within", "processors busy")
	for _, s := range []float64{1, 10, 60, 300} {
		fmt.Printf("%-30s %20.1f\n", fmt.Sprintf("%.0f s", s), full.Seconds()*1e5/s)
	}
}

func serve(secure bool) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("/state", func(w http.ResponseWriter, r *http.Request) {
		debug.FreeOSMemory()
		fmt.Fprint(w, runtime.NumGoroutine())
	})
	s := &http.Server{Handler: mux}
	fmt.Println(l.Addr())
	if secure {
		s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{certificate()}, NextProtos: []string{"http/1.1"}}
		check(s.ServeTLS(l, "", ""))
	}
	check(s.Serve(l))
}

func certificate() tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	t := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "crowd"}, NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"crowd"}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	check(err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

var known atomic.Int64 // handshakes that continued an earlier one

func measure(secure, back bool) (per, goroutines, kernel float64, cpu time.Duration) {
	role := "plain"
	if secure {
		role = "tls"
	}
	cmd := exec.Command("/proc/self/exe", "-role", role)
	out, err := cmd.StdoutPipe()
	check(err)
	check(cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	address, err := bufio.NewReader(out).ReadString('\n')
	check(err)
	address = strings.TrimSpace(address)

	config := &tls.Config{InsecureSkipVerify: true, ServerName: "crowd", ClientSessionCache: tls.NewLRUClientSessionCache(crowd)} // only for this experiment!
	enter := func(k int) net.Conn {
		// One address has too few ports for everybody.
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 1, byte(1+k%50))}}
		c, err := d.Dial("tcp", address)
		check(err)
		if secure {
			mine := config.Clone()
			if !back {
				mine.ClientSessionCache = nil
			}
			c = tls.Client(c, mine)
		}
		_, err = io.WriteString(c, "GET / HTTP/1.1\r\nHost: crowd\r\n\r\n")
		check(err)
		b := make([]byte, 1024)
		_, err = c.Read(b)
		check(err)
		if t, ok := c.(*tls.Conn); ok && t.ConnectionState().DidResume {
			known.Add(1)
		}
		return c
	}
	state := func(k int) int {
		c := enter(k)
		defer c.Close()
		_, err := io.WriteString(c, "GET /state HTTP/1.1\r\nHost: crowd\r\nConnection: close\r\n\r\n")
		check(err)
		b, err := io.ReadAll(c)
		check(err)
		n, err := strconv.Atoi(string(b[strings.LastIndexByte(string(b), '\n')+1:]))
		check(err)
		return n
	}
	for k := range 200 { // warm up, and give those who come back a ticket
		enter(k).Close()
	}
	state(0)
	pid := cmd.Process.Pid
	memory, sockets, used := rss(pid), socketMemory(), cpuTime(pid)
	conns := make([]net.Conn, crowd)
	known.Store(0)
	var wg sync.WaitGroup
	for w := range callers {
		wg.Go(func() {
			for i := w; i < crowd; i += callers {
				conns[i] = enter(i)
			}
		})
	}
	wg.Wait()
	cpu = (cpuTime(pid) - used) / crowd
	if back && known.Load() < crowd*9/10 {
		panic(fmt.Sprint("only so many were recognized: ", known.Load()))
	}
	time.Sleep(500 * time.Millisecond)
	kernel = float64(socketMemory()-sockets) / crowd
	n := state(0)
	per = float64(rss(pid)-memory) / crowd
	for _, c := range conns {
		c.Close()
	}
	return per, float64(n) / crowd, kernel, cpu
}

func rss(pid int) int64 {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	check(err)
	n, err := strconv.ParseInt(strings.Fields(string(b))[1], 10, 64)
	check(err)
	return n * int64(os.Getpagesize())
}

// cpuTime of a process, from the scheduler, in nanoseconds.
func cpuTime(pid int) (sum time.Duration) {
	list, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	check(err)
	for _, t := range list {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/schedstat", pid, t.Name()))
		if err != nil {
			continue
		}
		n, err := strconv.ParseInt(strings.Fields(string(b))[0], 10, 64)
		check(err)
		sum += time.Duration(n)
	}
	return sum
}

// socketMemory is what the kernel's own lists need for TCP sockets. Both ends are on this machine, so
// it's half of the growth.
func socketMemory() (sum int64) {
	// /proc/slabinfo needs root, so take the total for all kernel objects.
	b, err := os.ReadFile("/proc/meminfo")
	check(err)
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); f[0] == "Slab:" {
			n, err := strconv.ParseInt(f[1], 10, 64)
			check(err)
			return n * 1024 / 2
		}
	}
	return 0
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func warm() {
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			x := uint32(1)
			for start := time.Now(); time.Since(start) < 8*time.Second; {
				for range 1_000_000 {
					x ^= x << 13
					x ^= x >> 17
				}
			}
			runtime.KeepAlive(x)
		})
	}
	wg.Wait()
}
