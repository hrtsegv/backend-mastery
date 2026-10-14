// Command wallab demonstrates framing and conservative prefix recovery in memory.
// This is a codec experiment, not a durable WAL implementation.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

const maxPayload = 1 << 20

var (
	errCorrupt = errors.New("corrupt frame")
	table      = crc32.MakeTable(crc32.Castagnoli)
)

func frame(payload []byte) []byte {
	if len(payload) > maxPayload {
		panic("oversize payload")
	}
	b := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(b, uint32(len(payload)))
	copy(b[8:], payload)
	h := crc32.New(table)
	h.Write(b[:4])
	h.Write(payload)
	binary.LittleEndian.PutUint32(b[4:], h.Sum32())
	return b
}

func scan(b []byte) (records, valid int, err error) {
	for valid < len(b) {
		remaining := b[valid:]
		if len(remaining) < 8 {
			return records, valid, io.ErrUnexpectedEOF
		}
		n := binary.LittleEndian.Uint32(remaining)
		if n > maxPayload {
			return records, valid, errCorrupt
		}
		if uint64(n)+8 > uint64(len(remaining)) {
			return records, valid, io.ErrUnexpectedEOF
		}
		h := crc32.New(table)
		h.Write(remaining[:4])
		h.Write(remaining[8 : 8+int(n)])
		if h.Sum32() != binary.LittleEndian.Uint32(remaining[4:]) {
			return records, valid, errCorrupt
		}
		valid += 8 + int(n)
		records++
	}
	return records, valid, nil
}

func main() {
	var log []byte
	for _, payload := range []string{"alpha", "beta", "gamma"} {
		log = append(log, frame([]byte(payload))...)
	}
	for _, cut := range []int{0, 12, 13, 25, len(log) - 1, len(log)} {
		n, end, err := scan(log[:cut])
		fmt.Printf("cut=%2d records=%d valid-bytes=%2d error=%v\n", cut, n, end, err)
	}
	bad := append([]byte(nil), log...)
	bad[8] ^= 1
	n, end, err := scan(bad)
	fmt.Printf("middle corruption: records=%d valid-bytes=%d error=%v\n", n, end, err)
}
