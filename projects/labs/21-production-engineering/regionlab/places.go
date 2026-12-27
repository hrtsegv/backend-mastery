package main

import "fmt"

// place is where a copy really is. Each of the four can be lost as a whole.
type place struct{ provider, account, region, zone string }

type thing struct {
	name   string
	copies []place
	need   int    // so many copies must be left
	uses   string // it's worthless without this other thing
}

// The system of an invented shop: "three zones, and the backup is in another region".
func inventory(repaired bool) []thing {
	at := func(region, zones string) (p []place) {
		for _, z := range zones {
			p = append(p, place{"cloud", "main", region, region + string(z)})
		}
		return p
	}
	queue, key, backup := at("west", "aab"), at("west", "abc"), at("north", "a")
	images, login := at("west", "abc"), at("west", "a")
	if repaired {
		queue = at("west", "abc")
		key = append(key, at("north", "a")...)
		backup = append(backup, place{"cloud", "backup only", "north", "northb"})
		key = append(key, place{"cloud", "backup only", "north", "northb"})
		images = append(images, at("north", "a")...)
		login = []place{{provider: "another company"}} // their zones are their business
	}
	return []thing{
		{"servers of the shop", at("west", "abc"), 1, ""},
		{"database", at("west", "ab"), 1, ""},
		{"queue: 3 nodes, 2 must agree", queue, 2, ""},
		{"images of the programs", images, 1, ""},
		{"backup", backup, 1, "key of the backup"},
		{"key of the backup", key, 1, ""},
		{"login of the employees", login, 1, ""},
	}
}

// survives tells whether enough copies of t are left when everything for which lost is true is gone.
func survives(t thing, all []thing, lost func(place) bool) bool {
	left := 0
	for _, c := range t.copies {
		if !lost(c) {
			left++
		}
	}
	if left < t.need {
		return false
	}
	for _, other := range all {
		if other.name == t.uses {
			return survives(other, all, lost)
		}
	}
	return true
}

func places() {
	units := []struct {
		name string
		of   func(place) string
	}{
		{"any zone", func(p place) string { return p.zone }},
		{"region west", func(p place) string { return p.region }},
		{"account main", func(p place) string { return p.account }},
	}
	for _, repaired := range []bool{false, true} {
		title := "What's left if we lose ..."
		if repaired {
			title = "... after five changes"
		}
		all := inventory(repaired)
		fmt.Printf("%-32s", title)
		for _, u := range units {
			fmt.Printf(" %14s", u.name)
		}
		fmt.Println()
		for _, t := range all {
			fmt.Printf("%-32s", t.name)
			for i, u := range units {
				worst := "works"
				values := map[string]bool{}
				for _, other := range all {
					for _, c := range other.copies {
						values[u.of(c)] = true
					}
				}
				for v := range values {
					if v == "" || i > 0 && v != "west" && v != "main" {
						continue // we ask about every zone, but only about this region and this account
					}
					if !survives(t, all, func(p place) bool { return u.of(p) == v }) {
						worst = "GONE"
					}
				}
				fmt.Printf(" %14s", worst)
			}
			fmt.Println()
		}
		if !repaired {
			fmt.Println()
		}
	}
}
