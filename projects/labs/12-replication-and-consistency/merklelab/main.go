// Command merklelab compares two replicas with a million records by means of hash trees,
// and counts what has to be sent until they are equal.
//
//	go run ./12-replication-and-consistency/merklelab      # 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
)

const (
	records  = 1_000_000
	keySize  = 16
	valSize  = 200
	hashSize = 16
)

// mix is a good 64-bit hash of a number. It stands for a real hash of key and value.
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// tree is a binary hash tree in an array: node i has the children 2i and 2i+1. A record
// belongs to a leaf according to the first bits of the hash of its key.
func tree(versions []uint64, bits int) []uint64 {
	leaves := 1 << bits
	t := make([]uint64, 2*leaves)
	for key, v := range versions {
		t[leaves+int(mix(uint64(key))>>(64-bits))] ^= mix(uint64(key)<<20 ^ v)
	}
	for i := leaves - 1; i > 0; i-- {
		t[i] = mix(t[2*i] ^ mix(t[2*i+1]))
	}
	return t
}

func main() {
	fmt.Printf("%d records of %d bytes. A list of all keys and hashes would be %.0f MB\n\n", records, keySize+valSize, float64(records*(keySize+hashSize))/1e6)
	fmt.Printf("%-10s %10s %16s %14s %16s %14s\n", "different", "leaves", "hashes compared", "tree, sent", "records, sent", "really needed")
	r := rand.New(rand.NewPCG(12, 7))
	for _, different := range []int{0, 10, 1000, 50_000} {
		a := make([]uint64, records)
		b := make([]uint64, records)
		for _, key := range r.Perm(records)[:different] {
			b[key] = 1
		}
		for _, bits := range []int{10, 15, 20} {
			ta, tb := tree(a, bits), tree(b, bits)
			compared, bad := 0, []int{}
			level := []int{1}
			for len(level) > 0 {
				var next []int
				for _, i := range level {
					compared++
					switch {
					case ta[i] == tb[i]:
					case i >= 1<<bits:
						bad = append(bad, i)
					default:
						next = append(next, 2*i, 2*i+1)
					}
				}
				level = next
			}
			inLeaf := make([]int, 1<<bits)
			for key := range records {
				inLeaf[mix(uint64(key))>>(64-bits)]++
			}
			send := 0
			for _, i := range bad {
				send += inLeaf[i-1<<bits]
			}
			fmt.Printf("%-10d %10d %16d %11.3f MB %13.3f MB %11.3f MB\n", different, 1<<bits, compared,
				float64(compared*hashSize)/1e6, float64(send*(keySize+valSize))/1e6, float64(different*(keySize+valSize))/1e6)
		}
	}
}
