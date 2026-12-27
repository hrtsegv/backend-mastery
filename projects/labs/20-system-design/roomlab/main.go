// Command roomlab sells the rooms of a hotel with 78,999 real bookings, in the order in which they
// were made, with their real cancellations and the guests who never came. Then it plays two
// situations that aren't in the data: people who are paying, and websites with old copies.
//
//	go run ./20-system-design/roomlab        # 1 s
//	go run ./20-system-design/roomlab -pg    # 20 s, Docker: sells nights in PostgreSQL in four ways
package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
)

//go:embed bookings.csv.gz
var packed []byte // its first lines say where the data comes from

const (
	rooms  = 200 // the real hotel had a few more
	days   = 900 // nights in the calendar
	months = 26

	sentAway = 250 // euros for a guest without a room: another hotel, a taxi, an apology (our assumption)
)

type booking struct {
	made, arrives, nights int // days since 1 July 2015, so early bookings have negative ones
	fate                  fate
	canceled              int // the day, if that's what happened
	price                 int // euros per night
}

type fate int

const (
	came fate = iota
	canceled
	neverCame
)

func main() {
	pg := flag.Bool("pg", false, "sell nights in PostgreSQL instead")
	flag.Parse()
	if *pg {
		nights()
		return
	}
	all := read()
	fmt.Printf("%s bookings, %.0f%% of them canceled. Of the rest, %.1f%% never came.\n", group(len(all)),
		100*share(all, canceled), 100*share(all, neverCame)/(1-share(all, canceled)))

	fmt.Printf("\n1. The same bookings for %d rooms. When does a guest get the number of a room?\n", rooms)
	fmt.Printf("   %-46s %8s %22s %12s %12s\n", "", "refused", "...with a free room", "nights sold", "euros per")
	fmt.Printf("   %-46s %8s %22s %12s %12s\n", "", "", "on every night", "", "month")
	for _, r := range []rule{firstFree, bestFit, count} {
		s := sell(all, r, rooms)
		stays, _, _ := arrive(all, s.accepted)
		fmt.Printf("   %-46s %8s %22s %12s %12s\n", r, group(s.refused), group(s.noRoom), group(s.nights), group(stays/months))
	}
	_, without, _ := arrive(all, sell(all, count, rooms).accepted)
	fmt.Printf("   With counts, each guest gets any free room on the day of the arrival, for all nights. Without a room: %d\n", without)

	fmt.Printf("\n2. %d rooms, but more are sold, because some guests won't come\n", rooms)
	fmt.Printf("   %-6s %26s %22s %16s\n", "sold", "empty on sold-out nights", "sent away per month", "euros per month")
	for limit := rooms; limit <= rooms+16; limit += 2 {
		s := sell(all, count, limit)
		money, without, empty := arrive(all, s.accepted)
		fmt.Printf("   %-6d %26.1f %22.1f %16s\n", limit, empty, float64(without)/months, group((money-without*sentAway)/months))
	}

	pay()
	websites()
}

// ---- 1. which room?

type rule int

const (
	firstFree rule = iota
	bestFit
	count
)

func (r rule) String() string {
	return [...]string{"when booking: the first room that's free", "when booking: the room with the smallest gap", "on arrival. Until then, only count each night"}[r]
}

type result struct {
	accepted                []int // indexes of bookings
	refused, noRoom, nights int
}

// sell goes through the bookings. limit is how many rooms may be sold for one night.
func sell(all []booking, r rule, limit int) (s result) {
	var taken [rooms][days]bool // only for the rules that choose a room at once
	var sold [days]int
	room := make([]int, len(all))
	cancels := map[int][]int{} // by day
	today := all[0].made
	for i, b := range all {
		for ; today < b.made; today++ {
			for _, c := range cancels[today] {
				for n := all[c].arrives; n < all[c].arrives+all[c].nights; n++ {
					sold[n]--
					if r != count {
						taken[room[c]][n] = false
					}
				}
			}
		}
		everyNight := !slices.ContainsFunc(sold[b.arrives:b.arrives+b.nights], func(n int) bool { return n >= limit })
		room[i] = -1
		if r != count {
			room[i] = choose(&taken, b, r)
		}
		if !everyNight || r != count && room[i] < 0 {
			s.refused++
			if everyNight {
				s.noRoom++
			}
			continue
		}
		s.accepted = append(s.accepted, i)
		for n := b.arrives; n < b.arrives+b.nights; n++ {
			sold[n]++
			if r != count {
				taken[room[i]][n] = true
			}
		}
		if b.fate == canceled {
			cancels[max(b.canceled, b.made)] = append(cancels[max(b.canceled, b.made)], i)
		} else {
			s.nights += b.nights
		}
	}
	return s
}

