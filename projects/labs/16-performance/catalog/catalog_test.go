// Package catalog holds pairs of benchmarks for the optimizations of Chapter 11: the usual code,
// the "faster" code, and, where there is one, the case in which the trick doesn't help.
//
//	go test ./16-performance/catalog -run '^$' -bench . -benchmem -benchtime 100ms
package catalog

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	sinkInt    int
	sinkString string
	sinkInts   []int
	sinkBool   bool
	sinkAny    any
	sinkTime   time.Time

	thousand = make([]int, 1000)
	words    = strings.Fields(strings.Repeat("alpha beta gamma delta ", 25)) // 100 words
	text     = strings.Join(words, ",")
	first    = "customer"
	second   = "42"
)

func init() {
	for i := range thousand {
		thousand[i] = i * 7919 % 1000
	}
}

// ---- 1. The size is known

func BenchmarkSliceGrow(b *testing.B) {
	for b.Loop() {
		var out []int
		for _, v := range thousand {
			out = append(out, v)
		}
		sinkInts = out
	}
}

func BenchmarkSliceSized(b *testing.B) {
	for b.Loop() {
		out := make([]int, 0, len(thousand))
		for _, v := range thousand {
			out = append(out, v)
		}
		sinkInts = out
	}
}

func BenchmarkMapGrow(b *testing.B) {
	for b.Loop() {
		m := map[int]int{}
		for i, v := range thousand {
			m[v] = i
		}
		sinkInt = len(m)
	}
}

func BenchmarkMapSized(b *testing.B) {
	for b.Loop() {
		m := make(map[int]int, len(thousand))
		for i, v := range thousand {
			m[v] = i
		}
		sinkInt = len(m)
	}
}

// ---- 2. Strings

func BenchmarkJoin100Plus(b *testing.B) {
	for b.Loop() {
		s := ""
		for _, w := range words {
			s += w
		}
		sinkString = s
	}
}

func BenchmarkJoin100Builder(b *testing.B) {
	for b.Loop() {
		var sb strings.Builder
		for _, w := range words {
			sb.WriteString(w)
		}
		sinkString = sb.String()
	}
}

func BenchmarkJoin3Plus(b *testing.B) {
	for b.Loop() {
		sinkString = first + ":" + second
	}
}

func BenchmarkJoin3Builder(b *testing.B) {
	for b.Loop() {
		var sb strings.Builder
		sb.WriteString(first)
		sb.WriteString(":")
		sb.WriteString(second)
		sinkString = sb.String()
	}
}

func BenchmarkJoin3Sprintf(b *testing.B) {
	for b.Loop() {
		sinkString = fmt.Sprintf("%s:%s", first, second)
	}
}

func BenchmarkNumberSprint(b *testing.B) {
	n := 1_234_567
	for b.Loop() {
		n++
		sinkString = fmt.Sprintf("%d", n)
	}
}

func BenchmarkNumberItoa(b *testing.B) {
	n := 1_234_567
	for b.Loop() {
		n++
		sinkString = strconv.Itoa(n)
	}
}

func BenchmarkSplit(b *testing.B) {
	for b.Loop() {
		n := 0
		for _, w := range strings.Split(text, ",") {
			n += len(w)
		}
		sinkInt = n
	}
}

func BenchmarkSplitSeq(b *testing.B) {
	for b.Loop() {
		n := 0
		for w := range strings.SplitSeq(text, ",") {
			n += len(w)
		}
		sinkInt = n
	}
}

// The compiler already avoids the copy when a []byte is only used to look something up.
func BenchmarkLookupBytes(b *testing.B) {
	m := map[string]int{"customer:42": 1}
	key := []byte("customer:42")
	for b.Loop() {
		sinkInt = m[string(key)]
	}
}

func BenchmarkLookupString(b *testing.B) {
	m := map[string]int{"customer:42": 1}
	key := "customer:42"
	for b.Loop() {
		sinkInt = m[key]
	}
}

// ---- 3. Do it once

const pattern = `^/orders/[0-9]+$`

var compiled = regexp.MustCompile(pattern)

func BenchmarkRegexpCompileEachTime(b *testing.B) {
	for b.Loop() {
		sinkBool = regexp.MustCompile(pattern).MatchString("/orders/12345")
	}
}

func BenchmarkRegexpCompiled(b *testing.B) {
	for b.Loop() {
		sinkBool = compiled.MatchString("/orders/12345")
	}
}

func BenchmarkRegexpByHand(b *testing.B) {
	path := "/orders/12345"
	for b.Loop() {
		id, ok := strings.CutPrefix(path, "/orders/")
		ok = ok && id != ""
		for i := 0; ok && i < len(id); i++ {
			ok = id[i] >= '0' && id[i] <= '9'
		}
		sinkBool = ok
	}
}

func BenchmarkNow1000Times(b *testing.B) {
	for b.Loop() {
		for range thousand {
			sinkTime = time.Now()
		}
	}
}

func BenchmarkNowOnce(b *testing.B) {
	for b.Loop() {
		now := time.Now()
		for range thousand {
			sinkTime = now
		}
	}
}

