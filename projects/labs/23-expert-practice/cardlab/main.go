// cardlab takes the design from the chapter about design reviews at its word. A gift card is worth 50,
// two shops want to take 40 from it at the same time, and a third person looks at the balance. The lab
// tries every order of their steps, and looks for the shortest one that ends badly.
//
// FLAWED: the first rules are wrong on purpose.
package main

import "fmt"

const worth, price = 50, 40

// ----- part 1: a cache in front of a database with a replica

type rules struct {
	name    string
	asks    bool // the database takes the money only if there's enough: UPDATE … WHERE balance >= 40
	primary bool // after a miss, the primary is asked, not the replica
	newer   bool // the cache only takes what's newer than what it has, and a payment writes to it
	noCache bool // nobody keeps anything
}

type value struct{ balance, version int8 }

type person struct {
	at   int8 // which step is next
	seen value
}

type world struct {
	primary, replica, cache value // cache.version == 0: empty
	people                  [3]person
	paid                    int8 // how often a shop said yes
}

type step struct {
	text string
	next world
}

const (
	start int8 = iota
	missed
	read
	filled
	taken
	done
)

func (r rules) steps(w world) (all []step) {
	add := func(text string, change func(w *world)) {
		n := w
		change(&n)
		all = append(all, step{text, n})
	}
	if w.replica != w.primary {
		add("the replica catches up", func(w *world) { w.replica = w.primary })
	}
	names := [3]string{"shop A", "shop B", "a customer"}
	for i, p := range w.people {
		who, shop := names[i], i < 2
		// decide is what follows as soon as somebody has seen a balance.
		decide := func(p *person) {
			p.at = done
			if shop && p.seen.balance >= price {
				p.at = filled
			}
		}
		switch p.at {
		case start:
			if w.cache.version > 0 {
				add(fmt.Sprintf("%s reads %d from the cache", who, w.cache.balance), func(w *world) {
					w.people[i].seen = w.cache
					decide(&w.people[i])
				})
				continue
			}
			from, source := "the replica", w.replica
			if r.primary || r.noCache {
				from, source = "the primary", w.primary
			}
			add(fmt.Sprintf("%s reads %d from %s", who, source.balance, from), func(w *world) {
				w.people[i].seen = source
				w.people[i].at = read
				if r.noCache {
					decide(&w.people[i])
				}
			})
		case read:
			add(fmt.Sprintf("%s puts %d into the cache", who, p.seen.balance), func(w *world) {
				if !r.newer || p.seen.version > w.cache.version {
					w.cache = p.seen
				}
				decide(&w.people[i])
			})
		case filled:
			if r.asks && w.primary.balance < price {
				add(who+" is refused by the database", func(w *world) { w.people[i].at = done })
				continue
			}
			add(fmt.Sprintf("%s takes %d, the primary has %d left", who, price, w.primary.balance-price), func(w *world) {
				w.primary.balance -= price
				w.primary.version++
				w.paid++
				w.people[i].seen = w.primary
				w.people[i].at = taken
				if r.noCache {
					w.people[i].at = done
				}
			})
		case taken:
			if r.newer {
				add(fmt.Sprintf("%s writes %d into the cache", who, p.seen.balance), func(w *world) {
					if p.seen.version > w.cache.version {
						w.cache = p.seen
					}
					w.people[i].at = done
				})
				continue
			}
			add(who+" deletes the entry in the cache", func(w *world) {
				w.cache = value{}
				w.people[i].at = done
			})
		}
	}
	return all
}

func spentTooMuch(w world, _ bool) bool { return int(w.paid)*price > worth }

// staysWrong is about the time when everybody's finished: what does the next one see?
func staysWrong(w world, quiet bool) bool {
	return quiet && w.cache.version > 0 && w.cache != w.primary
}

