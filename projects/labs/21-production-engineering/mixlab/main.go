// Mixlab is the time during a rollout: two versions of a shop, one store, one customer. The
// customer makes seven requests, and each goes to the old or to the new version. That's 128 ways
// through the shop. Both versions are correct if they're alone.
//
//	go run ./21-production-engineering/mixlab
//	go run ./21-production-engineering/mixlab -show idempotency    one way that fails, step by step
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
)

// Eight changes. In each one, the new version still understands everything that the old one has
// written, because its author has thought of that.
var changes = []struct{ name, what string }{
	{"field", "a new field in the stored order"},
	{"rename", "a field of the stored order is renamed"},
	{"status", "a new status"},
	{"cookie", "the session cookie has a new format"},
	{"cache", "the cache entry has a new format"},
	{"assets", "the page asks for a file with a new name"},
	{"idempotency", "the key for repeated payments contains more"},
	{"rounding", "the tax is rounded in another way"},
}

// version is one release of the shop. For each change, it can understand the new form, and it
// can write it. The old version does neither, the new one both.
type version struct {
	name       string
	change     string
	understand bool
	write      bool
	*world
}

// world is what both versions share, and what outlives a request.
type world struct {
	orders  map[string]string // JSON
	cache   map[string]string
	files   map[string]bool // where all instances can reach them
	charged map[string]int  // payments, by key
}

func (v version) new(change string) bool   { return v.change == change && v.write }
func (v version) knows(change string) bool { return v.change == change && v.understand }

type order struct {
	Qty      int     `json:"qty,omitempty"`
	Quantity int     `json:"quantity,omitempty"` // only after "rename"
	Note     *string `json:"note,omitempty"`     // only after "field"
	Status   string  `json:"status"`
}

func (v version) load() (o order) {
	json.Unmarshal([]byte(v.orders["1"]), &o)
	if !v.knows("field") {
		o.Note = nil // The struct of this version has no such field, so it's dropped here.
	}
	if v.knows("rename") && o.Quantity > 0 {
		o.Qty = o.Quantity
	}
	o.Quantity = 0
	return o
}

func (v version) save(o order) {
	if v.new("rename") {
		o.Qty, o.Quantity = 0, o.Qty
	}
	b, _ := json.Marshal(o)
	v.orders["1"] = string(b)
}

// price comes from the cache if it's there. A pair costs 12.55 plus 19% tax.
func (v version) price() (cents int, ok bool) {
	entry, hit := v.cache["price/shoes"]
	if !hit {
		entry = "1255"
		if v.new("cache") {
			entry = `{"cents":1255,"currency":"EUR"}`
		}
		v.cache["price/shoes"] = entry
	}
	if n, err := strconv.Atoi(entry); err == nil {
		return n, true
	}
	var p struct{ Cents int }
	if !v.knows("cache") || json.Unmarshal([]byte(entry), &p) != nil {
		return 0, false
	}
	return p.Cents, true
}

// total rounds the tax for the whole order, or for each pair. For 3 pairs, that's 44.80 or 44.79.
func (v version) total(o order, perPair bool) (cents int, ok bool) {
	p, ok := v.price()
	if perPair {
		return o.Qty * int(math.Round(float64(p)*1.19)), ok
	}
	return int(math.Round(float64(o.Qty*p) * 1.19)), ok
}

func (v version) session(r *http.Request) bool {
	c, err := r.Cookie("session")
	return err == nil && (c.Value == "customer-7" || v.knows("cookie") && c.Value == "v2.customer-7")
}

func (v version) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/page" {
		value, file := "customer-7", "app.old.js"
		if v.new("cookie") {
			value = "v2.customer-7"
		}
		if v.new("assets") {
			file = "app.new.js"
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: value})
		fmt.Fprintf(w, `<script src="/%s"></script>`, file)
		if v.new("field") {
			fmt.Fprint(w, `<input name="note">`)
		}
		return
	}
	if strings.HasSuffix(r.URL.Path, ".js") {
		// Each version contains its own file, and the new one also the old file.
		if name := r.URL.Path[1:]; !(name == "app.old.js" || v.new("assets") || v.files[name]) {
			w.WriteHeader(404)
		}
		return
	}
	if !v.session(r) {
		w.WriteHeader(401)
		return
	}
	o := v.load()
	switch r.Method + " " + r.URL.Path {
	case "PUT /order":
		var in struct {
			Qty  int
			Note *string
		}
		json.NewDecoder(r.Body).Decode(&in)
		o = order{Qty: in.Qty, Status: "new"}
		if v.knows("field") {
			o.Note = in.Note
		}
		if v.new("status") {
			o.Status = "reserved"
		}
		v.save(o)
	case "PATCH /order":
		json.NewDecoder(r.Body).Decode(&struct{ Qty *int }{&o.Qty})
		v.save(o) // the whole order, as this version knows it
	case "POST /pay":
		// The browser sends the sum that the customer has seen.
		seen, _ := strconv.Atoi(r.FormValue("cents"))
		sum, ok := v.total(o, false)
		other, _ := v.total(o, true)
		if !ok {
			w.WriteHeader(500)
			return
		}
		if seen != sum && !(v.knows("rounding") && seen == other) {
			w.WriteHeader(409) // "The price has changed"
			return
		}
		if o.Status == "paid" || o.Status != "new" && !(v.knows("status") && o.Status == "reserved") {
			w.WriteHeader(409)
			return
		}
		// Whoever pays again with the same key gets the first answer again.
		key, more := "order-1", "order-1/EUR"
		if v.charged[key] == 0 && (!v.knows("idempotency") || v.charged[more] == 0) {
			if v.new("idempotency") {
				key = more
			}
			v.charged[key] += seen
		}
		return
	}
	sum, ok := v.total(o, v.new("rounding"))
	if !ok {
		w.WriteHeader(500)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"order": o, "cents": sum})
}

