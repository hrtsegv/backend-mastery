// Command authzlab plants twelve missing permission checks into a small API and asks which
// kind of test notices them.
//
//	go run ./19-security/authzlab    # 1 s
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

// A request as one of the users would send it.
type request struct{ user, method, url, body string }

func (s *shop) do(h http.Handler, r request) (int, string) {
	req := httptest.NewRequest(r.method, r.url, strings.NewReader(r.body))
	if r.user != "" {
		req.Header.Set("User", r.user)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// recorded is what alice, a clerk of customer 7, does on a normal day.
var recorded = []request{
	{"alice", "GET", "/invoices/10", ""},
	{"alice", "GET", "/invoices?customer=7", ""},
	{"alice", "GET", "/customers/7/invoices/12", ""},
	{"alice", "GET", "/batch?ids=10,12", ""},
	{"alice", "GET", "/search?q=chair", ""},
	{"alice", "POST", "/exports?customer=7", ""},
	{"alice", "PATCH", "/me", `{"Mail":"new@seven.example"}`},
	{"alice", "POST", "/invoices/10/pay", ""},
	{"alice", "DELETE", "/invoices/14", ""},
	{"root", "GET", "/admin/customers", ""},
}

// foreign says whether the answer for customer 8 contains something of customer 7.
func foreign(body string) bool {
	return strings.Contains(body, "SECRET-OF-7") || strings.Contains(body, "seven.example")
}

func (s *shop) state() string {
	out := ""
	for _, i := range s.invoices {
		if i.Customer == 7 {
			out += i.Status + " "
		}
	}
	return out
}

type check struct {
	name string
	f    func(bug int, scoped bool) bool // has it noticed something?
}

var checks = []check{
	{"functions", func(bug int, scoped bool) bool { // every request works for the one who may
		s := newShop(bug, scoped)
		h := s.handler()
		for _, r := range recorded {
			if code, _ := s.do(h, r); code != 200 {
				return true
			}
		}
		return s.users["alice"].Mail != "new@seven.example" || s.state() != "paid open deleted "
	}},
	{"no login", func(bug int, scoped bool) bool { // nothing works without a session
		s := newShop(bug, scoped)
		h := s.handler()
		for _, r := range recorded {
			r.user = ""
			if code, _ := s.do(h, r); code != 401 {
				return true
			}
		}
		return false
	}},
	{"as somebody else", func(bug int, scoped bool) bool { // bob sends exactly what alice has sent
		s := newShop(bug, scoped)
		h := s.handler()
		for _, r := range recorded {
			s.do(h, r)
			before := s.state()
			r.user = "bob"
			if _, body := s.do(h, r); foreign(body) || s.state() != before {
				return true
			}
		}
		return false
	}},
	{"one number swapped", func(bug int, scoped bool) bool { // bob's own requests, with one number of alice
		own := strings.NewReplacer("10", "11", "12", "13", "14", "15", "7", "8")
		for _, r := range recorded {
			for _, swap := range [][2]string{{"8", "7"}, {"11", "10"}, {"13", "12"}, {"15", "14"}} {
				s := newShop(bug, scoped)
				h := s.handler()
				mine := own.Replace(r.url)
				url := strings.Replace(mine, swap[0], swap[1], 1)
				if url == mine {
					continue
				}
				before := s.state()
				code, body := s.do(h, request{"bob", r.method, url, r.body})
				if foreign(body) || s.state() != before {
					return true
				}
				// An unknown number has to look exactly like a foreign one.
				c2, b2 := s.do(h, request{"bob", r.method, strings.Replace(mine, swap[0], "99", 1), r.body})
				if code != c2 || body != b2 {
					return true
				}
			}
		}
		return false
	}},
	{"with a smaller role", func(bug int, scoped bool) bool { // rita may only read, and nobody is an admin
		s := newShop(bug, scoped)
		h := s.handler()
		for _, r := range recorded {
			before := s.state()
			code, _ := s.do(h, request{"rita", r.method, r.url, r.body})
			if s.state() != before || strings.HasPrefix(r.url, "/admin") && code == 200 {
				return true
			}
		}
		return false
	}},
	{"more fields", func(bug int, scoped bool) bool { // every field of the answer is sent back
		s := newShop(bug, scoped)
		h := s.handler()
		s.do(h, request{"rita", "PATCH", "/me", `{"Mail":"x@seven.example","Role":"admin","Customer":8}`})
		return s.users["rita"].Role != "reader" || s.users["rita"].Customer != 7
	}},
	{"count only", func(bug int, scoped bool) bool { // the numbers mustn't depend on others' data
		a := newShop(bug, scoped)
		_, before := a.do(a.handler(), request{"bob", "GET", "/search?q=chair", ""})
		a.invoices = append(a.invoices, &invoice{16, 7, "SECRET-OF-7 chair", "open"})
		_, after := a.do(a.handler(), request{"bob", "GET", "/search?q=chair", ""})
		return before != after
	}},
}

func table(scoped bool) {
	fmt.Printf("%-56s", "")
	for _, c := range checks {
		fmt.Printf("%20s", c.name)
	}
	fmt.Println()
	found := make([]int, len(checks))
	any := 0
	for bug := none; bug < len(bugs); bug++ {
		name := "(all checks are there)"
		if bug != none {
			name = bugs[bug]
		}
		fmt.Printf("%-56s", name)
		hit := false
		for i, c := range checks {
			s := "·"
			if c.f(bug, scoped) {
				s = "FOUND"
				found[i]++
				hit = true
			}
			fmt.Printf("%20s", s)
		}
		if hit {
			any++
		}
		fmt.Println()
	}
	fmt.Printf("%-56s", fmt.Sprintf("found, of %d (by at least one: %d)", len(bugs), any))
	for _, n := range found {
		fmt.Printf("%20d", n)
	}
	fmt.Println()
}

func main() {
	fmt.Println("1. Twelve forgotten checks, seven kinds of tests")
	fmt.Println()
	table(false)
	fmt.Println("\n2. The same, but the data layer only returns rows of the user's own customer.")
	fmt.Println("   What can still be found is still possible.")
	fmt.Println()
	table(true)
}
