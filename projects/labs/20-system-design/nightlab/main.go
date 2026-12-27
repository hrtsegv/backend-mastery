// Command nightlab runs the 10,000 nightly jobs of a company in four ways: when people asked for them
// to begin, spread over the hour, the urgent ones first, and by the time at which they have to be
// finished. Then a machine is missing, a night is lost, and a job waits for another one by looking
// at the clock.
//
//	go run ./20-system-design/nightlab    # 1 s
package main

import (
	"cmp"
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strconv"
)

const (
	jobs   = 10_000
	minute = 60
	hour   = 60 * minute
	slots  = 16 // jobs at the same time on one machine
	long   = 90 * minute
)

// job is one run in one night. Times are seconds after 22:00.
type job struct {
	asked    int // the start that somebody wrote into the schedule. The data isn't ready earlier
	takes    int
	guess    int // what the scheduler expects from the last runs
	finished int // the latest moment at which the result is useful
	urgent   bool
}

func main() {
	all := night()
	work, atMidnight, lasting := 0, 0, 0
	for _, j := range all {
		if j.guess > long {
			lasting++
		}
		work += j.takes
		if j.asked == 2*hour {
			atMidnight++
		}
	}
	fmt.Printf("%s jobs, %d hours of work. %s of them are asked for at 00:00 sharp.\n", group(jobs), work/hour, group(atMidnight))
	fmt.Printf("%d of them are expected to take longer than %d minutes.\n", lasting, long/minute)

	fmt.Println("\n1. How many machines until every result is there in time?")
	fmt.Printf("   %-46s %10s %16s\n", "", "machines", "busy, all day")
	need := map[plan]int{}
	for p := range longestLast {
		n := sort.Search(1000, func(n int) bool { return n > 0 && len(run(all, p, n*slots).late) == 0 })
		need[p] = n
		fmt.Printf("   %-46s %10d %15.0f%%\n", p, n, 100*float64(work)/float64(n*slots*24*hour))
	}

	for _, n := range []int{need[byDeadline], need[byDeadline] - 1} {
		fmt.Printf("\n   With %d machines:\n", n)
		fmt.Printf("   %-46s %10s %12s %14s %16s\n", "", "late jobs", "urgent ones", "longest queue", "last one is done")
		for p := range plans {
			if p == longestLast && n == need[byDeadline] {
				continue
			}
			r := run(all, p, n*slots)
			urgent := 0
			for _, j := range r.late {
				if j.urgent {
					urgent++
				}
			}
			fmt.Printf("   %-46s %10s %12s %14s %16s\n", p, group(len(r.late)), group(urgent), group(r.queue), clock(r.end))
		}
	}

	lost()
	gap()
}

// night makes the jobs. All shares in it are our assumptions.
func night() []job {
	r := rand.New(rand.NewPCG(20, 17))
	out := make([]job, jobs)
	for i := range out {
		var j job
		switch x := r.Float64(); {
		case x < 0.45:
			j.asked = 2 * hour // midnight
		case x < 0.65:
			j.asked = r.IntN(8) * hour
		case x < 0.75:
			j.asked = r.IntN(32) * 15 * minute
		default:
			j.asked = r.IntN(8*60) * minute
		}
		// Half of them take less than 100 seconds, and one in a hundred more than an hour.
		j.takes = min(3*hour, int(100*math.Exp(1.55*r.NormFloat64()))+1)
		// The longest of the last runs, more or less.
		j.guess = int(float64(j.takes) * math.Exp(0.25+0.2*r.NormFloat64()))
		switch x := r.Float64(); {
		case x < 0.05: // new prices from midnight on, for example
			j.urgent = true
			j.takes = min(j.takes, 5*minute)
			j.guess = min(j.guess, 7*minute)
			j.finished = j.asked + 15*minute
		case x < 0.40:
			j.finished = 8 * hour // 06:00
		case x < 0.80:
			j.finished = 10 * hour // 08:00
		default:
			j.finished = j.asked + 24*hour
		}
		if !j.urgent { // then it has at least two hours more than it needs
			j.finished = max(j.finished, j.asked+j.takes*3/2+2*hour)
		}
		out[i] = j
	}
	return out
}

// ---- 1. three plans

type plan int

const (
	byClock plan = iota
	spread
	urgentFirst
	byDeadline
	longestLast // for a bad night: not everybody can be in time, so choose who isn't
	plans
)

func (p plan) String() string {
	return [...]string{"begin when it was asked for", "the same, spread over the next hour",
		"urgent ones first, the rest as it comes", "least time left before the deadline first",
		fmt.Sprintf("the same, and more than %d minutes goes last", long/minute)}[p]
}