// choose finds a room that's free on all nights of a stay.
func choose(taken *[rooms][days]bool, b booking, r rule) int {
	best, room := math.MaxInt, -1
	for i := range taken {
		t := &taken[i]
		if slices.Contains(t[b.arrives:b.arrives+b.nights], true) {
			continue
		}
		if r == firstFree {
			return i
		}
		gap := 0 // free nights directly before and after
		for n := b.arrives - 1; n >= 0 && !t[n] && gap < 30; n-- {
			gap++
		}
		for n := b.arrives + b.nights; n < days && !t[n] && gap < 60; n++ {
			gap++
		}
		if gap < best {
			best, room = gap, i
		}
	}
	return room
}

// arrive plays the days themselves. Whoever comes gets any free room for the whole stay, and if
// there's none, the guests with the shortest stays are sent to another hotel.
func arrive(all []booking, accepted []int) (euros, without int, empty float64) {
	come := map[int][]booking{}
	var sold [days]int
	for _, i := range accepted {
		b := all[i]
		if b.fate == canceled {
			if b.canceled >= b.arrives {
				sold[b.arrives]++ // canceled on the last day: the room was sold until then
			}
			continue
		}
		for n := b.arrives; n < b.arrives+b.nights; n++ {
			sold[n]++
		}
		if b.fate == came {
			come[b.arrives] = append(come[b.arrives], b)
		}
	}
	var leaves [days + 100]int // guests who leave on that day
	here, full := 0, 0
	for day := range days {
		here -= leaves[day]
		today := come[day]
		slices.SortStableFunc(today, func(a, b booking) int { return cmp.Compare(b.nights, a.nights) })
		for _, b := range today {
			if here == rooms {
				without++
				continue
			}
			here++
			leaves[day+b.nights]++
			euros += b.nights * b.price
		}
		if sold[day] >= rooms {
			full++
			empty += float64(rooms - here)
		}
	}
	return euros, without, empty / max(1, float64(full))
}

// ---- 3. people who are paying

const (
	left   = 100 // rooms for the weekend of a concert
	asking = 1000
	pays   = 0.35 // of those who get a room
	runs   = 300
)

type hold struct {
	name    string
	minutes float64
	renewed bool // the page says every few seconds that it's still open, for 15 minutes at most
	queue   bool // others may wait instead of being sent away
}

func pay() {
	fmt.Printf("\n3. The last %d rooms for a concert. %s people ask, most of them in the first ten minutes. %.0f%% of those who get a room pay for it.\n",
		left, group(asking), pays*100)
	fmt.Printf("   %-46s %14s %20s %12s\n", "a room is held for", "sold after 2 h", "told that it's full", "money back")
	for _, h := range []hold{
		{name: "2 minutes", minutes: 2},
		{name: "5 minutes", minutes: 5},
		{name: "10 minutes", minutes: 10},
		{name: "30 minutes", minutes: 30},
		{name: "10 minutes, and others may wait", minutes: 10, queue: true},
		{name: "1 minute, renewed while the page is open", minutes: 1, renewed: true},
		{name: "the same, and others may wait", minutes: 1, renewed: true, queue: true},
	} {
		var sold, full, back float64
		for i := range runs {
			a, b, c := concert(rand.New(rand.NewPCG(20, uint64(i))), h)
			sold, full, back = sold+a, full+b, back+c
		}
		fmt.Printf("   %-46s %14.0f %20.0f %12.1f\n", h.name, sold/runs, full/runs, back/runs)
	}
}

