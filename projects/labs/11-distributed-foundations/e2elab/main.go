// Command e2elab sends messages through three relays. Each hop checks a checksum and
// confirms. Then it looks at what arrived, with and without a check at the two ends.
//
//	go run ./11-distributed-foundations/e2elab      # about 2 s, no server needed
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"math/rand/v2"
)

const (
	messages = 1_000_000
	hops     = 3
	flips    = 1e-5 // a relay damages a message in its own memory
	crashes  = 1e-5 // a relay dies after it has confirmed and before it has sent
)

type packet struct {
	body []byte
	crc  uint32
}

func pack(body []byte) packet { return packet{body, crc32.ChecksumIEEE(body)} }

// forward sends a message through all relays. Every link is perfect, and every relay
// checks the checksum when a message arrives and calculates a new one when it sends.
func forward(r *rand.Rand, body []byte) (out []byte, arrived bool, refused int) {
	p := pack(append([]byte(nil), body...))
	for range hops {
		if crc32.ChecksumIEEE(p.body) != p.crc {
			return nil, false, 1
		}
		if r.Float64() < crashes {
			return nil, false, 0
		}
		if r.Float64() < flips {
			p.body[r.IntN(len(p.body))] ^= 1 << r.IntN(8)
		}
		p = pack(p.body)
	}
	if crc32.ChecksumIEEE(p.body) != p.crc {
		return nil, false, 1
	}
	return p.body, true, 0
}

func main() {
	fmt.Printf("1. %d messages through %d relays; every hop checks a CRC and confirms\n", messages, hops)
	for _, endToEnd := range []bool{false, true} {
		r := rand.New(rand.NewPCG(1, 6))
		lost, damaged, refusedByHop, repeated, answersLost, twice := 0, 0, 0, 0, 0, 0
		seen := make([]bool, messages)
		body := make([]byte, 64)
		for id := range messages {
			for i := 0; i < len(body); i += 8 {
				binary.LittleEndian.PutUint64(body[i:], r.Uint64())
			}
			binary.LittleEndian.PutUint64(body, uint64(id))
			sum := sha256.Sum256(body)
			for {
				got, arrived, refused := forward(r, body)
				refusedByHop += refused
				if !endToEnd {
					if !arrived {
						lost++
					} else if sha256.Sum256(got) != sum {
						damaged++
					}
					break
				}
				// The receiver checks the sender's hash, remembers the number, and confirms.
				ok := arrived && sha256.Sum256(got) == sum
				if ok {
					if seen[id] {
						twice++ // recognized and ignored
					}
					seen[id] = true
					if r.Float64() >= crashes {
						break
					}
					answersLost++
				}
				repeated++
			}
		}
		if !endToEnd {
			fmt.Printf("   checks between neighbors only:   %d lost, %d damaged, %d of them noticed by a hop\n", lost, damaged, refusedByHop)
			continue
		}
		missing := 0
		for _, ok := range seen {
			if !ok {
				missing++
			}
		}
		fmt.Printf("   hash and confirmation at the ends: %d lost, 0 damaged, %d sent again, %d arrived twice and were recognized\n", missing, repeated, twice)
	}

	fmt.Println("\n2. A page that calls 10 services, each of them available 99.9% of the time")
	fmt.Printf("   %-36s %12s %22s\n", "services that the page can't do without", "available", "broken per month")
	for _, hard := range []int{10, 5, 2, 1} {
		a := math.Pow(0.999, float64(hard))
		fmt.Printf("   %-36d %11.2f%% %18.0f min\n", hard, 100*a, (1-a)*30*24*60)
	}
}
