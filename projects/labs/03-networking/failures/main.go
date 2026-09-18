// failures produces the three ways a TCP connection fails — refused, reset,
// timed out — and prints the exact error Go returns for each and how long it
// took. Run under tcpdump to see the packets (or their absence).
//
//	go run ./03-networking/failures
package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

func main() {
	fmt.Println("1) refused: connect to a port nobody listens on")
	timed(func() error {
		_, err := net.DialTimeout("tcp", "127.0.0.1:9", 5*time.Second)
		return err
	})

	fmt.Println("\n2) reset: the peer closes with unread data in its receive buffer")
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() {
		c, _ := ln.Accept()
		time.Sleep(200 * time.Millisecond) // client's data is now sitting unread in our buffer
		c.Close()                          // closing with unread data makes the kernel send RST, not FIN
	}()
	c, _ := net.Dial("tcp", ln.Addr().String())
	c.Write([]byte("hello"))
	time.Sleep(400 * time.Millisecond)
	timed(func() error {
		_, err := c.Write([]byte("more")) // first write after the RST arrived
		if err == nil {
			_, err = c.Read(make([]byte, 1))
		}
		return err
	})
	ln.Close()

	fmt.Println("\n3) timeout: SYN to an address that never answers (a blackhole)")
	timed(func() error {
		_, err := net.DialTimeout("tcp", "10.255.255.1:80", 6*time.Second)
		return err
	})

	fmt.Println("\n4) timeout after connecting: the peer accepts and never responds")
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() { c, _ := ln2.Accept(); time.Sleep(time.Hour); c.Close() }()
	c2, _ := net.Dial("tcp", ln2.Addr().String())
	c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	timed(func() error {
		_, err := c2.Read(make([]byte, 1))
		return err
	})
}

func timed(f func() error) {
	start := time.Now()
	err := f()
	el := time.Since(start).Round(time.Millisecond)
	fmt.Printf("   after %-8v err=%v\n", el, err)
	var errno syscall.Errno
	var nerr net.Error
	switch {
	case errors.As(err, &errno):
		fmt.Printf("   errno=%d (%s)  timeout=%v\n", int(errno), errno.Error(), errors.As(err, &nerr) && nerr.Timeout())
	case errors.Is(err, os.ErrDeadlineExceeded):
		fmt.Printf("   os.ErrDeadlineExceeded  timeout=%v\n", errors.As(err, &nerr) && nerr.Timeout())
	case errors.As(err, &nerr):
		fmt.Printf("   net.Error  timeout=%v\n", nerr.Timeout())
	}
}