// customer goes through the shop. Request i goes to way[i]. It returns what went wrong.
func customer(way []version, show bool) string {
	cookie, step, typed := "", 0, false
	ask := func(method, path, body string) (int, string) {
		v := way[step]
		step++
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		v.ServeHTTP(w, r)
		if c := w.Header().Get("Set-Cookie"); c != "" {
			cookie = c
		}
		if show {
			fmt.Printf("  %-4s %-6s %-12s %-22s %d %s\n", v.name, method, path, body, w.Code, strings.TrimSpace(w.Body.String()))
		}
		return w.Code, w.Body.String()
	}
	_, page := ask("GET", "/page", "")
	file := strings.Split(page, `"`)[1]
	if code, _ := ask("GET", file, ""); code != 200 {
		return "a broken page"
	}
	body := `{"qty":1}`
	if typed = strings.Contains(page, "note"); typed {
		body = `{"qty":1,"note":"ring"}`
	}
	refused := func(code int) string {
		return map[int]string{401: "logged out", 409: "can't pay", 500: "an error"}[code]
	}
	if code, _ := ask("PUT", "/order", body); code != 200 {
		return refused(code)
	}
	code, answer := ask("PATCH", "/order", `{"qty":3}`)
	if code != 200 {
		return refused(code)
	}
	var seen struct {
		Order order
		Cents int
	}
	json.Unmarshal([]byte(answer), &seen)
	// The first answer to the payment gets lost, so the browser asks again.
	for range 2 {
		if code, _ := ask("POST", "/pay", fmt.Sprint("cents=", seen.Cents)); code != 200 {
			return refused(code)
		}
	}
	w := way[0].world
	switch n := len(w.charged); {
	case n > 1:
		return "paid twice"
	case w.charged["order-1"]+w.charged["order-1/EUR"] < 4000:
		return "paid too little"
	}
	code, answer = ask("GET", "/order", "")
	if code != 200 {
		return refused(code)
	}
	json.Unmarshal([]byte(answer), &seen)
	switch {
	case typed && seen.Order.Note == nil:
		return "the note is gone"
	case seen.Order.Qty != 3:
		return "a wrong order"
	}
	return ""
}

const requests = 7

// all sends a customer through each of the 128 ways and counts what goes wrong.
func all(a, b version) (bad int, what map[string]int, first int) {
	what, first = map[string]int{}, -1
	for mask := range 1 << requests {
		if s := customer(way(a, b, mask), false); s != "" {
			bad++
			what[s]++
			if first < 0 {
				first = mask
			}
		}
	}
	return bad, what, first
}

func way(a, b version, mask int) (w []version) {
	a.world = &world{orders: map[string]string{}, cache: map[string]string{},
		files: map[string]bool{}, charged: map[string]int{}}
	b.world = a.world
	if a.knows("assets") || a.name == "old" && b.name == "ready" {
		a.files["app.new.js"] = true // Prepared means here: the new file is already there.
	}
	for i := range requests {
		w = append(w, []version{a, b}[mask>>i&1])
	}
	return w
}

func main() {
	show := flag.String("show", "", "a change, to see one way that fails")
	flag.Parse()
	if *show == "" {
		fmt.Printf("Ways through the shop that go wrong, of 128\n\n")
	}
	header := fmt.Sprintf("%-44s %4s %4s %8s %-16s %10s %10s %8s %9s\n",
		"Change", "old", "new", "old+new", "", "old+ready", "ready+new", "to find", "way back")
	total := 0
	if *show == "" {
		fmt.Print(header)
	}
	for _, c := range changes {
		old := version{name: "old", change: c.name}
		ready := version{name: "ready", change: c.name, understand: true}
		new := version{name: "new", change: c.name, understand: true, write: true}
		if *show != "" {
			if *show == c.name {
				_, _, first := all(old, new)
				fmt.Println("  ->", customer(way(old, new, first), true))
				return
			}
			continue
		}
		x, _, _ := all(old, old)
		y, _, _ := all(new, new)
		mixed, what, _ := all(old, new)
		p, _, _ := all(old, ready)
		q, _, _ := all(ready, new)
		var kinds []string
		for k := range what {
			kinds = append(kinds, k)
		}
		slices.Sort(kinds)
		back := 0 // of the six moments at which the new version can be taken away again
		for k := 1; k < requests; k++ {
			if customer(way(old, new, 1<<k-1), false) != "" {
				back++
			}
		}
		// How many customers on random ways find it in 99 of 100 cases?
		need := math.Ceil(math.Log(.01) / math.Log(1-float64(mixed)/128))
		fmt.Printf("%-44s %4d %4d %8d %-16s %10d %10d %8.0f %4d of 6\n",
			c.what, x, y, mixed, strings.Join(kinds, ", "), p, q, need, back)
		total += mixed
	}
	if *show != "" {
		fmt.Println("No such change:", *show)
		return
	}
	fmt.Printf("\nEach version alone: no way fails. Mixed: %d of %d\n", total, len(changes)<<requests)
}
