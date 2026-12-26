// Command contractlab changes an API in thirteen ways and asks three kinds of checks whether
// the change is dangerous. Two real consumers say afterwards what was right.
//
//	go run ./18-testing/contractlab    # 1 s
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
)

// change is one version of the provider: a few answers, and what its schema says.
type change struct {
	name   string
	edit   func(p *provider)
	schema map[string]string // field → type. Only what differs from the old one. "": removed
}

type provider struct {
	order   map[string]any // the answer to GET /orders/1
	missing int            // the status for an unknown order
	maxQty  int            // POST /orders accepts at most this many
}

func old() *provider {
	return &provider{
		order: map[string]any{
			"id": "1", "status": "paid", "total_cents": 2290, "paid_at": "2026-12-26T10:00:00Z",
			"lines": []any{map[string]any{"sku": "b", "qty": 1}, map[string]any{"sku": "a", "qty": 2}}, "note": "ring twice",
		},
		missing: 404, maxQty: 100,
	}
}

var oldSchema = map[string]string{
	"id": "string", "status": "enum(open,paid)", "total_cents": "integer", "paid_at": "date-time", "lines": "array", "note": "string",
	"POST qty": "1..100", "404": "documented",
}

var changes = []change{
	{"a new field", func(p *provider) { p.order["currency"] = "EUR" }, map[string]string{"currency": "string"}},
	{"a field that nobody uses is removed", func(p *provider) { delete(p.order, "note") }, map[string]string{"note": ""}},
	{"a used field is removed", func(p *provider) { delete(p.order, "paid_at") }, map[string]string{"paid_at": ""}},
	{"a field is renamed", func(p *provider) { p.order["total"] = p.order["total_cents"]; delete(p.order, "total_cents") }, map[string]string{"total_cents": "", "total": "integer"}},
	{"a number becomes a text", func(p *provider) { p.order["total_cents"] = "2290" }, map[string]string{"total_cents": "string"}},
	{"a field may be null now", func(p *provider) { p.order["paid_at"] = nil }, map[string]string{"paid_at": "date-time|null"}},
	{"a new value for the status", func(p *provider) { p.order["status"] = "partly_paid" }, map[string]string{"status": "enum(open,paid,partly_paid)"}},
	{"cents become euros, same name", func(p *provider) { p.order["total_cents"] = 23 }, nil},
	{"the time is local, without a zone", func(p *provider) { p.order["paid_at"] = "2026-12-26T12:00:00" }, nil},
	{"the lines come in another order", func(p *provider) { slices.Reverse(p.order["lines"].([]any)) }, nil},
	{"unknown orders give 200 and {}", func(p *provider) { p.missing = 200 }, map[string]string{"404": ""}},
	{"at most 10 pieces instead of 100", func(p *provider) { p.maxQty = 10 }, map[string]string{"POST qty": "1..10"}},
	{"the status is written in capitals", func(p *provider) { p.order["status"] = "PAID" }, nil},
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == "POST":
		var in struct{ Qty int }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Qty < 1 || in.Qty > p.maxQty {
			w.WriteHeader(422)
			return
		}
		w.WriteHeader(201)
	case r.URL.Path == "/orders/1":
		json.NewEncoder(w).Encode(p.order)
	default:
		w.WriteHeader(p.missing)
		fmt.Fprint(w, "{}")
	}
}

// The consumers. Each returns what goes wrong for its users, or "".

// invoice prints bills. It needs the sum and the time of the payment, and it's strict.
func invoice(url string) string {
	var o struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Total  *int   `json:"total_cents"`
		PaidAt string `json:"paid_at"`
	}
	if _, err := get(url+"/orders/1", &o); err != nil {
		return "crashes: " + err.Error()
	}
	switch {
	case o.Total == nil:
		return "a bill without a sum"
	case *o.Total != 2290:
		return fmt.Sprintf("a bill of %d.%02d instead of 22.90", *o.Total/100, *o.Total%100)
	case o.Status != "paid":
		return "sends a reminder although it's paid"
	case !strings.HasSuffix(o.PaidAt, "Z"):
		return "the wrong time of the payment, or none"
	}
	return ""
}

// warehouse packs. It needs the lines, asks for orders that may not exist, and orders 50.
func warehouse(url string) string {
	var o struct {
		Lines []struct {
			SKU string
			Qty int
		}
	}
	if _, err := get(url+"/orders/1", &o); err != nil {
		return "crashes: " + err.Error()
	}
	if len(o.Lines) != 2 {
		return "packs nothing"
	}
	if o.Lines[0].SKU != "b" { // it relies on "first in, first packed". Nobody has promised that
		return "packs the wrong box first"
	}
	if code, _ := get(url+"/orders/unknown", &o); code != 404 {
		return "packs an empty parcel for an order that doesn't exist"
	}
	res, err := http.Post(url+"/orders", "application/json", strings.NewReader(`{"qty":50}`))
	if err != nil || res.StatusCode != 201 {
		return "can't order 50 pieces any more"
	}
	return ""
}

