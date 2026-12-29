//go:build linux

package sluicesim_test

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"backend-mastery/sluice/sluicereal"
	"backend-mastery/sluice/sluicesim"
)

var (
	real   = flag.Bool("real", false, "also run the tests with real processes that measure or need minutes")
	fast   = flag.String("fast", "", "what makes the reference quicker, with commas")
	rate   = flag.Float64("rate", 0, "batches per second for TestRealLoad. 0: as fast as possible")
	parts  = flag.Int("parts", 100, "partitions for TestRealLoad")
	delay  = flag.Duration("delay", 0, "between brokers, for TestRealLoad")
	pprof  = flag.String("pprof", "", "address for a profile of broker 1")
	stats  = flag.Bool("stats", false, "TestRealLoad also prints what the loop of broker 1 does")
	fly    = flag.Int("inflight", 1, "batches of a producer that are on their way, for TestRealLoad")
	wrong  = flag.String("broken", "", "the name of a planted error, for TestRealChaos")
	only   = flag.String("only", "", "the name of one trouble, for TestRealChaos")
	seed   = flag.Uint64("seed", 1, "for TestRealChaos")
	lie    = flag.Bool("lie", false, "for TestRealChaos: all disks say that everything is safe, and do nothing")
	many   = flag.Int("brokers", 3, "for TestRealChaos: 1 or 3")
	keep   = flag.Bool("keep", false, "keeps the files of the brokers when a test with real processes fails")
	pause  = flag.Duration("pause", 2*time.Second, "between two brokers, for TestRealRollback and TestRealRestart")
	down   = flag.Duration("down", 2*time.Second, "how long a broker is away, for TestRealRestart")
	secure = flag.Bool("tls", false, "with certificates for everybody, for TestRealLoad")
	secs   = flag.Int("secs", 10, "how long TestRealLoad measures")
)

func system(broken, fast string) sluicereal.System { return secured(broken, fast, "") }

// secured is a system whose brokers and clients have certificates from this directory.
func secured(broken, fast, certs string) sluicereal.System {
	name := ""
	return sluicereal.System{
		Command: func(s sluicereal.Start) *exec.Cmd {
			name = s.Cluster
			if _, err := os.Stat(filepath.Join(certs, "ca.pem")); certs != "" && err != nil {
				if err := sluicesim.WriteCertificates(certs, s.Cluster, len(s.Peers)+1); err != nil {
					panic(err)
				}
			}
			o := sluicesim.RealOptions{ID: s.ID, Dir: s.Dir, Listen: s.Listen, Peers: s.Peers, Partitions: s.Partitions, Copies: s.Copies,
				MinInSync: s.MinInSync, Broken: broken, Fast: fast, Cluster: s.Cluster, Certs: certs, Stats: *stats}
			if s.ID == 1 {
				o.Pprof = *pprof
			}
			return sluicesim.RealCommand(o)
		},
		Dial: func(addrs map[int]string) (sluicereal.Client, error) {
			return sluicesim.DialReal(addrs, certs, name), nil
		},
	}
}

func cluster(t *testing.T, sys sluicereal.System, size sluicereal.Size) *sluicereal.Cluster {
	dir, err := os.MkdirTemp("", "sluicereal")
	if err != nil {
		t.Fatal(err)
	}
	c, err := sluicereal.New(dir, sys, size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		if t.Failed() && *keep {
			t.Log("the files of the brokers are in", dir)
		} else {
			os.RemoveAll(dir)
		}
	})
	if err := c.Ready(20 * time.Second); err != nil {
		for id := 1; id <= size.Brokers; id++ {
			t.Logf("B%d, running: %v, has printed:\n%s", id, c.Running(id), c.Log(id, 1500))
		}
		t.Fatal(err)
	}
	return c
}

// TestReal is short enough for every day: three processes, some load, one kill, and the audit.
func TestReal(t *testing.T) {
	c := cluster(t, system("", *fast), sluicereal.Size{Brokers: 3, Partitions: 4, Copies: 3, MinInSync: 2})
	rep, err := sluicereal.Chaos{Troubles: []string{"kill"}, For: 3 * time.Second, Seed: 1, Print: t.Logf}.Make(c,
		sluicereal.Load{Producers: 8, Rate: 400, Records: 2, Bytes: 100, Readers: 1})
	t.Log(rep)
	if err != nil {
		t.Fatal(err)
	}
}

