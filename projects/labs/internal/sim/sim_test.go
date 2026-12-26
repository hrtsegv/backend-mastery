package sim

import (
	"math"
	"testing"
)

func near(t *testing.T, what string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance*want {
		t.Errorf("%s = %.4f, want %.4f within %.0f%%", what, got, want, 100*tolerance)
	}
}

func TestVariedHasTheRequestedMoments(t *testing.T) {
	s := New(1)
	for _, cv2 := range []float64{0.25, 0.5, 1, 4, 16} {
		d, n, sum, squares := Varied(3, cv2), 2_000_000, 0.0, 0.0
		for range n {
			x := d(s.Rand)
			sum += x
			squares += x * x
		}
		mean := sum / float64(n)
		near(t, "mean", mean, 3, 0.02)
		near(t, "cv2", (squares/float64(n)-mean*mean)/(mean*mean), cv2, 0.03)
	}
}

// The simulator has to agree with the cases that have an exact solution.
func TestStationMatchesTheory(t *testing.T) {
	for _, c := range []int{1, 8, 32} {
		const rho, work = 0.8, 0.010
		s := New(2)
		st, waits, late := s.Station(c), &Sample{}, 0
		offered := rho * float64(c)
		s.Arrivals(func(float64) float64 { return offered / work }, func() {
			at, w := s.Now(), s.Rand.ExpFloat64()*work
			st.Do(w, func() {
				wait := s.Now() - at - w
				waits.Add(wait)
				if wait > 1e-9 {
					late++
				}
			})
		})
		s.Run(2_000_000 * work / offered)
		pWait := ErlangC(c, offered)
		near(t, "share that waits", float64(late)/float64(waits.Len()), pWait, 0.04)
		near(t, "mean wait", waits.Mean(), pWait*work/(float64(c)*(1-rho)), 0.06)
	}
}

func TestEventsAtTheSameTimeKeepTheirOrder(t *testing.T) {
	s, got := New(3), []int{}
	for i := range 100 {
		s.After(1, func() { got = append(got, i) })
	}
	s.Run(1)
	for i, x := range got {
		if i != x {
			t.Fatalf("event %d ran at position %d", x, i)
		}
	}
}
