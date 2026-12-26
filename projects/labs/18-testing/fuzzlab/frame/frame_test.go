package frame

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// FRAME_ERRORS=13 leaves only the errors 1 and 3 in the code. fuzzlab uses it.
func init() {
	if only, ok := os.LookupEnv("FRAME_ERRORS"); ok {
		for i := range Broken {
			Broken[i] = strings.Contains(only, string(rune('0'+i)))
		}
	}
}

// The tests that everybody writes. They pass, with all four errors in the code.
func TestRoundTrip(t *testing.T) {
	for _, m := range examples() {
		got, err := Decode(Encode(m))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(Encode(got), Encode(m)) {
			t.Errorf("%+v became %+v", m, got)
		}
	}
	for _, bad := range [][]byte{nil, []byte("BM"), Encode(examples()[0])[:20], bytes.Repeat([]byte{0}, 50)} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("%x was accepted", bad)
		}
	}
}

func examples() []*Message {
	return []*Message{
		{Kind: 1, Entries: [][]byte{[]byte("hello"), []byte("fuzz")}},
		{Kind: 2, Part: []byte("part of the data")},
		{Kind: 3, Numbers: []uint64{0, 1, 300, 1 << 40}},
	}
}

// 1. The simplest target: any bytes, and no examples.
func FuzzNothing(f *testing.F) {
	f.Fuzz(func(t *testing.T, b []byte) { Decode(b) })
}

// 2. The same with three valid messages to start from.
func FuzzExamples(f *testing.F) {
	for _, m := range examples() {
		f.Add(Encode(m))
	}
	f.Fuzz(func(t *testing.T, b []byte) { Decode(b) })
}

// 3. The target builds the header itself, so every input gets past the checksum.
func FuzzBody(f *testing.F) {
	for _, m := range examples() {
		f.Add(m.Kind, Encode(m)[headerSize:])
	}
	f.Fuzz(func(t *testing.T, kind byte, body []byte) { Decode(Frame(kind%4, body)) })
}

// 4. The same, and it asks for more than "no panic". What was read, written again, must be
// the same bytes. (Not for kind 2: there, the offset may be lost.)
func FuzzSame(f *testing.F) {
	for _, m := range examples() {
		f.Add(m.Kind, Encode(m)[headerSize:])
	}
	f.Fuzz(func(t *testing.T, kind byte, body []byte) {
		b := Frame(kind%4, body)
		m, err := Decode(b)
		if err == nil && m.Kind != 2 && !bytes.Equal(Encode(m), b) {
			t.Fatalf("%x is read as %+v, and that is written as %x", body, *m, Encode(m)[headerSize:])
		}
	})
}
