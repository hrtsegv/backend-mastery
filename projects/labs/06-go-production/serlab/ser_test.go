// serlab: what serialization costs, on the same data, in bytes and in time.
//
//	go test -bench . -benchmem ./06-go-production/serlab
//	GOEXPERIMENT=jsonv2 go test -bench . -benchmem ./06-go-production/serlab
//
// The protobuf messages are chapter 7's, so the comparison is the same fields
// with the same values rather than two approximations of each other.
package serlab

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	pb "backend-mastery/labs/06-go-production/grpclab/orderpb"
)

// Order mirrors pb.Order exactly, with the json tags a real service would use.
type Order struct {
	ID         string   `json:"id"`
	Quantity   int32    `json:"quantity"`
	TotalCents int64    `json:"total_cents"`
	Paid       bool     `json:"paid"`
	Tags       []string `json:"tags,omitempty"`
}

func sample(n int) ([]Order, []*pb.Order) {
	gs := make([]Order, n)
	ps := make([]*pb.Order, n)
	for i := range gs {
		id := "order-" + strconv.Itoa(i)
		gs[i] = Order{ID: id, Quantity: int32(i%7 + 1), TotalCents: int64(i*131 + 99), Paid: i%2 == 0, Tags: []string{"web", "rush"}}
		ps[i] = &pb.Order{Id: id, Quantity: gs[i].Quantity, TotalCents: gs[i].TotalCents, Paid: gs[i].Paid, Tags: gs[i].Tags}
	}
	return gs, ps
}

var (
	small, smallPB   = sample(1)
	large, largePB   = sample(1000)
	smallJSON, _     = json.Marshal(small[0])
	largeJSON, _     = json.Marshal(large)
	smallProto, _    = proto.Marshal(smallPB[0])
	largeProtoBundle = func() []byte {
		// A repeated field, so one message holds all 1000 -- the fair
		// comparison with a JSON array.
		var out []byte
		for _, p := range largePB {
			m, err := proto.Marshal(p)
			if err != nil {
				panic(err)
			}
			// Length-delimited framing, as a stream of messages requires.
			out = protowire.AppendVarint(out, uint64(len(m)))
			out = append(out, m...)
		}
		return out
	}()
)

func TestSizes(t *testing.T) {
	t.Logf("one order:    json %d bytes, protobuf %d bytes (%.2fx)",
		len(smallJSON), len(smallProto), float64(len(smallJSON))/float64(len(smallProto)))
	t.Logf("1000 orders:  json %d bytes, protobuf %d bytes framed, %d bytes as one batch (%.2fx)",
		len(largeJSON), len(largeProtoBundle), len(largeProtoBatch),
		float64(len(largeJSON))/float64(len(largeProtoBatch)))

	zj, zp := gzipped(largeJSON), gzipped(largeProtoBatch)
	t.Logf("  the same, gzip:  json %d bytes (%.1fx smaller), protobuf %d bytes (%.1fx smaller)",
		len(zj), float64(len(largeJSON))/float64(len(zj)), len(zp), float64(len(largeProtoBatch))/float64(len(zp)))
}

func gzipped(b []byte) []byte {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	w.Write(b)
	w.Close()
	return out.Bytes()
}

// BenchmarkGzipLargeJSON is what those bytes cost: compare with LargeJSONMarshal.
func BenchmarkGzipLargeJSON(b *testing.B) {
	w := gzip.NewWriter(io.Discard)
	for b.Loop() {
		w.Reset(io.Discard)
		w.Write(largeJSON)
		w.Close()
	}
}

var (
	sinkB   []byte
	sinkErr error
)

// ---------------------------------------------------------------- marshalling

func BenchmarkJSONMarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkB, sinkErr = json.Marshal(small[0])
	}
}

func BenchmarkProtoMarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkB, sinkErr = proto.Marshal(smallPB[0])
	}
}

// BenchmarkManualMarshalSmall is the floor: no reflection, no schema, a
// hand-written encoder. It says how much of JSON's cost is reflection.
func BenchmarkManualMarshalSmall(b *testing.B) {
	o := small[0]
	for b.Loop() {
		buf := make([]byte, 0, 128)
		buf = append(buf, `{"id":"`...)
		buf = append(buf, o.ID...)
		buf = append(buf, `","quantity":`...)
		buf = strconv.AppendInt(buf, int64(o.Quantity), 10)
		buf = append(buf, `,"total_cents":`...)
		buf = strconv.AppendInt(buf, o.TotalCents, 10)
		buf = append(buf, `,"paid":`...)
		buf = strconv.AppendBool(buf, o.Paid)
		buf = append(buf, `,"tags":[`...)
		for i, t := range o.Tags {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, '"')
			buf = append(buf, t...)
			buf = append(buf, '"')
		}
		buf = append(buf, `]}`...)
		sinkB = buf
	}
}

