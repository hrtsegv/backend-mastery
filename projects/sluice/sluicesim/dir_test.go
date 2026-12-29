package sluicesim

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestDir runs one reference broker on a real directory, as a program would, and starts it again.
func TestDir(t *testing.T) {
	dir := t.TempDir()
	start := func() (Broker, func(q Question) (Reply, error)) {
		fs, err := Dir(dir)
		if err != nil {
			t.Fatal(err)
		}
		b, err := reference(broken{})(Config{ID: 1, Brokers: []int{1}, Disk: fs, Rand: rand.New(rand.NewPCG(1, 1)),
			Partitions: 2, Copies: 1, MinInSync: 1, SegmentBytes: 500, SessionTicks: 100, LagTicks: 80, KeepProducers: 2000,
			Log: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		id := uint64(0)
		return b, func(q Question) (Reply, error) {
			id++
			b.Ask(id, q)
			for range 300 {
				out := b.Output()
				if out.Stop != nil {
					t.Fatal(out.Stop)
				}
				for _, a := range out.Answers {
					if a.ID == id {
						return a.Reply, a.Err
					}
				}
				b.Tick()
			}
			t.Fatalf("no answer to %+v", q)
			return nil, nil
		}
	}
	b, ask := start()
	for range 100 { // until it leads
		b.Tick()
		b.Output()
	}
	const n = 40
	for i := range n {
		r, err := ask(Produce{Partition: 1, Producer: 7, First: uint64(i), Records: [][]byte{fmt.Appendf(nil, "record %d", i)}})
		if err != nil || r.(Appended).Offset != int64(i) {
			t.Fatalf("record %d: %v, %v", i, r, err)
		}
	}
	b, ask = start()
	for range 100 {
		b.Tick()
		b.Output()
	}
	if r, err := ask(Produce{Partition: 1, Producer: 7, First: n - 1, Records: [][]byte{fmt.Appendf(nil, "record %d", n-1)}}); err != nil || r.(Appended).Offset != n-1 {
		t.Fatalf("a repetition after the start: %v, %v", r, err)
	}
	r, err := ask(Fetch{Partition: 1, Offset: 0, Max: 100})
	if err != nil {
		t.Fatal(err)
	}
	f := r.(Fetched)
	if len(f.Records) == 0 || f.High != n || string(f.Records[0]) != "record 0" {
		t.Fatalf("%d records, high %d", len(f.Records), f.High)
	}
}
