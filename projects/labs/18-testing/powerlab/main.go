// Command powerlab switches off the power during every single write of a small store, on a
// simulated disk, and looks at what's left after the restart. Six planted errors, seven
// ways of testing.
//
//	go run ./18-testing/powerlab    # 15 s
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"backend-mastery/labs/18-testing/internal/disk"
	"backend-mastery/labs/18-testing/internal/logkv"
)

const segment = 64

type op struct {
	kind, key, value string
	n                int
}

func (o op) String() string {
	switch o.kind {
	case "put":
		return fmt.Sprintf("Put(%s, %q)", o.key, o.value)
	case "delete":
		return fmt.Sprintf("Delete(%s)", o.key)
	}
	return fmt.Sprintf("Merge(%d)", o.n)
}

func workload(r *rand.Rand, n int) []op {
	ops := make([]op, n)
	for i := range ops {
		key := string(rune('a' + r.IntN(3)))
		switch p := r.IntN(100); {
		case p < 60:
			ops[i] = op{kind: "put", key: key, value: strings.Repeat(string(rune('a'+r.IntN(26))), 1+r.IntN(10))}
		case p < 80:
			ops[i] = op{kind: "delete", key: key}
		default:
			ops[i] = op{kind: "merge", n: 1 + r.IntN(4)}
		}
	}
	return ops
}

// A state is what the store may contain. After a call without an answer, there are two.
type state map[string]string

func (s state) with(o op) state {
	next := state{}
	for k, v := range s {
		next[k] = v
	}
	switch o.kind {
	case "put":
		next[o.key] = o.value
	case "delete":
		delete(next, o.key)
	}
	return next
}

func (s state) equal(o state) bool {
	if len(s) != len(o) {
		return false
	}
	for k, v := range s {
		if w, ok := o[k]; !ok || v != w {
			return false
		}
	}
	return true
}

func do(s *logkv.Store, o op) error {
	switch o.kind {
	case "put":
		return s.Put(o.key, o.value)
	case "delete":
		return s.Delete(o.key)
	}
	return s.Merge(o.n)
}

func content(s *logkv.Store) (state, error) {
	all := state{}
	for _, k := range []string{"a", "b", "c"} {
		v, ok, err := s.Get(k)
		if err != nil {
			return nil, err
		}
		if ok {
			all[k] = v
		}
	}
	return all, nil
}

// life runs the calls until the end or until the power fails. It returns what may be on the
// disk afterwards: everything that was confirmed, with or without the call that wasn't.
func life(fs *disk.Sim, bug logkv.Bug, from state, ops []op) (allowed []state, rest []op, err error) {
	s, err := logkv.Open(fs, segment, bug)
	if errors.Is(err, disk.ErrPower) {
		return []state{from}, ops, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("doesn't start: %w", err)
	}
	got, err := content(s)
	if err != nil {
		return nil, nil, err
	}
	if !got.equal(from) {
		return nil, nil, fmt.Errorf("after the start, it contains %v instead of %v", got, from)
	}
	now := from
	for i, o := range ops {
		next := now.with(o)
		if err := do(s, o); err != nil {
			return []state{now, next}, ops[i+1:], nil // no answer: both are possible
		}
		now = next
	}
	return []state{now}, nil, nil
}

// restart looks at the disk like a new process, and returns which of the states it is.
func restart(fs *disk.Sim, bug logkv.Bug, allowed []state) (state, error) {
	s, err := logkv.Open(fs, segment, bug)
	if err != nil {
		return nil, fmt.Errorf("doesn't start: %w", err)
	}
	got, err := content(s)
	if err != nil {
		return nil, err
	}
	for _, a := range allowed {
		if got.equal(a) {
			return got, nil
		}
	}
	return nil, fmt.Errorf("contains %v, but %v was confirmed", got, allowed[0])
}

// A way of testing gets a workload and says how many runs it needed, and what it found.
type way struct {
	name string
	test func(bug logkv.Bug, ops []op, r *rand.Rand) (runs int, err error)
}

// crash tests one crash, and a second one in the next life if again is set.
func crash(bug logkv.Bug, ops []op, at int, how disk.Survives, again bool, r *rand.Rand) error {
	fs := disk.New()
	fs.PowerOff = at
	allowed, rest, err := life(fs, bug, state{}, ops)
	if err != nil {
		return err
	}
	fs = fs.Restart(how, r)
	if !again {
		_, err := restart(fs, bug, allowed)
		return err
	}
	// The restart itself isn't checked with a copy, but continues to work. The power fails
	// again, sometime.
	fs.PowerOff = 1 + r.IntN(30)
	s, err := logkv.Open(fs, segment, bug)
	if errors.Is(err, disk.ErrPower) {
		_, err := restart(fs.Restart(how, r), bug, allowed)
		return err
	}
	if err != nil {
		return fmt.Errorf("doesn't start: %w", err)
	}
	got, err := content(s)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(allowed, got.equal) {
		return fmt.Errorf("contains %v, but %v was confirmed", got, allowed[0])
	}
	now := got
	allowed = []state{now}
	for _, o := range rest {
		next := now.with(o)
		if err := do(s, o); err != nil {
			allowed = []state{now, next}
			break
		}
		now, allowed = next, []state{next}
	}
	_, err = restart(fs.Restart(how, r), bug, allowed)
	return err
}

