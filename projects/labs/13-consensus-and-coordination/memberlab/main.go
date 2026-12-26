// Command memberlab changes the members of a cluster. It looks for pairs of majorities that
// don't share a server, lets the Raft model of this module change its members with three
// different rules, and calculates how long a server needs to catch up.
//
//	go run ./13-consensus-and-coordination/memberlab      # 20 s, no server needed
package main

import (
	"fmt"
	"math/bits"
	"strings"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
	"backend-mastery/labs/13-consensus-and-coordination/internal/raftmodel"
)

func main() {
	pairs()
	rules()
	catchUp()
}

func name(set uint8) string {
	var s []string
	for i := range 8 {
		if set>>i&1 == 1 {
			s = append(s, fmt.Sprint(i+1))
		}
	}
	return "{" + strings.Join(s, " ") + "}"
}

// pairs: while a list of members is being replaced, some servers use the old one and some
// the new one. Can two groups decide without knowing of each other?
func pairs() {
	fmt.Println("1. One majority of the old list, one of the new list: can they have no server in common?")
	for _, c := range []struct {
		what     string
		old, new uint8
	}{
		{"add one", 0b0111, 0b1111},
		{"add one", 0b01111, 0b11111},
		{"remove one", 0b11111, 0b01111},
		{"remove one", 0b1111, 0b0111},
		{"add two", 0b00111, 0b11111},
		{"remove two", 0b11111, 0b00111},
		{"replace one", 0b0111, 0b1011},
		{"replace one of five", 0b011111, 0b101111},
	} {
		example, count, total := "", 0, 0
		for a := uint8(1); a < 128; a++ {
			for b := uint8(1); b < 128; b++ {
				if a&^c.old != 0 || b&^c.new != 0 || bits.OnesCount8(a) != bits.OnesCount8(c.old)/2+1 || bits.OnesCount8(b) != bits.OnesCount8(c.new)/2+1 {
					continue
				}
				total++
				if a&b == 0 {
					count++
					if example == "" {
						example = fmt.Sprintf(", for example %s and %s", name(a), name(b))
					}
				}
			}
		}
		fmt.Printf("   %-20s %-14s → %-14s %2d of %3d pairs%s\n", c.what, name(c.old), name(c.new), count, total, example)
	}
}

func rules() {
	fmt.Println("\n2. The Raft model with changes of the members")
	for _, v := range []struct {
		name string
		r    raftmodel.Rules
	}{
		{"any change at once", raftmodel.Rules{Servers: 4, Members: 0b0111, Terms: 3, Log: 2, Changes: true, AnyChange: true, ChangeImmediately: true}},
		{"one server at a time, but a new leader may begin at once", raftmodel.Rules{Servers: 4, Terms: 3, Log: 2, Changes: true, ChangeImmediately: true}},
	} {
		res := explore.Search(v.r.Protocol(), 2_000_000)
		fmt.Printf("   %s:\n", v.name)
		res.Print("   ")
	}
	r := raftmodel.Rules{Servers: 4, Terms: 3, Log: 2, Changes: true}
	n, problem, full := explore.Check(r.Protocol(), r.Same, 1_500_000)
	if problem == "" {
		problem = "nothing goes wrong"
	}
	fmt.Printf("   one at a time, and only after the leader has committed an entry of its own term:\n      %d situations, all visited: %v, %s\n", n, full, problem)
}

// catchUp: a new or returning server needs the state. Until then, it doesn't help anybody.
func catchUp() {
	const network = 100e6 // bytes per second for one follower
	fmt.Println("\n3. Catching up at 100 MB/s, while the others write 20 MB/s")
	fmt.Printf("   %-18s %14s %22s\n", "state", "snapshot", "and the log since then")
	for _, gb := range []float64{0.1, 2, 8, 100, 1000} {
		first := gb * 1e9 / network
		// While the snapshot is sent, 20 MB/s of log are added, and so on.
		all := gb * 1e9 / (network - 20e6)
		fmt.Printf("   %-18s %12.0f s %20.0f s\n", fmt.Sprintf("%g GB", gb), first, all)
	}
}
