// relaylab brings three rows from an outbox table into a log, in every possible order of commits,
// crashes and repetitions. For each kind of relay, it says whether an event can be missing, can be
// there twice, or can come before an older one with the same key, and prints some of the stories.
package main

import (
	"flag"
	"fmt"
)

const (
	rows   = 3
	maxLog = 5
)

// The rows have the numbers 1, 2 and 3 from a sequence. The first one belongs to a slow transaction
// and to another key. The other two belong to one order: the third row can't commit before the second.
var key = [rows]string{"B", "A", "A"}

type kind int

const (
	bookmark    kind = iota // everything after the highest number that was sent
	marksBefore             // marks a row as sent, and then sends it
	marksAfter              // sends a row, and then marks it
	skipLocked              // ... and locks it for so long, so that others take the next one
	ownNumbers              // numbers the rows in the table, and is a new producer after each start
	tableNumber             // numbers the rows in the table. These are its numbers as a producer, too
)

var names = []string{
	"remembers the highest number that was sent",
	"marks a row, then sends it",
	"sends a row, then marks it",
	"... with FOR UPDATE SKIP LOCKED",
	"numbers the rows, is a new producer after each start",
	"numbers the rows, is always the same producer",
}

type relay struct {
	phase int8 // 0: looks for work, 1: has a row, 2: has sent it
	row   int8
	life  uint8 // which producer it is, for ownNumbers
	next  uint8 // that producer's next number
}

type world struct {
	committed [rows]bool
	marked    [rows]bool
	locked    [rows]bool
	number    [rows]uint8 // from 1. 0: none yet
	last      uint8       // the highest one
	high      uint8       // the bookmark
	relays    [2]relay
	log       [maxLog]uint8 // row+1
	n         uint8
	knows     uint8 // the broker knows of the fixed producer: the next number, minus one
	lives     uint8
	crashes   uint8
}

func (w *world) append(row int8) bool {
	if w.n == maxLog {
		return false
	}
	w.log[w.n] = uint8(row) + 1
	w.n++
	return true
}

type wrong int

const (
	missing wrong = iota
	twice
	order
)

// check compares the log with what was committed.
func (w *world) check(k kind, what wrong) string {
	var seen [rows]int
	for _, r := range w.log[:w.n] {
		if seen[r-1]++; seen[r-1] > 1 {
			if what == twice {
				return fmt.Sprintf("event %d is there twice", r)
			}
			continue // an old event that's repeated isn't the first one that anybody sees
		}
		for later := int(r); later < rows; later++ {
			if what == order && seen[later] > 0 && key[later] == key[r-1] {
				return fmt.Sprintf("event %d comes after event %d, and both belong to the same order", r, later+1)
			}
		}
	}
	for r := range rows {
		if what != missing || !w.committed[r] || seen[r] > 0 || w.holds(int8(r)) {
			continue
		}
		if k == bookmark && int(w.high) > r || w.marked[r] {
			return fmt.Sprintf("event %d will never be sent", r+1)
		}
	}
	return ""
}

func (w *world) holds(row int8) bool {
	for _, r := range w.relays {
		if r.phase == 1 && r.row == row {
			return true
		}
	}
	return false
}

type next struct {
	w    world
	what string
}

