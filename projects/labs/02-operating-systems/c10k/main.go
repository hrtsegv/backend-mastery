//go:build linux

// c10k holds N idle TCP connections (client and server ends in one process)
// and reports OS threads and resident memory. In -mode goroutine each
// connection is a goroutine parked in the netpoller. In -mode thread each
// server-side connection is a goroutine pinned to its own OS thread and
// blocked in a raw read(2), which is what a thread-per-connection server does.
//
//	go run ./02-operating-systems/c10k -n 5000 -mode goroutine
//	go run ./02-operating-systems/c10k -n 2000 -mode thread
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

func main() {
	n := flag.Int("n", 5000, "connections")
	mode := flag.String("mode", "goroutine", "goroutine | thread")
	flag.Parse()

	var lim syscall.Rlimit
	syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim)
	if int(lim.Cur) < 2*(*n)+100 {
		fmt.Printf("descriptor limit %d is too low for %d connections; raise it (ulimit -n)\n", lim.Cur, *n)
		os.Exit(1)
	}
	report("start")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	var wg sync.WaitGroup
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go serve(c, *mode, &wg)
		}
	}()

	clients := make([]net.Conn, 0, *n)
	start := time.Now()
	for i := range *n {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			fmt.Printf("dial %d: %v\n", i, err)
			break
		}
		clients = append(clients, c)
	}
	time.Sleep(time.Second)
	fmt.Printf("%d connections established in %v (mode=%s)\n", len(clients), time.Since(start), *mode)
	report("idle connections held")
	for _, c := range clients {
		c.Close()
	}
	wg.Wait()
	report("after closing")
}

func serve(c net.Conn, mode string, wg *sync.WaitGroup) {
	defer wg.Done()
	defer c.Close()
	buf := make([]byte, 64)
	if mode == "goroutine" {
		c.Read(buf) // parked in the netpoller; no thread held
		return
	}
	// thread mode: get the raw descriptor, make it blocking, pin this
	// goroutine to an OS thread, and block in read(2) like a C server would.
	runtime.LockOSThread()
	raw, _ := c.(*net.TCPConn).SyscallConn()
	raw.Control(func(fd uintptr) {
		syscall.SetNonblock(int(fd), false)
		syscall.Read(int(fd), buf)
	})
}

func report(label string) {
	b, _ := os.ReadFile("/proc/self/status")
	var threads, rss, vsz string
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "Threads:":
			threads = f[1]
		case "VmRSS:":
			rss = f[1] + " kB"
		case "VmSize:":
			vsz = f[1] + " kB"
		}
	}
	fmt.Printf("%-28s threads=%-5s VmRSS=%-12s VmSize=%s\n", label, threads, rss, vsz)
}
