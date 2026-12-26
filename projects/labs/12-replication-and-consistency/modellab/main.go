// Command modellab names the strongest consistency model that allows a history, and
// counts for four small programs which results each model allows. It tries all orders.
//
//	go run ./12-replication-and-consistency/modellab      # 1 s, no server needed
package main

import (
	"fmt"
	"strings"

	"backend-mastery/labs/12-replication-and-consistency/internal/history"
)

var histories = []struct{ name, ops string }{
	{"1", `
		A w x 1 0 2
		B r x 1 3 5
		B r x 1 6 8`},
	{"2", `
		A w x 1 0 2
		B r x 0 3 5
		B r x 1 6 8`},
	{"3", `
		A w x 1 0 6
		B r x 1 1 3
		C r x 0 4 6`},
	{"4", `
		A w x 1 0 2
		A w y 1 3 5
		B r y 1 6 8
		B r x 0 9 11`},
	{"5", `
		A w x 1 0 2
		B r x 1 3 5
		B w y 1 6 8
		C r y 1 9 11
		C r x 0 12 14`},
	{"6", `
		A w x 1 0 2
		B w x 2 0 2
		C r x 1 3 5
		C r x 2 6 8
		D r x 2 3 5
		D r x 1 6 8`},
}

// program is a list of processes, each with operations such as "w x 1" and "r y".
type program struct {
	name  string
	procs []string
}

var programs = []program{
	{"announce, then look", []string{"w x 1; r y", "w y 1; r x"}},
	{"data, then flag", []string{"w x 1; w y 1", "r y; r x"}},
	{"question, answer, reader", []string{"w x 1", "r x; w y 1", "r y; r x"}},
	{"two writers, two readers", []string{"w x 1", "w x 2", "r x; r x", "r x; r x"}},
}

func main() {
	for _, h := range histories {
		ops := history.Parse(h.ops)
		fmt.Printf("history %s: %s\n%s\n", h.name, history.Strongest(ops), history.Draw(ops))
	}
	fmt.Printf("%-28s %10s", "results that are possible", "all")
	for _, m := range history.Models[1:] {
		fmt.Printf("%12s", m.Name)
	}
	fmt.Println()
	for _, p := range programs {
		ops, reads := p.ops()
		all, allowed := 0, make([]int, len(history.Models))
		var strange []string
		p.results(ops, reads, func() {
			all++
			for i, m := range history.Models[1:] {
				if m.Check(ops) {
					allowed[i]++
				}
			}
			if history.Causal(ops) && !history.Sequential(ops) {
				strange = append(strange, show(ops, reads))
			}
		})
		fmt.Printf("%-28s %10d", p.name, all)
		for i := range history.Models[1:] {
			fmt.Printf("%12d", allowed[i])
		}
		fmt.Printf("   causal, but in no single order: %s\n", strings.Join(strange, " or "))
	}
}

func (p program) ops() (ops []history.Op, reads []int) {
	for i, text := range p.procs {
		for step := range strings.SplitSeq(text, ";") {
			f := strings.Fields(step)
			o := history.Op{Proc: string(rune('A' + i)), Write: f[0] == "w", Key: f[1]}
			if o.Write {
				fmt.Sscan(f[2], &o.Value)
			} else {
				reads = append(reads, len(ops))
			}
			ops = append(ops, o)
		}
	}
	return ops, reads
}

// results calls f for every combination of values that the reads could return.
func (p program) results(ops []history.Op, reads []int, f func()) {
	if len(reads) == 0 {
		f()
		return
	}
	o := &ops[reads[0]]
	o.Value = 0
	p.results(ops, reads[1:], f)
	for _, w := range ops {
		if w.Write && w.Key == o.Key {
			o.Value = w.Value
			p.results(ops, reads[1:], f)
		}
	}
}

func show(ops []history.Op, reads []int) string {
	var s []string
	for _, i := range reads {
		s = append(s, fmt.Sprintf("%s reads %s=%d", ops[i].Proc, ops[i].Key, ops[i].Value))
	}
	return strings.Join(s, ", ")
}
