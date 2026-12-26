package main

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"

	"backend-mastery/labs/internal/sim"
)

// The world: customers place orders and sometimes cancel them. Three workers take orders from
// the database, charge the card at a payment provider, and send the goods. Everything goes
// over a network that loses and delays messages, and the workers crash and stand still.
//
// The rule that must always be true: nobody pays twice. And when it's calm again, every order
// is either paid once and sent once, or not paid and not sent.

type bug int

const (
	none         bug = iota
	freshKey         // each attempt to charge gets a new idempotency key
	timeoutIsNo      // three attempts without an answer mean "not paid"
	cancelLate       // an order can still be cancelled while it's being charged
	lostShip         // if a worker dies after the payment, nobody goes on
	askThenFail      // after three attempts, ask the provider. "Not paid" means failed
	keyForgotten     // the provider forgets keys after two minutes, and nobody thinks of it
	slotLeak         // a call without an answer never gives back its connection. There are 8
)

var bugNames = []string{"none", "freshKey", "timeoutIsNo", "cancelLate", "lostShip", "askThenFail", "keyForgotten", "slotLeak"}

// faults says how bad the world is.
type faults struct {
	loss    float64 // probability that a request or an answer gets lost
	slow    float64 // ... that it's on its way for up to 40 seconds
	crashes float64 // seconds between two crashes of a worker, on average. 0: never
	pauses  float64 // ... between two pauses of up to 45 seconds
	outages float64 // ... between two failures of the provider of up to 3 minutes
}

const (
	timeout  = 5.0
	leaseFor = 30.0
	keysLast = 120.0 // seconds. In reality it's rather 24 hours
	trouble  = 400.0
	calm     = 400.0
)

type order struct {
	id    int
	state string // new, charging, paid, sent, failed, cancelled
	token int
	lease float64
	first float64 // when somebody first tried to charge
	bad   bool    // the card will be declined
}

type worker struct {
	id     int
	life   int
	paused float64 // until
	leaked int     // connections, in this life
}

type world struct {
	*sim.Sim
	f       faults
	bug     bug
	orders  []*order
	workers []*worker
	calm    bool
	outage  float64 // until

	keys    map[string]float64
	charged map[int]int
	sent    map[int]int

	fresh   int
	log     []string
	keep    bool
	hash    uint64
	events  int
	trace   bool // compute hash and events
	want    int  // orders
	seconds float64
	problem string
	unfair  bool // for the check of determinism: takes the orders in the order of a Go map
}

func newWorld(seed uint64, f faults, b bug, orders int) *world {
	w := &world{Sim: sim.New(seed), f: f, bug: b, keys: map[string]float64{}, charged: map[int]int{}, sent: map[int]int{}, want: orders}
	for i := range 3 {
		w.workers = append(w.workers, &worker{id: i + 1})
	}
	for i := range orders {
		w.After(w.Rand.Float64()*trouble/2, func() {
			o := &order{id: i + 1, state: "new", bad: w.Rand.IntN(10) == 0}
			w.orders = append(w.orders, o)
			w.say("order %d is placed", o.id)
			if w.Rand.IntN(4) == 0 {
				w.After(w.Rand.ExpFloat64()*10, func() { w.cancel(o) })
			}
		})
	}
	return w
}

func (w *world) say(format string, args ...any) {
	if !w.trace && !w.keep {
		return
	}
	line := fmt.Sprintf("%7.2f  ", w.Now()) + fmt.Sprintf(format, args...)
	h := fnv.New64a()
	fmt.Fprint(h, w.hash, line)
	w.hash = h.Sum64()
	w.events++
	if w.keep {
		w.log = append(w.log, line)
	}
}

// run returns the violated rule, or "".
func (w *world) run() string {
	for _, k := range w.workers {
		w.look(k)
		w.every(w.f.crashes, func() {
			w.say("worker %d crashes", k.id)
			k.life++
			k.paused, k.leaked = 0, 0
			w.After(1+w.Rand.Float64()*10, func() { w.look(k) })
		})
		w.every(w.f.pauses, func() {
			k.paused = w.Now() + w.Rand.Float64()*45
			w.say("worker %d stands still until %.2f", k.id, k.paused)
		})
	}
	w.every(w.f.outages, func() {
		w.outage = w.Now() + w.Rand.Float64()*180
		w.say("the provider doesn't answer until %.2f", w.outage)
	})
	w.After(trouble, func() { w.calm, w.outage = true, 0 })
	// When every order has reached its end, wait for what's still on its way, and stop.
	for quiet := 0.0; w.problem == "" && w.Now() < trouble+calm && quiet < 60; {
		w.Run(w.Now() + 10)
		if quiet += 10; !w.settled() {
			quiet = 0
		}
	}
	w.seconds = w.Now()
	if w.problem == "" {
		w.final()
	}
	return w.problem
}

