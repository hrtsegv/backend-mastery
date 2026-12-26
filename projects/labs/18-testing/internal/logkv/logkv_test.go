package logkv

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"backend-mastery/labs/18-testing/internal/disk"
)

// compare runs random calls against a map. The full version, with all errors, is proplab.
func compare(bug Bug, seed uint64, n int) error {
	r := rand.New(rand.NewPCG(seed, 0))
	fs := disk.New()
	s, err := Open(fs, 64, bug)
	if err != nil {
		return err
	}
	model := map[string]string{}
	for i := range n {
		key := string(rune('a' + r.IntN(3)))
		switch r.IntN(10) {
		case 0:
			err = s.Merge(1 + r.IntN(4))
		case 1:
			s, err = Open(fs, 64, bug)
		case 2, 3:
			err = s.Delete(key)
			delete(model, key)
		default:
			v := fmt.Sprint(i)
			if r.IntN(5) == 0 {
				v = ""
			}
			err = s.Put(key, v)
			model[key] = v
		}
		if err != nil {
			return err
		}
		for _, k := range []string{"a", "b", "c"} {
			got, ok, err := s.Get(k)
			want, exists := model[k]
			if err != nil || ok != exists || got != want {
				return fmt.Errorf("step %d: Get(%s) = %q, %v, %v, want %q, %v", i, k, got, ok, err, want, exists)
			}
		}
	}
	return nil
}

func TestAgainstMap(t *testing.T) {
	for seed := range uint64(200) {
		if err := compare(None, seed, 200); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	for _, bug := range []Bug{WrongPlace, EmptyIsGone, MergeStale, MergeRevives, TenBeforeTwo} {
		found := false
		for seed := range uint64(200) {
			if compare(bug, seed, 200) != nil {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%v isn't found any more", bug)
		}
	}
}
