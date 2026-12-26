// Command sagalab lets an orchestrator book three services one after the other and undo
// them if one refuses. It tries all orders of events, with lost answers, late requests and
// one crash, and removes one protection at a time. Then it shows what others can see in
// the meantime, and in which order the steps should run.
//
//	go run ./13-consensus-and-coordination/sagalab      # 1 s, no server needed
package main

import (
	"fmt"
	"slices"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
)

func main() {
	crashes()
	others()
	order()
}

type label = explore.Label

const n = 3

var services = [n]string{"stock", "card", "courier"}

type state struct {
	effect    [n]int8 // how many times the step counts at the moment
	cancelled [n]bool // the service remembers that this request is over: undone, or refused
	onItsWay  [n]int8 // requests that haven't arrived yet
	answer    [n]int8 // the last answer on its way back: 1 yes, 2 no
	at        int8    // the step that the orchestrator is working on
	back      bool    // it is undoing
	sent      bool    // the request for this step has been sent
	savedAt   int8    // what a restarted orchestrator finds
	savedBack bool
	refused   bool // somebody has refused. Once per run is enough
	crashed   bool // so is one crash
	end       int8 // 1: everything done, 2: everything undone, 3: nobody remembers this saga
}

type variant struct {
	name string
	// Protections that are missing.
	memory, twice, optimist, late, once, forgetNo bool
}

const (
	send = iota
	arrive
	refuse
	proceed
	turn
	giveUp
	undo
	lose
	crash
	restart
)

func (v variant) next(s state, emit func(label, state)) {
	// Services: a request arrives, now or much later.
	for i := range n {
		if s.onItsWay[i] == 0 {
			continue
		}
		t := s
		t.onItsWay[i]--
		switch {
		case s.cancelled[i] && !v.late:
			t.answer[i] = 2
			emit(label{Kind: refuse, A: int8(i), B: 1}, t)
		case s.effect[i] > 0 && !v.twice:
			t.answer[i] = 1 // I have done this already
			emit(label{Kind: arrive, A: int8(i), B: 1}, t)
		default:
			t.effect[i]++
			t.answer[i] = 1
			emit(label{Kind: arrive, A: int8(i)}, t)
			if !s.refused {
				t = s
				t.onItsWay[i]--
				t.answer[i], t.refused = 2, true
				t.cancelled[i] = !v.forgetNo
				emit(label{Kind: refuse, A: int8(i)}, t)
			}
		}
	}
	if s.end != 0 {
		return
	}
	if !s.crashed {
		t := s
		t.crashed, t.sent = true, false
		t.at, t.back = s.savedAt, s.savedBack
		if v.memory {
			t.end = 3
		}
		emit(label{Kind: crash, A: s.savedAt, B: b2i(v.memory)}, t)
	}
	save := func(t state) state {
		t.savedAt, t.savedBack = t.at, t.back
		return t
	}
	i := s.at
	if s.back {
		if i < 0 {
			s.end = 2
			emit(label{Kind: undo, B: 9}, s)
			return
		}
		t := s
		t.effect[i], t.cancelled[i] = max(0, s.effect[i]-1), true
		if !v.twice {
			t.effect[i] = 0
		}
		t.at--
		emit(label{Kind: undo, A: i}, save(t))
		if v.once { // the request to undo gets lost, and nobody repeats it
			t = s
			t.at--
			emit(label{Kind: lose, A: i}, save(t))
		}
		return
	}
	if i == n {
		s.end = 1
		emit(label{Kind: proceed, A: n}, s)
		return
	}
	if !s.sent {
		t := s
		t.sent, t.answer[i] = true, 0
		t.onItsWay[i]++
		emit(label{Kind: send, A: i}, t)
		return
	}
	t := s
	t.sent = false
	switch s.answer[i] {
	case 1:
		t.at++
		emit(label{Kind: proceed, A: i}, save(t))
	case 2:
		t.at, t.back = i-1, true
		emit(label{Kind: turn, A: i}, save(t))
	}
	// No answer in time: did it happen? The careful answer is to undo this step as well.
	t = s
	t.sent, t.at, t.back = false, i, true
	if v.optimist {
		t.at = i - 1
	}
	emit(label{Kind: giveUp, A: i}, save(t))
}

