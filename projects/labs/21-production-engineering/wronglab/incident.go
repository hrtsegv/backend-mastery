package main

import (
	"encoding/json"
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

// The carts of a shop, as JSON in a store that two services read: cart and checkout.
// Version 118 of cart and version 57 of checkout know a discount as a number: percent.
// Version 119 of cart also knows discounts in euros, so it writes an object. It reads both.

func readOld(b []byte) (items, discount int, err error) {
	type Cart struct {
		Items    int `json:"items"`
		Discount int `json:"discount"`
	}
	var c Cart
	err = json.Unmarshal(b, &c)
	return c.Items, c.Discount, err
}

func writeOld(items, discount int) []byte {
	return fmt.Appendf(nil, `{"items":%d,"discount":%d}`, items, discount)
}

type amount struct {
	Kind  string `json:"kind"`
	Value int    `json:"value"`
}

func (a *amount) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &a.Value) == nil { // the old form
		a.Kind = "percent"
		return nil
	}
	type plain amount
	return json.Unmarshal(b, (*plain)(a))
}

type newCart struct {
	Items    int    `json:"items"`
	Discount amount `json:"discount,omitzero"`
}

func readNew(b []byte) (items, discount int, err error) {
	var c newCart
	err = json.Unmarshal(b, &c)
	return c.Items, c.Discount.Value, err
}

func writeNew(items, discount int) []byte {
	c := newCart{Items: items}
	if discount > 0 {
		c.Discount = amount{"percent", discount}
	}
	b, _ := json.Marshal(c)
	return b
}

const (
	perSecond    = 5.0  // new customers
	comeBack     = 1.5  // customers per second who come back to a cart, half of them to one from the last 3 hours
	withDiscount = 0.07 // of all carts
	otherReasons = 0.001
	stock        = 300_000 // carts that exist in the beginning
	minute       = 60.0
	end          = 6 * 60 * minute // 19:00
)

func clock(h, m int) float64 { return float64((h-13)*60+m) * minute } // the simulation begins at 13:00

type count struct{ requests, errors int }

func (c count) String() string {
	if c.requests == 0 {
		return "–"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(c.errors)/float64(c.requests))
}

type day struct {
	*sim.Sim
	carts       map[int][]byte
	next        int
	share       float64 // of the requests that go to version 119
	checkoutNew bool    // checkout 58 reads both forms
	tolerant    bool    // the version of cart before 119 reads both, too
	window      map[string]*count
	message     string
	bought      int
	lost        int // customers who gave up because of an error
	emptied     int // carts that somebody deleted
}

func newDay() *day {
	d := &day{Sim: sim.New(21), carts: map[int][]byte{}, window: map[string]*count{}}
	for d.next < stock {
		discount := 0
		if d.Rand.Float64() < withDiscount {
			discount = 10
		}
		d.carts[d.next] = writeOld(1+d.Rand.IntN(4), discount)
		d.next++
	}
	return d
}

func (d *day) note(service string, failed bool) {
	c := d.window[service]
	if c == nil {
		c = &count{}
		d.window[service] = c
	}
	c.requests++
	if failed {
		c.errors++
	}
}

// change is a request to cart: read, change, write back.
func (d *day) change(id int, f func(items, discount int) (int, int)) bool {
	version, read, write := "cart 118", readOld, writeOld
	if d.tolerant {
		read = readNew
	}
	if d.Rand.Float64() < d.share {
		version, read, write = "cart 119", readNew, writeNew
	}
	items, discount, err := 0, 0, error(nil)
	if b := d.carts[id]; b != nil {
		items, discount, err = read(b)
	}
	if err != nil {
		d.message = err.Error()
	}
	failed := err != nil || d.Rand.Float64() < otherReasons
	d.note(version, failed)
	if !failed {
		d.carts[id] = write(f(items, discount))
	}
	return !failed
}

func (d *day) checkout(id int) bool {
	version, read := "checkout 57", readOld
	if d.checkoutNew {
		version, read = "checkout 58", readNew
	}
	if d.carts[id] == nil {
		return true // somebody else in the family has just bought it
	}
	_, _, err := read(d.carts[id])
	failed := err != nil || d.Rand.Float64() < otherReasons
	d.note(version, failed)
	return !failed
}

// try repeats a request twice, as a customer does. After that, they leave.
func (d *day) try(request func() bool, then func()) {
	var again func(left int)
	again = func(left int) {
		switch {
		case request():
			then()
		case left > 0:
			d.After(3, func() { again(left - 1) })
		default:
			d.lost++
		}
	}
	again(2)
}

func (d *day) customer(id, steps int, code bool) {
	if steps == 0 {
		if d.Rand.Float64() < 0.6 {
			d.try(func() bool { return d.checkout(id) }, func() { d.bought++; delete(d.carts, id) })
		}
		return
	}
	d.try(func() bool {
		return d.change(id, func(items, discount int) (int, int) {
			if code {
				discount = 10
			}
			return items + 1, discount
		})
	}, func() { d.After(d.Rand.ExpFloat64()*40, func() { d.customer(id, steps-1, false) }) })
}

func (d *day) every(rate float64, f func()) {
	d.After(d.Rand.ExpFloat64()/rate, func() { f(); d.every(rate, f) })
}

