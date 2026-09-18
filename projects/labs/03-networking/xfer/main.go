// xfer streams bytes over one TCP connection on loopback and reports
// throughput. With `tc netem` adding delay and loss to loopback it shows the
// bandwidth-delay product, window autotuning, and the cost of loss:
//
//	tc qdisc add dev lo root netem delay 25ms          # 50 ms RTT
//	go run ./03-networking/xfer -mb 64                  # autotuned windows
//	go run ./03-networking/xfer -mb 64 -rcvbuf 65536    # a fixed 64 KiB receive buffer
//	tc qdisc change dev lo root netem delay 25ms loss 1%
//	go run ./03-networking/xfer -mb 64
//	tc qdisc del dev lo root
//
// While it runs: ss -ti '( sport = :9001 )'   shows cwnd, rtt, retransmits.
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"time"
)

func main() {
	mb := flag.Int("mb", 64, "MiB to transfer")
	rcvbuf := flag.Int("rcvbuf", 0, "receiver SO_RCVBUF in bytes (0 = kernel autotuning)")
	flag.Parse()
	total := int64(*mb) << 20

	ln, err := net.Listen("tcp", "127.0.0.1:9001")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	done := make(chan time.Duration, 1)
	go func() { // receiver
		c, _ := ln.Accept()
		if *rcvbuf > 0 {
			c.(*net.TCPConn).SetReadBuffer(*rcvbuf) // disables autotuning for this socket
		}
		start := time.Now()
		n, _ := io.CopyN(io.Discard, c, total)
		done <- time.Since(start)
		_ = n
		c.Close()
	}()

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		panic(err)
	}
	buf := make([]byte, 256<<10)
	start := time.Now()
	for sent := int64(0); sent < total; {
		n, err := c.Write(buf)
		if err != nil {
			panic(err)
		}
		sent += int64(n)
	}
	sendTime := time.Since(start)
	recvTime := <-done
	c.Close()
	fmt.Printf("%d MiB: sender finished writing in %v; receiver finished in %v → %.1f MB/s\n",
		*mb, sendTime.Round(time.Millisecond), recvTime.Round(time.Millisecond), float64(total)/recvTime.Seconds()/1e6)
}
