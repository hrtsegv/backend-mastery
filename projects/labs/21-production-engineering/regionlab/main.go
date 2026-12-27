// Regionlab asks four questions about a system in several regions.
//
//	places   what survives the loss of a zone, a region, an account?   (places.go)
//	load     how many servers does the reserve for one region cost?    (load.go)
//	marker   does a customer's data leave its region?                  (marker.go)
//	runbook  what happens to a move when every third command fails?    (runbook.go)
//
//	go run ./21-production-engineering/regionlab          # all four
//	go run ./21-production-engineering/regionlab marker   # only one
package main

import (
	"fmt"
	"os"
	"slices"
)

func main() {
	parts := []struct {
		name string
		run  func()
	}{{"places", places}, {"load", load}, {"marker", marker}, {"runbook", runbook}}
	found := false
	for i, p := range parts {
		if len(os.Args) > 1 && !slices.Contains(os.Args[1:], p.name) {
			continue
		}
		if found && i > 0 {
			fmt.Println()
		}
		found = true
		p.run()
	}
	if !found {
		fmt.Println("Which part: places, load, marker or runbook?")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
