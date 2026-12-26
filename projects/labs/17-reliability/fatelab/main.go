// Fatelab reads a list of parts and what each of them needs, and answers four questions about
// it. Write such a list for your own system: that's the exercise.
//
//	go run ./17-reliability/fatelab                 the shop of the chapter
//	go run ./17-reliability/fatelab my-system.txt
package main

import (
	_ "embed"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strings"
)

//go:embed shop.txt
var shop string

func main() {
	var r io.Reader = strings.NewReader(shop)
	if len(os.Args) > 1 {
		f, err := os.Open(os.Args[1])
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		r = f
	}
	g, err := Parse(r)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("1. The largest failures: what goes down with it, out of %d parts\n", len(g))
	for _, b := range g.Blasts()[:min(9, len(g))] {
		var list []string
		for _, n := range g.names() {
			if n != b.Name && g.Without(b.Name)[n] {
				list = append(list, n)
			}
		}
		fmt.Printf("   %-12s %3d   %s\n", b.Name, b.Down, strings.Join(list, " "))
	}
	fmt.Println("\n2. Alternatives that fail together")
	for _, t := range g.Twins() {
		fmt.Printf("   %-26s (for %s): %s\n", strings.Join(t.Any, " | "), t.Of, strings.Join(t.Because, ", "))
	}
	fmt.Println("\n3. Everything is off. What can't start any more?")
	if c := g.Circles(); len(c) > 0 {
		fmt.Printf("   a circle:       %s\n   waiting for it: %d more parts\n", strings.Join(c, " "), len(g.Stuck())-len(c))
	} else {
		fmt.Println("   nothing, every part can be started")
	}

	fmt.Println("\n4. Copies, each 99.9% available. A part of the failures hits all copies at once")
	shares := []float64{0, .01, .05, .1, .3}
	fmt.Printf("   %-8s", "copies")
	for _, c := range shares {
		fmt.Printf(" %14s", fmt.Sprintf("%.0f%% shared", 100*c))
	}
	fmt.Println()
	for n := 1; n <= 4; n++ {
		fmt.Printf("   %-8d", n)
		for _, c := range shares {
			u := .001
			down := c*u + math.Pow((1-c)*u, float64(n))
			if n == 1 {
				down = u
			}
			fmt.Printf(" %14s", minutes(down*365*1440))
		}
		fmt.Println(" per year")
	}
}

func minutes(m float64) string {
	switch {
	case m >= 1:
		return fmt.Sprintf("%.0f min", m)
	case m >= 1./60:
		return fmt.Sprintf("%.0f s", m*60)
	}
	return fmt.Sprintf("%.2g ms", m*60e3)
}