// ---- 4. Which structure?

func find(b *testing.B, n int, m bool) {
	keys, set := make([]string, n), map[string]int{}
	for i := range keys {
		keys[i] = "header-" + strconv.Itoa(i)
		set[keys[i]] = i
	}
	i := 0
	for b.Loop() {
		k := keys[i%n]
		i++
		if m {
			sinkInt = set[k]
		} else {
			sinkInt = slices.Index(keys, k)
		}
	}
}

func BenchmarkFind5InSlice(b *testing.B)   { find(b, 5, false) }
func BenchmarkFind5InMap(b *testing.B)     { find(b, 5, true) }
func BenchmarkFind20InSlice(b *testing.B)  { find(b, 20, false) }
func BenchmarkFind20InMap(b *testing.B)    { find(b, 20, true) }
func BenchmarkFind500InSlice(b *testing.B) { find(b, 500, false) }
func BenchmarkFind500InMap(b *testing.B)   { find(b, 500, true) }

func BenchmarkSortSlice(b *testing.B) {
	v := make([]int, len(thousand))
	for b.Loop() {
		copy(v, thousand)
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	}
}

func BenchmarkSlicesSort(b *testing.B) {
	v := make([]int, len(thousand))
	for b.Loop() {
		copy(v, thousand)
		slices.Sort(v)
	}
}

// ---- 5. Copies and pointers

type small struct{ a, b, c int }
type large struct{ v [64]int } // 512 bytes

//go:noinline
func smallValue(s small) int { return s.a + s.c }

//go:noinline
func smallPointer(s *small) int { return s.a + s.c }

//go:noinline
func largeValue(l large) int { return l.v[0] + l.v[63] }

//go:noinline
func largePointer(l *large) int { return l.v[0] + l.v[63] }

func BenchmarkPassSmallValue(b *testing.B) {
	s := small{1, 2, 3}
	for b.Loop() {
		sinkInt = smallValue(s)
	}
}

func BenchmarkPassSmallPointer(b *testing.B) {
	s := small{1, 2, 3}
	for b.Loop() {
		sinkInt = smallPointer(&s)
	}
}

func BenchmarkPassLargeValue(b *testing.B) {
	var l large
	for b.Loop() {
		sinkInt = largeValue(l)
	}
}

func BenchmarkPassLargePointer(b *testing.B) {
	var l large
	for b.Loop() {
		sinkInt = largePointer(&l)
	}
}

//go:noinline
func newSmall(i int) small { return small{i, i, i} }

//go:noinline
func newSmallPointer(i int) *small { return &small{i, i, i} }

func BenchmarkReturnSmallValue(b *testing.B) {
	for b.Loop() {
		s := newSmall(3)
		sinkInt = s.a
	}
}

func BenchmarkReturnSmallPointer(b *testing.B) {
	for b.Loop() {
		s := newSmallPointer(3)
		sinkInt = s.a
	}
}

func BenchmarkRangeLargeCopies(b *testing.B) {
	list := make([]large, 100)
	for b.Loop() {
		n := 0
		for _, l := range list {
			n += l.v[0]
		}
		sinkInt = n
	}
}

func BenchmarkRangeLargeIndex(b *testing.B) {
	list := make([]large, 100)
	for b.Loop() {
		n := 0
		for i := range list {
			n += list[i].v[0]
		}
		sinkInt = n
	}
}

// ---- 6. Old rumours

var (
	mu      sync.Mutex
	counter int
)

func BenchmarkUnlockDeferred(b *testing.B) {
	f := func() {
		mu.Lock()
		defer mu.Unlock()
		counter++
	}
	for b.Loop() {
		f()
	}
}

func BenchmarkUnlockDirect(b *testing.B) {
	f := func() {
		mu.Lock()
		counter++
		mu.Unlock()
	}
	for b.Loop() {
		f()
	}
}

var pool = sync.Pool{New: func() any { return new(small) }}

func BenchmarkSmallObjectPool(b *testing.B) {
	for b.Loop() {
		s := pool.Get().(*small)
		s.a, s.b, s.c = 1, 2, 3
		sinkAny = s
		pool.Put(s)
	}
}

func BenchmarkSmallObjectNew(b *testing.B) {
	for b.Loop() {
		s := new(small)
		s.a, s.b, s.c = 1, 2, 3
		sinkAny = s
	}
}

//go:noinline
func dot(a, b []int) (sum int) {
	for i := range a {
		sum += a[i] * b[i]
	}
	return
}

//go:noinline
func dotHint(a, b []int) (sum int) {
	b = b[:len(a)] // now the compiler knows that b[i] exists
	for i := range a {
		sum += a[i] * b[i]
	}
	return
}

func BenchmarkBoundsChecked(b *testing.B) {
	for b.Loop() {
		sinkInt = dot(thousand, thousand)
	}
}

func BenchmarkBoundsHint(b *testing.B) {
	for b.Loop() {
		sinkInt = dotHint(thousand, thousand)
	}
}
