// Command matchlab takes 200,000 payments on one day through a payment provider that sometimes doesn't
// answer. Four programs write down what happened. The provider has a list too, and the two aren't
// the same.
//
//	go run ./20-system-design/matchlab    # 1 s
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"
)

// Times are in minutes after midnight. All probabilities are our assumptions.
const (
	payments = 200_000
	hour     = 60.0
	day      = 24 * hour

	declined = 0.025
	noAnswer = 0.004 // of the calls. Four of five are carried out in spite of that

	outage     = 17 * hour // for ten minutes, there's no answer at all
	outageEnds = outage + 10

	lateMessage  = 0.003 // the provider tells us what happened, but some messages take hours,
	neverMessage = 0.002 // and some never come

	takenBack = 0.004  // days later, the bank of the customer takes the money back
	byHand    = 40     // refunds that our support team makes on the provider's website
	crash     = 0.0002 // our program dies between the answer and its own list
)

type state int

const (
	unpaid state = iota
	paid
	unknown
)

func (s state) String() string { return [...]string{"unpaid", "paid", "unknown"}[s] }

// payment has two timelines: what the provider did, and what our list says.
type payment struct {
	at    float64
	cents int
	truth []change // the provider's list
	ours  []belief
}

type change struct {
	at    float64
	cents int
}

type belief struct {
	at    float64
	state state
}

func (p *payment) balance(t float64) (cents int) {
	for _, c := range p.truth {
		if c.at <= t {
			cents += c.cents
		}
	}
	return cents
}

func (p *payment) says(t float64) (s state) {
	latest := math.Inf(-1)
	for _, b := range p.ours {
		if b.at <= t && b.at >= latest {
			s, latest = b.state, b.at
		}
	}
	return s
}

type way int

const (
	noKey way = iota
	withKey
	listens
	compares
	ways
)

func (w way) String() string {
	return [...]string{"no answer: try again, up to three times", "the same, with a key", "\"unknown\" until a message comes", "and compare the two lists every night"}[w]
}

func main() {
	fmt.Printf("%s payments on one day. The provider doesn't answer %.1f%% of the calls, and none of them for ten minutes.\n", group(payments), noAnswer*100)
	fmt.Printf("\n1. Four programs. How many payments are wrong in our list, and how many are \"unknown\"?\n")
	fmt.Printf("   %-42s %9s | %17s | %17s | %17s %12s\n", "", "charged", "after an hour", "next day, 5:00", "after 10 days", "")
	fmt.Printf("   %-42s %9s | %8s %8s | %8s %8s | %8s %8s %12s\n", "", "too often", "wrong", "unknown", "wrong", "unknown", "wrong", "unknown", "euros wrong")
	var third []payment
	for w := range ways {
		all := run(w)
		often := 0
		for i := range all {
			n := 0
			for _, c := range all[i].truth {
				if c.cents > 0 {
					n++
				}
			}
			if n > 1 {
				often++
			}
		}
		h, hu, _ := judge(all, func(p *payment) float64 { return p.at + hour })
		n, nu, _ := judge(all, func(*payment) float64 { return day + 5*hour })
		t, tu, cents := judge(all, func(*payment) float64 { return 10*day + 5*hour })
		fmt.Printf("   %-42s %9s | %8s %8s | %8s %8s | %8s %8s %12s\n", w, group(often), group(h), group(hu), group(n), group(nu), group(t), group(tu), group(cents/100))
		if w == listens {
			third = all
		}
	}
	found(third)
	match(third)
}

// judge compares both timelines of each payment at one moment.
func judge(all []payment, when func(*payment) float64) (wrong, dontKnow, cents int) {
	for i := range all {
		p := &all[i]
		s, has, should := p.says(when(p)), p.balance(when(p)), 0
		if s == unknown {
			dontKnow++
			continue
		}
		if s == paid {
			should = p.cents
		}
		if has != should {
			wrong++
			cents += max(has-should, should-has)
		}
	}
	return wrong, dontKnow, cents
}

