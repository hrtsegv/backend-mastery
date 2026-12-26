package main

import (
	"fmt"
	"time"
)

// Hop is one caller in a chain and the way it calls the next one.
type Hop struct {
	Name     string
	Timeout  time.Duration // for one attempt
	Attempts int
	Pause    time.Duration // between two attempts
}

// Whole is the longest time a hop can take before it gives up.
func (h Hop) Whole() time.Duration {
	return time.Duration(h.Attempts)*h.Timeout + time.Duration(h.Attempts-1)*h.Pause
}

// Useful is the number of attempts that can begin before a caller with this limit has gone.
func (h Hop) Useful(limit time.Duration) int {
	n := 0
	for at := time.Duration(0); n < h.Attempts && at < limit; at += h.Timeout + h.Pause {
		n++
	}
	return n
}

type Report struct {
	User     time.Duration // the longest time until the user sees a result
	Calls    int           // at the last service, for one click, if it fails quickly
	Hidden   float64       // the share of its capacity that may be used, so that it recovers by itself
	Findings []string
}

// Check looks at the numbers only. It needs no running system.
func Check(chain []Hop) Report {
	r := Report{User: chain[0].Whole(), Calls: 1}
	for i, h := range chain {
		r.Calls *= h.Attempts
		if i == 0 {
			continue
		}
		up := chain[i-1]
		if h.Whole() > up.Timeout {
			f := fmt.Sprintf("%s may take %v, but %s waits only %v", h.Name, h.Whole(), up.Name, up.Timeout)
			switch u := h.Useful(up.Timeout); {
			case u == h.Attempts:
				f += ": its last attempt is cut off"
			case u+1 == h.Attempts:
				f += fmt.Sprintf(": attempt %d is never seen by anybody", h.Attempts)
			default:
				f += fmt.Sprintf(": attempts %d to %d are never seen by anybody", u+1, h.Attempts)
			}
			r.Findings = append(r.Findings, f)
		}
	}
	retrying := 0
	for _, h := range chain {
		if h.Attempts > 1 {
			retrying++
		}
	}
	if retrying > 1 {
		r.Findings = append(r.Findings, fmt.Sprintf("%d of %d layers retry: one click can become %d calls", retrying, len(chain), r.Calls))
	}
	r.Hidden = 1 / float64(r.Calls)
	return r
}