// concert returns the rooms that were sold, the people who were sent away, and the payments that
// have to be given back because the room was gone.
func concert(r *rand.Rand, h hold) (sold, full, back float64) {
	type step struct {
		at   float64
		kind int // 0 asks, 1 the hold ends, 2 the payment arrives
		id   int
	}
	var steps []step
	add := func(s step) {
		i, _ := slices.BinarySearchFunc(steps, s, func(a, b step) int { return cmp.Compare(a.at, b.at) })
		steps = slices.Insert(steps, i, s)
	}
	for id := range asking {
		add(step{at: r.ExpFloat64() * 10, id: id})
	}
	free := left
	held := map[int]bool{}
	give := func(id int, now float64) {
		free--
		held[id] = true
		end := h.minutes
		if r.Float64() < pays { // half of them need less than three minutes, one in twenty more than nine
			takes := 3 * math.Exp(0.7*r.NormFloat64())
			add(step{now + takes, 2, id})
			if h.renewed {
				end = min(15, takes+h.minutes)
			}
		} else if h.renewed { // most of the others close the page soon, and one in five forgets it
			end = min(15, r.ExpFloat64()*2+h.minutes)
			if r.IntN(5) == 0 {
				end = 15
			}
		}
		add(step{now + end, 1, id})
	}
	var queue []step
	for len(steps) > 0 && steps[0].at < 120 {
		s := steps[0]
		steps = steps[1:]
		switch s.kind {
		case 0:
			switch {
			case free > 0:
				give(s.id, s.at)
			case h.queue: // "All rooms are being paid for at the moment. You're number 34."
				queue = append(queue, s)
			default:
				full++
			}
		case 1:
			if held[s.id] {
				delete(held, s.id)
				free++
			}
		case 2:
			switch {
			case held[s.id]:
				delete(held, s.id)
				sold++
			case free > 0: // too late, but there's still one
				free--
				sold++
			default:
				back++
			}
		}
		for free > 0 && len(queue) > 0 {
			first := queue[0]
			queue = queue[1:]
			if s.at-first.at > 15 { // nobody waits for longer
				full++
				continue
			}
			give(first.id, s.at)
		}
	}
	return sold, full + float64(len(queue)), back
}

// ---- 4. five websites sell the same rooms

func websites() {
	const nights = 4000
	demand := [...]float64{0.55, 0.2, 0.13, 0.08, 0.04} // of the five websites
	fmt.Println("\n4. The last 30 rooms of a night, sold by five websites. 45 people ask, one per minute.")
	fmt.Printf("   %-54s %16s %14s\n", "", "sold too many", "left empty")
	show := func(name string, many, empty float64) {
		fmt.Printf("   %-54s %16.2f %14.2f\n", name, many/nights, empty/nights)
	}
	who := func(r *rand.Rand) int {
		x := r.Float64()
		for i, d := range demand {
			if x < d {
				return i
			}
			x -= d
		}
		return 0
	}
	r := rand.New(rand.NewPCG(20, 19))
	empty := 0.0
	for range nights {
		quota := [...]int{6, 6, 6, 6, 6}
		for range 45 {
			if w := who(r); quota[w] > 0 {
				quota[w]--
			}
		}
		for _, q := range quota {
			empty += float64(q)
		}
	}
	show("each website has 6 rooms of its own", 0, empty)
	for _, c := range []struct {
		name   string
		delay  float64 // minutes
		margin int     // a website stops when its copy says so many
	}{
		{"all share 30, each copy is 1 second old", 1.0 / 60, 0},
		{"all share 30, each copy is 1 minute old", 1, 0},
		{"all share 30, each copy is 15 minutes old", 15, 0},
		{"15 minutes old, and a website stops at 5", 15, 5},
		{"every sale asks the hotel first", 0, 0},
	} {
		many, empty := 0.0, 0.0
		for range nights {
			var sold []float64 // times
			var own [len(demand)][]float64
			at := 0.0
			for range 45 {
				at += r.ExpFloat64()
				w := who(r)
				// A website knows its own sales, and those of the others with a delay.
				seen := 0
				for _, t := range sold {
					if t <= at-c.delay {
						seen++
					}
				}
				for _, t := range own[w] {
					if t > at-c.delay {
						seen++
					}
				}
				if 30-seen > c.margin {
					sold = append(sold, at)
					own[w] = append(own[w], at)
				}
			}
			many += max(0, float64(len(sold)-30))
			empty += max(0, float64(30-len(sold)))
		}
		show(c.name, many, empty)
	}
}

// ---- reading

func read() []booking {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	check(err)
	lines := csv.NewReader(z)
	lines.Comment = '#'
	rows, err := lines.ReadAll()
	check(err)
	number := func(s string) int {
		n, err := strconv.Atoi(s)
		check(err)
		return n
	}
	out := make([]booking, 0, len(rows))
	made := 0
	for _, r := range rows {
		made += number(r[0])
		b := booking{made: made, arrives: made + number(r[1]), nights: number(r[2]), price: number(r[4])}
		switch r[3] {
		case "":
		case "x":
			b.fate = neverCame
		default:
			b.fate, b.canceled = canceled, b.arrives-number(r[3])
		}
		out = append(out, b)
	}
	return out
}

func share(all []booking, f fate) float64 {
	n := 0
	for _, b := range all {
		if b.fate == f {
			n++
		}
	}
	return float64(n) / float64(len(all))
}

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