func b2i(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

func text(l label) string {
	name := "-"
	if l.A >= 0 && l.A < n {
		name = services[l.A]
	}
	switch l.Kind {
	case send:
		return "the orchestrator sends a request to: " + name
	case arrive:
		return name + []string{" does its step", " has already done this, and says yes"}[l.B]
	case refuse:
		return name + []string{" refuses", " refuses: this request is over"}[l.B]
	case proceed:
		if l.A == n {
			return "the orchestrator reports: everything is done"
		}
		return "the orchestrator gets a yes from: " + name
	case turn:
		return "the orchestrator gets a no from: " + name + ". It starts to undo"
	case giveUp:
		return "no answer in time from: " + name + ". The orchestrator starts to undo"
	case undo:
		if l.B == 9 {
			return "the orchestrator reports: everything is undone"
		}
		return name + " undoes its step, if there is one"
	case lose:
		return "the request to undo is lost: " + name
	}
	if l.B == 1 {
		return "the orchestrator crashes, and nobody knows about this order any more"
	}
	return "the orchestrator crashes and starts again"
}

func crashes() {
	fmt.Println("1. Three steps, all orders of events: one refusal, one crash, lost answers and late requests")
	for _, v := range []variant{
		{name: "all protections"},
		{name: "progress is only in memory", memory: true},
		{name: "a repeated request is executed again", twice: true},
		{name: "a step without an answer counts as not done", optimist: true},
		{name: "a request to undo isn't repeated", once: true},
		{name: "services forget what was cancelled", late: true},
		{name: "services forget that they have refused", forgetNo: true},
	} {
		p := explore.Protocol[state]{Start: []state{{}}, Next: v.next, Text: text, Broken: func(s state) string {
			if s.end == 0 || s.onItsWay != [n]int8{} {
				return "" // not the end yet
			}
			all, none := true, true
			for _, e := range s.effect {
				all = all && e == 1
				none = none && e == 0
			}
			if s.end == 1 && all || s.end != 1 && none {
				return ""
			}
			what := ""
			for i, e := range s.effect {
				what += fmt.Sprintf(" %s %d", services[i], e)
			}
			return "the end, with:" + what
		}}
		ends, bad := 0, 0
		states := explore.All(p, func(s state, steps int) {
			if s.end != 0 && s.onItsWay == [n]int8{} {
				ends++
				if p.Broken(s) != "" {
					bad++
				}
			}
		})
		fmt.Printf("\n   %-46s %5d situations, %4d ways to end, %4d of them wrong\n", v.name, states, ends, bad)
		if bad > 0 {
			explore.Search(p, 1<<20).Print("   ")
		}
	}
}

// others: while a saga is running, everybody can see its half-finished state.
func others() {
	fmt.Println("\n2. Order A reserves one item and is cancelled later. B and C want one item each. All orders of events")
	type event int
	const (
		aReserves event = iota
		aUndoes
		bBuys
		cBuys
	)
	for _, v := range []struct {
		name      string
		stock     int
		writeBack bool
	}{
		{"3 items. Undo writes the old number back", 3, true},
		{"3 items. Undo adds one", 3, false},
		{"2 items. Undo adds one", 2, false},
	} {
		orders, wrong, refused := 0, 0, 0
		var try func(done []event)
		try = func(done []event) {
			if len(done) == 4 {
				orders++
				stock, old, sold := v.stock, 0, 0
				buy := func() {
					if stock > 0 {
						stock--
						sold++
					} else {
						refused++
					}
				}
				for _, e := range done {
					switch e {
					case aReserves:
						old = stock
						buy()
						sold--
					case aUndoes:
						stock++
						if v.writeBack {
							stock = old
						}
					default:
						buy()
					}
				}
				if stock+sold != v.stock {
					wrong++
				}
				return
			}
			for e := aReserves; e <= cBuys; e++ {
				if slices.Contains(done, e) || e == aUndoes && !slices.Contains(done, aReserves) {
					continue
				}
				try(append(slices.Clone(done), e))
			}
		}
		try(nil)
		fmt.Printf("   %-44s %2d orders of events: the stock is wrong in %d, somebody is sent away for nothing in %d\n", v.name, orders, wrong, refused)
	}
}

// order: which step first? A step that has been done has to be undone when a later one fails.
func order() {
	type step struct {
		name    string
		refuses float64 // probability
		undo    float64 // in euros
	}
	steps := []step{{"stock", 0.02, 0.01}, {"card", 0.05, 0.30}, {"courier", 0.01, 4}, {"e-mail", 0, 10}}
	type plan struct {
		names string
		cost  float64
	}
	var plans []plan
	var try func(rest []step, names string, reach, undo, cost float64)
	try = func(rest []step, names string, reach, undo, cost float64) {
		if len(rest) == 0 {
			plans = append(plans, plan{names[2:], cost * 100_000})
			return
		}
		for i, s := range rest {
			others := append(slices.Clone(rest[:i]), rest[i+1:]...)
			try(others, names+", "+s.name, reach*(1-s.refuses), undo+s.undo, cost+reach*s.refuses*undo)
		}
	}
	try(steps, "", 1, 0, 0)
	slices.SortStableFunc(plans, func(a, b plan) int {
		if a.cost < b.cost {
			return -1
		}
		if a.cost > b.cost {
			return 1
		}
		return 0
	})
	fmt.Printf("\n3. The cost of undoing, for 100,000 orders. Refusals: stock 2%%, card 5%%, courier 1%%. Undoing: %.2f, %.2f, %.2f, and %.0f € for a wrong e-mail\n", steps[0].undo, steps[1].undo, steps[2].undo, steps[3].undo)
	for _, i := range []int{0, 1, 2, len(plans) - 1} {
		fmt.Printf("   %2d. of %d: %-34s %8.0f €\n", i+1, len(plans), plans[i].names, plans[i].cost)
	}
}
