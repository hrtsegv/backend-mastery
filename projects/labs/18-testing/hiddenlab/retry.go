package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

// The component: it delivers a message and tries again when that fails.
//
//	Rules: at most 6 attempts, and nothing more than 60 s after the beginning. The pause
//	doubles from 1 s, plus up to a quarter. If the receiver says how long to wait, wait at
//	least that long. "Refused" is final.

type outcome int

const (
	delivered outcome = iota
	failed            // 500
	silent            // no answer within 10 s
	busy              // 429, "come back in 30 s"
	refused           // 400
	outcomes
)

func (o outcome) String() string {
	return []string{"delivered", "failed", "silent", "busy", "refused"}[o]
}

const (
	maxAttempts = 6
	deadline    = 60 * time.Second
	silence     = 10 * time.Second
	comeBack    = 30 * time.Second
)

// First design: everything in one loop. To test it, somebody has to wait.
func deliver(ctx context.Context, send func(context.Context) (outcome, time.Duration)) error {
	start := time.Now()
	pause := time.Second
	for attempt := 1; ; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, silence)
		result, after := send(callCtx)
		cancel()
		switch result {
		case delivered:
			return nil
		case refused:
			return errors.New("refused")
		}
		wait := pause + time.Duration(rand.Int64N(int64(pause/4)))
		wait = max(wait, after)
		pause *= 2
		if attempt == maxAttempts || time.Since(start) > deadline {
			return errors.New("given up")
		}
		time.Sleep(wait)
	}
}

// Second design: a function that decides. It has no clock, doesn't wait, and calls nobody.

type state struct {
	attempts int
	pause    time.Duration
}

type decision struct {
	wait time.Duration // and then try again
	done bool
	ok   bool
}

// decide says what to do after a result. elapsed is the time since the beginning, chance is
// between 0 and 1. careful is the repaired version.
func decide(s state, result outcome, after, elapsed time.Duration, chance float64, careful bool) (state, decision) {
	s.attempts++
	switch result {
	case delivered:
		return s, decision{done: true, ok: true}
	case refused:
		return s, decision{done: true}
	}
	if s.pause == 0 {
		s.pause = time.Second
	}
	wait := max(s.pause+time.Duration(chance*float64(s.pause/4)), after)
	s.pause *= 2
	late := elapsed > deadline
	if careful {
		late = elapsed+wait > deadline // the next attempt counts, and not this moment
	}
	if s.attempts == maxAttempts || late {
		return s, decision{done: true}
	}
	return s, decision{wait: wait}
}

// play runs one course of events against the decision and returns the broken rule.
func play(course []outcome, careful bool) (rule string, took time.Duration) {
	var s state
	var now time.Duration
	attempts := 0
	for {
		result := failed
		if attempts < len(course) {
			result = course[attempts]
		}
		if now > deadline {
			return fmt.Sprintf("attempt %d starts %v after the beginning", attempts+1, now), now
		}
		attempts++
		after := time.Duration(0)
		switch result {
		case silent:
			now += silence
		case busy:
			after = comeBack
		}
		var d decision
		s, d = decide(s, result, after, now, 1, careful)
		switch {
		case d.done && d.ok != (result == delivered):
			return "wrong answer to the caller", now
		case d.done:
			return "", now
		case result == delivered || result == refused:
			return "goes on although it's over", now
		case d.wait < after:
			return "comes back too early", now
		case attempts >= maxAttempts:
			return "too many attempts", now
		}
		now += d.wait
	}
}

// The five examples that everybody would write.
var examples = [][]outcome{
	{delivered}, {failed, delivered}, {refused}, {failed, failed, failed, failed, failed, failed}, {busy, delivered},
}

func part2() {
	fmt.Println("\n2. The decision as a function")
	var waited time.Duration
	for _, careful := range []bool{false, true} {
		broken := 0
		waited = 0
		for _, e := range examples {
			rule, took := play(e, careful)
			waited += took
			if rule != "" {
				broken++
			}
		}
		n, bad, first := 0, 0, ""
		var shortest []outcome
		start := time.Now()
		var all func(course []outcome)
		all = func(course []outcome) {
			n++
			if rule, _ := play(course, careful); rule != "" {
				bad++
				if shortest == nil || len(course) < len(shortest) {
					shortest, first = append([]outcome(nil), course...), rule
				}
			}
			if n := len(course); n == maxAttempts || n > 0 && (course[n-1] == delivered || course[n-1] == refused) {
				return // nothing comes after that
			}
			for o := range outcomes {
				all(append(course[:len(course):len(course)], o))
			}
		}
		all(nil)
		name := "first version"
		if careful {
			name = "repaired"
		}
		fmt.Printf("   %-14s 5 examples: %d broken. All %d courses of events: %d broken (%v)\n", name, broken, n, bad, time.Since(start).Round(10*time.Microsecond))
		if bad > 0 {
			fmt.Printf("                  the shortest: %v → %s\n", shortest, first)
		}
	}
	fmt.Printf("   With a real clock, the 5 examples alone would take %.0f s\n", waited.Seconds())
}