func BenchmarkJSONMarshalLarge(b *testing.B) {
	for b.Loop() {
		sinkB, sinkErr = json.Marshal(large)
	}
}

// BenchmarkProtoMarshalLargeBatch is the fair comparison with json.Marshal of a
// slice: one message with a repeated field, one allocation pass.
func BenchmarkProtoMarshalLargeBatch(b *testing.B) {
	batch := &pb.OrderBatch{Orders: largePB}
	for b.Loop() {
		sinkB, sinkErr = proto.Marshal(batch)
	}
}

// BenchmarkProtoMarshalLargeFramed marshals 1000 separate messages and frames
// them by hand, which is what a stream of messages costs.
func BenchmarkProtoMarshalLargeFramed(b *testing.B) {
	for b.Loop() {
		var out []byte
		for _, p := range largePB {
			m, err := proto.Marshal(p)
			if err != nil {
				b.Fatal(err)
			}
			out = protowire.AppendVarint(out, uint64(len(m)))
			out = append(out, m...)
		}
		sinkB = out
	}
}

// ------------------------------------------------------------- unmarshalling

var (
	sinkOrder  Order
	sinkOrders []Order
	sinkPB     pb.Order
)

func BenchmarkJSONUnmarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkOrder = Order{}
		sinkErr = json.Unmarshal(smallJSON, &sinkOrder)
	}
}

func BenchmarkProtoUnmarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkPB = pb.Order{}
		sinkErr = proto.Unmarshal(smallProto, &sinkPB)
	}
}

var largeProtoBatch = func() []byte {
	b, err := proto.Marshal(&pb.OrderBatch{Orders: largePB})
	if err != nil {
		panic(err)
	}
	return b
}()

var sinkBatch pb.OrderBatch

func BenchmarkProtoUnmarshalLargeBatch(b *testing.B) {
	for b.Loop() {
		sinkBatch = pb.OrderBatch{}
		sinkErr = proto.Unmarshal(largeProtoBatch, &sinkBatch)
	}
}

func BenchmarkJSONUnmarshalLarge(b *testing.B) {
	for b.Loop() {
		sinkOrders = nil
		sinkErr = json.Unmarshal(largeJSON, &sinkOrders)
	}
}

// BenchmarkJSONDecoderLarge streams instead of holding the whole document, which
// is the choice that matters for request bodies rather than for CPU.
func BenchmarkJSONDecoderLarge(b *testing.B) {
	for b.Loop() {
		dec := json.NewDecoder(bytes.NewReader(largeJSON))
		sinkOrders = nil
		if _, err := dec.Token(); err != nil { // consume '['
			b.Fatal(err)
		}
		for dec.More() {
			var o Order
			if err := dec.Decode(&o); err != nil {
				b.Fatal(err)
			}
			sinkOrders = append(sinkOrders, o)
		}
	}
}

// BenchmarkJSONReadAllThenUnmarshal is what most handlers do with a body.
func BenchmarkJSONReadAllThenUnmarshal(b *testing.B) {
	for b.Loop() {
		body, err := io.ReadAll(bytes.NewReader(largeJSON))
		if err != nil {
			b.Fatal(err)
		}
		sinkOrders = nil
		sinkErr = json.Unmarshal(body, &sinkOrders)
	}
}

// --------------------------------------------------- the pass-through case

type Envelope struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

type EnvelopeParsed struct {
	Kind    string `json:"kind"`
	Payload Order  `json:"payload"`
}

var envelopeJSON = func() []byte {
	b, err := json.Marshal(EnvelopeParsed{Kind: "order", Payload: small[0]})
	if err != nil {
		panic(err)
	}
	return b
}()

// A gateway that only routes on Kind should not pay to parse Payload.
func BenchmarkEnvelopeRawMessage(b *testing.B) {
	for b.Loop() {
		var e Envelope
		sinkErr = json.Unmarshal(envelopeJSON, &e)
		sinkB = e.Payload
	}
}

func BenchmarkEnvelopeFullyParsed(b *testing.B) {
	for b.Loop() {
		var e EnvelopeParsed
		sinkErr = json.Unmarshal(envelopeJSON, &e)
		sinkOrder = e.Payload
	}
}

// --------------------------------------------------------- map vs struct

// Decoding into map[string]any is what "we don't know the schema" costs.
func BenchmarkJSONUnmarshalToMap(b *testing.B) {
	var m map[string]any
	for b.Loop() {
		m = nil
		sinkErr = json.Unmarshal(smallJSON, &m)
	}
	_ = fmt.Sprint(len(m))
}
