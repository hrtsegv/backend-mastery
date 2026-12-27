// Command weightlab calculates a message log for a whole company: 1 GB per second, kept for a week.
// How long does it take to replace a machine, how often does a second one fail in the meantime, and
// what does each design cost?
//
//	go run ./20-system-design/weightlab    # 4 s
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	arrives    = 1.0    // GB per second, compressed
	readers    = 3.0    // each byte is read three times
	keep       = 7.0    // days
	local      = 6.0    // hours that stay on disks if old data moves to object storage
	copies     = 3      // in three zones
	partitions = 10_000 // each with one copy per zone
	full       = 0.8    // of a disk, at most

	perYear = 0.5     // failures of one machine (our assumption)
	restart = 1.0 / 6 // hours: a planned restart, once a month for each machine

	// AWS list prices, us-east-1, December 2026
	month       = 730.0
	diskMachine = 1.051  // per hour: d3en.2xlarge with 56 TB of hard disks
	machine     = 0.4284 // per hour: r7g.2xlarge without disks
	networkDisk = 0.08   // per GB and month (gp3)
	betweenZone = 0.02   // per GB: 0.01 on each side
	put, get    = 5e-6, 0.4e-6
)

func objectStorage(gb float64) float64 {
	return min(gb, 50e3)*0.023 + max(0, min(gb-50e3, 450e3))*0.022 + max(0, gb-500e3)*0.021
}

// threes rounds up to the same number of machines in each of the three zones.
func threes(n float64) float64 { return max(1, math.Ceil(n/3)) * 3 }

func main() {
	week := arrives * keep * 86400 // GB, one copy
	// Enough room, and at most 200 MB/s of new data for the four hard disks of a machine.
	brokers := threes(max(week*copies/full/56e3, arrives*copies/0.2))
	each := week * copies / brokers / 1e3 // TB
	fmt.Printf("%g GB per second for %g days: %.0f TB, in three copies %.0f. On %.0f machines: %.0f TB each.\n",
		arrives, keep, week/1e3, week*copies/1e3, brokers, each)

	alone := each * 1e3 / 0.4 / 3600
	helpers := brokers/3 - 1 // each zone has one copy, so only machines in the same zone may take it
	together := each * 1e3 / (0.3 * helpers) / 3600
	fmt.Println("\n1. A machine is dead. How long until everything has three copies again?")
	fmt.Printf("   %-54s %8.1f h\n", "one new machine copies all of it, 400 MB/s", alone)
	if helpers > 0 {
		fmt.Printf("   %-54s %8.1f h\n", fmt.Sprintf("the %.0f others in its zone take a part, 300 MB/s each", helpers), together)
	}
	fmt.Printf("   %-54s %8.1f h\n", "one new machine, but only the last 6 hours are here", arrives*local*3600*copies/threes(30*arrives)/0.4/3600)
	fmt.Printf("   %-54s %8.1f h\n", "the disk is in the network and moves to a new machine", 1.0/6)
	fmt.Printf("   %-54s %8.1f h\n", "the machine had no data", 0.0)

	years(int(brokers), alone, together)
	bill(brokers)
	window()
	grow(brokers, each)
}

// ---- 2. what happens during the repair

type down struct {
	machine int
	until   float64
}

// years counts how often two or three machines in different zones are away at the same time. With
// two, the partitions that they share refuse new messages (at least two copies have to exist).
// With three, the partitions that all three share are lost, if the data died with the machine.
func years(n int, alone, together float64) {
	const span = 100_000
	perZone := n / 3
	shared2, shared3 := partitions/math.Pow(float64(perZone), 2), partitions/math.Pow(float64(perZone), 3)
	fmt.Printf("\n2. %s years with %d machines. Each fails once in two years and is restarted once a month.\n", group(span), n)
	fmt.Printf("   Two machines in different zones share %.0f of %s partitions, three share %.1f.\n", shared2, group(partitions), shared3)
	fmt.Printf("   %-42s %16s %14s %20s\n", "repair takes", "two are away", "for", "three are away")
	for _, d := range []struct {
		name  string
		hours float64
	}{{"one new machine", alone}, {"the others in its zone", together}, {"the disk moves", 1.0 / 6}} {
		if math.IsInf(d.hours, 1) {
			continue // there are no others
		}
		r := rand.New(rand.NewPCG(20, 10))
		var broken []down
		two, three, hours := 0, 0, 0.0
		// The next failure of any machine, and the next planned restart of one.
		fail := func() float64 { return r.ExpFloat64() / (float64(n) * perYear) * 8760 }
		gap := month / float64(n)
		nextFail, nextStart := fail(), gap
		for t := 0.0; t < span*8760; {
			planned := nextStart < nextFail
			t = min(nextStart, nextFail)
			broken = slices.DeleteFunc(broken, func(b down) bool { return b.until <= t })
			m, takes := r.IntN(n), d.hours
			if planned {
				nextStart += gap
				if len(broken) > 0 {
					continue // nobody restarts anything while something is broken
				}
				takes = restart
			} else {
				nextFail += fail()
			}
			if slices.ContainsFunc(broken, func(b down) bool { return b.machine == m }) {
				continue
			}
			for i, a := range broken {
				if a.machine%3 == m%3 {
					continue
				}
				two++
				hours += min(a.until, t+takes) - t
				for _, b := range broken[i+1:] {
					if b.machine%3 != m%3 && b.machine%3 != a.machine%3 {
						three++
					}
				}
			}
			broken = append(broken, down{m, t + takes})
		}
		fmt.Printf("   %-42s %13s /y %14s %20s\n", fmt.Sprintf("%s: %s", d.name, long(d.hours)),
			fmt.Sprintf("%.2f", float64(two)/span), long(hours/float64(two)), times(three, span))
	}
}

