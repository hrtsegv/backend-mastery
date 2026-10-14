// Command encodinglab compares byte counts and measured DEFLATE encode/decode
// cost for row/column layouts. It creates deterministic, correlated input.
package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"runtime"
	"time"
)

func main() {
	const n = 100_000
	fmt.Printf("%s rows=%d; DEFLATE BestSpeed; one timed run per layout\n", runtime.Version(), n)
	var rows, columns, varints []byte
	for i := range uint64(n) {
		rows = binary.LittleEndian.AppendUint64(rows, i)
		rows = binary.LittleEndian.AppendUint64(rows, i/1000)
		rows = binary.LittleEndian.AppendUint64(rows, i%4)
		varints = binary.AppendUvarint(varints, i)
		varints = binary.AppendUvarint(varints, i/1000)
		varints = binary.AppendUvarint(varints, i%4)
	}
	for col := range 3 {
		for i := range uint64(n) {
			v := i
			if col == 1 {
				v = i / 1000
			} else if col == 2 {
				v = i % 4
			}
			columns = binary.LittleEndian.AppendUint64(columns, v)
		}
	}
	for _, sample := range []struct {
		name string
		data []byte
	}{{"fixed rows", rows}, {"fixed columns", columns}, {"varint rows", varints}} {
		var compressed bytes.Buffer
		start := time.Now()
		w, err := flate.NewWriter(&compressed, flate.BestSpeed)
		check(err)
		_, err = w.Write(sample.data)
		check(err)
		check(w.Close())
		encode := time.Since(start)
		start = time.Now()
		r := flate.NewReader(bytes.NewReader(compressed.Bytes()))
		decoded, err := io.ReadAll(io.LimitReader(r, int64(len(sample.data))+1))
		check(err)
		check(r.Close())
		decode := time.Since(start)
		if !bytes.Equal(decoded, sample.data) {
			panic("round trip mismatch or output exceeded limit")
		}
		fmt.Printf("%-13s raw=%7d compressed=%6d encode=%7.2fms decode=%7.2fms\n", sample.name, len(sample.data), compressed.Len(), float64(encode.Microseconds())/1000, float64(decode.Microseconds())/1000)
	}
	var rawKeys, prefixKeys int
	previous := ""
	for i := range n {
		key := fmt.Sprintf("tenant/0001/event/%08d", i)
		shared := 0
		if i%16 != 0 {
			for shared < min(len(previous), len(key)) && previous[shared] == key[shared] {
				shared++
			}
		}
		rawKeys += 1 + len(key)             // one-byte length, keys shorter than 128 bytes
		prefixKeys += 2 + len(key) - shared // one-byte shared and suffix lengths
		previous = key
	}
	fmt.Printf("keys: length-prefixed=%d prefix-encoded=%d restart-interval=16 (offset array excluded)\n", rawKeys, prefixKeys)
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