type outcome struct {
	late       []job
	queue, end int
}

type waiting struct {
	key int
	job job
}

type line []waiting

func (l line) Len() int           { return len(l) }
func (l line) Less(i, j int) bool { return l[i].key < l[j].key }
func (l line) Swap(i, j int)      { l[i], l[j] = l[j], l[i] }
func (l *line) Push(x any)        { *l = append(*l, x.(waiting)) }
func (l *line) Pop() any {
	old := *l
	x := old[len(old)-1]
	*l = old[:len(old)-1]
	return x
}

// run plays the night with n slots.
func run(all []job, p plan, n int) (o outcome) {
	type arrival struct {
		at  int
		job job
	}
	var come []arrival
	r := rand.New(rand.NewPCG(17, 20))
	for _, j := range all {
		at := j.asked
		if p == spread && !j.urgent { // like H in Jenkins
			at += r.IntN(hour)
		}
		come = append(come, arrival{at, j})
	}
	slices.SortStableFunc(come, func(a, b arrival) int { return cmp.Compare(a.at, b.at) })

	var queue, busy line // busy: key is the end
	now, order := 0, 0
	for len(come) > 0 || len(queue) > 0 {
		if len(queue) == 0 || len(busy) == n { // nothing to do until the next event
			next := math.MaxInt
			if len(come) > 0 {
				next = come[0].at
			}
			if len(busy) == n || len(busy) > 0 && busy[0].key < next {
				next = min(next, busy[0].key)
			}
			now = max(now, next)
		}
		for len(busy) > 0 && busy[0].key <= now {
			heap.Pop(&busy)
		}
		for len(come) > 0 && come[0].at <= now {
			key := order // first come, first served
			if p == urgentFirst && come[0].job.urgent {
				key -= jobs
			}
			if p >= byDeadline {
				key = come[0].job.finished - come[0].job.guess // the latest moment to begin
			}
			if p == longestLast && come[0].job.guess > long {
				key += 1000 * hour
			}
			order++
			heap.Push(&queue, waiting{key, come[0].job})
			come = come[1:]
		}
		o.queue = max(o.queue, len(queue)-(n-len(busy)))
		for len(queue) > 0 && len(busy) < n {
			j := heap.Pop(&queue).(waiting).job
			end := now + j.takes
			heap.Push(&busy, waiting{end, j})
			o.end = max(o.end, end)
			if end > j.finished {
				o.late = append(o.late, j)
			}
		}
	}
	return o
}

// ---- 2. a night is lost

func lost() {
	fmt.Println("\n2. The scheduler stands still for one night. How many nights until the lost one is made up for?")
	fmt.Printf("   %-22s %8s %8s %8s %8s %8s\n", "the night is so full", "50%", "70%", "80%", "90%", "95%")
	fmt.Printf("   %-22s", "nights")
	for _, full := range []float64{0.5, 0.7, 0.8, 0.9, 0.95} {
		behind, nights := full, 0 // in whole nights of work
		for behind > 1e-9 {
			behind += full - 1
			nights++
		}
		fmt.Printf(" %8d", nights)
	}
	fmt.Println()
}

// ---- 3. a gap in the clock isn't a dependency

// gap has two jobs. The first one begins at 02:00 and needs about 25 minutes, 1% more each week. The
// second one needs its result, so somebody has scheduled it for 03:00.
func gap() {
	r := rand.New(rand.NewPCG(3, 0))
	const runs = 2000
	var years [3]float64
	var first []int
	for range runs {
		begin := 0
		for day := range 3 * 365 {
			usual := 25 * math.Pow(1.01, float64(day)/7)
			if usual*math.Exp(0.2*r.NormFloat64()) > 60 {
				years[day/365]++
				if begin == 0 {
					begin = day
				}
			}
		}
		first = append(first, begin/7)
	}
	slices.Sort(first)
	fmt.Println("\n3. A job at 02:00 needs 25 minutes, and 1% more each week. The next one begins at 03:00 and needs its result.")
	fmt.Printf("   Nights on which the second one takes yesterday's result: %.1f in the first year, %.1f in the second, %.0f in the third.\n",
		years[0]/runs, years[1]/runs, years[2]/runs)
	fmt.Printf("   It happens for the first time after about %d weeks. No job reports an error.\n", first[runs/2])
}

// ----

func clock(s int) string {
	s += 22 * hour
	return fmt.Sprintf("%02d:%02d", s/hour%24, s%hour/minute)
}

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
