//go:build linux

// sigpipe shows the two faces of SIGPIPE in Go: writing to a closed TCP
// connection returns EPIPE as an error, while writing to standard output
// whose reader has gone away kills the process.
//
//	go run ./02-operating-systems/sigpipe            # part 1 only
//	go run ./02-operating-systems/sigpipe | head -1  # part 2: killed by SIGPIPE, exit 141 in a shell
package main

import (
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	// Part 1: a peer closes the socket; our next writes fail with EPIPE.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() {
		c, _ := ln.Accept()
		c.Close() // peer closes immediately
	}()
	c, _ := net.Dial("tcp", ln.Addr().String())
	time.Sleep(100 * time.Millisecond)
	for i := 1; i <= 3; i++ {
		_, err := c.Write([]byte("hello"))
		fmt.Fprintf(os.Stderr, "socket write %d: err=%v\n", i, err)
		time.Sleep(50 * time.Millisecond)
	}

	// Part 2: write to stdout forever. If stdout is a pipe whose reader has
	// exited (| head -1), the runtime lets SIGPIPE terminate the process.
	for i := 0; ; i++ {
		if _, err := fmt.Println("line", i); err != nil {
			fmt.Fprintf(os.Stderr, "stdout write failed: %v\n", err)
			os.Exit(2)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
