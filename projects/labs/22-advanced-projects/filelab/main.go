// filelab asks what a confirmation costs when a broker has many partitions, and so many files. 256
// producers send one batch of 1 KB each and wait until it's on the disk.
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const producers = 256

type request struct {
	partition int
	done      chan struct{}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

var payload = make([]byte, 1024)

// broker returns a function that writes a batch and comes back when it's on the disk.
type broker struct {
	name string
	run  func(files []*os.File, journal *os.File, in <-chan request, stop <-chan struct{})
}

// take waits for one request and then takes everything else that's already there.
func take(in <-chan request, stop <-chan struct{}) []request {
	var got []request
	select {
	case r := <-in:
		got = append(got, r)
	case <-stop:
		return nil
	}
	for {
		select {
		case r := <-in:
			got = append(got, r)
		default:
			return got
		}
	}
}

func write(files []*os.File, got []request) (dirty []*os.File) {
	seen := map[int]bool{}
	for _, r := range got {
		_, err := files[r.partition].Write(payload)
		must(err)
		if !seen[r.partition] {
			seen[r.partition] = true
			dirty = append(dirty, files[r.partition])
		}
	}
	return dirty
}

func answer(got []request) {
	for _, r := range got {
		r.done <- struct{}{}
	}
}

var brokers = []broker{
	{"a Sync for every batch, per partition", func(files []*os.File, _ *os.File, in <-chan request, stop <-chan struct{}) {
		locks := make([]sync.Mutex, len(files))
		var wg sync.WaitGroup
		for range producers {
			wg.Go(func() {
				for {
					select {
					case r := <-in:
						locks[r.partition].Lock()
						_, err := files[r.partition].Write(payload)
						must(err)
						must(files[r.partition].Sync())
						locks[r.partition].Unlock()
						r.done <- struct{}{}
					case <-stop:
						return
					}
				}
			})
		}
		wg.Wait()
	}},
	{"one loop, one file after the other", func(files []*os.File, _ *os.File, in <-chan request, stop <-chan struct{}) {
		for got := take(in, stop); got != nil; got = take(in, stop) {
			for _, f := range write(files, got) {
				must(f.Sync())
			}
			answer(got)
		}
	}},
	{"one loop, all files at the same time", func(files []*os.File, _ *os.File, in <-chan request, stop <-chan struct{}) {
		for got := take(in, stop); got != nil; got = take(in, stop) {
			var wg sync.WaitGroup
			for _, f := range write(files, got) {
				wg.Go(func() { must(f.Sync()) })
			}
			wg.Wait()
			answer(got)
		}
	}},
	{"one loop, one journal for all", func(files []*os.File, journal *os.File, in <-chan request, stop <-chan struct{}) {
		var p []byte
		for got := take(in, stop); got != nil; got = take(in, stop) {
			p = p[:0]
			for range got {
				p = append(p, payload...)
			}
			_, err := journal.Write(p)
			must(err)
			write(files, got) // these get to the disk later
			must(journal.Sync())
			answer(got)
		}
	}},
}

type result struct {
	perSecond float64
	p50, p99  time.Duration
}

func measure(dir string, b broker, partitions int, d time.Duration) result {
	dir, err := os.MkdirTemp(dir, "filelab")
	must(err)
	defer os.RemoveAll(dir)
	open := func(name string) *os.File {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		must(err)
		return f
	}
	var files []*os.File
	for p := range partitions {
		files = append(files, open(fmt.Sprint(p)))
	}
	journal := open("journal")
	in, stop := make(chan request, producers), make(chan struct{})
	var broker, clients sync.WaitGroup
	broker.Go(func() { b.run(files, journal, in, stop) })
	var mu sync.Mutex
	var all []time.Duration
	warm := time.Now().Add(d / 4)
	end := warm.Add(d)
	for i := range producers {
		clients.Go(func() {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			done := make(chan struct{}, 1)
			var mine []time.Duration
			for {
				t := time.Now()
				if t.After(end) {
					break
				}
				in <- request{r.IntN(partitions), done}
				<-done
				if t.After(warm) {
					mine = append(mine, time.Since(t))
				}
			}
			mu.Lock()
			all = append(all, mine...)
			mu.Unlock()
		})
	}
	clients.Wait()
	close(stop)
	broker.Wait()
	for _, f := range append(files, journal) {
		must(f.Close())
	}
	slices.Sort(all)
	return result{float64(len(all)) / d.Seconds(), all[len(all)/2], all[len(all)*99/100]}
}

func main() {
	dir := flag.String("dir", "", "where the files are. It has to be a real disk, not a tmpfs")
	flag.Parse()
	partitions := []int{1, 10, 100, 1000}
	measure(*dir, brokers[3], 1, 6*time.Second) // the processor and the disk wake up
	const rounds = 3
	got := map[[2]int][]result{}
	for range rounds {
		for pi, p := range partitions {
			for bi, b := range brokers {
				got[[2]int{bi, pi}] = append(got[[2]int{bi, pi}], measure(*dir, b, p, 600*time.Millisecond))
			}
		}
	}
	fmt.Printf("%d producers, 1 KB per batch, each waits until its batch is on the disk. Median of %d rounds\n\n", producers, rounds)
	fmt.Printf("%-40s", "confirmed batches per second, partitions:")
	for _, p := range partitions {
		fmt.Printf("%10d", p)
	}
	fmt.Println()
	table := func(cell func(result) string) {
		for bi, b := range brokers {
			fmt.Printf("%-40s", b.name)
			for pi := range partitions {
				rs := got[[2]int{bi, pi}]
				slices.SortFunc(rs, func(a, b result) int { return int(a.perSecond - b.perSecond) })
				fmt.Printf("%10s", cell(rs[rounds/2]))
			}
			fmt.Println()
		}
	}
	table(func(r result) string { return fmt.Sprintf("%.0f", r.perSecond) })
	fmt.Println("\np99 in ms")
	table(func(r result) string { return fmt.Sprintf("%.1f", float64(r.p99.Microseconds())/1000) })
}
