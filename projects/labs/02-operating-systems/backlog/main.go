//go:build linux

// backlog listens on a TCP port and never calls Accept, then connects
// clients to itself and times each connect. Once the accept queue is full,
// the kernel drops SYNs and clients wait through SYN retransmissions.
// Run with a small backlog to see it quickly:
//
//	docker run --rm --sysctl net.core.somaxconn=8 ... go run ./02-operating-systems/backlog -clients 20
//
// In another shell inside the container: ss -tln  (Recv-Q / Send-Q)
package main

import (
	"flag"
	"fmt"
	"net"
	"time"
)

func main() {
	clients := flag.Int("clients", 20, "connections to attempt")
	timeout := flag.Duration("timeout", 5*time.Second, "per-connect timeout")
	hold := flag.Duration("hold", 15*time.Second, "keep the listener open afterwards for inspection")
	flag.Parse()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Printf("listening on %s and never accepting\n", ln.Addr())

	var conns []net.Conn
	for i := 1; i <= *clients; i++ {
		start := time.Now()
		c, err := net.DialTimeout("tcp", ln.Addr().String(), *timeout)
		el := time.Since(start)
		if err != nil {
			fmt.Printf("client %2d: FAILED after %v: %v\n", i, el.Round(time.Millisecond), err)
			continue
		}
		conns = append(conns, c)
		fmt.Printf("client %2d: connected in %v\n", i, el.Round(time.Millisecond))
	}
	fmt.Printf("holding for %v; inspect with: ss -tln\n", *hold)
	time.Sleep(*hold)
}
