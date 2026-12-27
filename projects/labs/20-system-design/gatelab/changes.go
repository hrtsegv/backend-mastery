//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// request is what the gateway has written down about one request of yesterday.
type request struct {
	path   string
	second int
	body   int
	token  bool
}

// A change is a new version of the file of one team.
type change struct {
	name string
	team string
	edit func(file string) string
}

func replace(old, new string) func(string) string {
	return func(s string) string {
		if !strings.Contains(s, old) {
			panic("not in the file: " + old)
		}
		return strings.Replace(s, old, new, 1)
	}
}

var wrong = []change{
	{"a timeout of \"30\" instead of \"30s\"", "team07", replace(`"timeout": "2s"`, `"timeout": "30"`)},
	{"a field with a typo: \"pubic\"", "team07", replace(`"public": false`, `"pubic": true`)},
	{"a service that doesn't exist", "team07", replace(`"service": "team07-0"`, `"service": "taem07-0"`)},
	{"a service of the test system", "team07", replace(`"service": "team07-0"`, `"service": "team07-0.test"`)},
	{"a route in the area of another team", "team07", replace(`"prefix": "/team07/v1/part00/"`, `"prefix": "/team00/v1/part00/items/"`)},
	{"an old route is removed, and is still in use", "team00", removeFirst},
	{"a route that needs no login any more", "team00", replace(`"public": false`, `"public": true`)},
	{"a limit of 20 per second instead of 2,000", "team00", replace(`"per_sec": 2000`, `"per_sec": 20`)},
	{"bodies of 1 MB instead of 20", "team00", replace(`"max_body": 20971520`, `"max_body": 1048576`)},
	{"the wrong part of the path is cut off", "team00", replace(`"strip": "/team00"`, `"strip": "/team00/v1"`)},
	{"a new service that needs three seconds", "team00", replace(`"service": "team00-0"`, `"service": "team00-new"`)},
	{"allowed, but it triggers a bug in the gateway", "team00", replace(`"strip": "/team00"`, `"strip": "/"`)},
}

func removeFirst(file string) string {
	var list []json.RawMessage
	check(json.Unmarshal([]byte(file), &list))
	b, err := json.MarshalIndent(list[1:], "", "  ")
	check(err)
	return string(b)
}

func text(list []route) string {
	b, err := json.MarshalIndent(list, "", "  ")
	check(err)
	return string(b)
}

// ---- the four checks

