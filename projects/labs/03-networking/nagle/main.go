// nagle shows the interaction between Nagle's algorithm and delayed ACKs: a
// client that writes a request in two small pieces and then waits for a
// reply stalls for ~40 ms per round when Nagle is on, and does not when it
// is off (Go's default). Most visible with some latency on loopback:
//
//	tc qdisc add dev lo root netem delay 5ms
//	go run ./03-networking/nagle
//	tc qdisc del dev lo root
package main

import (
	"fmt"
	"net"
	"time"
)

func main() {
	ln, err := net.Listen("tcp", "127.0.0.1:9002")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				buf := make([]byte, 64)
				for {
					// read the two-part request ("HEAD" + "BODY"), reply once
					n := 0
					for n < 8 {
						m, err := c.Read(buf[n:])
						if err != nil {
							return
						}
						n += m
					}
					c.Write([]byte("OK"))
				}
			}()
		}
	}()

	for _, nodelay := range []bool{true, false} {
		c, _ := net.Dial("tcp", ln.Addr().String())
		c.(*net.TCPConn).SetNoDelay(nodelay)
		const rounds = 20
		reply := make([]byte, 2)
		start := time.Now()
		for range rounds {
			c.Write([]byte("HEAD")) // write-
			c.Write([]byte("BODY")) // write-
			c.Read(reply)           // read: the pattern Nagle + delayed ACK punishes
		}
		el := time.Since(start)
		fmt.Printf("TCP_NODELAY=%-5v  %d write-write-read rounds: %v total, %v per round\n",
			nodelay, rounds, el.Round(time.Millisecond), (el / rounds).Round(100*time.Microsecond))
		c.Close()
	}
}
