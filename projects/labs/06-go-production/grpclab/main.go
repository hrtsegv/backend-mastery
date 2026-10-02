// grpclab: gRPC from the wire up -- the protobuf encoding byte by byte, the
// HTTP/2 request a call actually becomes, deadline propagation, cancellation,
// and what a stream saves over repeated unary calls.
//
//	go run ./06-go-production/grpclab
//
// Regenerating the stubs (only needed if order.proto changes):
//
//	protoc --go_out=. --go_opt=module=backend-mastery/labs/06-go-production/grpclab \
//	       --go-grpc_out=. --go-grpc_opt=module=backend-mastery/labs/06-go-production/grpclab \
//	       orderpb/order.proto
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	pb "backend-mastery/labs/06-go-production/grpclab/orderpb"
)

func main() {
	wireFormat()
	http2Mapping()
	deadlinesAndCancellation()
	unaryVsStream()
}

// --------------------------------------------------------- 1. the wire format

func wireFormat() {
	fmt.Println("=== 1. protobuf on the wire, decoded by hand ===")

	o := &pb.Order{Id: "A7", Quantity: 3, TotalCents: 1999, Paid: true, Tags: []string{"rush"}}
	b, err := proto.Marshal(o)
	if err != nil {
		panic(err)
	}
	fmt.Printf("  message: %d bytes: % x\n", len(b), b)
	decode(b, "  ")

	// Zero values cost nothing: proto3 omits them entirely.
	empty, _ := proto.Marshal(&pb.Order{})
	zeroish, _ := proto.Marshal(&pb.Order{Id: "A7", Quantity: 0, Paid: false})
	fmt.Printf("  all fields zero:            %d bytes\n", len(empty))
	fmt.Printf("  one string, rest zero:      %d bytes (the zero fields are absent, not zero-valued)\n", len(zeroish))

	// Field number 16 costs an extra tag byte, forever.
	low, _ := proto.Marshal(&pb.Order{Tags: []string{"x"}})           // field 5
	high, _ := proto.Marshal(&pb.Order{NoteWithHighFieldNumber: "x"}) // field 16
	fmt.Printf("  one byte in field 5:        %d bytes\n", len(low))
	fmt.Printf("  one byte in field 16:       %d bytes (tags for fields >= 16 take two bytes)\n", len(high))

	// The comparison chapter 8 extends.
	j, _ := json.Marshal(map[string]any{
		"id": "A7", "quantity": 3, "total_cents": 1999, "paid": true, "tags": []string{"rush"},
	})
	fmt.Printf("  the same data as JSON:      %d bytes (%.1fx)\n", len(j), float64(len(j))/float64(len(b)))
	fmt.Println()
}

// decode walks a protobuf message with protowire, which is all a decoder is:
// read a tag, split it into field number and wire type, read the value.
func decode(b []byte, indent string) {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			fmt.Printf("%sbad tag\n", indent)
			return
		}
		b = b[n:]
		var desc string
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			b, n = b[m:], m
			desc = fmt.Sprintf("varint %d", v)
		case protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			b, n = b[m:], m
			desc = fmt.Sprintf("bytes(%d) %q", len(v), v)
		case protowire.Fixed64Type:
			v, m := protowire.ConsumeFixed64(b)
			b, n = b[m:], m
			desc = fmt.Sprintf("fixed64 %d", v)
		case protowire.Fixed32Type:
			v, m := protowire.ConsumeFixed32(b)
			b, n = b[m:], m
			desc = fmt.Sprintf("fixed32 %d", v)
		default:
			fmt.Printf("%sunsupported wire type %v\n", indent, typ)
			return
		}
		fmt.Printf("%s  field %-2d wire type %d  %-3d bytes of value  %s\n", indent, num, typ, n, desc)
	}
	fmt.Printf("%s  (no field names on the wire: the .proto file is the schema, which is why\n", indent)
	fmt.Printf("%s   renaming a field is free and renumbering one is a breaking change.)\n", indent)
}

// ------------------------------------------------------- 2. the HTTP/2 mapping

// http2Mapping points a real gRPC client at a plain HTTP/2 (h2c) server, which
// prints the request it receives. A gRPC call is an HTTP/2 POST with a
// particular path, content type, and trailers -- nothing more.
func http2Mapping() {
	fmt.Println("=== 2. what a gRPC call looks like as HTTP/2 ===")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Printf("  %s %s %s\n", r.Proto, r.Method, r.URL.Path)
		var keys []string
		for k := range r.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("    %-18s %s\n", strings.ToLower(k)+":", strings.Join(r.Header[k], ", "))
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) >= 5 {
			msgLen := uint32(body[1])<<24 | uint32(body[2])<<16 | uint32(body[3])<<8 | uint32(body[4])
			fmt.Printf("    body: %d bytes = 1 compressed flag + 4 big-endian length (%d) + message: % x\n",
				len(body), msgLen, body[5:])
		}

		// Answer as gRPC does: a length-prefixed message, then status in trailers.
		resp, _ := proto.Marshal(&pb.GetResponse{Order: &pb.Order{Id: "A7"}})
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
		w.WriteHeader(http.StatusOK)
		frame := make([]byte, 5, 5+len(resp))
		frame[0] = 0
		frame[1], frame[2], frame[3], frame[4] = byte(len(resp)>>24), byte(len(resp)>>16), byte(len(resp)>>8), byte(len(resp))
		frame = append(frame, resp...)
		w.Write(frame)
		w.Header().Set("Grpc-Status", "0")
		fmt.Println("    response: HTTP 200 + content-type application/grpc + trailer grpc-status: 0")
	})
	srv := &http.Server{Handler: h2c.NewHandler(h, &http2.Server{})}
	go srv.Serve(ln)
	defer srv.Close()

	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		panic(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	_, err = pb.NewOrdersClient(conn).Get(ctx, &pb.GetRequest{Id: "A7"})
	fmt.Printf("  client result: %v\n", err)
	fmt.Println("  Note grpc-timeout: the client's deadline travels as a header, which is why a")
	fmt.Println("  gRPC deadline reaches the server and an HTTP timeout does not.")
	fmt.Println()
}

