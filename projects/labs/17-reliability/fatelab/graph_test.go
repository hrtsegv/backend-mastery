package main

import (
	"reflect"
	"strings"
	"testing"
)

func parse(t *testing.T, s string) Graph {
	t.Helper()
	g, err := Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestWithout(t *testing.T) {
	g := parse(t, "shop: a|b, ~reviews, ^config\na: power\nb: power\nreviews: power")
	if g.Without("a")["shop"] {
		t.Error("one of two alternatives is enough")
	}
	if !g.Without("a", "b")["shop"] {
		t.Error("without both, the shop is down")
	}
	if !g.Without("power")["shop"] {
		t.Error("both alternatives need power")
	}
	if g.Without("reviews")["shop"] || g.Without("config")["shop"] {
		t.Error("soft needs and needs for starting don't stop a running shop")
	}
}

func TestStuck(t *testing.T) {
	g := parse(t, "dns: ^config\nconfig: storage\nstorage: dns\nshop: dns\nlight:")
	if got, want := g.Stuck(), []string{"config", "dns", "shop", "storage"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stuck %v, want %v", got, want)
	}
	if got, want := g.Circles(), []string{"config", "dns", "storage"}; !reflect.DeepEqual(got, want) {
		t.Errorf("circles %v, want %v", got, want)
	}
	if got := parse(t, "a: b|c\nb: a\nc:").Stuck(); got != nil && len(got) > 0 {
		t.Errorf("a can start with c, and b follows. Got %v", got)
	}
}

func TestTwins(t *testing.T) {
	g := parse(t, "shop: a|b\na: zone-1, keys\nb: zone-2, keys")
	got := g.Twins()
	if len(got) != 1 || !reflect.DeepEqual(got[0].Because, []string{"keys"}) {
		t.Errorf("got %v, want the shared keys", got)
	}
}
