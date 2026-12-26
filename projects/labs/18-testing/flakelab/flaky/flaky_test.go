// Package flaky contains nine tests that usually pass. In each of them, the code under test
// is right and the test is wrong, except for one.
package flaky

// FLAWED: do not copy

import (
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("FLAKY") == "" { // so that `go test ./...` stays green
		fmt.Println("flaky: skipped. flakelab runs these tests")
		return
	}
	os.Exit(m.Run())
}

// A: waits for a fixed time.
func TestA(t *testing.T) {
	done := false
	go func() {
		for end := time.Now().Add(time.Millisecond); time.Now().Before(end); {
		}
		done = true
	}()
	time.Sleep(4 * time.Millisecond)
	if !done {
		t.Fatal("not done yet")
	}
}

var settings = map[string]string{}

// B: leaves something behind.
func TestB(t *testing.T) {
	settings["currency"] = "EUR"
}

// C: needs what B has left behind.
func TestC(t *testing.T) {
	if settings["currency"] != "EUR" {
		t.Fatal("no currency")
	}
}

// D: relies on the order of a map.
func TestD(t *testing.T) {
	var out []string
	for k := range map[string]int{"a": 1, "b": 2} {
		out = append(out, k)
	}
	if got := strings.Join(out, ","); got != "a,b" {
		t.Fatal(got)
	}
}

// E: always uses the same port.
func TestE(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:18123")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	time.Sleep(3 * time.Millisecond)
}

// F: compares two dates, one of them in UTC.
func TestF(t *testing.T) {
	if today := time.Now().Format("2006-01-02"); today != time.Now().UTC().Format("2006-01-02") {
		t.Fatal("not today: ", today)
	}
}

// G: chance without a memory. Two of eight numbers are the same now and then.
func TestG(t *testing.T) {
	seen := map[int]bool{}
	for range 8 {
		id := rand.IntN(1000)
		if seen[id] {
			t.Fatal("the number exists: ", id)
		}
		seen[id] = true
	}
}

// H: two goroutines change the same variable. This is the one with an error in the *code*.
func TestH(t *testing.T) {
	n := 0
	done := make(chan bool)
	for range 2 {
		go func() { n++; done <- true }()
	}
	<-done
	<-done
	if n != 2 {
		t.Fatal(n)
	}
}

var places = make(chan bool, 100)

// I: takes something and never gives it back.
func TestI(t *testing.T) {
	select {
	case places <- true:
	default:
		t.Fatal("no place left")
	}
}