// TestRealChaos makes one kind of trouble after the other, or with -broken shows what each kind finds.
func TestRealChaos(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	for _, x := range sluicereal.Troubles {
		if *only != "" && x.Name != *only {
			continue
		}
		t.Run(x.Name, func(t *testing.T) {
			t.Parallel()
			c := cluster(t, system(*wrong, *fast), sluicereal.Size{Brokers: *many, Partitions: 4, Copies: *many, MinInSync: (*many + 1) / 2})
			rep, err := sluicereal.Chaos{Troubles: []string{x.Name}, For: time.Duration(*secs) * time.Second, Seed: *seed, Lie: *lie, Print: t.Logf}.Make(c,
				sluicereal.Load{Producers: 8, Rate: 400, Records: 2, Bytes: 100, Readers: 1})
			t.Log(rep)
			if err != nil {
				t.Error(err)
			}
		})
	}
}

func TestRealLoad(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	certs := ""
	if *secure {
		certs = t.TempDir()
	}
	c := cluster(t, secured("", *fast, certs), sluicereal.Size{Brokers: 3, Partitions: *parts, Copies: 3, MinInSync: 2})
	c.Delay(*delay)
	began := time.Now()
	rep := c.Run(sluicereal.Load{Producers: 256, InFlight: *fly, Rate: *rate, Records: 1, Bytes: 1000, Readers: 1, Warm: 5 * time.Second,
		For: time.Duration(*secs) * time.Second}, nil)
	fmt.Println(rep)
	var cpu time.Duration
	for id := 1; id <= 3; id++ {
		cpu += c.CPU(id)
	}
	fmt.Printf("the three brokers need %.2f CPUs together\n", cpu.Seconds()/time.Since(began).Seconds())
	leads := map[int]int{}
	if d, err := c.Describe(1); err == nil {
		for _, p := range d.Partitions {
			leads[p.Leader]++
		}
	}
	fmt.Println("partitions per leader:", leads)
	if *stats {
		for _, l := range strings.Split(c.Log(1, 1500), "\n") {
			if i := strings.Index(l, "STATS"); i >= 0 {
				fmt.Println(l[i:])
			}
		}
	}
}

// TestRealRollback writes in a new format and goes back to the old program, one broker after the other.
func TestRealRollback(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	before, after := system("", ""), system("", "format2")
	c := cluster(t, before, sluicereal.Size{Brokers: 3, Partitions: 4, Copies: 3, MinInSync: 2})
	roll := func(to sluicereal.System) {
		for id := 1; id <= 3; id++ {
			c.Terminate(id)
			c.Use(id, to.Command)
			if err := c.Start(id); err != nil {
				t.Fatal(err)
			}
			time.Sleep(*pause)
		}
	}
	rep := c.Run(sluicereal.Load{Producers: 8, Rate: 400, Records: 2, Bytes: 100, Check: true}, func() {
		time.Sleep(2 * time.Second)
		t.Log("upgrade")
		roll(after)
		time.Sleep(2 * time.Second)
		t.Log("rollback")
	})
	roll(before)
	t.Log(rep)
	records, err := rep.History.Audit(c, 20*time.Second)
	t.Log(records, "records are there")
	if err != nil {
		t.Error(err)
	}
	for id := 1; id <= 3; id++ {
		t.Logf("B%d has printed:\n%s", id, c.Log(id, 600))
	}
}

// TestRealRestart restarts all brokers under load, one after the other, and shows what clients notice.
func TestRealRestart(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	for _, x := range []struct {
		name, fast string
		stop       func(c *sluicereal.Cluster, id int)
		wait       bool
	}{
		{"kill -9, then a pause", "more,journal,raw,binary", (*sluicereal.Cluster).Kill, false},
		{"kill -9, then until all copies are in sync", "more,journal,raw,binary", (*sluicereal.Cluster).Kill, true},
		{"it says goodbye, then a pause", "more,journal,raw,binary,leaves", (*sluicereal.Cluster).Terminate, false},
		{"it says goodbye, then until all copies are in sync", "more,journal,raw,binary,leaves", (*sluicereal.Cluster).Terminate, true},
		{"... and gets its partitions back", "more,journal,raw,binary,leaves,balance", (*sluicereal.Cluster).Terminate, true},
	} {
		if *only != "" && x.name != *only {
			continue
		}
		c := cluster(t, system("", x.fast), sluicereal.Size{Brokers: 3, Partitions: 20, Copies: 3, MinInSync: 2})
		var took time.Duration
		rep := c.Run(sluicereal.Load{Producers: 40, Rate: 1000, Records: 1, Bytes: 1000, Warm: 6 * time.Second, Check: true}, func() {
			began := time.Now()
			for id := 1; id <= 3; id++ {
				x.stop(c, id)
				time.Sleep(*down)
				if err := c.Start(id); err != nil {
					t.Fatal(err)
				}
				if !x.wait {
					time.Sleep(*pause)
				} else if err := c.Ready(20 * time.Second); err != nil {
					t.Error(err)
				}
			}
			took = time.Since(began)
			time.Sleep(4 * time.Second)
		})
		leads := map[int]int{}
		d, _ := c.Describe(1)
		for _, p := range d.Partitions {
			leads[p.Leader]++
		}
		_, err := rep.History.Audit(c, 20*time.Second)
		slow := 0
		for _, l := range rep.Latency {
			if l > 100*time.Millisecond {
				slow++
			}
		}
		fmt.Printf("%-52s took %5.1f s   slower than 100 ms: %4d of %d   slowest %5d ms   leaders %v   audit: %v\n",
			x.name, took.Seconds(), slow, len(rep.Latency), sluicereal.At(rep.Latency, 1).Milliseconds(), leads, err)
		c.Close()
	}
}

