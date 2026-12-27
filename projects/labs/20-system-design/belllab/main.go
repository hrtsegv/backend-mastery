// Command belllab sends messages to people. A login code waits behind a campaign, a campaign brings
// its own visitors, a campaign has a mistake in it, and 20,000 people live for a week with the small
// news of an app.
//
//	go run ./20-system-design/belllab    # 7 s
package main

import (
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
)

const (
	phones = 10_000_000 // of the campaign
	speed  = 10_000.0   // messages per second: the usual limit of Firebase, 600,000 per minute

	// Our assumptions about people:
	opens    = 0.06      // of all who get the campaign open the app
	requests = 12        // that the app sends when it's opened
	writes   = 1.0 / 500 // of those who open a message with a mistake tell us about it
)

// reacts is how long somebody needs, in seconds: half of them less than five minutes.
func reacts(r *rand.Rand) float64 { return 300 * math.Exp(1.2*r.NormFloat64()) }

func main() {
	lanes()
	visitors()
	mistake()
	week()
}

// ---- 1. a login code behind the campaign

func lanes() {
	const codes = 50.0 // login codes per second, valid for five minutes
	fmt.Printf("1. A campaign for %s phones begins, %s messages per second. In the meantime, %.0f people per second need a login code.\n",
		group(phones), group(speed), codes)
	waiting, late, expired, all, longest := float64(phones), 0.0, 0.0, 0.0, 0.0
	for s := 0; waiting > speed; s++ {
		wait := waiting / speed
		longest = max(longest, wait)
		all += codes
		if wait > 60 {
			late += codes
		}
		if wait > 300 {
			expired += codes
		}
		waiting += codes - speed
	}
	fmt.Printf("   one queue: up to %.0f minutes. Of %s codes, %s take longer than a minute, and %s arrive when they've expired.\n",
		longest/60, group(all), group(late), group(expired))
	fmt.Printf("   a lane of their own: less than a second.\n")
}

// ---- 2. the visitors that a campaign brings

func visitors() {
	const spare = 4000.0 // requests per second that the service could do on top of a normal evening
	fmt.Printf("\n2. %.0f%% of them open the app, and each sends %d requests. The service has %s per second to spare.\n", opens*100, requests, group(spare))
	fmt.Printf("   %-28s %12s %26s %22s\n", "messages per second", "sent after", "most requests per second", "more than we can do")
	// How many react in which second after they've got the message?
	var after [4 * 3600]float64
	r := rand.New(rand.NewPCG(20, 16))
	const sample = 2_000_000
	for range sample {
		if s := int(reacts(r)); s < len(after) {
			after[s] += 1.0 / sample
		}
	}
	for _, rate := range []float64{100_000, speed, spare / (opens * requests), 2000} {
		seconds := int(phones / rate)
		most, over := 0.0, 0
		sum := 0.0 // of after, over the seconds in which something was sent
		for s := range seconds + len(after) {
			if s < len(after) {
				sum += after[s]
			}
			if k := s - seconds; k >= 0 && k < len(after) {
				sum -= after[k]
			}
			now := rate * sum * opens * requests
			most = max(most, now)
			if now > spare {
				over++
			}
		}
		fmt.Printf("   %-28s %8d min %26s %18d min\n", group(rate), seconds/60, group(most), over/60)
	}
	fmt.Println("   The third line is: spare requests / (share that opens x requests).")
}

// ---- 3. a mistake in the text

type step struct {
	messages int
	pause    float64 // minutes, before the next step
}

func mistake() {
	fmt.Printf("\n3. The text has a mistake. 1 in %.0f of those who open it writes to us. After three letters, somebody needs five minutes to stop the rest.\n", 1/writes)
	fmt.Printf("   %-46s %14s %24s %20s\n", "", "a good one is", "wrong messages: median", "worst of 20")
	fmt.Printf("   %-46s %14s\n", "", "finished after")
	for _, p := range []struct {
		name  string
		steps []step
	}{
		{"everything at once", []step{{phones, 0}}},
		{"first 1,000, then 30 minutes of waiting", []step{{1000, 30}, {phones - 1000, 0}}},
		{"first 10,000, then 30 minutes", []step{{10_000, 30}, {phones - 10_000, 0}}},
		{"first 100,000, then 30 minutes", []step{{100_000, 30}, {phones - 100_000, 0}}},
		{"100,000, 30 minutes, 1 million, 15 minutes", []step{{100_000, 30}, {1_000_000, 15}, {phones - 1_100_000, 0}}},
	} {
		const runs = 2000
		var wrong []float64
		for i := range runs {
			wrong = append(wrong, stopped(rand.New(rand.NewPCG(16, uint64(i))), p.steps))
		}
		slices.Sort(wrong)
		end := 0.0
		for _, s := range p.steps {
			end += float64(s.messages)/speed/60 + s.pause
		}
		fmt.Printf("   %-46s %10.0f min %24s %20s\n", p.name, end, group(wrong[runs/2]), group(wrong[runs*19/20]))
	}
}

// stopped returns how many have got the message with the mistake when the campaign is stopped.
func stopped(r *rand.Rand, steps []step) float64 {
	const needed = 3
	var letters []float64 // minutes at which they arrive
	begin := 0.0
	for _, s := range steps {
		// The letters of this step come from random people in it.
		at := 0.0
		for {
			at += r.ExpFloat64() / (opens * writes)
			if at > float64(s.messages) {
				break
			}
			letters = append(letters, begin+at/speed/60+reacts(r)/60+2) // two minutes to write it
		}
		begin += float64(s.messages)/speed/60 + s.pause
	}
	slices.Sort(letters)
	stop := math.Inf(1)
	if len(letters) >= needed {
		stop = letters[needed-1] + 5
	}
	sent, begin := 0.0, 0.0
	for _, s := range steps {
		long := float64(s.messages) / speed / 60
		sent += min(float64(s.messages), max(0, stop-begin)*60*speed)
		begin += long + s.pause
	}
	return sent
}

