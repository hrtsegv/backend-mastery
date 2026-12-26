package main

import (
	"flag"
	"testing"

	"backend-mastery/labs/18-testing/internal/disk"
	"backend-mastery/labs/18-testing/internal/logkv"

	"pgregory.net/rapid"
)

var bugName = flag.String("bug", "none", "a planted error, such as MergeRevives")

// machine is the store together with its model. Rapid calls the methods in a random order.
type machine struct {
	bug   logkv.Bug
	fs    *disk.Sim
	store *logkv.Store
	model map[string]string
}

var (
	keys   = rapid.SampledFrom([]string{"a", "b", "c"}) // few, so that they meet again
	values = rapid.StringMatching(`[a-z]{0,11}`)
)

func (m *machine) Put(t *rapid.T) {
	k, v := keys.Draw(t, "key"), values.Draw(t, "value")
	if err := m.store.Put(k, v); err != nil {
		t.Fatal(err)
	}
	m.model[k] = v
}

func (m *machine) Delete(t *rapid.T) {
	k := keys.Draw(t, "key")
	if err := m.store.Delete(k); err != nil {
		t.Fatal(err)
	}
	delete(m.model, k)
}

func (m *machine) Merge(t *rapid.T) {
	if err := m.store.Merge(rapid.IntRange(1, 4).Draw(t, "files")); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) Reopen(t *rapid.T) {
	s, err := logkv.Open(m.fs, segment, m.bug)
	if err != nil {
		t.Fatal(err)
	}
	m.store = s
}

// Check runs after every call.
func (m *machine) Check(t *rapid.T) {
	for _, k := range []string{"a", "b", "c"} {
		got, ok, err := m.store.Get(k)
		if want, exists := m.model[k]; err != nil || ok != exists || got != want {
			t.Fatalf("%s: store %q, %v, %v. Map %q, %v", k, got, ok, err, want, exists)
		}
	}
}

func TestStoreLikeAMap(t *testing.T) {
	bug := logkv.None
	for b, name := range logkv.Names {
		if name == *bugName {
			bug = b
		}
	}
	rapid.Check(t, func(t *rapid.T) {
		m := &machine{bug: bug, fs: disk.New(), model: map[string]string{}}
		m.Reopen(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}
