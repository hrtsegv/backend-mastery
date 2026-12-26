// Package frame reads the messages of a small binary protocol, with four planted errors. They
// are of the kind that real parsers of binary formats had.
//
//	magic "BM"  | version 1 | kind | length of the body (4) | CRC-32 of the body (4) | body
//
// Kind 1 is a batch: the number of entries (4), then for each: length (2), bytes.
// Kind 2 is a range: offset (4), length (4), then the data that it refers to.
// Kind 3 is a list of numbers as varints.
package frame

// FLAWED: do not copy

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
)

const headerSize = 12

// Broken says which of the errors 1 to 4 are switched on. Each repair is one condition.
var Broken = [5]bool{1: true, 2: true, 3: true, 4: true}

var ErrBad = errors.New("frame: not a valid message")

type Message struct {
	Kind    byte
	Entries [][]byte // kind 1
	Part    []byte   // kind 2
	Numbers []uint64 // kind 3
}

// Decode reads one message.
func Decode(b []byte) (*Message, error) {
	if len(b) < headerSize || b[0] != 'B' || b[1] != 'M' || b[2] != 1 {
		return nil, ErrBad
	}
	size := binary.BigEndian.Uint32(b[4:])
	if uint64(size) != uint64(len(b)-headerSize) {
		return nil, ErrBad
	}
	body := b[headerSize:]
	if crc32.ChecksumIEEE(body) != binary.BigEndian.Uint32(b[8:]) {
		return nil, ErrBad
	}
	return decodeBody(b[3], body)
}

func decodeBody(kind byte, b []byte) (*Message, error) {
	m := &Message{Kind: kind}
	switch kind {
	case 1:
		if len(b) < 4 {
			return nil, ErrBad
		}
		n := binary.BigEndian.Uint32(b)
		b = b[4:]
		// Error 1: the sender decides how much memory we take. 4 bytes cost 100 GB.
		if !Broken[1] && int(n) > len(b)/2 {
			return nil, ErrBad
		}
		m.Entries = make([][]byte, 0, n)
		for range n {
			if len(b) < 2 {
				return nil, ErrBad
			}
			size := int(binary.BigEndian.Uint16(b))
			// Error 2: the two bytes of the length aren't counted.
			if len(b) < size || !Broken[2] && len(b) < 2+size {
				return nil, ErrBad
			}
			m.Entries = append(m.Entries, b[2:2+size])
			b = b[2+size:]
		}
	case 2:
		if len(b) < 8 {
			return nil, ErrBad
		}
		off, size := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:])
		data := b[8:]
		// Error 3: off+size overflows. 4294967295 + 2 = 1.
		if off+size > uint32(len(data)) || !Broken[3] && uint64(off)+uint64(size) > uint64(len(data)) {
			return nil, ErrBad
		}
		m.Part = data[off:][:size]
		b = nil
	case 3:
		for len(b) > 0 {
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return nil, ErrBad
			}
			// Error 4: 0x80 0x00 is also a zero. Two different messages mean the same, so
			// whoever compares or signs the bytes can be deceived.
			if !Broken[4] && n > 1 && b[n-1] == 0 {
				return nil, ErrBad
			}
			m.Numbers = append(m.Numbers, v)
			b = b[n:]
		}
	default:
		return nil, ErrBad
	}
	if len(b) > 0 {
		return nil, ErrBad
	}
	return m, nil
}

// Encode is the opposite of Decode.
func Encode(m *Message) []byte {
	var body []byte
	switch m.Kind {
	case 1:
		body = binary.BigEndian.AppendUint32(body, uint32(len(m.Entries)))
		for _, e := range m.Entries {
			body = binary.BigEndian.AppendUint16(body, uint16(len(e)))
			body = append(body, e...)
		}
	case 2:
		body = binary.BigEndian.AppendUint32(body, 0)
		body = binary.BigEndian.AppendUint32(body, uint32(len(m.Part)))
		body = append(body, m.Part...)
	case 3:
		for _, v := range m.Numbers {
			body = binary.AppendUvarint(body, v)
		}
	}
	return Frame(m.Kind, body)
}

// Frame puts the right header in front of any body.
func Frame(kind byte, body []byte) []byte {
	b := []byte{'B', 'M', 1, kind}
	b = binary.BigEndian.AppendUint32(b, uint32(len(body)))
	b = binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(body))
	return append(b, body...)
}
