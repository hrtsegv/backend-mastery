// Command proplab lets random sequences of calls loose on a small store and compares it with
// a map. It measures how long this takes to find five planted errors, and what decides it:
// the number of keys and the length of a sequence. Then it shortens what it has found.
//
//	go run ./18-testing/proplab                       # 20 s
//	go test ./18-testing/proplab -bug MergeRevives    # the same idea with the library rapid
package main

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"

	"backend-mastery/labs/18-testing/internal/disk"
	"backend-mastery/labs/18-testing/internal/logkv"
)

const (
	segment = 64      // bytes, so that a file is full after two or three changes
	limit   = 300_000 // steps, after which we give up
	seeds   = 31
)

// op is one call. A sequence is data, so it can be repeated and shortened.
type op struct {
	kind  string // put, delete, get, merge, reopen
	key   int
	value string
	n     int
}

func (o op) String() string {
	switch o.kind {
	case "put":
		return fmt.Sprintf("Put(k%d, %q)", o.key, o.value)
	case "delete", "get":
		return fmt.Sprintf("%s(k%d)", title(o.kind), o.key)
	case "merge":
		return fmt.Sprintf("Merge(%d)", o.n)
	}
	return "Reopen()"
}

func random(r *rand.Rand, keys int) op {
	switch p := r.IntN(100); {
	case p < 50:
		return op{kind: "put", key: r.IntN(keys), value: strings.Repeat(string(rune('a'+r.IntN(26))), r.IntN(12))}
	case p < 70:
		return op{kind: "delete", key: r.IntN(keys)}
	case p < 90:
		return op{kind: "get", key: r.IntN(keys)}
	case p < 95:
		return op{kind: "merge", n: 1 + r.IntN(4)}
	}
	return op{kind: "reopen"}
}

// run carries out the calls on the store and on a map, and returns the step at which they
// differ, or -1.
func run(ops []op, bug logkv.Bug) (at int, why string) {
	fs := disk.New()
	s, err := logkv.Open(fs, segment, bug)
	if err != nil {
		return 0, err.Error()
	}
	model := map[string]string{}
	same := func(key string) string {
		got, ok, err := s.Get(key)
		want, exists := model[key]
		if err != nil || ok != exists || got != want {
			return fmt.Sprintf("%s: the store says %q, %v, %v. The map says %q, %v", key, got, ok, err, want, exists)
		}
		return ""
	}
	for i, o := range ops {
		key := fmt.Sprintf("k%d", o.key)
		var err error
		check := []string{key}
		switch o.kind {
		case "put":
			err = s.Put(key, o.value)
			model[key] = o.value
		case "delete":
			err = s.Delete(key)
			delete(model, key)
		case "merge", "reopen":
			if o.kind == "merge" {
				err = s.Merge(o.n)
			} else {
				s, err = logkv.Open(fs, segment, bug)
			}
			check = check[:0]
			for k := range model {
				check = append(check, k)
			}
			if err == nil && s.Keys() != len(model) {
				return i, fmt.Sprintf("the store has %d keys, the map %d", s.Keys(), len(model))
			}
		}
		if err != nil {
			return i, err.Error()
		}
		slices.Sort(check)
		for _, k := range check {
			if why := same(k); why != "" {
				return i, why
			}
		}
	}
	return -1, ""
}

// find returns the number of steps until the error shows, and the sequence.
func find(bug logkv.Bug, keys, length int, seed uint64) (int, []op) {
	r := rand.New(rand.NewPCG(seed, 18))
	for steps := 0; steps < limit; {
		ops := make([]op, length)
		for i := range ops {
			ops[i] = random(r, keys)
		}
		if at, _ := run(ops, bug); at >= 0 {
			return steps + at + 1, ops[:at+1]
		}
		steps += length
	}
	return limit, nil
}