// shortest looks at all worlds, the near ones first.
func shortest[W comparable](first W, steps func(W) ([]string, []W), bad func(w W, quiet bool) bool) (story []string, worlds int) {
	type from struct {
		w    W
		text string
	}
	came := map[W]from{first: {}}
	for queue := []W{first}; len(queue) > 0; queue = queue[1:] {
		w := queue[0]
		texts, next := steps(w)
		if bad(w, len(next) == 0) {
			for w != first {
				story = append([]string{came[w].text}, story...)
				w = came[w].w
			}
			return story, len(came)
		}
		for i, n := range next {
			if _, ok := came[n]; !ok {
				came[n] = from{w, texts[i]}
				queue = append(queue, n)
			}
		}
	}
	return nil, len(came)
}

// ----- part 2: the way back

type back struct {
	old, new     int8 // balance in the two systems
	copied, now  bool // copied: the big copy is finished. now: the shops use the new system
	went, sold   int8
	wentBackOnce bool
}

func backSteps(both bool) func(back) ([]string, []back) {
	return func(b back) (texts []string, next []back) {
		add := func(text string, n back) { texts, next = append(texts, text), append(next, n) }
		if !b.copied {
			n := b
			n.copied, n.new = true, b.old
			add(fmt.Sprintf("the balances are copied, the new system says %d", n.new), n)
		}
		if b.copied && !b.now && !b.wentBackOnce {
			n := b
			n.now = true
			add("the shops are switched to the new system", n)
		}
		if b.now {
			n := b
			n.now, n.wentBackOnce = false, true
			add("something is wrong, the shops are switched back", n)
		}
		if b.sold < 2 && (!b.copied || b.now || b.wentBackOnce) { // between copy and switch, the shops are closed
			n := b
			n.sold++
			switch {
			case b.now && b.new >= price:
				n.new -= price
				if both {
					n.old -= price
				}
				n.went++
				add(fmt.Sprintf("a customer pays %d, the new system says %d", price, n.new), n)
			case !b.now && b.old >= price:
				n.old -= price
				n.went++
				add(fmt.Sprintf("a customer pays %d, the old system says %d", price, n.old), n)
			}
		}
		return texts, next
	}
}

func main() {
	all := []rules{
		{name: "as in the design"},
		{name: "after a miss, ask the primary", primary: true},
		{name: "the database checks again", asks: true},
		{name: "... and after a miss, ask the primary", asks: true, primary: true},
		{name: "... and the cache only takes what's newer", asks: true, newer: true},
		{name: "the database checks, and there's no cache", asks: true, noCache: true},
	}
	first := world{primary: value{worth, 1}, replica: value{worth, 1}}
	type found struct {
		name  string
		story []string
	}
	var stories []found
	cell := func(name string, story []string) string {
		if story == nil {
			return "never"
		}
		stories = append(stories, found{name, story})
		return fmt.Sprint(len(story), " steps")
	}
	fmt.Println("ALL ORDERS OF TWO PAYMENTS AND ONE LOOK        paid twice   a wrong balance stays     worlds")
	for _, r := range all {
		steps := func(w world) (texts []string, next []world) {
			for _, s := range r.steps(w) {
				texts, next = append(texts, s.text), append(next, s.next)
			}
			return texts, next
		}
		twice, n := shortest(first, steps, spentTooMuch)
		wrong, m := shortest(first, steps, staysWrong)
		fmt.Printf("  %-42s %12s %23s %10d\n", r.name, cell(r.name+": paid twice", twice), cell(r.name+": a wrong balance stays", wrong), max(n, m))
	}

	fmt.Println("\nTHE WAY BACK                                   paid twice")
	for _, both := range []bool{false, true} {
		name := "switch back, as in the design"
		if both {
			name = "until the decision, the new one tells the old one"
		}
		story, _ := shortest(back{old: worth}, backSteps(both), func(b back, _ bool) bool { return int(b.went)*price > worth })
		fmt.Printf("  %-49s %6s\n", name, cell(name, story))
	}

	for _, f := range stories {
		fmt.Printf("\n%s\n", f.name)
		for i, s := range f.story {
			fmt.Printf("  %d. %s\n", i+1, s)
		}
	}
}
