// versionlab looks at every order in which three brokers can be upgraded, rolled back, stopped and
// started while records with a new format are written. For each rule about who may use the new
// format and when, it prints the shortest story in which something goes wrong.
package main

import (
	"fmt"
	"strings"
)

const (
	brokers = 3
	records = 2 // one that was written before anything changed, and up to two later ones
	most    = 1 + records
)

type rule int

const (
	atOnce    rule = iota // the new program writes the new format
	converts              // ... and translates it for a follower that doesn't know it
	whoIsUp               // when the operator says so, and every broker that's running knows it
	everybody             // ... and every broker that belongs to the cluster knows it
	guarded               // ... and a program that doesn't know it can't start any more
)

var names = map[rule]string{
	atOnce:    "the new program writes the new format at once",
	converts:  "... and translates it for old followers",
	whoIsUp:   "after a decision, if all running brokers know it",
	everybody: "after a decision, if all brokers know it",
	guarded:   "... and from then on, old programs don't start",
}

// world is small enough to be the key of a map.
type world struct {
	program   [brokers]uint8       // 1 or 2
	up        [brokers]bool        //
	log       [brokers][most]uint8 // the format of each record: 0 isn't there
	leader    int8                 // -1: none
	level     uint8                // the format that has been decided on
	confirmed uint8                // how many records
	written   uint8
	changes   uint8 // restarts of any kind
}

func (w *world) end(b int) (n int) {
	for n < most && w.log[b][n] != 0 {
		n++
	}
	return n
}

type strategy struct {
	rule
	cuts     bool // an old program takes a format that it doesn't know for a torn write
	backLate bool // the operator goes back even after the decision
	hasty    bool // ... and goes on as soon as the program is running
}

// start starts a program that finds what's in its files.
func (w *world) start(b int, s strategy) (problem string) {
	w.up[b] = true
	for i, f := range w.log[b] {
		if f <= w.program[b] {
			continue
		}
		if !s.cuts {
			w.up[b] = false
			return fmt.Sprintf("B%d doesn't start: it can't read its own file", b+1)
		}
		for ; i < most; i++ {
			w.log[b][i] = 0
		}
		break
	}
	return ""
}

func (w *world) stop(b int) {
	w.up[b] = false
	if int(w.leader) == b {
		w.leader = -1
	}
}

// lost says whether a confirmed record isn't on any disk any more.
func (w *world) lost() bool {
	for b := range brokers {
		if w.end(b) >= int(w.confirmed) {
			return false
		}
	}
	return true
}

type next struct {
	w       world
	what    string
	problem string
}

// ready says whether the operator goes on with the next broker: when all are running and have
// everything, or, if they're in a hurry, when all are running.
func (w *world) ready(s strategy) bool {
	for b := range brokers {
		if !w.up[b] || !s.hasty && (w.leader < 0 || w.end(b) < w.end(int(w.leader))) {
			return false
		}
	}
	return true
}

