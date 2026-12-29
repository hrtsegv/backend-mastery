package orders

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

type memory []Order // newest first

func (m memory) Orders(q Query) (found []Order, _ error) {
	for _, o := range m {
		if o.Customer == q.Customer && o.Created.Before(q.Before) && len(found) < q.Limit {
			found = append(found, o)
		}
	}
	return found, nil
}

func get(t *testing.T, m memory, who, query string) (p page, raw string) {
	w := httptest.NewRecorder()
	List(m, func(*http.Request) string { return who })(w, httptest.NewRequest("GET", "/orders?"+query, nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	raw = w.Body.String()
	json.Unmarshal(w.Body.Bytes(), &p)
	return p, raw
}

func all(t *testing.T, m memory, who string, limit int) (seen int) {
	for next := ""; ; {
		p, _ := get(t, m, who, fmt.Sprintf("limit=%d&cursor=%s", limit, url.QueryEscape(next)))
		seen += len(p.Orders)
		if next = p.Next; next == "" {
			return seen
		}
	}
}

func orders(n int, distance time.Duration) (m memory) {
	for i := range n {
		m = append(m, Order{fmt.Sprint("o-", i), "ann", time.Unix(1e9, 0).Add(-time.Duration(i) * distance), 1000})
	}
	return m
}

// The test that came with the pull request.
func TestAllPagesTogether(t *testing.T) {
	if n := all(t, orders(95, time.Second), "ann", 20); n != 95 {
		t.Fatal(n)
	}
}

func TestProofACursorOpensForeignOrders(t *testing.T) {
	made := base64.RawURLEncoding.EncodeToString([]byte(`{"c":"ann","b":"2100-01-01T00:00:00Z"}`))
	p, _ := get(t, orders(5, time.Second), "mallory", "cursor="+made)
	if len(p.Orders) != 5 {
		t.Fatal("the finding isn't true any more:", p)
	}
	t.Log("mallory is logged in as mallory and sees", len(p.Orders), "orders of ann")
}

func TestProofSameTimeIsSkipped(t *testing.T) {
	m := orders(95, 0) // an import: all at the same moment
	if n := all(t, m, "ann", 20); n != 20 {
		t.Fatal("the finding isn't true any more:", n)
	}
	t.Log("95 orders from an import, and the pages show 20")
}

func TestProofTheOldAppShowsZero(t *testing.T) {
	_, raw := get(t, orders(1, 0), "ann", "")
	var app struct { // what the app from last year reads
		Orders []struct {
			Total int64 `json:"total"`
		} `json:"orders"`
	}
	if err := json.Unmarshal([]byte(raw), &app); err != nil || app.Orders[0].Total != 0 {
		t.Fatal("the finding isn't true any more:", err, app)
	}
	t.Log("the old app reads an order of 1000 cents without an error, and shows", app.Orders[0].Total)
}
