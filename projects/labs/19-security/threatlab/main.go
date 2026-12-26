// Command threatlab is a threat model that can be calculated: who can reach what, by which
// steps, how much work it is, and which control really changes that.
//
//	go run ./19-security/threatlab    # 1 s
//
// The system and the days of work are invented. Replace them with your own.
package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// A step turns what the attacker has into something they want. It needs everything in needs,
// costs days of work, and any of the controls in stops makes it impossible.
type step struct {
	name  string
	needs []string
	gives string
	days  float64
	stops []string
}

var starts = []string{"anybody", "a customer", "a stolen laptop", "a bad library", "a support agent"}

var goals = []string{"all invoices", "money to another account", "backups gone", "the signing key"}

var steps = []step{
	{"sign up", []string{"anybody"}, "a customer", 0.1, nil},
	{"try leaked passwords", []string{"anybody"}, "somebody's session", 2, []string{"second factor"}},
	{"count up the invoice number", []string{"a customer"}, "all invoices", 1, []string{"owner check in every query"}},
	{"enter an internal address as webhook", []string{"a customer"}, "requests from inside", 1, []string{"outgoing requests through a filter"}},
	{"upload a broken PDF", []string{"a customer"}, "code in the worker", 20, []string{"PDF tool in a sandbox"}},
	{"ask the metadata service", []string{"requests from inside"}, "the worker's cloud rights", 0.5, []string{"metadata needs a token"}},
	{"ask the metadata service from the worker", []string{"code in the worker"}, "the worker's cloud rights", 0.5, nil},
	{"call the admin API", []string{"requests from inside"}, "admin API", 1, []string{"services prove who they are"}},
	{"call the admin API from the network", []string{"internal network"}, "admin API", 0.5, []string{"services prove who they are"}},
	{"read the bucket with the exports", []string{"the worker's cloud rights"}, "all invoices", 0.5, []string{"small rights for each service"}},
	{"delete the backup bucket", []string{"the worker's cloud rights"}, "backups gone", 0.5, []string{"small rights for each service", "backups in another account"}},
	{"read all secrets", []string{"the worker's cloud rights"}, "database password", 0.5, []string{"small rights for each service"}},
	{"read the signing key", []string{"the worker's cloud rights"}, "the signing key", 0.5, []string{"small rights for each service", "signing key in a KMS"}},
	{"connect to the database", []string{"database password", "internal network"}, "all invoices", 0.2, nil},
	{"connect to the database from the worker", []string{"database password", "code in the worker"}, "all invoices", 0.2, nil},
	{"open the VPN", []string{"a stolen laptop"}, "internal network", 0.5, []string{"no trust in the network"}},
	{"use the stored cloud login", []string{"a stolen laptop"}, "admin of the cloud account", 0.5, []string{"admin rights only for an hour, on request"}},
	{"push to main", []string{"a stolen laptop"}, "own code in production", 2, []string{"second person for every change"}},
	{"run in the pipeline", []string{"a bad library"}, "code in the pipeline", 0.1, nil},
	{"run in production", []string{"a bad library"}, "own code in production", 0.1, nil},
	{"take the pipeline's secrets", []string{"code in the pipeline"}, "admin of the cloud account", 0.5, []string{"pipeline without lasting secrets"}},
	{"send data out", []string{"own code in production"}, "all invoices", 1, []string{"outgoing requests through a filter"}},
	{"change the account numbers", []string{"own code in production"}, "money to another account", 1, []string{"account changes are confirmed and wait"}},
	{"copy everything", []string{"admin of the cloud account"}, "all invoices", 0.5, nil},
	{"delete everything", []string{"admin of the cloud account"}, "backups gone", 0.2, []string{"backups in another account"}},
	{"copy the key", []string{"admin of the cloud account"}, "the signing key", 0.2, []string{"signing key in a KMS"}},
	{"change a payout", []string{"admin API"}, "money to another account", 0.5, []string{"account changes are confirmed and wait"}},
	{"list all customers", []string{"admin API"}, "all invoices", 0.5, []string{"admin API has limits"}},
	{"change the account number", []string{"somebody's session"}, "money to another account", 0.5, []string{"account changes are confirmed and wait"}},
	{"open one customer after the other", []string{"a support agent"}, "all invoices", 5, []string{"admin API has limits"}},
	{"change a payout as support", []string{"a support agent"}, "money to another account", 0.1, []string{"account changes are confirmed and wait"}},
	// What the popular controls are good for. Nobody in the list of starts is there.
	{"take a disk out of the data center", []string{"a thief in the data center"}, "all invoices", 30, []string{"encrypted disks"}},
	{"listen on the network", []string{"a listener on the network"}, "somebody's session", 5, []string{"TLS inside"}},
	{"guess an old password", []string{"a former employee"}, "admin API", 1, []string{"new passwords every 90 days"}},
	{"send a known attack string", []string{"a script on the internet"}, "database password", 1, []string{"web application firewall"}},
}

