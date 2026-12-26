// Command creditlab counts how much a sender can send to a receiver that does not
// read, before the sender has to stop. Each layer has its own hidden queue. A real
// measurement over loopback.
//
//	go run ./10-scalability/creditlab      # about 5 s, no server needed
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const message = 1024

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// stall waits until the counter has not changed for half a second.
func stall(n *atomic.Int64) int64 {
	last, since := int64(-1), time.Now()
	for {
		if v := n.Load(); v != last {
			last, since = v, time.Now()
		} else if time.Since(since) > 500*time.Millisecond {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func show(name string, messages int64) {
	fmt.Printf("  %-46s %8d messages %10.0f KiB\n", name, messages, float64(messages)*message/1024)
}

func channel() {
	ch, sent := make(chan []byte, 16), atomic.Int64{}
	go func() {
		for {
			ch <- make([]byte, message)
			sent.Add(1)
		}
	}()
	show("Go channel with room for 16", stall(&sent))
}

func tcp() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	c, err := net.Dial("tcp", l.Addr().String()) // connects and never reads
	check(err)
	defer c.Close()
	s, err := l.Accept()
	check(err)
	defer s.Close()
	sent := atomic.Int64{}
	go func() {
		for {
			if _, err := s.Write(make([]byte, message)); err != nil {
				return
			}
			sent.Add(1)
		}
	}()
	show("TCP connection", stall(&sent))
}

func overHTTP() {
	sent := atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for {
			if _, err := w.Write(make([]byte, message)); err != nil {
				return
			}
			sent.Add(1)
		}
	}))
	resp, err := http.Get(srv.URL) // the body is not read
	check(err)
	n := stall(&sent)
	resp.Body.Close()
	srv.Close()
	show("HTTP/1.1 response", n)
}

// The gRPC service has one method, which streams messages until it is cancelled. It is
// registered by hand, so that no generated code is needed.
type streamer struct{ sent [2]atomic.Int64 }

func (s *streamer) stream(which int, ss grpc.ServerStream) error {
	for {
		if err := ss.SendMsg(wrapperspb.Bytes(make([]byte, message))); err != nil {
			return err
		}
		s.sent[which].Add(1)
	}
}

func overGRPC() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	impl := &streamer{}
	handler := func(which int) grpc.StreamHandler {
		return func(_ any, ss grpc.ServerStream) error {
			if err := ss.RecvMsg(&wrapperspb.BytesValue{}); err != nil {
				return err
			}
			return impl.stream(which, ss)
		}
	}
	srv := grpc.NewServer()
	srv.RegisterService(&grpc.ServiceDesc{ServiceName: "lab.Credit", HandlerType: (*any)(nil), Streams: []grpc.StreamDesc{
		{StreamName: "Ignored", ServerStreams: true, Handler: handler(0)},
		{StreamName: "Read", ServerStreams: true, Handler: handler(1)},
	}}, impl)
	go srv.Serve(l)
	defer srv.Stop()
	conn, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	check(err)
	defer conn.Close()
	open := func(method string) grpc.ClientStream {
		cs, err := conn.NewStream(context.Background(), &grpc.StreamDesc{ServerStreams: true}, "/lab.Credit/"+method)
		check(err)
		check(cs.SendMsg(wrapperspb.Bytes(nil)))
		check(cs.CloseSend())
		return cs
	}
	open("Ignored")
	show("gRPC stream", stall(&impl.sent[0]))

	// A second stream on the same connection, whose messages are read.
	read := open("Read")
	start, n := time.Now(), 0
	for time.Since(start) < time.Second {
		if err := read.RecvMsg(&wrapperspb.BytesValue{}); err != nil {
			if err == io.EOF {
				break
			}
			check(err)
		}
		n++
	}
	fmt.Printf("  a second stream on this connection, which is read:  %d messages in one second; the first one still has %d\n", n, impl.sent[0].Load())
}

func main() {
	fmt.Printf("messages of %d bytes that a sender can hand over while nobody reads\n", message)
	channel()
	tcp()
	overHTTP()
	overGRPC()
}