// shorten leaves out what isn't needed for the error: first large pieces, then small ones,
// then single details.
func shorten(ops []op, bug logkv.Bug) (small []op, tries int) {
	fails := func(o []op) bool {
		tries++
		at, _ := run(o, bug)
		return at >= 0
	}
	for size := len(ops) / 2; size >= 1; {
		cut := false
		for i := 0; i+size <= len(ops); {
			if without := slices.Delete(slices.Clone(ops), i, i+size); fails(without) {
				ops, cut = without, true
			} else {
				i += size
			}
		}
		if !cut || size > 1 {
			size /= 2
		}
	}
	for i := range ops {
		for _, simpler := range []op{
			{kind: ops[i].kind, key: 0, value: "", n: 1},
			{kind: ops[i].kind, key: ops[i].key, value: "", n: 1},
			{kind: ops[i].kind, key: ops[i].key, value: "a", n: ops[i].n},
		} {
			old := ops[i]
			ops[i] = simpler
			if old == simpler || fails(ops) {
				break
			}
			ops[i] = old
		}
	}
	return ops, tries
}

// median searches with many seeds, on all processors.
func median(bug logkv.Bug, keys, length int) string {
	steps := make([]int, seeds)
	var wg sync.WaitGroup
	free := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i := range steps {
		wg.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			steps[i], _ = find(bug, keys, length, uint64(i+1))
		})
	}
	wg.Wait()
	slices.Sort(steps)
	if m := steps[seeds/2]; m < limit {
		return fmt.Sprint(m)
	}
	return "-"
}

var bugs = []logkv.Bug{logkv.WrongPlace, logkv.EmptyIsGone, logkv.MergeStale, logkv.MergeRevives, logkv.TenBeforeTwo}

func main() {
	fmt.Printf("Steps until the error is found, median of %d searches. -: not within %d steps\n\n", seeds, limit)
	fmt.Println("1. How many different keys? (sequences of 100 steps)")
	fmt.Printf("%-14s", "")
	for _, k := range []int{1, 3, 20, 200, 5000} {
		fmt.Printf("%10d", k)
	}
	fmt.Println()
	for _, b := range bugs {
		fmt.Printf("%-14s", b)
		for _, k := range []int{1, 3, 20, 200, 5000} {
			fmt.Printf("%10s", median(b, k, 100))
		}
		fmt.Println()
	}
	fmt.Println("\n2. How long is a sequence? (3 keys)")
	fmt.Printf("%-14s", "")
	for _, n := range []int{5, 10, 30, 100, 1000} {
		fmt.Printf("%10d", n)
	}
	fmt.Println()
	for _, b := range bugs {
		fmt.Printf("%-14s", b)
		for _, n := range []int{5, 10, 30, 100, 1000} {
			fmt.Printf("%10s", median(b, 3, n))
		}
		fmt.Println()
	}

	fmt.Println("\n3. What's left after shortening (3 keys, 100 steps)")
	for _, b := range bugs {
		var before, after, tries []int
		var shortest []op
		for seed := range uint64(seeds) {
			_, ops := find(b, 3, 100, seed+1)
			n := len(ops)
			small, t := shorten(ops, b)
			before, after, tries = append(before, n), append(after, len(small)), append(tries, t)
			if shortest == nil || len(small) < len(shortest) {
				shortest = small
			}
		}
		slices.Sort(before)
		slices.Sort(after)
		slices.Sort(tries)
		_, why := run(shortest, b)
		fmt.Printf("%s: median %d steps → %d (%d to %d), %d repetitions\n", b, before[seeds/2], after[seeds/2], after[0], after[seeds-1], tries[seeds/2])
		for _, o := range shortest {
			fmt.Printf("    %v\n", o)
		}
		fmt.Printf("    → %s\n", why)
	}

	fmt.Println("\n4. Without a planted error")
	r := rand.New(rand.NewPCG(1, 99))
	total := 0
	for total < 2_000_000 {
		ops := make([]op, 100)
		for i := range ops {
			ops[i] = random(r, 3)
		}
		if at, why := run(ops, logkv.None); at >= 0 {
			fmt.Println("an error that nobody planted:", why, ops[:at+1])
			return
		}
		total += len(ops)
	}
	fmt.Printf("%d steps, no difference\n", total)
}

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