func moves(w world, s strategy) (out []next) {
	add := func(n world, problem, what string, args ...any) {
		if problem == "" && n.lost() {
			problem = "a confirmed record is gone, and nobody has reported an error"
		}
		out = append(out, next{n, fmt.Sprintf(what, args...), problem})
	}
	for b := range brokers {
		name := b + 1
		if w.changes < 6 {
			others := 0
			for x := range brokers {
				if x != b && w.up[x] {
					others++
				}
			}
			if w.program[b] == 1 && w.ready(s) {
				n := w
				n.changes++
				n.stop(b)
				n.program[b] = 2
				add(n, n.start(b, s), "B%d is upgraded", name)
			}
			if w.program[b] == 2 && w.ready(s) && (w.level == 1 || s.backLate) {
				n := w
				n.changes++
				n.stop(b)
				n.program[b] = 1
				if s.rule == guarded && w.level == 2 {
					n = w // refuses before it touches a file. The operator puts the new one back
					n.changes++
					add(n, "", "B%d is rolled back, says that it's too old, and is upgraded again", name)
				} else {
					add(n, n.start(b, s), "B%d is rolled back", name)
				}
			}
			if w.up[b] && others == 2 { // an accident
				n := w
				n.changes++
				n.stop(b)
				add(n, "", "B%d stops", name)
			}
		}
		if !w.up[b] {
			n := w
			if s.rule == guarded && w.level > w.program[b] {
				n.program[b] = 2
				add(n, n.start(b, s), "B%d starts, says that it's too old, and is upgraded", name)
			} else {
				add(n, n.start(b, s), "B%d starts again", name)
			}
		}
		if w.leader < 0 && w.up[b] { // whoever has everything that was confirmed
			best := true
			for x := range brokers {
				best = best && (!w.up[x] || w.end(x) <= w.end(b))
			}
			if best {
				n := w
				n.leader = int8(b)
				add(n, "", "B%d leads", name)
			}
		}
	}
	if s.rule >= whoIsUp && w.level == 1 {
		ok := true
		for b := range brokers {
			if w.program[b] < 2 && (s.rule != whoIsUp || w.up[b]) {
				ok = false
			}
		}
		if ok {
			n := w
			n.level = 2
			add(n, "", "the operator decides on the new format")
		}
	}
	if w.leader < 0 {
		return out
	}
	l := int(w.leader)
	if w.written < records && w.end(l) < most {
		n := w
		format := w.program[l]
		if s.rule >= whoIsUp {
			format = w.level
		}
		n.written++
		n.log[l][w.end(l)] = format
		add(n, "", "B%d writes a record in format %d", l+1, format)
	}
	for b := range brokers {
		if b == l || !w.up[b] {
			continue
		}
		if at := w.end(b); at < w.end(l) {
			format := w.log[l][at]
			if s.rule == converts && w.program[b] < format {
				format = w.program[b]
			}
			if format > w.program[b] {
				add(w, fmt.Sprintf("B%d can't read what B%d sends, and gets nothing any more", b+1, l+1), "B%d asks B%d for more", b+1, l+1)
				continue
			}
			n := w
			n.log[b][at] = format
			// Confirmed is what everybody has who's running, if that's at least two.
			least, up := most, 0
			for x := range brokers {
				if n.up[x] {
					least, up = min(least, n.end(x)), up+1
				}
			}
			if up >= 2 {
				n.confirmed = max(n.confirmed, uint8(least))
			}
			add(n, "", "B%d gets it in format %d", b+1, format)
		}
	}
	return out
}

func explore(s strategy, only string) (worlds int, story []string) {
	first := world{program: [brokers]uint8{1, 1, 1}, up: [brokers]bool{true, true, true}, level: 1, confirmed: 1}
	for b := range brokers {
		first.log[b][0] = 1
	}
	type step struct {
		from int
		what string
	}
	seen := map[world]bool{first: true}
	queue, steps := []world{first}, []step{{-1, ""}}
	for i := 0; i < len(queue); i++ {
		for _, n := range moves(queue[i], s) {
			if n.problem != "" && strings.Contains(n.problem, only) {
				story = []string{n.what, "→ " + n.problem}
				for k := i; k > 0; k = steps[k].from {
					story = append([]string{steps[k].what}, story...)
				}
				return len(seen), story
			}
			if n.problem == "" && !seen[n.w] {
				seen[n.w] = true
				queue, steps = append(queue, n.w), append(steps, step{i, n.what})
			}
		}
	}
	return len(seen), nil
}

func main() {
	show := func(title string, s strategy, only string) {
		fmt.Printf("\n%s\n", title)
		n, story := explore(s, only)
		if story == nil {
			fmt.Printf("    nothing goes wrong in any of %d worlds\n", n)
			return
		}
		for i, what := range story {
			fmt.Printf("    %d. %s\n", i+1, what)
		}
	}
	fmt.Println("A PROGRAM THAT DOESN'T KNOW A FORMAT SAYS SO, AND STOPS")
	for r := atOnce; r <= guarded; r++ {
		show(names[r], strategy{rule: r}, "")
	}
	fmt.Println("\nTHE OPERATOR ALSO GOES BACK AFTER THE DECISION")
	for r := everybody; r <= guarded; r++ {
		show(names[r], strategy{rule: r, backLate: true}, "")
	}
	fmt.Println("\nIT TAKES THE FORMAT FOR A TORN WRITE AND CUTS IT OFF, AND THE OPERATOR IS IN A HURRY")
	for r := atOnce; r <= guarded; r++ {
		show(names[r], strategy{rule: r, cuts: true, backLate: true, hasty: true}, "is gone")
	}
}
