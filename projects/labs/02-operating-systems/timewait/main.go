//go:build linux

// timewait opens and closes many short-lived connections from the client
// side, then holds so you can count the TIME_WAIT sockets they leave behind:
//
//	go run ./02-operating-systems/timewait -conns 3000 &
//	sleep 3; ss -tan state time-wait | wc -l; cat /proc/sys/net/ipv4/ip_local_port_range
package main

import (
	"flag"
	"fmt"
	"net"
	"time"
)

func main() {
	conns := flag.Int("conns", 3000, "connections to open and close")
	hold := flag.Duration("hold", 20*time.Second, "how long to stay alive afterwards")
	flag.Parse()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				b := make([]byte, 1)
				c.Read(b) // wait for the client to close, then close our side
				c.Close()
			}()
		}
	}()

	start := time.Now()
	for i := range *conns {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			fmt.Printf("dial %d failed: %v\n", i, err)
			break
		}
		c.Close() // the side that closes first owns the TIME_WAIT
	}
	fmt.Printf("opened and closed %d connections in %v; now run: ss -tan state time-wait | wc -l\n", *conns, time.Since(start))
	time.Sleep(*hold)
}
