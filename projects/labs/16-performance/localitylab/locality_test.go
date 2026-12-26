// Package localitylab measures the same calculation on differently arranged memory. All the
// benchmarks add up or count numbers of a million orders. What differs is where they are.
//
//	go test ./16-performance/localitylab -run '^$' -bench . -benchtime 300ms
//	GOEXPERIMENT=simd go test ./16-performance/localitylab -run '^$' -bench Sum
package localitylab

import (
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
)

const n = 1 << 20

// Order has 128 bytes, two cache lines.
type Order struct {
	ID     int64
	Amount int32
	Status uint8
	Name   string
	Street string
	City   string
	Note   string
	rest   [6]int64
}

var (
	rows     = make([]Order, n) // one after the other
	inOrder  = make([]*Order, n)
	shuffled = make([]*Order, n)
	amounts  = make([]int32, n) // a column
	sorted   = make([]int32, n)
	byID     = make(map[int64]int32, n)
	probes   = make([]int64, 4096)
	head     *item

	sink int64
)

// An item is as large as an Order, so that the list and the shuffled pointers jump through equally
// much memory. The only difference is who knows the next address, and when.
type item struct {
	next   *item
	amount int32
	_      [116]byte
}

func init() {
	r := rand.New(rand.NewPCG(16, 7))
	for i := range rows {
		o := &rows[i]
		o.ID, o.Amount = int64(i), int32(r.IntN(1000))
		inOrder[i], shuffled[i], amounts[i], byID[o.ID] = o, o, o.Amount, o.Amount
	}
	r.Shuffle(n, func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	copy(sorted, amounts)
	slices.Sort(sorted)
	items := make([]item, n)
	for _, i := range r.Perm(n) {
		items[i] = item{next: head, amount: amounts[i]}
		head = &items[i]
	}
	for i := range probes {
		probes[i] = int64(r.IntN(n))
	}
}

// ---- Where is the number?

func BenchmarkSumColumn(b *testing.B) {
	for b.Loop() {
		sum := int64(0)
		for _, a := range amounts {
			sum += int64(a)
		}
		sink = sum
	}
}

func BenchmarkSumRows(b *testing.B) {
	for b.Loop() {
		sum := int64(0)
		for i := range rows {
			sum += int64(rows[i].Amount)
		}
		sink = sum
	}
}

func sumPointers(b *testing.B, list []*Order) {
	for b.Loop() {
		sum := int64(0)
		for _, o := range list {
			sum += int64(o.Amount)
		}
		sink = sum
	}
}

func BenchmarkSumPointersInOrder(b *testing.B)  { sumPointers(b, inOrder) }
func BenchmarkSumPointersShuffled(b *testing.B) { sumPointers(b, shuffled) }

// In a list, the address of the next item is known only when the present one has arrived.
func BenchmarkSumLinkedList(b *testing.B) {
	for b.Loop() {
		sum := int64(0)
		for it := head; it != nil; it = it.next {
			sum += int64(it.amount)
		}
		sink = sum
	}
}

// ---- Can the processor guess what comes next?

//go:noinline
func countBranch(list []int32) (count int64, sum int64) {
	for _, a := range list {
		if a >= 500 {
			count++
			sum += int64(a) * 3
		}
	}
	return
}

func BenchmarkFilterRandom(b *testing.B) {
	for b.Loop() {
		_, sink = countBranch(amounts)
	}
}

func BenchmarkFilterSorted(b *testing.B) {
	for b.Loop() {
		_, sink = countBranch(sorted)
	}
}

// Without an if, there is nothing to guess.
//
//go:noinline
func countNoBranch(list []int32) (count int64, sum int64) {
	for _, a := range list {
		keep := int64(^((a - 500) >> 31)) // all ones if a >= 500, otherwise 0
		count -= keep
		sum += int64(a) * 3 & keep
	}
	return
}

func BenchmarkFilterRandomNoBranch(b *testing.B) {
	for b.Loop() {
		_, sink = countNoBranch(amounts)
	}
}

// ---- Do more cores help?

func parallel(b *testing.B, workers int, part func(from, to int) int64) {
	for b.Loop() {
		var wg sync.WaitGroup
		sums := make([]int64, workers)
		for w := range workers {
			wg.Go(func() { sums[w] = part(w*n/workers, (w+1)*n/workers) })
		}
		wg.Wait()
		sink = sums[0]
	}
}

func rowsPart(from, to int) int64 {
	sum := int64(0)
	for i := from; i < to; i++ {
		sum += int64(rows[i].Amount)
	}
	return sum
}

func BenchmarkCoresRows1(b *testing.B) { parallel(b, 1, rowsPart) }
func BenchmarkCoresRows2(b *testing.B) { parallel(b, 2, rowsPart) }
func BenchmarkCoresRows4(b *testing.B) { parallel(b, 4, rowsPart) }
func BenchmarkCoresRows8(b *testing.B) { parallel(b, 8, rowsPart) }

func columnPart(from, to int) int64 {
	sum := int64(0)
	for range 16 { // so that there is about as much to do as with the rows
		for _, a := range amounts[from:to] {
			sum += int64(a)
		}
	}
	return sum
}

func BenchmarkCoresColumn1(b *testing.B) { parallel(b, 1, columnPart) }
func BenchmarkCoresColumn2(b *testing.B) { parallel(b, 2, columnPart) }
func BenchmarkCoresColumn4(b *testing.B) { parallel(b, 4, columnPart) }
func BenchmarkCoresColumn8(b *testing.B) { parallel(b, 8, columnPart) }

// ---- Find 4,096 orders by their ID

func BenchmarkFindMap(b *testing.B) {
	for b.Loop() {
		sum := int64(0)
		for _, id := range probes {
			sum += int64(byID[id])
		}
		sink = sum
	}
}

func BenchmarkFindBinarySearch(b *testing.B) {
	for b.Loop() {
		sum := int64(0)
		for _, id := range probes {
			i, _ := slices.BinarySearchFunc(rows, id, func(o Order, id int64) int { return int(o.ID - id) })
			sum += int64(rows[i].Amount)
		}
		sink = sum
	}
}

func BenchmarkFindIndex(b *testing.B) { // the ID is the position
	for b.Loop() {
		sum := int64(0)
		for _, id := range probes {
			sum += int64(rows[id].Amount)
		}
		sink = sum
	}
}
