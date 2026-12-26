package logkv

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

// A record is: checksum (4), length of the key (2), length of the value (4), key, value.
// The highest bit of the value's length means that the key was deleted.
type record struct {
	key, value string
	gone       bool
}

const (
	header  = 10
	deleted = 1 << 31
)

var errShort = errors.New("logkv: the record is incomplete or damaged")

func (r record) encode() []byte {
	size := uint32(len(r.value))
	if r.gone {
		size |= deleted
	}
	b := make([]byte, 4, header+len(r.key)+len(r.value))
	b = binary.BigEndian.AppendUint16(b, uint16(len(r.key)))
	b = binary.BigEndian.AppendUint32(b, size)
	b = append(append(b, r.key...), r.value...)
	binary.BigEndian.PutUint32(b, crc32.ChecksumIEEE(b[4:]))
	return b
}

func decode(b []byte) (r record, size int, err error) {
	if len(b) < header {
		return r, 0, errShort
	}
	key, value := int(binary.BigEndian.Uint16(b[4:])), binary.BigEndian.Uint32(b[6:])
	r.gone = value&deleted != 0
	size = header + key + int(value&^deleted)
	if len(b) < size || crc32.ChecksumIEEE(b[4:size]) != binary.BigEndian.Uint32(b) {
		return r, 0, errShort
	}
	r.key, r.value = string(b[header:header+key]), string(b[header+key:size])
	return r, size, nil
}

// each calls f for every record and returns where the undamaged part of the file ends.
func each(g *segment, f func(record, place)) (int64, error) {
	b := make([]byte, g.f.Size())
	if len(b) > 0 {
		if _, err := g.f.ReadAt(b, 0); err != nil && err != io.EOF {
			return 0, err
		}
	}
	off := 0
	for off < len(b) {
		r, size, err := decode(b[off:])
		if err != nil {
			break
		}
		f(r, place{g, int64(off), size})
		off += size
	}
	return int64(off), nil
}
