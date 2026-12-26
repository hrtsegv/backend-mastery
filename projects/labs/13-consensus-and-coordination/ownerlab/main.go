// Command ownerlab divides 60 shards among six workers that crash, stand still and are
// deployed. Each shard should have exactly one owner at any time. Four ways to organize
// this are compared. Then a cron job survives, or doesn't, a change of its scheduler.
//
//	go run ./13-consensus-and-coordination/ownerlab      # 13 s, no server needed
package main

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sync"
)

const (
	workers = 6
	shards  = 60
	step    = 0.1 // seconds
	hours   = 48
	silence = 5.0  // after which a worker counts as dead
	lease   = 10.0 // seconds
	margin  = 1.0
)

type method int

const (
	everybody method = iota // each worker calculates the owners from its own list of the living
	list                    // a coordinator publishes a list of owners
	leases                  // ... and a worker stops when it can't renew its lease
	handover                // ... and a living owner says when it has let go
)

type design struct {
	name   string
	method method
	outage float64 // how long the coordinator is away when it fails
}

type worker struct {
	up, asleep bool
	until      float64          // end of the crash or the pause
	seen       [workers]float64 // when it has heard from the others (method everybody)
	next       float64          // the next contact
	version    int              // of the list that it knows
	leaseEnd   float64
	acts       [shards]bool // it works on these shards at the moment
}

type entry struct {
	owner int
	epoch int
	from  float64 // the owner may start at this time
	wait  int     // ... or as soon as this worker has seen the new list. -1: nobody
}

type outcome struct {
	two, none float64 // shard-seconds
	late      int     // writes by an owner that has been replaced, after one of the new owner
	fenced    int     // ... that a storage accepts although it compares epochs
}

// score says how much a worker wants a shard: rendezvous hashing, as in Module 10.
var score = func() (s [shards][workers]uint32) {
	for shard := range s {
		for w := range s[shard] {
			h := fnv.New32a()
			h.Write([]byte{byte(shard), 7, byte(w), 13})
			s[shard][w] = h.Sum32() * 2654435761
		}
	}
	return s
}()

func pick(shard int, alive func(w int) bool) int {
	best, who := uint32(0), -1
	for w := range workers {
		if alive(w) {
			if s := score[shard][w]; who < 0 || s > best {
				best, who = s, w
			}
		}
	}
	return who
}

func run(d design) (o outcome) {
	r := rand.New(rand.NewPCG(13, 11))
	var w [workers]worker
	var heard [workers]float64 // by the coordinator
	var table [shards]entry
	var epoch [shards]int      // the highest epoch that the storage has seen
	var lastWriter [shards]int // the epoch of the last write, at a storage that accepts everything
	known := [workers][shards]entry{}
	version, down := 1, 0.0
	for i := range w {
		w[i].up = true
		w[i].leaseEnd = lease
	}
	for s := range table {
		table[s] = entry{owner: pick(s, func(int) bool { return true }), epoch: 1, wait: -1}
		for i := range w {
			known[i][s] = table[s]
		}
	}
	chance := func(every float64) bool { return r.Float64() < step/every }
	deploy := -1 // the worker that is being replaced
	for tick := 1; float64(tick)*step < hours*3600; tick++ {
		now := float64(tick) * step
		// Trouble.
		if chance(4 * 3600) {
			down = now + d.outage
		}
		if tick%int(6*3600/step) == 0 {
			deploy = 0
		}
		if deploy >= 0 && tick%int(60/step) == 0 && deploy < workers {
			w[deploy].up, w[deploy].until, w[deploy].asleep = false, now+15, false
			deploy++
		}
		for i := range w {
			me := &w[i]
			switch {
			case (!me.up || me.asleep) && now >= me.until:
				if me.asleep {
					// It wakes up in the middle of a write, and finishes it.
					for s := range shards {
						if !me.acts[s] {
							continue
						}
						if e := known[i][s].epoch; d.method != everybody && e < lastWriter[s] {
							o.late++
							if e >= epoch[s] {
								o.fenced++
							}
						} else if d.method == everybody && lastWriter[s] != i+1 {
							o.late++ // there is no number that a storage could compare
							o.fenced++
						}
					}
				} else {
					for j := range me.seen {
						me.seen[j] = now
					}
					me.version, me.leaseEnd = 0, 0
				}
				me.up, me.asleep, me.next = true, false, now+r.Float64()
			case me.up && !me.asleep && chance(4*3600):
				me.up, me.until = false, now+60
			case me.up && !me.asleep && chance(1800):
				me.asleep, me.until = true, now+r.ExpFloat64()*8
			}
		}
		// Once per second, each worker talks to the others, or to the coordinator.
		for i := range w {
			me := &w[i]
			if !me.up || me.asleep || now < me.next {
				continue
			}
			me.next += 1
			if me.next < now {
				me.next = now + 1
			}
			if d.method == everybody {
				for j := range w {
					if w[j].up && !w[j].asleep {
						w[j].seen[i] = now
					}
				}
				continue
			}
			if now < down {
				continue
			}
			heard[i] = now
			me.version, me.leaseEnd = version, now+lease
			known[i] = table
			for s := range table { // it has seen that it has to let go
				if table[s].wait == i {
					table[s].wait, table[s].from = -1, now
				}
			}
		}
		// The coordinator looks at its list once per second.
		if d.method != everybody && now >= down && tick%int(1/step) == 0 {
			alive := func(i int) bool { return now-heard[i] < silence }
			for s := range table {
				to := pick(s, alive)
				if e := &table[s]; to >= 0 && to != e.owner {
					old := e.owner
					*e = entry{owner: to, epoch: e.epoch + 1, wait: -1, from: now}
					if d.method >= leases {
						e.from = heard[old] + lease + margin
						if alive(old) && d.method == handover {
							e.wait = old
						} else if alive(old) {
							e.from = now + lease + margin
						}
					}
					version++
				}
			}
		}
		// Who works on what?
		var owners [shards]int
		for i := range w {
			me := &w[i]
			if !me.up {
				me.acts = [shards]bool{}
				continue
			}
			if me.asleep {
				continue // it doesn't work, but it doesn't know that it has stopped, either
			}
			for s := range shards {
				mine := false
				if d.method == everybody {
					mine = pick(s, func(j int) bool { return j == i || now-me.seen[j] < silence }) == i
				} else {
					e := known[i][s]
					mine = me.version > 0 && e.owner == i && now >= table[s].from
					if table[s].epoch != e.epoch {
						mine = me.version > 0 && e.owner == i // it doesn't know better
					}
					if d.method >= leases && now >= me.leaseEnd {
						mine = false
					}
				}
				me.acts[s] = mine
				if mine {
					owners[s]++
					if d.method == everybody {
						lastWriter[s] = i + 1
					} else {
						lastWriter[s] = max(lastWriter[s], known[i][s].epoch)
						epoch[s] = max(epoch[s], known[i][s].epoch)
					}
				}
			}
		}
		for _, n := range owners {
			switch {
			case n == 0:
				o.none += step
			case n > 1:
				o.two += step
			}
		}
	}
	return o
}

