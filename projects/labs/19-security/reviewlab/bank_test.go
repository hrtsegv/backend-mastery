package main

import (
	"strings"
	"testing"
)

func TestAttacks(t *testing.T) {
	for i, a := range attacks {
		t.Run(a.name, func(t *testing.T) {
			if !attack(i, false) {
				t.Error("doesn't work against the program from the checkpoint")
			}
			if attack(i, true) {
				t.Error("works against the repaired program")
			}
		})
	}
}

// Whoever only tests this finds nothing.
func TestNormalDay(t *testing.T) {
	for name, fixed := range map[string]bool{"checkpoint": false, "repaired": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(fixed)
			w.attacker = w.inside
			defer w.login.Close()
			defer w.inside.Close()
			ann := w.token("ann", "bank")
			for _, c := range []struct{ got, want string }{
				{w.do("GET", "/balance?account=A1", ann, ""), "200 A1 1000"},
				{w.do("GET", "/reports/1001", ann, ""), "200 ann's year"},
				{w.do("POST", "/transfers", ann, `{"from":"A1","to":"B1","cents":300}`), "200 "},
				{w.do("POST", "/transfers", ann, `{"from":"A1","to":"B1","cents":701}`), "409 "},
				{w.do("POST", "/transfers", ann, `{"from":"B1","to":"A1","cents":1}`), "409 "},
				{w.do("GET", "/balance?account=B1", ann, ""), "404 "},
				{w.do("GET", "/balance?account=A1", "", ""), "401 "},
				{w.do("POST", "/partner/credits", "", w.mail, "Signature", sign(w.partner, w.mail)), "200 "},
				{w.do("POST", "/partner/credits", "", w.mail, "Signature", "guess"), "401 "},
				{w.do("GET", "/balance?account=A1", ann, ""), "200 A1 1200"},
			} {
				if !strings.HasPrefix(c.got, c.want) {
					t.Errorf("got %q, want %q", c.got, c.want)
				}
			}
		})
	}
}