func (d *day) start() {
	d.every(perSecond, func() {
		id := d.next
		d.next++
		d.customer(id, 2+d.Rand.IntN(5), d.Rand.Float64() < withDiscount)
	})
	d.every(comeBack, func() {
		oldest := 0
		if d.Rand.Float64() < 0.5 {
			oldest = d.next - 3*3600*perSecond
		}
		id := oldest + d.Rand.IntN(d.next-oldest)
		for d.carts[id] == nil { // bought already
			id = oldest + d.Rand.IntN(d.next-oldest)
		}
		d.customer(id, 2, false)
	})
}

func (d *day) at(t float64, f func()) { d.After(t-d.Now(), f) }

// release brings 119 out from 14:00 on, and takes it back at the time back.
func (d *day) release(back float64) {
	for _, step := range []struct{ at, share float64 }{{clock(14, 0), 0.05}, {clock(14, 30), 0.25}, {clock(14, 40), 1}} {
		if step.at < back {
			d.at(step.at, func() { d.share = step.share })
		}
	}
	d.at(back, func() { d.share = 0 })
}

var asItWas = clock(16, 3)

// convert writes every cart that the old version can't read in the old form again.
func (d *day) convert() {
	for id, b := range d.carts {
		if _, _, err := readOld(b); err != nil {
			items, discount, _ := readNew(b)
			d.carts[id] = writeOld(items, discount)
		}
	}
}

func incident() {
	d := newDay()
	d.start()
	d.release(asItWas)
	fmt.Printf("Requests that fail\n\n%-16s %6s %10s %10s %13s\n", "", "119", "cart 118", "cart 119", "checkout 57")
	for _, w := range [][4]int{{13, 30, 14, 0}, {14, 0, 14, 30}, {14, 30, 14, 40}, {14, 40, 15, 10}, {15, 10, 15, 40}, {15, 40, 16, 0}, {16, 5, 16, 35}, {16, 35, 17, 5}} {
		d.Run(clock(w[0], w[1]) + 1)
		clear(d.window)
		share := d.share
		d.Run(clock(w[2], w[3]) - 1)
		get := func(s string) count {
			if c := d.window[s]; c != nil {
				return *c
			}
			return count{}
		}
		fmt.Printf("%d:%02d to %d:%02d  %5.0f%% %10s %10s %13s\n", w[0], w[1], w[2], w[3], 100*share, get("cart 118"), get("cart 119"), get("checkout 57"))
	}
	fmt.Println("\nThe message in the log:", d.message)

	var wg sync.WaitGroup
	var lines []*string
	from := func(name string, do func(d *day), released bool) {
		line := new(string)
		lines = append(lines, line)
		wg.Go(func() { *line = later(name, do, released) })
	}
	fmt.Printf("\n%-58s %11s %12s %15s\n", "From 16:06 to 19:00", "unreadable", "customers", "carts")
	fmt.Printf("%-58s %11s %12s %15s\n", "", "carts 16:06", "lost", "deleted")
	from("stay with 118 and wait", nil, true)
	from("stay with 118, delete the carts it can't read (16:14)", func(d *day) {
		d.at(clock(16, 14), func() {
			for id, b := range d.carts {
				if _, _, err := readOld(b); err != nil {
					d.carts[id] = writeOld(0, 0)
					d.emptied++
				}
			}
		})
	}, true)
	from("stay with 118, convert these carts back (16:20)", func(d *day) { d.at(clock(16, 20), d.convert) }, true)
	from("forward to 119 (16:10)", func(d *day) { d.at(clock(16, 10), func() { d.share = 1 }) }, true)
	from("forward to 119 (16:10), and checkout 58 (16:45)", func(d *day) {
		d.at(clock(16, 10), func() { d.share = 1 })
		d.at(clock(16, 45), func() { d.checkoutNew = true })
	}, true)
	from("(a day without the release)", nil, false)
	wg.Wait()
	for _, l := range lines {
		fmt.Print(*l)
	}

	fmt.Printf("\n%-58s %11s %12s\n", "The whole day. The carts are converted 17 min after the", "at 119 for", "customers")
	fmt.Printf("%-58s %11s %12s\n", "way back", "", "lost")
	lines = nil
	whole := func(name string, back float64, tolerant bool) {
		line := new(string)
		lines = append(lines, line)
		wg.Go(func() {
			d := newDay()
			d.tolerant, d.checkoutNew = tolerant, tolerant
			d.start()
			d.release(back)
			d.at(back+17*minute, d.convert)
			d.Run(end)
			*line = fmt.Sprintf("  %-56s %7.0f min %12d\n", name, (back-clock(14, 0))/minute, d.lost)
		})
	}
	whole("as it was", asItWas, false)
	whole("checkout's alarm at 5% instead of 25%", clock(14, 52), false)
	whole("the canary also compares the old version with yesterday", clock(14, 10), false)
	whole("a release before, with which both services read both", end, true)
	wg.Wait()
	for _, l := range lines {
		fmt.Print(*l)
	}
}

// later plays the day until 16:06, does something, and says what has happened by 19:00.
func later(name string, do func(d *day), released bool) string {
	d := newDay()
	d.start()
	if released {
		d.release(asItWas)
	}
	d.Run(clock(16, 6))
	unreadable := 0
	for _, b := range d.carts {
		if _, _, err := readOld(b); err != nil {
			unreadable++
		}
	}
	if do != nil {
		do(d)
	}
	lost := d.lost
	d.Run(end)
	return fmt.Sprintf("  %-56s %11d %12d %15d\n", name, unreadable, d.lost-lost, d.emptied)
}
