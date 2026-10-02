//go:build goexperiment.jsonv2

// These benchmarks exist only when the toolchain is built with the jsonv2
// experiment enabled:
//
//	GOEXPERIMENT=jsonv2 go test -bench 'V2|JSONMarshalSmall|JSONUnmarshalSmall' -benchmem ./06-go-production/serlab
package serlab

import (
	jsonv2 "encoding/json/v2"
	"testing"
)

func BenchmarkJSONv2MarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkB, sinkErr = jsonv2.Marshal(small[0])
	}
}

func BenchmarkJSONv2MarshalLarge(b *testing.B) {
	for b.Loop() {
		sinkB, sinkErr = jsonv2.Marshal(large)
	}
}

func BenchmarkJSONv2UnmarshalSmall(b *testing.B) {
	for b.Loop() {
		sinkOrder = Order{}
		sinkErr = jsonv2.Unmarshal(smallJSON, &sinkOrder)
	}
}

func BenchmarkJSONv2UnmarshalLarge(b *testing.B) {
	for b.Loop() {
		sinkOrders = nil
		sinkErr = jsonv2.Unmarshal(largeJSON, &sinkOrders)
	}
}
