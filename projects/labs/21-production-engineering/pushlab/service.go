package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
)

// Config is what the service gets from outside, many times a day. Version 1 of the program is
// still running on ten of a hundred instances, and it doesn't know the last field yet.
type Config struct {
	V1
	Region string `json:"region,omitempty"`
}

type V1 struct {
	TimeoutMS int            `json:"timeoutMs"`
	Share     map[string]int `json:"share"`    // percent of the requests for each backend
	Features  []string       `json:"features"` // the input of a model that scores each request
	Rules     []Rule         `json:"rules"`
	Limits    map[string]int `json:"limits"` // requests per minute, for some customers
	Off       []string       `json:"off"`    // rules that are switched off in an emergency
}

type Rule struct {
	Name   string   `json:"name"`
	Prefix string   `json:"prefix"`
	Action string   `json:"action"` // block, or run other rules
	Run    []string `json:"run,omitempty"`
	From   string   `json:"from,omitempty"` // a day
}

const maxFeatures = 100 // The program reserves the memory for them when it starts.

// room is what a backend can take per minute. Nobody has written it into the settings.
var room = map[string]int{"old": 12_000, "new": 3_000}

func strict(b []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(into)
}

// load is what the program does with a new file.
func load(version int, b []byte) (*Config, error) {
	c := &Config{}
	var err error
	if version == 1 {
		err = strict(b, &c.V1)
	} else {
		err = strict(b, c)
	}
	if err != nil {
		return nil, err
	}
	if len(c.Features) > maxFeatures {
		return nil, fmt.Errorf("%d features, room for %d", len(c.Features), maxFeatures)
	}
	for name := range c.Share {
		if room[name] == 0 {
			return nil, fmt.Errorf("no backend %q", name)
		}
	}
	return c, nil
}

type Request struct {
	Path     string
	Customer string
	Took     int // milliseconds in the backend
	Dice     int
}

type result struct{ rules int }

// handle answers one request. Used counts the requests of each customer in this minute.
func (c *Config) handle(r Request, used map[string]int, day string) (status int) {
	defer func() {
		if recover() != nil {
			status = 500
		}
	}()
	for _, rule := range c.Rules {
		if rule.From > day || !strings.HasPrefix(r.Path, rule.Prefix) {
			continue
		}
		var res *result
		if !slices.Contains(c.Off, rule.Name) {
			if rule.Action == "block" {
				return 403
			}
			res = &result{rules: len(rule.Run)}
		}
		// FLAWED: if a rule that runs others has been switched off, res is nil. The switch has often
		// been used, but never for a rule of this kind.
		if rule.Action == "run" && res.rules > 5 {
			return 403
		}
	}
	used[r.Customer]++
	if n := c.Limits[r.Customer]; n > 0 && used[r.Customer] > n {
		return 429
	}
	if r.Took >= c.TimeoutMS {
		return 504
	}
	return 200
}

func (c *Config) backend(r Request) string {
	for _, name := range slices.Sorted(maps.Keys(c.Share)) {
		if r.Dice -= c.Share[name]; r.Dice < 0 {
			return name
		}
	}
	return "old"
}

type instance struct {
	conf  *Config // nil: it couldn't read the file and has stopped
	fresh bool    // has the new file
}

// minute sends the requests of a minute through all instances, and says how many of them have
// failed or were refused, for instances with the old and with the new file.
func minute(requests []Request, fleet []instance, day string) (failed, total [2]int) {
	used, load := map[string]int{}, map[string]int{}
	for i, r := range requests {
		in := fleet[i%len(fleet)]
		kind := 0
		if in.fresh {
			kind = 1
		}
		total[kind]++
		status := 502
		if in.conf != nil {
			status = in.conf.handle(r, used, day)
			if status == 200 {
				b := in.conf.backend(r)
				if load[b]++; load[b] > room[b] {
					status = 503
				}
			}
		}
		if status != 200 {
			failed[kind]++
		}
	}
	return failed, total
}