func (w *world) settled() bool {
	for _, o := range w.orders {
		if o.state == "new" || o.state == "charging" || o.state == "paid" {
			return false
		}
	}
	return len(w.orders) == w.want
}

func (w *world) every(mean float64, f func()) {
	if mean > 0 {
		w.After(w.Rand.ExpFloat64()*mean, func() {
			if !w.calm {
				f()
				w.every(mean, f)
			}
		})
	}
}

func (w *world) final() {
	for _, o := range w.orders {
		paid, sent := w.charged[o.id], w.sent[o.id]
		switch o.state {
		case "sent":
			if paid != 1 || sent != 1 {
				w.problem = fmt.Sprintf("order %d is %s, but was paid %d times and sent %d times", o.id, o.state, paid, sent)
			}
		case "failed", "cancelled":
			if paid != 0 || sent != 0 {
				w.problem = fmt.Sprintf("order %d is %s, but the customer has paid", o.id, o.state)
			}
		default:
			w.problem = fmt.Sprintf("order %d is still %s", o.id, o.state)
		}
	}
}

// on runs f in the worker, if it's still the same life, and not before the end of a pause.
func (w *world) on(k *worker, life int, f func()) {
	if k.life != life {
		return
	}
	if k.paused > w.Now() {
		w.After(k.paused-w.Now(), func() { w.on(k, life, f) })
		return
	}
	f()
}

// call sends a request, lets the other side work, and brings back the answer. If nothing has
// come after 5 seconds, ok is false. Then the caller doesn't know whether it was carried out.
func (w *world) call(k *worker, provider bool, serve func() string, answer func(a string, ok bool)) {
	if w.bug == slotLeak && k.leaked == 8 {
		return // waits for a free connection, forever
	}
	life, done := k.life, false
	w.After(timeout, func() {
		w.on(k, life, func() {
			if !done {
				done = true
				k.leaked++
				answer("", false)
			}
		})
	})
	if w.lost() {
		return
	}
	w.After(w.delay(), func() {
		if provider && w.outage > w.Now() {
			return
		}
		a := serve()
		if w.lost() {
			return
		}
		w.After(w.delay(), func() {
			w.on(k, life, func() {
				if !done {
					done = true
					answer(a, true)
				}
			})
		})
	})
}

func (w *world) lost() bool { return !w.calm && w.Rand.Float64() < w.f.loss }

func (w *world) delay() float64 {
	if !w.calm && w.Rand.Float64() < w.f.slow {
		return w.Rand.Float64() * 40
	}
	return w.Rand.ExpFloat64() * 0.05
}

// The customers.

func (w *world) cancel(o *order) {
	if o.state == "new" || w.bug == cancelLate && o.state == "charging" {
		w.say("order %d is cancelled (it was %s)", o.id, o.state)
		o.state = "cancelled"
	}
}

// The workers.

func (w *world) look(k *worker) {
	life := k.life
	w.call(k, false, func() string { return w.take(k) }, func(a string, ok bool) {
		var id, token int
		var state string
		var first float64
		if n, _ := fmt.Sscan(a, &id, &token, &state, &first); !ok || n < 4 {
			w.After(2, func() { w.on(k, life, func() { w.look(k) }) })
			return
		}
		again := func() { w.look(k) }
		if state == "paid" {
			w.ship(k, id, again)
		} else {
			w.charge(k, id, token, first, 1, again)
		}
	})
}

// take is a transaction in the database.
func (w *world) take(k *worker) string {
	candidates := w.orders
	if w.unfair {
		m := map[int]*order{}
		for _, o := range w.orders {
			m[o.id] = o
		}
		candidates = nil
		for _, o := range m {
			candidates = append(candidates, o)
		}
	}
	for _, o := range candidates {
		open := o.state == "new" || o.state == "charging" || o.state == "paid" && w.bug != lostShip
		if !open || o.lease > w.Now() {
			continue
		}
		if o.state == "new" {
			o.state, o.first = "charging", w.Now()
		}
		o.token++
		o.lease = w.Now() + leaseFor
		w.say("worker %d takes order %d (%s)", k.id, o.id, o.state)
		return fmt.Sprint(o.id, " ", o.token, " ", o.state, " ", o.first)
	}
	return ""
}