func controls() []string {
	var out []string
	for _, s := range steps {
		for _, c := range s.stops {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

// reach calculates the cheapest way to everything that can be reached from one start.
func reach(start string, with []string) (map[string]float64, map[string]step) {
	days, by := map[string]float64{start: 0}, map[string]step{}
	for changed := true; changed; {
		changed = false
	next:
		for _, s := range steps {
			for _, c := range s.stops {
				if slices.Contains(with, c) {
					continue next
				}
			}
			sum := s.days
			for _, n := range s.needs {
				d, ok := days[n]
				if !ok {
					continue next
				}
				sum += d
			}
			if old, ok := days[s.gives]; !ok || sum < old-1e-9 {
				days[s.gives], by[s.gives], changed = sum, s, true
			}
		}
	}
	return days, by
}

func path(goal string, by map[string]step) string {
	s, ok := by[goal]
	if !ok {
		return ""
	}
	out := ""
	for _, n := range s.needs {
		if p := path(n, by); p != "" {
			out += p + " → "
		}
	}
	return out + s.name
}

// open counts the pairs of start and goal that are still possible, and the cheapest one.
func open(with []string) (n int, cheapest float64) {
	cheapest = math.Inf(1)
	for _, s := range starts {
		days, _ := reach(s, with)
		for _, g := range goals {
			if d, ok := days[g]; ok {
				n++
				cheapest = min(cheapest, d)
			}
		}
	}
	return n, cheapest
}

func table(with []string) {
	fmt.Printf("%-20s", "")
	for _, g := range goals {
		fmt.Printf("%26s", g)
	}
	fmt.Println()
	for _, s := range starts {
		days, _ := reach(s, with)
		fmt.Printf("%-20s", s)
		for _, g := range goals {
			if d, ok := days[g]; ok {
				fmt.Printf("%26s", fmt.Sprintf("%.1f days", d))
			} else {
				fmt.Printf("%26s", "·")
			}
		}
		fmt.Println()
	}
}

func main() {
	all := controls()
	fmt.Println("1. Who can reach what, with how many days of work? Nothing is protected yet.")
	fmt.Println()
	table(nil)
	fmt.Println("\nThe cheapest way for each start to all invoices")
	for _, s := range starts {
		_, by := reach(s, nil)
		fmt.Printf("  %-18s %s\n", s, path("all invoices", by))
	}

	before, _ := open(nil)
	fmt.Printf("\n2. One control alone. How many of the %d ways are gone?\n\n", before)
	type row struct {
		c         string
		n, harder int
	}
	var rows []row
	for _, c := range all {
		n, _ := open([]string{c})
		r := row{c: c, n: before - n}
		for _, s := range starts {
			old, _ := reach(s, nil)
			now, _ := reach(s, []string{c})
			for _, g := range goals {
				if d, ok := now[g]; ok && d > old[g]+1e-9 {
					r.harder++
				}
			}
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b row) int { return (b.n-a.n)*100 + b.harder - a.harder })
	fmt.Printf("  %-44s %6s %14s\n", "", "gone", "take longer")
	for _, r := range rows {
		fmt.Printf("  %-44s %6d %14d\n", r.c, r.n, r.harder)
	}

	fmt.Println("\n3. The best set of k controls, all combinations tried")
	fmt.Println()
	for k := 1; k <= 7; k++ {
		best, bestSet, tried := before+1, []string(nil), 0
		var try func(from int, set []string)
		try = func(from int, set []string) {
			if len(set) == k {
				tried++
				if n, _ := open(set); n < best {
					best, bestSet = n, slices.Clone(set)
				}
				return
			}
			for i := from; i < len(all); i++ {
				try(i+1, append(set, all[i]))
			}
		}
		try(0, nil)
		single := []string{}
		for _, r := range rows[:k] {
			single = append(single, r.c)
		}
		byRank, _ := open(single)
		fmt.Printf("  %d: %2d ways left (%2d with the %d best from the list above), %5d sets\n     %s\n", k, best, byRank, k, tried, strings.Join(bestSet, " + "))
	}

	popular := []string{"web application firewall", "encrypted disks", "TLS inside", "new passwords every 90 days", "second factor"}
	n, cheap := open(popular)
	fmt.Printf("\n4. The five from the questionnaire: %s\n   %d of %d ways are left, the cheapest takes %.1f days\n", strings.Join(popular, ", "), n, before, cheap)
	n, _ = open(all)
	fmt.Printf("   With all %d controls: %d ways are left\n\n", len(all), n)
	table(all)
	fmt.Println("\nWhat's left")
	for _, s := range starts {
		days, by := reach(s, all)
		for _, g := range goals {
			if _, ok := days[g]; ok {
				fmt.Printf("  %s, %s: %s\n", s, g, path(g, by))
			}
		}
	}
}
