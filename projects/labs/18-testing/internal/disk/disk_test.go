package disk

import (
	"errors"
	"math/rand/v2"
	"testing"
)

func write(t *testing.T, fs FS, name, text string, sync bool) {
	t.Helper()
	f, err := fs.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Append([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if sync {
		if err := f.Sync(); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, fs FS, name string) string {
	t.Helper()
	names, err := fs.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == name {
			f, err := fs.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			p := make([]byte, f.Size())
			f.ReadAt(p, 0)
			return string(p)
		}
	}
	return "(no file)"
}

// What a power failure may take, and what it may not.
func TestRestart(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	s := New()
	write(t, s, "a", "safe", true)
	if err := s.SyncDir(); err != nil {
		t.Fatal(err)
	}
	write(t, s, "a", "+lost", false)
	write(t, s, "b", "content without a name", true) // no SyncDir
	for how, want := range map[Survives][2]string{
		Everything: {"safe+lost", "content without a name"},
		Nothing:    {"safe", "(no file)"},
	} {
		after := s.Restart(how, r)
		if a, b := read(t, after, "a"), read(t, after, "b"); a != want[0] || b != want[1] {
			t.Errorf("%v: a = %q, b = %q, want %q", how, a, b, want)
		}
	}
	seen := map[string]bool{}
	for range 500 {
		got := read(t, s.Restart(Something, r), "a")
		if len(got) < 4 || got[:4] != "safe" {
			t.Fatalf("synced content is gone: %q", got)
		}
		seen[got] = true
	}
	if len(seen) < 3 {
		t.Errorf("a part survives, but always the same: %v", seen)
	}
}

func TestPowerOff(t *testing.T) {
	s := New()
	s.PowerOff = 2
	f, err := s.Open("a")
	if err != nil {
		t.Fatal(err)
	}
	f.Append([]byte("x"))
	if err := f.Append([]byte("y")); !errors.Is(err, ErrPower) {
		t.Errorf("after the power failure: %v", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrPower) {
		t.Errorf("List after the power failure: %v", err)
	}
}

func TestFailSync(t *testing.T) {
	s := New()
	s.FailSync = 1
	f, _ := s.Open("a")
	s.SyncDir()
	f.Append([]byte("x"))
	if err := f.Sync(); !errors.Is(err, ErrSync) {
		t.Fatalf("the first sync: %v", err)
	}
	// Like Linux: the second one reports success, and the bytes are gone nevertheless.
	if err := f.Sync(); err != nil {
		t.Fatalf("the second sync: %v", err)
	}
	if got := read(t, s.Restart(Nothing, rand.New(rand.NewPCG(1, 1))), "a"); got != "" {
		t.Errorf("after the restart: %q", got)
	}
}
