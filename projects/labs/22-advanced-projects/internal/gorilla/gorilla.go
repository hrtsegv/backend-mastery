// Package gorilla compresses the samples of a time series, and reads them again. Times are the
// difference of differences, values the XOR with the value before (Pelkonen et al., "Gorilla: A
// Fast, Scalable, In-Memory Time Series Database", section 4.1).
//
// Write your own for P4.1 first, and compare afterwards. This one doesn't try to be fast.
package gorilla

import (
	"errors"
	"math"
	"math/bits"
)

// Chunk is a piece of a series. Its zero value is empty.
type Chunk struct {
	buf               []byte
	free              int // bits that are still free in the last byte
	N                 int
	t, delta          int64
	v                 uint64
	leading, trailing int
}

// Bytes returns the content. It is valid until the next Add.
func (c *Chunk) Bytes() []byte { return c.buf }

func (c *Chunk) write(v uint64, n int) {
	for n > 0 {
		if c.free == 0 {
			c.buf = append(c.buf, 0)
			c.free = 8
		}
		k := min(n, c.free)
		c.buf[len(c.buf)-1] |= byte(v>>(n-k)&(1<<k-1)) << (c.free - k)
		c.free -= k
		n -= k
	}
}

// Add appends a sample. Times must rise.
func (c *Chunk) Add(t int64, value float64) {
	v := math.Float64bits(value)
	switch {
	case c.N == 0:
		c.write(uint64(t), 64)
		c.write(v, 64)
		c.leading = -1
	default:
		delta := t - c.t
		switch dod := delta - c.delta; {
		case dod == 0:
			c.write(0, 1)
		case dod >= -63 && dod <= 64:
			c.write(0b10, 2)
			c.write(uint64(dod+63), 7)
		case dod >= -8191 && dod <= 8192:
			c.write(0b110, 3)
			c.write(uint64(dod+8191), 14)
		default:
			c.write(0b111, 3)
			c.write(uint64(dod), 64)
		}
		c.delta = delta
		c.value(v)
	}
	c.t, c.v = t, v
	c.N++
}

func (c *Chunk) value(v uint64) {
	x := v ^ c.v
	if x == 0 {
		c.write(0, 1)
		return
	}
	lead, trail := min(bits.LeadingZeros64(x), 31), bits.TrailingZeros64(x)
	if c.leading >= 0 && lead >= c.leading && trail >= c.trailing { // fits into the last window
		c.write(0b10, 2)
		c.write(x>>c.trailing, 64-c.leading-c.trailing)
		return
	}
	c.leading, c.trailing = lead, trail
	c.write(0b11, 2)
	c.write(uint64(lead), 5)
	c.write(uint64(64-lead-trail)&63, 6) // 64 is written as 0
	c.write(x>>trail, 64-lead-trail)
}

// ErrShort says that a chunk ends in the middle of a sample.
var ErrShort = errors.New("gorilla: the chunk is too short")

// Reader reads n samples from the content of a chunk.
type Reader struct {
	buf               []byte
	at                int // bits
	left, seen        int
	t, delta          int64
	v                 uint64
	leading, trailing int
	Err               error
}

func Read(b []byte, n int) *Reader { return &Reader{buf: b, left: n} }

func (r *Reader) read(n int) (v uint64) {
	if r.at+n > len(r.buf)*8 {
		r.Err = ErrShort
		return 0
	}
	for n > 0 {
		free := 8 - r.at&7
		k := min(n, free)
		v = v<<k | uint64(r.buf[r.at>>3]>>(free-k))&(1<<k-1)
		r.at += k
		n -= k
	}
	return v
}

// Next returns the next sample, or false at the end or after an error.
func (r *Reader) Next() (t int64, v float64, ok bool) {
	if r.left == 0 || r.Err != nil {
		return 0, 0, false
	}
	if r.seen == 0 {
		r.t, r.v = int64(r.read(64)), r.read(64)
	} else {
		switch {
		case r.read(1) == 0:
		case r.read(1) == 0:
			r.delta += int64(r.read(7)) - 63
		case r.read(1) == 0:
			r.delta += int64(r.read(14)) - 8191
		default:
			r.delta += int64(r.read(64))
		}
		r.t += r.delta
		if r.read(1) == 1 {
			if r.read(1) == 1 {
				r.leading = int(r.read(5))
				size := int(r.read(6))
				if size == 0 {
					size = 64
				}
				if r.trailing = 64 - r.leading - size; r.trailing < 0 {
					r.Err = ErrShort
					return 0, 0, false
				}
			}
			r.v ^= r.read(64-r.leading-r.trailing) << r.trailing
		}
	}
	if r.Err != nil {
		return 0, 0, false
	}
	r.left--
	r.seen++
	return r.t, math.Float64frombits(r.v), true
}
