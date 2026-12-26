// Command effectlab counts how many times an effect happens: inside a replicated state
// machine that remembers its clients in different ways, and outside of it, where a process
// can crash between any two steps.
//
//	go run ./13-consensus-and-coordination/effectlab      # 1 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
)

func main() {
	sessions()
	outside()
}

// An entry of the log: "add 1 to the account of this client".
type entry struct {
	client, seq int
	time        float64 // of the leader, when it wrote the entry
}

type replica struct {
	balance []int
	last    []int     // per client: the last number that was executed
	used    []float64 // when that was
}

const (
	clients  = 200
	commands = 50 // per client
	expiry   = 60.0
)

func sessions() {
	r := rand.New(rand.NewPCG(13, 12))
	// Each client sends its commands one after the other. One answer in 20 is lost, and the
	// client sends the same command again: usually after a second, sometimes much later.
	var log []entry
	for c := range clients {
		at := r.Float64() * 10
		for seq := 1; seq <= commands; seq++ {
			at += r.ExpFloat64() * 10
			log = append(log, entry{c, seq, at})
			for r.Float64() < 0.05 {
				wait := 1.0
				if r.Float64() < 0.1 {
					wait = 50 + r.Float64()*20
				}
				at += wait
				log = append(log, entry{c, seq, at})
			}
		}
	}
	sortByTime(log)
	fmt.Printf("1. %d clients add 1 for %d times each. One answer in 20 is lost, and the client sends the command again: %d entries in the log\n", clients, commands, len(log))
	fmt.Printf("   %-52s %24s %24s\n", "", "executed twice (server 1)", "accounts that differ")
	type variant struct {
		name     string
		remember bool
		expire   string
		snapshot bool // server 3 starts from a snapshot that doesn't contain the clients' numbers
	}
	for _, v := range []variant{
		{name: "no memory"},
		{name: "remember the last number of each client", remember: true},
		{name: "the same, but it isn't in the snapshots", remember: true, snapshot: true},
		{name: "forget after 60 s, by each server's own clock", remember: true, expire: "own"},
		{name: "forget after 60 s, by the time in the log", remember: true, expire: "log"},
	} {
		var servers [3]replica
		for i := range servers {
			servers[i] = replica{make([]int, clients), make([]int, clients), make([]float64, clients)}
		}
		apply := rand.New(rand.NewPCG(1, 2))
		var clock [3]float64
		for n, e := range log {
			for i := range servers {
				s := &servers[i]
				if v.snapshot && i == 2 && n%2000 == 1999 {
					clear(s.last)
				}
				now := e.time
				if v.expire == "own" {
					// Each server applies the entry when it gets it: a little later, and sometimes a lot.
					late := apply.Float64() * 0.01
					if i > 0 && apply.Float64() < 0.02 {
						late = apply.Float64() * 5
					}
					clock[i] = max(clock[i], e.time+late)
					now = clock[i]
				}
				known := s.last[e.client]
				if v.expire != "" && now-s.used[e.client] > expiry {
					known = 0
				}
				if v.remember && e.seq <= known {
					continue
				}
				s.balance[e.client]++
				s.last[e.client], s.used[e.client] = e.seq, now
			}
		}
		twice, differ := 0, 0
		for c := range clients {
			twice += servers[0].balance[c] - commands
			if servers[0].balance[c] != servers[1].balance[c] || servers[0].balance[c] != servers[2].balance[c] {
				differ++
			}
		}
		fmt.Printf("   %-52s %24d %24d\n", v.name, twice, differ)
	}
}

func sortByTime(log []entry) {
	for i := 1; i < len(log); i++ {
		for j := i; j > 0 && log[j].time < log[j-1].time; j-- {
			log[j], log[j-1] = log[j-1], log[j]
		}
	}
}

// outside: a process gets a message "order 7 is paid", changes its database, and asks
// somebody else for a parcel. It can crash after each step. Then it gets the message again,
// if it hasn't confirmed it, and starts from the beginning.
func outside() {
	type world struct {
		confirmed bool // the message won't come again
		row       int  // changes of the own database
		seen      bool // ... which remembers the message
		outbox    bool // a parcel has to be ordered
		parcels   int
		known     bool // the other side knows the ID
	}
	type step struct {
		name string
		do   func(w *world)
	}
	confirm := step{"confirm", func(w *world) { w.confirmed = true }}
	row := step{"write", func(w *world) { w.row++ }}
	parcel := step{"parcel", func(w *world) { w.parcels++ }}
	parcelID := step{"parcel with ID", func(w *world) {
		if !w.known {
			w.parcels, w.known = w.parcels+1, true
		}
	}}
	rowOnce := step{"write once", func(w *world) {
		if !w.seen {
			w.row, w.seen = w.row+1, true
		}
	}}
	rowBox := step{"write once + outbox", func(w *world) {
		if !w.seen {
			w.row, w.seen, w.outbox = w.row+1, true, true
		}
	}}
	relay := func(p step) []step {
		return []step{
			{p.name, func(w *world) {
				if w.outbox {
					p.do(w)
				}
			}},
			{"clear outbox", func(w *world) { w.outbox = false }},
		}
	}
	fmt.Println("\n2. A message: change the own database and order one parcel. The process crashes after step 0, 1, 2 ... and starts again")
	fmt.Printf("   %-66s %s\n", "", "changes/parcels, for each moment of the crash")
	for _, p := range []struct {
		name  string
		steps []step
		later []step // done by a process that starts again on its own, not because of the message
	}{
		{"confirm, write, parcel", []step{confirm, row, parcel}, nil},
		{"write, parcel, confirm", []step{row, parcel, confirm}, nil},
		{"write once, parcel, confirm", []step{rowOnce, parcel, confirm}, nil},
		{"write once + outbox, confirm | parcel, clear outbox", []step{rowBox, confirm}, relay(parcel)},
		{"write once + outbox, confirm | parcel with ID, clear outbox", []step{rowBox, confirm}, relay(parcelID)},
		{"write once, parcel with ID, confirm (no outbox)", []step{rowOnce, parcelID, confirm}, nil},
	} {
		fmt.Printf("   %-66s", p.name)
		total := len(p.steps) + len(p.later)
		for crash := range total + 1 {
			var w world
			left := crash
			for round := 0; round < 2; round++ {
				if !w.confirmed {
					for _, s := range p.steps {
						if round == 0 && left == 0 {
							break
						}
						left--
						s.do(&w)
					}
				}
				for _, s := range p.later {
					if round == 0 && left <= 0 {
						break
					}
					left--
					s.do(&w)
				}
			}
			fmt.Printf("  %d/%d", w.row, w.parcels)
		}
		fmt.Println()
	}
}