func record(n int) []Request {
	rng := rand.New(rand.NewPCG(1, 2))
	all := make([]Request, n)
	for i := range all {
		r := Request{Customer: fmt.Sprint("customer-", 2+rng.IntN(2000)), Dice: rng.IntN(100),
			Took: int(40 * math.Exp(rng.NormFloat64()*0.8))}
		if rng.IntN(200) == 0 {
			r.Customer = "customer-1" // half a percent: the largest one
		}
		switch d := rng.IntN(1000); {
		case d < 3:
			r.Path = "/admin/users"
		case d < 23:
			r.Path = "/static/logo.png"
		case d < 303:
			r.Path = "/shop/eu/cart"
		case d < 550:
			r.Path = "/shop/us/cart"
		default:
			r.Path = "/api/orders"
		}
		all[i] = r
	}
	return all
}

// check looks at a new file. An error stops it, or asks a person whether it's meant that way.
type check struct {
	name string
	run  func(s *setting, old *Config, file []byte) string // "" if everything looks fine
}

type setting struct {
	requests []Request
	day      string
	versions []int // of the program, one for each instance
	order    []int // in which the instances get the file
}

var checks = []check{
	{"form", func(_ *setting, _ *Config, b []byte) string {
		var c Config
		if err := strict(b, &c); err != nil {
			return "x"
		}
		if c.Share == nil || c.Features == nil || c.Rules == nil {
			return "x"
		}
		return ""
	}},
	{"ranges", func(_ *setting, _ *Config, b []byte) string {
		var c Config
		if json.Unmarshal(b, &c) != nil || c.TimeoutMS < 100 || c.TimeoutMS > 60_000 {
			return "x"
		}
		sum := 0
		for _, n := range c.Share {
			sum += n
		}
		for _, n := range c.Limits {
			if n < 1 {
				return "x"
			}
		}
		if sum != 100 {
			return "x"
		}
		return ""
	}},
	{"program", func(s *setting, _ *Config, b []byte) string {
		for _, v := range slices.Compact(slices.Sorted(slices.Values(s.versions))) {
			if _, err := load(v, b); err != nil {
				return "x"
			}
		}
		return ""
	}},
	{"compared", func(_ *setting, old *Config, b []byte) string {
		var c Config
		if json.Unmarshal(b, &c) != nil {
			return "x"
		}
		length := func(a, b int) bool { d := a - b; return max(d, -d) >= 3 && float64(max(d, -d)) > 0.3*float64(a) }
		number := func(a, b int) bool { return a > 5*b || b > 5*a }
		if length(len(old.Features), len(c.Features)) || length(len(old.Rules), len(c.Rules)) ||
			length(len(old.Limits), len(c.Limits)) || number(old.TimeoutMS, c.TimeoutMS) {
			return "x"
		}
		for k, n := range c.Share {
			if number(old.Share[k], n) {
				return "x"
			}
		}
		for k, n := range c.Limits {
			if old.Limits[k] > 0 && number(old.Limits[k], n) {
				return "x"
			}
		}
		return ""
	}},
	{"replay", func(s *setting, old *Config, b []byte) string {
		c, err := load(2, b)
		if err != nil {
			return "x"
		}
		a, z, differ := map[string]int{}, map[string]int{}, 0
		for _, r := range s.requests {
			if old.handle(r, a, s.day) != c.handle(r, z, s.day) {
				differ++
			}
		}
		if differ*1000 > len(s.requests) { // more than one in a thousand
			return "x"
		}
		return ""
	}},
	{"steps", func(s *setting, old *Config, b []byte) string {
		step, _ := s.steps(old, b)
		return step
	}},
}

// steps gives the file to 1, 10, 50 and 100% of the instances. Every minute, those that have it are
// compared with those that don't. One point more errors, and all of them go back.
func (s *setting) steps(old *Config, b []byte) (noticed string, failures int) {
	for _, percent := range []int{1, 10, 50, 100} {
		fleet := s.fleet(old, b, percent)
		for range 10 {
			failed, total := minute(s.requests, fleet, s.day)
			failures += failed[0] + failed[1]
			before := float64(failed[0]) / float64(max(1, total[0]))
			if percent == 100 {
				before = 0.003 // what's normal: the visitors of /admin
			}
			if float64(failed[1])/float64(total[1]) > before+0.01 {
				return fmt.Sprintf("%d%%", percent), failures
			}
		}
	}
	return "", failures
}

func (s *setting) fleet(old *Config, b []byte, percent int) []instance {
	fleet := make([]instance, len(s.versions))
	for i := range fleet {
		fleet[i] = instance{conf: old}
	}
	for _, i := range s.order[:len(s.order)*percent/100] {
		c, _ := load(s.versions[i], b)
		fleet[i] = instance{c, true}
	}
	return fleet
}

