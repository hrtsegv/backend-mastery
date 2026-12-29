// Package orders is pull request 3 of the chapter about code review, after the change.
//
// FLAWED: do not copy. The proofs are in orders_test.go. Review it first.
package orders

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

type Order struct {
	ID         string    `json:"id"`
	Customer   string    `json:"-"`
	Created    time.Time `json:"created"`
	TotalCents int64     `json:"total_cents"`
}

// Query is what the store understands: the orders of one customer, newest first, older than Before.
type Query struct {
	Customer string
	Before   time.Time
	Limit    int
}

type Store interface {
	Orders(q Query) ([]Order, error)
}

// cursor says where the next page begins. Clients treat it as a black box.
type cursor struct {
	Customer string    `json:"c"`
	Before   time.Time `json:"b"`
}

type page struct {
	Orders []Order `json:"orders"`
	Next   string  `json:"next,omitempty"`
}

// List answers GET /orders?limit=20&cursor=…. The middleware has checked who's asking.
func List(store Store, who func(*http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := 20
		if s := r.FormValue("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > 100 {
				http.Error(w, "limit must be between 1 and 100", http.StatusBadRequest)
				return
			}
			limit = n
		}
		at := cursor{Customer: who(r), Before: time.Now().Add(time.Minute)} // clocks differ a little
		if s := r.FormValue("cursor"); s != "" {
			raw, err := base64.RawURLEncoding.DecodeString(s)
			if err != nil || json.Unmarshal(raw, &at) != nil {
				http.Error(w, "bad cursor", http.StatusBadRequest)
				return
			}
		}
		found, err := store.Orders(Query{at.Customer, at.Before, limit})
		if err != nil {
			http.Error(w, "try again later", http.StatusInternalServerError)
			return
		}
		out := page{Orders: found}
		if len(found) == limit {
			at.Before = found[limit-1].Created
			raw, _ := json.Marshal(at)
			out.Next = base64.RawURLEncoding.EncodeToString(raw)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	}
}