// ---- 4. a week with small news

// A person is part of a few conversations a day. Somebody comments, and often more comments follow.
type policy struct {
	name  string
	delay float64   // minutes between the news and the message
	gaps  []float64 // minutes until the next message, if the person hasn't looked in the meantime
	fixed float64   // messages leave only at full multiples of this
	blind bool      // sends even if the person has the app open or has seen everything
}

func week() {
	const people, days = 20_000, 7
	fmt.Printf("\n4. %s people, one week. Each has three conversations per day, looks into the app six times, and after every third message.\n", group(people))
	fmt.Printf("   %-50s %12s %12s %16s %16s\n", "", "messages", "worst 1% of", "knows after", "already seen")
	fmt.Printf("   %-50s %12s %12s %16s %16s\n", "", "per day", "the days", "(median)", "when it arrives")
	for _, p := range []policy{
		{name: "one for each comment, at once", blind: true},
		{name: "one for each, unless it has been seen", gaps: []float64{0}},
		{name: "the same, but wait two minutes first", delay: 2, gaps: []float64{0}},
		{name: "the first at once, then 10 min, 1 h, 4 h of rest", gaps: []float64{10, 60, 240}},
		{name: "wait two minutes, then 10 min, 1 h, 4 h of rest", delay: 2, gaps: []float64{10, 60, 240}},
		{name: "every hour", fixed: 60},
		{name: "once a day, at 8:00", fixed: 24 * 60},
	} {
		var perDay []int
		var knows []float64
		sent, seen := 0, 0
		for i := range people {
			r := rand.New(rand.NewPCG(4, uint64(i)))
			for range days {
				n, s, k := day(r, p)
				perDay = append(perDay, n)
				knows = append(knows, k...)
				sent += n
				seen += s
			}
		}
		slices.Sort(perDay)
		slices.Sort(knows)
		fmt.Printf("   %-50s %12.1f %12d %12.0f min %15.0f%%\n", p.name, float64(sent)/people/days,
			perDay[len(perDay)*99/100], knows[len(knows)/2], 100*float64(seen)/float64(max(1, sent)))
	}
}

type event struct {
	at   float64 // minutes after midnight
	kind int     // 0 a comment, 1 opens the app, 2 closes it, 3 time to send
}

type calendar []event

func (c calendar) Len() int           { return len(c) }
func (c calendar) Less(i, j int) bool { return c[i].at < c[j].at }
func (c calendar) Swap(i, j int)      { c[i], c[j] = c[j], c[i] }
func (c *calendar) Push(x any)        { *c = append(*c, x.(event)) }
func (c *calendar) Pop() any {
	old := *c
	x := old[len(old)-1]
	*c = old[:len(old)-1]
	return x
}

// day returns how many messages one person gets, how many of them were about something old, and for
// each comment how long it took until the person knew about it.
func day(r *rand.Rand, p policy) (sent, seen int, knows []float64) {
	var c calendar
	add := func(at float64, kind int) { heap.Push(&c, event{at, kind}) }
	for range 3 { // conversations
		at := 7*60 + r.Float64()*15*60
		n := 1
		if r.Float64() < 0.5 {
			n = min(60, 1+int(5*math.Exp(1.1*r.NormFloat64())))
		}
		for range n {
			add(at, 0)
			at += 2 * math.Exp(1.3*r.NormFloat64()) // half of the answers come within two minutes
		}
	}
	for range 6 {
		add(7*60+r.Float64()*16*60, 1)
	}
	var unseen, untold []float64 // comments that the person hasn't seen, and hasn't been told about
	open, rest, next, planned := 0, 0, 0.0, false
	tell := func(now float64) {
		for _, at := range untold {
			knows = append(knows, now-at)
		}
		untold = nil
	}
	for len(c) > 0 {
		e := heap.Pop(&c).(event)
		now := e.at
		if now > 32*60 { // 8:00 on the next day
			break
		}
		switch e.kind {
		case 0:
			untold = append(untold, now)
			if open > 0 {
				tell(now)
			} else {
				unseen = append(unseen, now)
			}
			if p.blind {
				add(now, 3)
				break
			}
			if len(unseen) == 0 || planned {
				break
			}
			at := max(now+p.delay, next)
			if p.fixed > 0 {
				at = math.Ceil((now-8*60)/p.fixed)*p.fixed + 8*60
			}
			add(at, 3)
			planned = true
		case 1:
			open++
			tell(now)
			unseen = nil
			rest, next = 0, 0 // whoever looks is told again at once
			add(now+4, 2)     // four minutes in the app
		case 2:
			open--
		case 3:
			planned = false
			if len(unseen) == 0 {
				if !p.blind {
					break
				}
				seen++
			}
			sent++
			tell(now)
			if len(p.gaps) > 0 {
				next = now + p.gaps[min(rest, len(p.gaps)-1)]
				rest++
			}
			if r.IntN(3) == 0 {
				add(now+r.ExpFloat64()*8, 1)
			}
		}
	}
	return sent, seen, knows
}

// ----

func group[N int | float64](n N) string {
	s := strconv.Itoa(int(math.Round(float64(n))))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