func write(c *Config) []byte {
	b, _ := json.MarshalIndent(c, "", " ") // Can't fail with these types.
	return b
}

func good() *Config {
	c := &Config{V1: V1{TimeoutMS: 2000, Share: map[string]int{"old": 90, "new": 10},
		Limits: map[string]int{"customer-1": 5000}, Off: []string{}}}
	for i := range 60 {
		c.Features = append(c.Features, fmt.Sprint("feature-", i))
	}
	for i := range 20 {
		c.Limits[fmt.Sprint("customer-", 100+i)] = 1000
	}
	c.Rules = []Rule{{Name: "admin", Prefix: "/admin/", Action: "block"},
		{Name: "eu", Prefix: "/shop/eu/", Action: "run", Run: []string{"tax", "cookies"}}}
	for i := range 8 {
		c.Rules = append(c.Rules, Rule{Name: fmt.Sprint("bot-", i), Prefix: fmt.Sprintf("/wp-%d/", i), Action: "block"})
	}
	return c
}

type change struct {
	name string
	edit func(c *Config) []byte
}

func edit(f func(c *Config)) func(c *Config) []byte {
	return func(c *Config) []byte { f(c); return write(c) }
}

var wrong = []change{
	{"the file is cut in half", func(c *Config) []byte { b := write(c); return b[:len(b)/2] }},
	{"timeout_ms instead of timeoutMs", func(c *Config) []byte {
		return bytes.Replace(write(c), []byte(`"timeoutMs"`), []byte(`"timeout_ms"`), 1)
	}},
	{"seconds instead of milliseconds", edit(func(c *Config) { c.TimeoutMS = 2 })},
	{"every feature is in it twice", edit(func(c *Config) { c.Features = append(c.Features, c.Features...) })},
	{"a backend that doesn't exist", edit(func(c *Config) { c.Share = map[string]int{"old": 90, "nwe": 10} })},
	{"a field that version 1 doesn't know", edit(func(c *Config) { c.Region = "eu" })},
	{"90 and 10 are the wrong way round", edit(func(c *Config) { c.Share = map[string]int{"old": 10, "new": 90} })},
	{"a rule for /a instead of /admin", edit(func(c *Config) { c.Rules[0].Prefix = "/a" })},
	{"a switch that was never used like this", edit(func(c *Config) { c.Off = append(c.Off, "eu") })},
	{"5000 becomes 5, for one customer", edit(func(c *Config) { c.Limits["customer-1"] = 5 })},
	{"the list of rules is empty", edit(func(c *Config) { c.Rules = []Rule{} })},
	{"blocks everything, from January 1", edit(func(c *Config) {
		c.Rules = append(c.Rules, Rule{Name: "maintenance", Prefix: "/", Action: "block", From: "2027-01-01"})
	})},
}

// right are ordinary changes. A check that complains about these will soon be clicked away.
var right = []change{
	{"five more features", edit(func(c *Config) { c.Features = append(c.Features, "a", "b", "c", "d", "e") })},
	{"twenty more features", edit(func(c *Config) {
		for i := range 20 {
			c.Features = append(c.Features, fmt.Sprint("more-", i))
		}
	})},
	{"one more rule", edit(func(c *Config) { c.Rules = append(c.Rules, Rule{Name: "x", Prefix: "/x/", Action: "block"}) })},
	{"an old rule is gone", edit(func(c *Config) { c.Rules = c.Rules[:9] })},
	{"a customer pays for more: 1000 to 2000", edit(func(c *Config) { c.Limits["customer-100"] = 2000 })},
	{"a customer pays for a lot more: 1000 to 20000", edit(func(c *Config) { c.Limits["customer-101"] = 20_000 })},
	{"a new customer", edit(func(c *Config) { c.Limits["customer-300"] = 1000 })},
	{"timeout 2 s to 3 s", edit(func(c *Config) { c.TimeoutMS = 3000 })},
	{"the new backend gets 20%", edit(func(c *Config) { c.Share = map[string]int{"old": 80, "new": 20} })},
	{"/static moves away and is blocked", edit(func(c *Config) {
		c.Rules = append(c.Rules, Rule{Name: "static", Prefix: "/static/", Action: "block"})
	})},
}