func (w *world) charge(k *worker, id, token int, first float64, attempt int, again func()) {
	// The provider forgets keys. If the first attempt was long ago, ask what became of it.
	if w.bug != keyForgotten && w.Now()-first > keysLast/2 {
		w.call(k, true, func() string { return w.lookup(id) }, func(a string, ok bool) {
			switch {
			case !ok:
				again()
			case a == "paid":
				w.finish(k, id, token, "paid", again)
			default:
				w.pay(k, id, token, first, attempt, again)
			}
		})
		return
	}
	w.pay(k, id, token, first, attempt, again)
}

func (w *world) pay(k *worker, id, token int, first float64, attempt int, again func()) {
	key := fmt.Sprint("order-", id)
	if w.bug == freshKey {
		w.fresh++
		key = fmt.Sprint(key, "-", w.fresh)
	}
	w.say("worker %d asks for the payment of order %d, attempt %d", k.id, id, attempt)
	w.call(k, true, func() string { return w.provider(id, key) }, func(a string, ok bool) {
		switch {
		case ok && a == "ok":
			w.finish(k, id, token, "paid", again)
		case ok:
			w.finish(k, id, token, "failed", again)
		case attempt < 3:
			w.charge(k, id, token, first, attempt+1, again)
		case w.bug == timeoutIsNo:
			w.finish(k, id, token, "failed", again)
		case w.bug == askThenFail:
			w.call(k, true, func() string { return w.lookup(id) }, func(a string, ok bool) {
				switch {
				case !ok:
					again()
				case a == "paid":
					w.finish(k, id, token, "paid", again)
				default:
					w.say("worker %d learns that order %d isn't paid", k.id, id)
					w.finish(k, id, token, "failed", again)
				}
			})
		default:
			again() // the lease runs out, and somebody tries again with the same key
		}
	})
}

func (w *world) finish(k *worker, id, token int, state string, again func()) {
	w.call(k, false, func() string {
		o := w.order(id)
		if o.token != token || o.state != "charging" {
			return "no"
		}
		o.state = state
		w.say("order %d is %s", id, state)
		return "ok"
	}, func(a string, ok bool) {
		if ok && a == "ok" && state == "paid" {
			w.ship(k, id, again)
			return
		}
		again()
	})
}

func (w *world) ship(k *worker, id int, again func()) {
	w.call(k, false, func() string {
		if w.sent[id] == 0 { // the warehouse recognizes the number of the order
			w.sent[id]++
			w.say("order %d leaves the warehouse", id)
		}
		return "ok"
	}, func(_ string, ok bool) {
		if !ok {
			again()
			return
		}
		w.call(k, false, func() string {
			if o := w.order(id); o.state == "paid" {
				o.state = "sent"
			}
			return ""
		}, func(string, bool) { again() })
	})
}

func (w *world) order(id int) *order {
	for _, o := range w.orders {
		if o.id == id {
			return o
		}
	}
	panic("no such order")
}

// The payment provider.

func (w *world) provider(id int, key string) string {
	if w.order(id).bad {
		return "declined"
	}
	if at, ok := w.keys[key]; ok && w.Now()-at < keysLast {
		return "ok" // it has seen this key, so it doesn't charge again
	}
	w.keys[key] = w.Now()
	w.charged[id]++
	w.say("the provider charges order %d", id)
	if w.charged[id] > 1 && w.problem == "" {
		w.problem = fmt.Sprintf("order %d was paid %d times", id, w.charged[id])
	}
	return "ok"
}

func (w *world) lookup(id int) string {
	if w.charged[id] > 0 {
		return "paid"
	}
	return "unknown"
}

// swarm switches each fault on or off by chance, and chooses its strength.
func swarm(seed uint64) faults {
	r := rand.New(rand.NewPCG(seed, 77))
	var f faults
	pick := func(p *float64, values ...float64) {
		if r.IntN(2) == 0 {
			*p = values[r.IntN(len(values))]
		}
	}
	pick(&f.loss, 0.01, 0.1, 0.4)
	pick(&f.slow, 0.01, 0.1, 0.4)
	pick(&f.crashes, 200, 60, 20)
	pick(&f.pauses, 200, 60, 20)
	pick(&f.outages, 300, 100)
	return f
}
