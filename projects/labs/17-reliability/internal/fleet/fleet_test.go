package fleet

import (
	"reflect"
	"testing"
)

// Ten instances with 8 workers and 50 ms per request can do 1,600 requests/s.
func plain(load float64) Config {
	return Config{Load: func(float64) float64 { return load }, Start: 10, Workers: 8, Own: .05, Timeout: 1, Attempts: 1,
		Every: 5, Wait: 1, Fails: 2, Passes: 1}
}

func TestLittleLoadIsAnswered(t *testing.T) {
	if g := Run(plain(800), 120, 1).Good(20, 120); g < 99.5 {
		t.Errorf("half of the capacity: %.1f%% answered, want all", g)
	}
}

// With a short queue, twice the possible load must leave about half of the users with an answer.
func TestOverloadWithShortQueue(t *testing.T) {
	c := plain(3200)
	c.Queue, c.OwnDoor = 10, true
	if g := Run(c, 120, 1).Good(20, 120); g < 45 || g > 52 {
		t.Errorf("twice the capacity: %.1f%% answered, want about 50%%", g)
	}
}

// 32 queries at a time, 90 ms each, are 355 per second, however many workers there are.
func TestDatabaseIsTheLimit(t *testing.T) {
	c := plain(1000)
	c.Own, c.Workers, c.Queue, c.OwnDoor = .001, 20, 2, true
	c.DBSlots, c.DBTime = 32, .09
	f := Run(c, 120, 1)
	n := 0
	for _, s := range f.Log[20:120] {
		n += s.OK
	}
	if perSecond := n / 100; perSecond < 330 || perSecond > 370 {
		t.Errorf("%d answers per second, want about 355", perSecond)
	}
}

func TestSameSeedSameResult(t *testing.T) {
	c := plain(1500)
	c.Die, c.DieN, c.Kill, c.Boot = 30, 1, 6, 30
	if !reflect.DeepEqual(Run(c, 90, 7).Log, Run(c, 90, 7).Log) {
		t.Error("two runs with the same seed differ")
	}
}
