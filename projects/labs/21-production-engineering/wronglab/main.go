// Wronglab belongs to the checkpoint of Module 21. Don't open its source before you have solved the
// parts: both answers are in it.
//
//	incident  a release that looked good, plays 13:00 to 19:00 in a few seconds      (incident.go)
//	plan      a table with one phone number per customer becomes one with several,
//	          on a real PostgreSQL, under load. Needs Docker, about 60 seconds       (plan.go)
//
//	go run ./21-production-engineering/wronglab incident
//	go run ./21-production-engineering/wronglab plan
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "incident" {
		incident()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "plan" {
		plan()
		return
	}
	fmt.Println("Which part: incident or plan?")
	os.Exit(2)
}