func moves(w world, k kind, relays int) (out []next) {
	add := func(n world, what string, args ...any) { out = append(out, next{n, fmt.Sprintf(what, args...)}) }
	for r := range rows {
		if !w.committed[r] && (r != 2 || w.committed[1]) {
			n := w
			n.committed[r] = true
			add(n, "the transaction with row %d commits", r+1)
		}
	}
	if k >= ownNumbers { // one short transaction, under a lock
		n, changed := w, false
		for r := range rows {
			if n.committed[r] && n.number[r] == 0 {
				n.last++
				n.number[r], changed = n.last, true
			}
		}
		if changed {
			add(n, "the committed rows get the next numbers")
		}
	}
	for i := range relays {
		r, name := w.relays[i], string(rune('X'+i))
		if r.phase > 0 && w.crashes < 2 {
			n := w
			n.crashes++
			if k == skipLocked {
				n.locked[r.row] = false
			}
			n.relays[i] = relay{}
			add(n, "relay %s dies and starts again", name)
		}
		switch r.phase {
		case 0:
			row := int8(-1)
			for x := range rows {
				ok := w.committed[x] && !w.marked[x] && !w.locked[x]
				if k == bookmark {
					ok = w.committed[x] && x >= int(w.high)
				}
				if k >= ownNumbers {
					ok = ok && w.number[x] != 0 && (row < 0 || w.number[x] < w.number[row])
				} else {
					ok = ok && row < 0
				}
				if ok {
					row = int8(x)
				}
			}
			if row < 0 {
				continue
			}
			n := w
			n.relays[i].phase, n.relays[i].row = 1, row
			switch k {
			case marksBefore:
				n.marked[row] = true
				add(n, "relay %s marks row %d", name, row+1)
				continue
			case skipLocked:
				n.locked[row] = true
			case ownNumbers:
				if r.life == 0 {
					n.lives++
					n.relays[i].life = n.lives
				}
			}
			add(n, "relay %s reads row %d", name, row+1)
		case 1:
			n := w
			n.relays[i].phase = 2
			if k == marksBefore {
				n.relays[i].phase = 0
			}
			if k == tableNumber {
				switch number := w.number[r.row]; {
				case number <= w.knows: // the broker has it already
					add(n, "relay %s sends event %d, and the broker recognizes it", name, r.row+1)
					continue
				case number > w.knows+1: // a gap. It looks again
					n.relays[i] = relay{}
					add(n, "relay %s sends event %d, and the broker refuses it", name, r.row+1)
					continue
				}
				n.knows++
			}
			if n.append(r.row) {
				add(n, "relay %s sends event %d", name, r.row+1)
			}
		case 2:
			n := w
			n.relays[i].phase = 0
			n.marked[r.row], n.locked[r.row] = true, false
			if k == bookmark {
				n.high = max(n.high, uint8(r.row)+1)
				add(n, "relay %s moves the bookmark to %d", name, n.high)
				continue
			}
			add(n, "relay %s marks row %d", name, r.row+1)
		}
	}
	return out
}

func explore(k kind, relays int, what wrong) (worlds int, story []string) {
	type step struct {
		from int
		what string
	}
	seen := map[world]bool{{}: true}
	queue, steps := []world{{}}, []step{{-1, ""}}
	for i := 0; i < len(queue); i++ {
		if problem := queue[i].check(k, what); problem != "" {
			story = []string{"→ " + problem}
			for k := i; k > 0; k = steps[k].from {
				story = append([]string{steps[k].what}, story...)
			}
			return len(seen), story
		}
		for _, n := range moves(queue[i], k, relays) {
			if !seen[n.w] {
				seen[n.w] = true
				queue, steps = append(queue, n.w), append(steps, step{i, n.what})
			}
		}
	}
	return len(seen), nil
}

func main() {
	real := flag.Bool("pg", false, "look for the right SQL instead. It needs Docker")
	flag.Parse()
	if *real {
		numbers()
		return
	}
	fmt.Println("AFTER HOW MANY STEPS CAN AN EVENT BE ...                missing  twice  in the wrong order")
	for relays := 1; relays <= 2; relays++ {
		fmt.Println(map[int]string{1: "one relay that can die", 2: "two relays: the old one was only asleep"}[relays])
		for k := bookmark; k <= tableNumber; k++ {
			fmt.Printf("  %-53s", names[k])
			for _, what := range []wrong{missing, twice, order} {
				if _, story := explore(k, relays, what); story != nil {
					fmt.Printf("%7d", len(story)-1)
				} else {
					fmt.Printf("  never")
				}
			}
			fmt.Println()
		}
	}
	for _, c := range []struct {
		kind
		relays int
		wrong
	}{{bookmark, 1, missing}, {skipLocked, 2, order}, {ownNumbers, 1, twice}} {
		_, story := explore(c.kind, c.relays, c.wrong)
		fmt.Printf("\n%s (%d)\n", names[c.kind], c.relays)
		for i, what := range story {
			fmt.Printf("  %d. %s\n", i+1, what)
		}
	}
	worlds, _ := explore(tableNumber, 2, twice)
	fmt.Printf("\n%s (2)\n  all %d worlds are fine\n", names[tableNumber], worlds)
}
