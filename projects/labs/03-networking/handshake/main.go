// handshake makes three short TCP connections to an in-process server so
// that a packet capture shows (1) a normal open and graceful close by the
// client, (2) a graceful close by the server, and (3) an abortive close (RST)
// by the client. Run it under tcpdump:
//
//	tcpdump -i lo -nn -ttt 'tcp port 9000' &
//	go run ./03-networking/handshake
package main

import (
	"fmt"
	"net"
	"time"
)

const addr = "127.0.0.1:9000"

func main() {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	serverCloses := make(chan bool, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				buf := make([]byte, 16)
				n, _ := c.Read(buf)
				c.Write(buf[:n]) // echo
				if <-serverCloses {
					c.Close() // server closes first: server holds TIME_WAIT
					return
				}
				c.Read(buf) // wait for the client's FIN (or RST), then close
				c.Close()
			}()
		}
	}()

	fmt.Println("1) client opens, exchanges one byte, closes gracefully (FIN)")
	serverCloses <- false
	c := dial()
	c.Write([]byte("a"))
	c.Read(make([]byte, 16))
	c.Close()
	time.Sleep(300 * time.Millisecond)

	fmt.Println("2) server closes first")
	serverCloses <- true
	c = dial()
	c.Write([]byte("b"))
	c.Read(make([]byte, 16))
	c.Read(make([]byte, 16)) // returns EOF when the server's FIN arrives
	c.Close()
	time.Sleep(300 * time.Millisecond)

	fmt.Println("3) client closes abortively (RST via SO_LINGER=0)")
	serverCloses <- false
	c = dial()
	c.Write([]byte("c"))
	c.Read(make([]byte, 16))
	c.(*net.TCPConn).SetLinger(0) // close() sends RST instead of FIN and skips TIME_WAIT
	c.Close()
	time.Sleep(300 * time.Millisecond)
	fmt.Println("done; now run: ss -tan state time-wait")
}

func dial() net.Conn {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		panic(err)
	}
	return c
}