// TestRealStrangers lets two clusters share an address: broker 2 of the first one can't start, and
// everybody who looks for it finds broker 2 of the second one.
func TestRealStrangers(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	for _, x := range []struct {
		name  string
		certs [2]string
	}{{"without certificates", [2]string{}}, {"with certificates", [2]string{t.TempDir(), t.TempDir()}}} {
		size := sluicereal.Size{Brokers: 3, Partitions: 4, Copies: 3, MinInSync: 2}
		a, b := cluster(t, secured("", "", x.certs[0]), size), cluster(t, secured("", "", x.certs[1]), size)
		if err := a.Misdirect(2, b); err != nil {
			t.Fatal(err)
		}
		load := sluicereal.Load{Producers: 8, Rate: 400, Records: 2, Bytes: 100, Check: true, For: 6 * time.Second}
		var wg sync.WaitGroup
		var reports [2]sluicereal.Report
		for i, c := range []*sluicereal.Cluster{a, b} {
			wg.Go(func() { reports[i] = c.Run(load, nil) })
		}
		wg.Wait()
		for i, c := range []*sluicereal.Cluster{a, b} {
			_, err := reports[i].History.Audit(c, 5*time.Second)
			fmt.Printf("%s, cluster %d: %d batches confirmed, %d sent again\n", x.name, i+1, reports[i].Confirmed, reports[i].Retries)
			if err != nil {
				all := strings.Split(err.Error(), "\n")
				fmt.Printf("     %d problems. The first one: %s\n", len(all), all[0])
			}
			for id := 1; id <= 3; id++ {
				if l := refusal(c.Log(id, 100_000)); l != "" {
					fmt.Printf("     broker %d says: %s\n", id, l)
				}
			}
		}
	}
}

func refusal(log string) string {
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, "certificate") {
			_, l, _ = strings.Cut(l, " ")
			_, l, _ = strings.Cut(l, " ")
			return l // without the time
		}
	}
	return ""
}

// TestRealStart fills the logs for -secs seconds, kills broker 1, and measures how long it needs until it
// answers, and until its copies are in sync again.
func TestRealStart(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	c := cluster(t, system("", *fast), sluicereal.Size{Brokers: 3, Partitions: *parts, Copies: 3, MinInSync: 2})
	for range 3 {
		c.Run(sluicereal.Load{Producers: 256, InFlight: 5, Records: 1, Bytes: 1000, For: time.Duration(*secs) * time.Second}, nil)
		c.Kill(1)
		time.Sleep(1500 * time.Millisecond) // the others have noticed it
		began := time.Now()
		if err := c.Start(1); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := c.Describe(1); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		answers := time.Since(began)
		if err := c.Ready(60 * time.Second); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("%5.0f MB of records: answers after %4.2f s, everything is in sync after %4.2f s\n", float64(c.Bytes(1))/1e6, answers.Seconds(), time.Since(began).Seconds())
	}
}

// TestRealSlowDisks starts clusters whose disks are all slow, and waits for the first leaders.
func TestRealSlowDisks(t *testing.T) {
	if !*real {
		t.Skip("run it with -real")
	}
	for _, slow := range []time.Duration{0, 20, 50, 100, 150, 200, 300} {
		var took []string
		for range 3 {
			dir := t.TempDir()
			c, err := sluicereal.New(dir, system("", ""), sluicereal.Size{Brokers: 3, Partitions: 4, Copies: 3, MinInSync: 2})
			if err != nil {
				t.Fatal(err)
			}
			for id := 1; id <= 3; id++ {
				c.Kill(id)
				os.RemoveAll(filepath.Join(dir, fmt.Sprint("broker-", id)))
				if slow > 0 {
					c.Disk(id, "slow "+(slow*time.Millisecond).String())
				}
			}
			began := time.Now()
			for id := 1; id <= 3; id++ {
				c.Start(id)
			}
			if err := c.Ready(10 * time.Second); err != nil {
				took = append(took, "never")
			} else {
				took = append(took, fmt.Sprintf("%.1f s", time.Since(began).Seconds()))
			}
			c.Close()
		}
		fmt.Printf("a Sync takes %3d ms longer: ready after %s\n", slow, strings.Join(took, ", "))
	}
}