// writes counts the calls of the disk during a workload without a crash.
func writes(bug logkv.Bug, ops []op) int {
	fs := disk.New()
	life(fs, bug, state{}, ops)
	return fs.Ops
}

func everywhere(how disk.Survives, times int, again bool) func(logkv.Bug, []op, *rand.Rand) (int, error) {
	return func(bug logkv.Bug, ops []op, r *rand.Rand) (int, error) {
		runs := 0
		for at := 1; at <= writes(bug, ops); at++ {
			for range times {
				runs++
				if err := crash(bug, ops, at, how, again, r); err != nil {
					return runs, err
				}
			}
		}
		return runs, nil
	}
}

var ways = []way{
	{"no crash, only restart", func(bug logkv.Bug, ops []op, r *rand.Rand) (int, error) {
		fs := disk.New()
		allowed, _, err := life(fs, bug, state{}, ops)
		if err == nil {
			_, err = restart(fs.Restart(disk.Everything, r), bug, allowed)
		}
		return 1, err
	}},
	{"kill the process, everywhere", everywhere(disk.Everything, 1, false)},
	{"power off once, at random", func(bug logkv.Bug, ops []op, r *rand.Rand) (int, error) {
		return 1, crash(bug, ops, 1+r.IntN(writes(bug, ops)), disk.Something, false, r)
	}},
	{"power off everywhere, unsynced is gone", everywhere(disk.Nothing, 1, false)},
	{"power off everywhere, a part survives", everywhere(disk.Something, 5, false)},
	{"the same, and again after the restart", everywhere(disk.Something, 5, true)},
	{"a sync fails, everywhere, then power off", func(bug logkv.Bug, ops []op, r *rand.Rand) (int, error) {
		runs := 0
		for at := 1; at <= writes(bug, ops); at++ {
			runs++
			fs := disk.New()
			fs.FailSync = at
			allowed, _, err := life(fs, bug, state{}, ops)
			if err == nil {
				_, err = restart(fs.Restart(disk.Nothing, r), bug, allowed)
			}
			if err != nil {
				return runs, err
			}
		}
		return runs, nil
	}},
}

var bugs = []logkv.Bug{logkv.NoSync, logkv.NoDirSync, logkv.RenameFirst, logkv.MergeForgets, logkv.TailStays, logkv.SyncAgain, logkv.None}

const (
	workloads = 200 // sequences per way and error
	length    = 30
)

func main() {
	fmt.Printf("%d workloads of %d calls each. In how many of them is the error found?\n\n%-42s", workloads, length, "")
	for _, b := range bugs {
		fmt.Printf("%14s", b)
	}
	fmt.Printf("%10s\n", "runs")
	examples := map[logkv.Bug]string{}
	for _, w := range ways {
		fmt.Printf("%-42s", w.name)
		total := 0
		start := time.Now()
		for _, b := range bugs {
			runs, errs := make([]int, workloads), make([]error, workloads)
			var wg sync.WaitGroup
			for part := range runtime.GOMAXPROCS(0) {
				wg.Go(func() {
					for i := part; i < workloads; i += runtime.GOMAXPROCS(0) {
						r := rand.New(rand.NewPCG(uint64(i), 8))
						runs[i], errs[i] = w.test(b, workload(r, length), r)
					}
				})
			}
			wg.Wait()
			found := 0
			for i, err := range errs {
				if b == logkv.None {
					total += runs[i]
				}
				if err != nil {
					found++
					if examples[b] == "" {
						examples[b] = w.name + ": " + err.Error()
					}
				}
			}
			fmt.Printf("%13.0f%%", 100*float64(found)/workloads)
		}
		fmt.Printf("%10d   %.1f s\n", total, time.Since(start).Seconds())
	}
	fmt.Println("\nThe first message for each error")
	for _, b := range bugs {
		if examples[b] != "" {
			fmt.Printf("  %-14s%s\n", b, examples[b])
		}
	}
	smallest()
}

// smallest prints the shortest workload that shows that deletions are forgotten too early.
func smallest() {
	fmt.Println("\nMergeForgets, the shortest sequence")
	for n := 3; n < 12; n++ {
		for seed := range uint64(20_000) {
			r := rand.New(rand.NewPCG(seed, 9))
			ops := workload(r, n)
			for at := 1; at <= writes(logkv.MergeForgets, ops); at++ {
				if err := crash(logkv.MergeForgets, ops, at, disk.Nothing, false, r); err != nil {
					fs := disk.New()
					life(fs, logkv.MergeForgets, state{}, ops)
					for _, o := range ops {
						fmt.Println("   ", o)
					}
					fmt.Printf("    power off during write %d of %d → %v\n", at, fs.Ops, err)
					return
				}
			}
		}
	}
}