func main() {
	fmt.Printf("1. %d shards, %d workers, %d hours. Workers crash, stand still, and are deployed every 6 hours.\n", shards, workers, hours)
	fmt.Println("   The coordinator fails every 4 hours")
	designs := []design{
		{"each worker calculates the owners itself", everybody, 30},
		{"a coordinator publishes a list", list, 30},
		{"list and leases of 10 s", leases, 30},
		{"list, leases, and owners say when they let go", handover, 30},
		{"the same, coordinator back after 2 s", handover, 2},
	}
	results := make([]outcome, len(designs))
	var wg sync.WaitGroup
	for i, d := range designs {
		wg.Go(func() { results[i] = run(d) })
	}
	wg.Wait()
	fmt.Printf("   %-48s %16s %16s %14s %14s\n", "", "two owners", "no owner", "late writes", "with epochs")
	for i, d := range designs {
		o := results[i]
		epochs := fmt.Sprint(o.fenced)
		if d.method == everybody {
			epochs = "no epoch"
		}
		fmt.Printf("   %-48s %14.0f s %14.0f s %14d %14s\n", d.name, o.two, o.none, o.late, epochs)
	}
	cron()
}

// cron: the scheduler that leads writes "started", runs the job, and writes "done". It can
// fail between any two of these, and another one takes over.
func cron() {
	fmt.Println("\n2. A job at 03:00. The scheduler fails at some moment, and another one takes over. How many times does the job run?")
	const (
		start = iota
		job
		done
	)
	names := []string{"before everything", "after 'started'", "after the job", "after 'done'"}
	fmt.Printf("   %-52s", "")
	for _, n := range names {
		fmt.Printf(" %18s", n)
	}
	fmt.Println()
	for _, p := range []struct {
		name string
		// again says whether the new scheduler runs the job, from what it finds.
		again func(started, finished bool) bool
		named bool // the receiver knows the name "report/03:00" and runs it once
	}{
		{"nothing is stored, wait for the next night", func(bool, bool) bool { return false }, false},
		{"not again if 'started' is stored", func(s, _ bool) bool { return !s }, false},
		{"again if 'done' is missing", func(_, d bool) bool { return !d }, false},
		{"again if 'done' is missing, and the run has a name", func(_, d bool) bool { return !d }, true},
	} {
		fmt.Printf("   %-52s", p.name)
		for crash := range names {
			started, finished, runs := false, false, 0
			execute := func() {
				if !p.named || runs == 0 {
					runs++
				}
			}
			for s := start; s < crash; s++ {
				switch s {
				case start:
					started = true
				case job:
					execute()
				case done:
					finished = true
				}
			}
			if p.again(started, finished) {
				execute()
			}
			fmt.Printf(" %18d", runs)
		}
		fmt.Println()
	}
}