// read is the first one: can the file be understood completely?
func read(file string) ([]route, error) {
	d := json.NewDecoder(bytes.NewReader([]byte(file)))
	d.DisallowUnknownFields()
	var list []route
	if err := d.Decode(&list); err != nil {
		return nil, err
	}
	for _, r := range list {
		if _, err := time.ParseDuration(r.Timeout); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// names is the second one: does everything exist, and does it belong to this team?
func names(team string, list []route, services map[string]bool) error {
	for _, r := range list {
		if !services[r.Service] {
			return fmt.Errorf("there's no service %q here", r.Service)
		}
		if !strings.HasPrefix(r.Prefix, "/"+team+"/") {
			return fmt.Errorf("%s belongs to somebody else", r.Prefix)
		}
	}
	return nil
}

// decision is everything that a customer notices of a route.
type decision struct {
	team    string // who gets the request, "" if nobody does
	refused string
	open    bool // nobody asks who it is
}

func decide(t table, r *request, used map[*route]int) decision {
	found := t.find(r.path)
	switch {
	case found == nil:
		return decision{refused: "404"}
	case !found.Public && !r.token:
		return decision{refused: "401"}
	case r.body > found.MaxBody:
		return decision{refused: "413"}
	}
	if used[found]++; used[found] > found.PerSec {
		return decision{refused: "429"}
	}
	return decision{team: found.team, open: found.Public}
}

// replay is the third one: which of yesterday's requests would be decided differently?
func replay(old, new table, yesterday []request) map[string]int {
	differs := map[string]int{}
	a, b := map[*route]int{}, map[*route]int{}
	second := -1
	for i := range yesterday {
		r := &yesterday[i]
		if r.second != second {
			clear(a)
			clear(b)
			second = r.second
		}
		x, y := decide(old, r, a), decide(new, r, b)
		switch {
		case x == y:
		case y.refused != "":
			differs["would be refused with "+y.refused]++
		case x.team != y.team:
			differs["would go from "+x.team+" to "+y.team]++
		default:
			differs["wouldn't need a login any more"]++
		}
	}
	return differs
}

// live is the fourth one: one of twenty gateways gets the new version. What really happens there
// isn't written in any file, so this function knows more than the gateway does.
func live(t table, yesterday []request) (failed int, crashed bool) {
	for i := range yesterday {
		r := &yesterday[i]
		found := t.find(r.path)
		if found == nil {
			continue
		}
		switch {
		case found.Strip == "/": // the bug: nothing is left of the path
			return failed, true
		case !strings.HasPrefix(strings.TrimPrefix(r.path, found.Strip), "/v1/"): // the service answers 404
			failed++
		case strings.HasSuffix(found.Service, "-new"): // slower than the timeout
			failed++
		}
	}
	return failed, false
}

func mistakes() {
	r := rand.New(rand.NewPCG(20, 21))
	all := routes()
	services := map[string]bool{"team00-new": true}
	for _, list := range all {
		for _, x := range list {
			services[x.Service] = true
		}
	}
	// A million requests of yesterday. A few teams have most of them.
	const seconds = 600
	yesterday := make([]request, 1_000_000)
	for i := range yesterday {
		t := int(math.Pow(teams, r.Float64())) - 1
		p := r.IntN(perTeam)
		if t == 0 {
			p = int(math.Pow(perTeam, r.Float64())) - 1 // and so do a few of their routes
		}
		body := 0
		if r.IntN(10) == 0 {
			body = int(20_000 * math.Exp(1.6*r.NormFloat64()))
		}
		yesterday[i] = request{fmt.Sprintf("/%s/v1/part%02d/items/%d", team(t), p, r.IntN(1e6)), i * seconds / len(yesterday), min(body, 20<<20), true}
	}

	fmt.Printf("\n2. %d teams with %s routes. Twelve changes that are wrong.\n", teams, group(teams*perTeam))
	fmt.Printf("   %-48s %-30s %s\n", "", "found by", "what the check says")
	old := build(routes())
	var took time.Duration
	found := map[string]int{}
	for _, c := range wrong {
		by, says := func() (string, string) {
			list, err := read(c.edit(text(all[c.team])))
			if err != nil {
				return "reading the file", err.Error()
			}
			if err := names(c.team, list, services); err != nil {
				return "names", err.Error()
			}
			next := routes()
			next[c.team] = list
			t := build(next)
			begin := time.Now()
			differs := replay(old, t, yesterday)
			took = max(took, time.Since(begin))
			if len(differs) > 0 {
				var lines []string
				for what, n := range differs {
					lines = append(lines, group(n)+" "+what)
				}
				slices.Sort(lines)
				return "yesterday's requests", strings.Join(lines, ", ")
			}
			failed, crashed := live(t, yesterday[:len(yesterday)/20])
			if crashed {
				return "one gateway of twenty first", "it's gone"
			}
			if failed > 0 {
				return "one gateway of twenty first", fmt.Sprintf("%s of %s requests failed", group(failed), group(len(yesterday)/20))
			}
			return "nobody", ""
		}()
		found[by]++
		fmt.Printf("   %-48s %-30s %s\n", c.name, by, strings.TrimPrefix(says, "json: "))
	}
	fmt.Printf("   Deciding a million requests twice takes %d ms. A change without a mistake: %d differences.\n",
		took.Milliseconds(), len(replay(old, build(routes()), yesterday)))
}
