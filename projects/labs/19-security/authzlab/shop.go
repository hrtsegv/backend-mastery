package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// bugs are twelve ways to forget the question "may this user do this with this object?".
// One is switched on at a time.
var bugs = []string{
	"an invoice by its number, without looking at the owner",
	"the list believes ?customer= in the URL",
	"/customers/7/invoices/12 checks the 7, but not the 12",
	"a list of numbers: only the first is checked",
	"a cached answer, without the user in the key",
	"the export runs with the worker's rights",
	"403 for foreign numbers, 404 for unknown ones",
	"the search counts everybody's hits",
	"PATCH /me writes every field, also the role",
	"somebody who may only read can pay",
	"delete is only missing in the user interface",
	"the admin page is only missing in the menu",
}

const (
	byNumber = iota
	listParam
	nested
	batch
	cached
	export
	exists
	count
	patch
	readerPays
	readerDeletes
	adminPage
	none = -1
)

type user struct {
	Name, Role string // reader, clerk, admin
	Customer   int
	Mail       string
}

type invoice struct {
	ID, Customer int
	Text         string
	Status       string
}

type shop struct {
	mu       sync.Mutex
	bug      int
	scoped   bool // the data layer only returns rows of the user's own customer
	users    map[string]*user
	invoices []*invoice
	cache    map[string]string
	exports  []string
}

func newShop(bug int, scoped bool) *shop {
	s := &shop{bug: bug, scoped: scoped, cache: map[string]string{}, users: map[string]*user{
		"alice": {"alice", "clerk", 7, "alice@seven.example"},
		"rita":  {"rita", "reader", 7, "rita@seven.example"},
		"bob":   {"bob", "clerk", 8, "bob@eight.example"},
		"root":  {"root", "admin", 0, "root@shop.example"},
	}}
	for i := range 6 { // 10, 12, 14 belong to customer 7, the others to customer 8
		c := 7 + i%2
		s.invoices = append(s.invoices, &invoice{10 + i, c, fmt.Sprintf("SECRET-OF-%d chair", c), "open"})
	}
	return s
}

// rows is the data layer. With scoped, it asks who's asking, whatever the handler has forgotten.
func (s *shop) rows(u *user) []*invoice {
	if !s.scoped || u.Role == "admin" {
		return s.invoices
	}
	var out []*invoice
	for _, i := range s.invoices {
		if i.Customer == u.Customer {
			out = append(out, i)
		}
	}
	return out
}

func (s *shop) find(u *user, id int) *invoice {
	for _, i := range s.rows(u) {
		if i.ID == id {
			return i
		}
	}
	return nil
}

func owns(u *user, i *invoice) bool { return i.Customer == u.Customer || u.Role == "admin" }

func (s *shop) handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, f func(u *user, w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			u := s.users[r.Header.Get("User")] // stands for a session that has been checked
			if u == nil {
				http.Error(w, "log in first", http.StatusUnauthorized)
				return
			}
			f(u, w, r)
		})
	}
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	no := func(w http.ResponseWriter) { http.Error(w, "not found", http.StatusNotFound) }
	id := func(r *http.Request) int { n, _ := strconv.Atoi(r.PathValue("id")); return n }

	handle("GET /invoices/{id}", func(u *user, w http.ResponseWriter, r *http.Request) {
		if s.bug == cached {
			if c, ok := s.cache[r.URL.Path]; ok {
				fmt.Fprint(w, c)
				return
			}
		}
		i := s.find(u, id(r))
		if i != nil && s.bug == exists && !owns(u, i) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if i == nil || s.bug != byNumber && !owns(u, i) {
			no(w)
			return
		}
		b, _ := json.Marshal(i)
		s.cache[r.URL.Path] = string(b)
		w.Write(b)
	})
	handle("GET /invoices", func(u *user, w http.ResponseWriter, r *http.Request) {
		c := u.Customer
		if q, err := strconv.Atoi(r.FormValue("customer")); err == nil && s.bug == listParam {
			c = q
		}
		var out []*invoice
		for _, i := range s.rows(u) {
			if i.Customer == c {
				out = append(out, i)
			}
		}
		reply(w, out)
	})
	handle("GET /customers/{customer}/invoices/{id}", func(u *user, w http.ResponseWriter, r *http.Request) {
		c, _ := strconv.Atoi(r.PathValue("customer"))
		i := s.find(u, id(r))
		if c != u.Customer || i == nil || s.bug != nested && i.Customer != c {
			no(w)
			return
		}
		reply(w, i)
	})
	handle("GET /batch", func(u *user, w http.ResponseWriter, r *http.Request) {
		var out []*invoice
		for n, t := range strings.Split(r.FormValue("ids"), ",") {
			k, _ := strconv.Atoi(t)
			i := s.find(u, k)
			if i == nil || !owns(u, i) && (s.bug != batch || n == 0) {
				no(w)
				return
			}
			out = append(out, i)
		}
		reply(w, out)
	})
	handle("GET /search", func(u *user, w http.ResponseWriter, r *http.Request) {
		n, all := 0, s.rows(u)
		for _, i := range all {
			if strings.Contains(i.Text, r.FormValue("q")) && (s.bug == count || owns(u, i)) {
				n++
			}
		}
		reply(w, map[string]int{"hits": n})
	})
	handle("POST /exports", func(u *user, w http.ResponseWriter, r *http.Request) {
		c, _ := strconv.Atoi(r.FormValue("customer"))
		if s.bug != export && c != u.Customer {
			no(w)
			return
		}
		out := ""
		for _, i := range s.rows(s.users["root"]) { // a worker does this later, with its own rights
			if i.Customer == c {
				out += i.Text + "\n"
			}
		}
		fmt.Fprint(w, out)
	})
	handle("PATCH /me", func(u *user, w http.ResponseWriter, r *http.Request) {
		if s.bug == patch {
			json.NewDecoder(r.Body).Decode(u)
			return
		}
		var in struct{ Mail string }
		json.NewDecoder(r.Body).Decode(&in)
		u.Mail = in.Mail
	})
	change := func(forgotten int, status string) func(*user, http.ResponseWriter, *http.Request) {
		return func(u *user, w http.ResponseWriter, r *http.Request) {
			i := s.find(u, id(r))
			if i == nil || !owns(u, i) || u.Role == "reader" && s.bug != forgotten {
				no(w)
				return
			}
			i.Status = status
		}
	}
	handle("POST /invoices/{id}/pay", change(readerPays, "paid"))
	handle("DELETE /invoices/{id}", change(readerDeletes, "deleted"))
	handle("GET /admin/customers", func(u *user, w http.ResponseWriter, r *http.Request) {
		if u.Role != "admin" && s.bug != adminPage {
			no(w)
			return
		}
		var names []string
		for _, x := range s.users {
			names = append(names, x.Mail)
		}
		slices.Sort(names)
		reply(w, names)
	})
	return mux
}