func get(url string, to any) (int, error) {
	res, err := http.Get(url)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, json.Unmarshal(b, to)
}

// The checks. Each returns true if it raises an alarm.

// The provider's own tests aren't among them: whoever changes the answer on purpose changes
// the test in the same commit.

// schemaDiff compares the descriptions, like oasdiff or `buf breaking`: removing something,
// changing a type, a new value in an answer, a stricter limit in a request.
func schemaDiff(c change, _ string) bool {
	for field, now := range c.schema {
		if before, ok := oldSchema[field]; ok && before != now {
			return true
		}
	}
	return false
}

// A contract is what a consumer has written down about what it uses. The provider replays the
// requests and looks at the shape of the answers.
type contract struct {
	consumer, method, path, body string
	status                       int
	fields                       map[string]string // name → a value like this, or one of these
}

var contracts = []contract{
	{"invoice", "GET", "/orders/1", "", 200, map[string]string{"id": "text", "status": "open|paid", "total_cents": "number", "paid_at": "time with zone"}},
	{"warehouse", "GET", "/orders/1", "", 200, map[string]string{"lines": "list"}},
	{"warehouse", "GET", "/orders/unknown", "", 404, nil},
	{"warehouse", "POST", "/orders", `{"qty":50}`, 201, nil},
}

func fits(v any, want string) bool {
	switch v := v.(type) {
	case string:
		switch want {
		case "text":
			return true
		case "time with zone":
			return len(v) == 20 && v[19] == 'Z'
		}
		return slices.Contains(strings.Split(want, "|"), v)
	case float64:
		return want == "number"
	case []any:
		return want == "list"
	}
	return false
}

func verify(_ change, url string) bool {
	for _, c := range contracts {
		req, _ := http.NewRequest(c.method, url+c.path, strings.NewReader(c.body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return true
		}
		var got map[string]any
		json.NewDecoder(res.Body).Decode(&got)
		res.Body.Close()
		if res.StatusCode != c.status {
			return true
		}
		for name, want := range c.fields {
			if !fits(got[name], want) {
				return true
			}
		}
	}
	return false
}

// withExample is the same, and the provider prepares the order from the example: 2 pieces of
// a, 1 of b, 22.90. So the value can be compared, too.
func withExample(c change, url string) bool {
	var o struct {
		Total any `json:"total_cents"`
	}
	get(url+"/orders/1", &o)
	return verify(c, url) || fmt.Sprint(o.Total) != "2290"
}

func main() {
	checks := []struct {
		name string
		run  func(change, string) bool
	}{{"schema diff", schemaDiff}, {"contracts", verify}, {"+ example", withExample}}
	fmt.Printf("%-38s", "change")
	for _, c := range checks {
		fmt.Printf("%13s", c.name)
	}
	fmt.Printf("   what really happens\n")
	hits, misses, alarms := make([]int, len(checks)), make([]int, len(checks)), make([]int, len(checks))
	for _, c := range changes {
		p := old()
		c.edit(p)
		s := httptest.NewServer(p)
		var harm []string
		for name, consumer := range map[string]func(string) string{"invoice": invoice, "warehouse": warehouse} {
			if h := consumer(s.URL); h != "" {
				harm = append(harm, name+": "+h)
			}
		}
		slices.Sort(harm)
		fmt.Printf("%-38s", c.name)
		for i, check := range checks {
			alarm := check.run(c, s.URL)
			cell := "·"
			switch {
			case alarm && harm != nil:
				cell = "alarm"
				hits[i]++
			case alarm:
				cell = "FALSE ALARM"
				alarms[i]++
			case harm != nil:
				cell = "missed"
				misses[i]++
			}
			fmt.Printf("%*s", 13+len(cell)-len([]rune(cell)), cell)
		}
		s.Close()
		if harm == nil {
			harm = []string{"nothing"}
		}
		fmt.Printf("   %s\n", strings.Join(harm, "; "))
	}
	for _, row := range []struct {
		name string
		n    []int
	}{{"right alarms", hits}, {"missed", misses}, {"false alarms", alarms}} {
		fmt.Printf("%-38s", row.name)
		for _, n := range row.n {
			fmt.Printf("%13d", n)
		}
		fmt.Println()
	}
}
