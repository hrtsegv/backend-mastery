//go:build solution

// Package closing proves the two faults in the design document of the seventh
// graduation assessment. Write your review first.
package closing

import "testing"

type event struct{ kind, account, order string }

// orders is the service in the document: it stores orders, and it deletes all
// orders of an account that was closed.
type orders map[string]string // order → account

func (o orders) handle(e event) {
	switch e.kind {
	case "order.placed":
		o[e.order] = e.account
	case "account.closed":
		for id, a := range o {
			if a == e.account {
				delete(o, id)
			}
		}
	}
}

// Two topics have no common order. Both of these are allowed.
func TestProofOrderComesBack(t *testing.T) {
	placed := event{"order.placed", "ann", "o1"}
	closed := event{"account.closed", "ann", ""}
	left := map[string]int{}
	for name, seq := range map[string][]event{"placed, closed": {placed, closed}, "closed, placed": {closed, placed}} {
		o := orders{}
		for _, e := range seq {
			o.handle(e)
		}
		left[name] = len(o)
		t.Logf("%s: %d order(s) of a closed account left", name, len(o))
	}
	if left["placed, closed"] != 0 || left["closed, placed"] != 1 {
		t.Error("the fault is gone")
	}
}

// cleanUp is the nightly job in the document.
func cleanUp(o orders, open []string) (deleted int) {
	known := map[string]bool{}
	for _, a := range open {
		known[a] = true
	}
	for id, a := range o {
		if !known[a] {
			delete(o, id)
			deleted++
		}
	}
	return deleted
}

// The accounts service answers with one page of its list, and with status 200.
func TestProofCleanUpDeletesTheLiving(t *testing.T) {
	o := orders{"o1": "ann", "o2": "ben", "o3": "cem"}
	firstPage := []string{"ann"}
	n := cleanUp(o, firstPage)
	t.Logf("%d of 3 orders of open accounts deleted", n)
	if n != 2 {
		t.Error("the fault is gone")
	}
}
