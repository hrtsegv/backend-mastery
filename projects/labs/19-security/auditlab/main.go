// Command auditlab changes an audit log in seven ways and checks who notices, calculates
// what an alarm is worth, and asks a log what a thief has seen.
//
//	go run ./19-security/auditlab    # 2 s
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"
)

// ---- 1. an audit log that somebody changes

type entry struct {
	n    int // running number
	text string
	sum  []byte // over the previous sum, the number and the text
}

func link(h hash.Hash, before []byte, n int, text string) []byte {
	h.Reset()
	h.Write(before)
	binary.Write(h, binary.BigEndian, int64(n))
	h.Write([]byte(text))
	return h.Sum(nil)
}

func chain(h hash.Hash, l []entry, from int) {
	var before []byte
	if from > 0 {
		before = l[from-1].sum
	}
	for i := from; i < len(l); i++ {
		l[i].n = i
		l[i].sum = link(h, before, i, l[i].text)
		before = l[i].sum
	}
}

func intact(h hash.Hash, l []entry) bool {
	var before []byte
	for i, e := range l {
		if e.n != i || !bytes.Equal(e.sum, link(h, before, i, e.text)) {
			return false
		}
		before = e.sum
	}
	return true
}

func manipulations() {
	fmt.Println("1. Somebody with write access to the database changes the audit log. Who notices?")
	key := []byte("known only to the program that writes the log")
	plain, keyed := sha256.New(), hmac.New(sha256.New, key)
	const size = 1000
	build := func(h hash.Hash) []entry {
		l := make([]entry, size)
		for i := range l {
			l[i].text = "user " + strconv.Itoa(i%17) + " reads invoice " + strconv.Itoa(i)
		}
		chain(h, l, 0)
		return l
	}
	attacks := []struct {
		name string
		f    func(l []entry, own hash.Hash) []entry // own: how the program itself makes the sums
	}{
		{"change one entry", func(l []entry, _ hash.Hash) []entry { l[500].text = "user 3 reads nothing"; return l }},
		{"delete one in the middle", func(l []entry, _ hash.Hash) []entry { return slices.Delete(l, 500, 501) }},
		{"... and number the rest again", func(l []entry, _ hash.Hash) []entry {
			l = slices.Delete(l, 500, 501)
			for i := range l {
				l[i].n = i
			}
			return l
		}},
		{"... and calculate all sums again", func(l []entry, _ hash.Hash) []entry { l = slices.Delete(l, 500, 501); chain(plain, l, 500); return l }},
		{"delete the last ten", func(l []entry, _ hash.Hash) []entry { return l[:size-10] }},
		{"all sums again, from within the program", func(l []entry, own hash.Hash) []entry { l = slices.Delete(l, 500, 501); chain(own, l, 500); return l }},
	}
	stores := []struct {
		name  string
		h     hash.Hash
		check func(l []entry, anchor map[int][]byte) bool
	}{
		{"plain table", plain, func([]entry, map[int][]byte) bool { return true }},
		{"running number", plain, func(l []entry, _ map[int][]byte) bool {
			for i, e := range l {
				if e.n != i {
					return false
				}
			}
			return true
		}},
		{"hash chain", plain, func(l []entry, _ map[int][]byte) bool { return intact(plain, l) }},
		{"chain with a key", keyed, func(l []entry, _ map[int][]byte) bool { return intact(keyed, l) }},
		{"chain, sum kept elsewhere", plain, func(l []entry, anchor map[int][]byte) bool {
			for n, sum := range anchor {
				if n >= len(l) || !bytes.Equal(l[n].sum, sum) {
					return false
				}
			}
			return intact(plain, l)
		}},
	}
	fmt.Printf("\n  %-42s", "")
	for _, s := range stores {
		fmt.Printf("%27s", s.name)
	}
	fmt.Println()
	for _, a := range attacks {
		fmt.Printf("  %-42s", a.name)
		for _, s := range stores {
			l := build(s.h)
			// Every 100 entries, and at the end, the sum goes to a place with other rights.
			anchor := map[int][]byte{size - 1: l[size-1].sum}
			for i := 99; i < size; i += 100 {
				anchor[i] = l[i].sum
			}
			r := "nobody"
			if !s.check(a.f(l, s.h), anchor) {
				r = "noticed"
			}
			fmt.Printf("%27s", r)
		}
		fmt.Println()
	}
	l := make([]entry, 200_000)
	for i := range l {
		l[i].text = "user 5 reads invoice 1234567"
	}
	start := time.Now()
	chain(plain, l, 0)
	fmt.Printf("\n  a chained entry costs %v\n", (time.Since(start) / time.Duration(len(l))).Round(10*time.Nanosecond))
}

// ---- 2. what an alarm is worth

func alarms() {
	fmt.Println("\n2. 20 million events a day, 20 of them belong to an attack. The rule finds 95 % of those.")
	fmt.Printf("\n  %-34s%14s%14s%22s%26s\n", "wrong alarms, share of the rest", "alarms/day", "real ones", "one alarm is real in", "work at 5 min per alarm")
	for _, f := range []float64{1, 0.1, 0.01, 0.001, 0.0001} {
		wrong, real := 20e6*f/100, 20*0.95
		fmt.Printf("  %-34s%14.0f%14.0f%21.2f%%%22.0f h/day\n", strconv.FormatFloat(f, 'f', -1, 64)+" %", wrong+real, real, 100*real/(wrong+real), (wrong+real)*5/60)
	}
}

// ---- 3. what has the thief seen?

func investigation() {
	fmt.Println("\n3. A service's key was stolen and used for 30 minutes. Who has to be told, if the log has ...")
	const customers = 10_000
	r := rand.New(rand.NewPCG(1, 1))
	type event struct {
		who, key, from string
		customer       int
		refused        bool
		minute         int
	}
	var log []event
	for minute := range 24 * 60 { // the normal day
		for range 200 {
			log = append(log, event{"web", "key-1", "10.0.1.4", r.IntN(customers), false, minute})
		}
		for range 40 {
			log = append(log, event{"billing", "key-2", "10.0.2.9", r.IntN(customers), false, minute})
		}
	}
	for i := range 60 { // the thief, from 03:00: numbers from 1 on, half of them refused
		log = append(log, event{"billing", "key-2", "198.51.100.9", 1 + i, i%2 == 1, 180 + i/2})
	}
	count := func(match func(e event) bool) int {
		seen := map[int]bool{}
		for _, e := range log {
			if match(e) {
				seen[e.customer] = true
			}
		}
		return len(seen)
	}
	in := func(e event) bool { return e.minute >= 180 && e.minute < 210 }
	for _, l := range []struct {
		name string
		n    int
	}{
		{"the time, and the path without the number", customers},
		{"and the customer", count(func(e event) bool { return in(e) })},
		{"and who has asked", count(func(e event) bool { return in(e) && e.who == "billing" })},
		{"and from which address", count(func(e event) bool { return in(e) && e.who == "billing" && e.from == "198.51.100.9" })},
		{"and whether it was refused", count(func(e event) bool { return in(e) && e.who == "billing" && e.from == "198.51.100.9" && !e.refused })},
	} {
		fmt.Printf("  %-44s%8d customers\n", l.name, l.n)
	}
}

func main() { manipulations(); alarms(); investigation() }