func long(h float64) string {
	if h < 1 {
		return fmt.Sprintf("%.0f min", h*60)
	}
	return fmt.Sprintf("%.1f h", h)
}

func times(n, span int) string {
	if n == 0 {
		return "never"
	}
	return fmt.Sprintf("once in %s y", group(span/n))
}

// ---- 3. what it costs

type costs struct{ machines, disks, zones, objects float64 }

func (c costs) sum() float64 { return c.machines + c.disks + c.zones + c.objects }

func bill(brokers float64) {
	busy := threes(30 * arrives) // machines that only have to move the bytes
	gb := arrives * 3600 * month // per month
	week := arrives * keep * 86400
	journey := (2.0/3 + 2) * gb * betweenZone // to the leader, and from there to two copies
	requests := func(files float64) float64 { // written once and read once in each zone
		return files * 3600 * month * (put + 3*get)
	}
	classic := costs{machines: busy * machine * month, disks: week * copies / full * networkDisk, zones: journey}
	tiered := costs{busy * machine * month, arrives * local * 3600 * copies / full * networkDisk, journey, objectStorage(week) + requests(arrives*1e3/100)}
	objects := costs{machines: (busy + 3) * machine * month, objects: objectStorage(week) + requests(busy*4)}
	part := func(c costs, share float64) costs {
		return costs{c.machines * share, c.disks * share, c.zones * share, c.objects * share}
	}
	a, b := part(tiered, 0.05), part(objects, 0.95)
	mixed := costs{a.machines + b.machines, a.disks + b.disks, a.zones + b.zones, a.objects + b.objects}

	fmt.Println("\n3. Per month, in thousands of dollars")
	fmt.Printf("   %-42s %9s %7s %14s %8s %7s %13s\n", "", "machines", "disks", "between zones", "objects", "all", "zones free")
	for _, d := range []struct {
		name string
		costs
	}{
		{"own disks", costs{machines: brokers * diskMachine * month, zones: journey}},
		{"network disks", classic},
		{"6 hours on disks, the rest in objects", tiered},
		{"everything in objects", objects},
		{"5% fast (third line), 95% in objects", mixed},
	} {
		fmt.Printf("   %-42s %9.1f %7.1f %14.1f %8.1f %7.1f %13.1f\n", d.name,
			d.machines/1e3, d.disks/1e3, d.zones/1e3, d.objects/1e3, d.sum()/1e3, (d.sum()-d.zones)/1e3)
	}
	fmt.Printf("   If readers don't read from the copy in their own zone: + %.1f in the first three lines.\n", 2.0/3*readers*gb*betweenZone/1e3)
}

// ---- 4. how long to collect

func window() {
	machines := threes(30 * arrives)
	fmt.Printf("\n4. Everything in objects: %.0f machines, and each writes one file per interval.\n", machines)
	fmt.Printf("   %-12s %12s %14s %18s\n", "interval", "files/s", "MB per file", "requests, $/month")
	for _, ms := range []float64{5, 50, 250, 1000} {
		files := machines * 1000 / ms
		fmt.Printf("   %-12s %12s %14.2f %18s\n", group(int(ms))+" ms", group(int(files)), arrives*1e3/files, group(int(files*3600*month*(put+3*get))))
	}
}

// ---- 5. a third more traffic

func grow(brokers, each float64) {
	fresh := threes(brokers / 3)
	moves := each * brokers * fresh / (brokers + fresh)
	fmt.Printf("\n5. A third more: %.0f new machines. The old ones send with 100 MB/s each.\n", fresh)
	fmt.Printf("   %-54s %5.0f TB, %5.1f h\n", "a week on disks", moves, moves*1e3/(0.1*brokers)/3600)
	six := arrives * local * 3600 * copies / 1e3 * fresh / (brokers + fresh)
	fmt.Printf("   %-54s %5.0f TB, %5.1f h\n", "6 hours on disks", six, six*1e3/(0.1*brokers)/3600)
	fmt.Printf("   %-54s %5.0f TB, %5.1f h\n", "everything in objects", 0.0, 0.0)
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