// run takes the payments. All four programs see the same customers and the same faults.
func run(w way) []payment {
	all := make([]payment, payments)
	hands := rand.New(rand.NewPCG(1, 20))
	for i := range all {
		r := rand.New(rand.NewPCG(20, uint64(i)))
		p := &all[i]
		p.at = 6*hour + r.Float64()*17*hour
		p.cents = 100 + int(1300*math.Exp(0.6*r.NormFloat64())) // half of them pay less than 14 euros
		away := p.at >= outage && p.at < outageEnds
		silent := away || r.Float64() < noAnswer
		dies := r.Float64() < crash

		if w >= listens {
			p.believe(p.at, unknown) // written down before the first call
		}
		if !silent && r.Float64() < declined {
			p.believe(p.at, unpaid)
			continue
		}
		// Each attempt can be carried out without an answer. With a key, it's carried out once.
		done, answered := false, false
		for try := 0; try < 3 && !answered; try++ {
			carriedOut := true
			if silent && (try == 0 || away) {
				carriedOut = r.Float64() < 0.8
				if away {
					carriedOut = r.Float64() < 0.33
				}
			} else {
				answered = true
			}
			if carriedOut && (!done || w == noKey) {
				p.truth = append(p.truth, change{p.at + float64(try)*0.1, p.cents})
				done = true
			}
		}
		if answered && !dies {
			p.believe(p.at+0.3, paid)
		}
		if !done {
			continue
		}
		// The provider sends a message about what it has done. It sends none about what it hasn't.
		if x := r.Float64(); x >= neverMessage && w >= listens {
			delay := r.ExpFloat64() * 0.1
			if x < neverMessage+lateMessage {
				delay = r.ExpFloat64() * 5 * hour
			}
			p.believe(p.at+0.3+delay, paid)
		}
		if r.Float64() < takenBack {
			back := p.at + (2+5*r.Float64())*day
			p.truth = append(p.truth, change{back, -p.cents})
			if r.Float64() >= neverMessage && w >= listens {
				p.believe(back+0.1, unpaid)
			}
		}
	}
	for range byHand {
		p := &all[hands.IntN(payments)]
		if len(p.truth) == 1 {
			p.truth = append(p.truth, change{p.at + hands.Float64()*2*day, -p.cents})
		}
	}
	if w == compares {
		for i := range all {
			all[i].correct()
		}
	}
	return all
}

func (p *payment) believe(at float64, s state) { p.ours = append(p.ours, belief{at, s}) }

// correct compares both lists every night at 4:00. The list of the provider contains everything
// until midnight.
func (p *payment) correct() {
	for night := 1.0; night <= 10; night++ {
		s := unpaid
		if p.balance(night*day) > 0 {
			s = paid
		}
		if p.says(night*day+4*hour) != s {
			p.believe(night*day+4*hour, s)
		}
	}
}

// ---- 2. what the comparison finds

func found(all []payment) {
	fmt.Println("\n2. What would the comparison find in the third program's list after 10 days?")
	type kind struct{ ours, theirs string }
	number, euros := map[kind]int{}, map[kind]int{}
	for i := range all {
		p := &all[i]
		has, s := p.balance(10*day), p.says(10*day)
		theirs := "nothing happened"
		switch {
		case has > 0:
			theirs = "paid"
		case len(p.truth) > 1:
			theirs = "paid, and given back"
		}
		if s == unknown || (s == paid) != (has > 0) {
			k := kind{s.String(), theirs}
			number[k]++
			euros[k] += p.cents
		}
	}
	fmt.Printf("   %-12s %-24s %8s %10s\n", "we say", "the provider says", "number", "euros")
	for _, k := range []kind{{"unknown", "nothing happened"}, {"unknown", "paid"}, {"unpaid", "paid"}, {"paid", "paid, and given back"}, {"unknown", "paid, and given back"}} {
		if number[k] > 0 {
			fmt.Printf("   %-12s %-24s %8d %10s\n", k.ours, k.theirs, number[k], group(euros[k]/100))
		}
	}
}

// ---- 3. how to find the same payment in the other list

func match(all []payment) {
	type line struct{ ours, cents int }
	var theirs []line
	amounts := map[int]int{}
	for i := range all {
		for _, c := range all[i].truth {
			theirs = append(theirs, line{i, c.cents})
			if c.cents > 0 {
				amounts[c.cents]++
			}
		}
	}
	took := time.Hour
	for range 5 {
		begin := time.Now()
		sum := make(map[int]int, len(theirs))
		for _, l := range theirs {
			sum[l.ours] += l.cents
		}
		different := 0
		for i := range all {
			if (all[i].ours[len(all[i].ours)-1].state == paid) != (sum[i] > 0) {
				different++
			}
		}
		took = min(took, time.Since(begin))
	}
	alone, all2 := 0, 0
	var most []int
	for _, n := range amounts {
		all2 += n
		if n == 1 {
			alone++
		}
		most = append(most, n)
	}
	slices.Sort(most)
	fmt.Printf("\n3. Comparing %s lines by our own number takes %d ms.\n", group(len(theirs)), took.Milliseconds())
	fmt.Printf("   By the amount, only %s of %s payments (%.1f%%) could be found. The most frequent amount appears %d times.\n",
		group(alone), group(all2), 100*float64(alone)/float64(all2), most[len(most)-1])
}

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
