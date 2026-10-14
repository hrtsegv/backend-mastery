package main

import "testing"

func TestReaderPinsOldGenerationAcrossPublication(t *testing.T) {
	e := newEngine()
	old := e.acquire()
	done := make(chan struct{})
	go func() {
		e.publish("new")
		close(done)
	}()
	<-done // force publication before testing reclamation, without sleeping
	if old.value != "old" || e.reclaim() != 0 {
		t.Fatal("old reader lost its immutable generation")
	}
	newer := e.acquire()
	if newer.value != "new" || newer.id != 2 {
		t.Fatal("new reader did not see publication")
	}
	e.release(old)
	if e.reclaim() != 1 {
		t.Fatal("retired generation was not reclaimed after release")
	}
	e.release(newer)
	if e.reclaim() != 0 {
		t.Fatal("current generation must not be reclaimed")
	}
}