// ------------------------------------------ 3. deadlines and cancellation

type ordersServer struct {
	pb.UnimplementedOrdersServer
	slowSawCancel atomic.Value // string
}

func (s *ordersServer) Get(ctx context.Context, _ *pb.GetRequest) (*pb.GetResponse, error) {
	var remaining int64 = -1
	if dl, ok := ctx.Deadline(); ok {
		remaining = time.Until(dl).Milliseconds()
	}
	return &pb.GetResponse{Order: &pb.Order{Id: "A7"}, RemainingMs: remaining}, nil
}

func (s *ordersServer) Slow(ctx context.Context, _ *pb.GetRequest) (*pb.GetResponse, error) {
	select {
	case <-time.After(2 * time.Second):
		s.slowSawCancel.Store("completed: never noticed the client leaving")
		return &pb.GetResponse{Order: &pb.Order{Id: "slow"}}, nil
	case <-ctx.Done():
		dl := "no deadline"
		if d, ok := ctx.Deadline(); ok {
			dl = fmt.Sprintf("deadline was set, %s past it", time.Since(d).Round(time.Millisecond))
		}
		s.slowSawCancel.Store(fmt.Sprintf("ctx.Err() = %v (%s)", ctx.Err(), dl))
		return nil, status.FromContextError(ctx.Err()).Err()
	}
}

func (s *ordersServer) List(req *pb.ListRequest, stream pb.Orders_ListServer) error {
	for i := 0; i < int(req.Count); i++ {
		if err := stream.Send(&pb.Order{Id: fmt.Sprintf("o%d", i), Quantity: int32(i)}); err != nil {
			return err
		}
	}
	return nil
}

func startServer() (*grpc.Server, *ordersServer, string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	impl := &ordersServer{}
	s := grpc.NewServer()
	pb.RegisterOrdersServer(s, impl)
	go s.Serve(ln)
	return s, impl, ln.Addr().String()
}

func deadlinesAndCancellation() {
	fmt.Println("=== 3. deadline propagation and cancellation ===")
	srv, impl, addr := startServer()
	defer srv.Stop()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	client := pb.NewOrdersClient(conn)

	// With a deadline: the server is told how long it has.
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	resp, err := client.Get(ctx, &pb.GetRequest{Id: "A7"})
	cancel()
	if err != nil {
		fmt.Printf("  with a 750ms deadline: error %v\n", err)
	} else {
		fmt.Printf("  client deadline 750ms -> server sees %d ms remaining\n", resp.RemainingMs)
	}

	// Without one: the server has no deadline at all, and cannot invent one.
	resp, err = client.Get(context.Background(), &pb.GetRequest{Id: "A7"})
	if err != nil {
		fmt.Printf("  with no deadline: error %v\n", err)
	} else {
		fmt.Printf("  client with no deadline -> server sees remaining = %d (-1 means no deadline)\n", resp.RemainingMs)
	}

	// Cancellation: the client goes away mid-call.
	cctx, ccancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Slow(cctx, &pb.GetRequest{Id: "A7"})
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	ccancel()
	clientErr := <-done
	time.Sleep(100 * time.Millisecond)
	fmt.Printf("  client cancels after 200ms: client gets code=%s\n", status.Code(clientErr))
	fmt.Printf("    server observed: %v\n", impl.slowSawCancel.Load())

	// A deadline that expires is a different code from a cancellation.
	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, err = client.Slow(dctx, &pb.GetRequest{Id: "A7"})
	dcancel()
	time.Sleep(100 * time.Millisecond)
	fmt.Printf("  client deadline expires:    client gets code=%s\n", status.Code(err))
	fmt.Printf("    server observed: %v\n", impl.slowSawCancel.Load())
	fmt.Println()
}

// ------------------------------------------------------ 4. unary vs streaming

func unaryVsStream() {
	fmt.Println("=== 4. 2000 messages: unary calls vs one server stream ===")
	srv, _, addr := startServer()
	defer srv.Stop()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	client := pb.NewOrdersClient(conn)
	const n = 2000

	start := time.Now()
	for i := 0; i < n; i++ {
		if _, err := client.Get(context.Background(), &pb.GetRequest{Id: "A7"}); err != nil {
			panic(err)
		}
	}
	unary := time.Since(start)

	start = time.Now()
	stream, err := client.List(context.Background(), &pb.ListRequest{Count: n})
	if err != nil {
		panic(err)
	}
	got := 0
	for {
		_, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		got++
	}
	streamed := time.Since(start)

	fmt.Printf("  %d unary calls:   %s total, %s per message\n", n, unary.Round(time.Millisecond), (unary / n).Round(time.Microsecond))
	fmt.Printf("  1 stream, %d msgs: %s total, %s per message (%.1fx)\n", got, streamed.Round(time.Millisecond),
		(streamed / time.Duration(got)).Round(time.Microsecond), float64(unary)/float64(streamed))
	fmt.Println("  Both run over one HTTP/2 connection; the difference is per-call stream setup,")
	fmt.Println("  headers and trailers, not connection or TLS setup.")
	fmt.Printf("  (codes used above: %s=%d, %s=%d)\n", codes.DeadlineExceeded, codes.DeadlineExceeded, codes.Canceled, codes.Canceled)
}
