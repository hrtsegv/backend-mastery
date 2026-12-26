package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Five suites for the same service. Each is what a careful person would write at this level.
// They're functions and not `go test` files, because they run once for every planted error.

// checker counts what was checked, and collects what was wrong.
type checker struct {
	n     int
	fails []string
}

func (c *checker) ok(good bool, format string, args ...any) {
	c.n++
	if !good {
		c.fails = append(c.fails, fmt.Sprintf(format, args...))
	}
}

type suite struct {
	name string
	run  func(c *checker, db *pgxpool.Pool, bug int)
}

var ctx = context.Background()

var suites = []suite{
	{"unit", unit}, {"property", property}, {"database", database}, {"handler", handler}, {"end-to-end", endToEnd},
}

// 1. Unit: the price with examples, and the logic with fakes.

type fakeRepo struct{ m map[string]order }

func (f *fakeRepo) create(_ context.Context, o order) error {
	if _, ok := f.m[o.Customer+"/"+o.ID]; ok {
		return errExists
	}
	f.m[o.Customer+"/"+o.ID] = o
	return nil
}
func (f *fakeRepo) get(_ context.Context, customer, id string) (order, error) {
	o, ok := f.m[customer+"/"+id]
	if !ok {
		return o, errNotFound
	}
	return o, nil
}
func (f *fakeRepo) list(context.Context, string, string, int) ([]order, error) { return nil, nil }
func (f *fakeRepo) begin(_ context.Context, customer, id string) (order, error) {
	o, err := f.get(ctx, customer, id)
	if err == nil && o.Status != "open" {
		err = errPaid
	}
	return o, err
}
func (f *fakeRepo) finish(_ context.Context, customer, id, status, payment string) error {
	o := f.m[customer+"/"+id]
	o.Status, o.Payment = status, payment
	f.m[customer+"/"+id] = o
	return nil
}

type fakePayer struct {
	err   error
	calls int
}

func (f *fakePayer) pay(context.Context, string, int64) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return fmt.Sprint("ref-", f.calls), nil
}

func unit(c *checker, _ *pgxpool.Pool, bug int) {
	for _, t := range []struct {
		name    string
		lines   []line
		voucher bool
		want    int64
		err     error
	}{
		{"one line", []line{{"a", 1, 1000}}, false, 1490, nil},
		{"two lines", []line{{"a", 2, 1000}, {"b", 1, 550}}, false, 3040, nil},
		{"with voucher", []line{{"a", 2, 1000}}, true, 2290, nil},
		{"just below free shipping", []line{{"a", 1, 4999}}, false, 5489, nil},
		{"exactly free shipping", []line{{"a", 1, 5000}}, false, 5000, nil},
		{"voucher takes it below", []line{{"a", 1, 5000}}, true, 4990, nil},
		{"no lines", nil, false, 0, errInvalid},
		{"quantity zero", []line{{"a", 0, 1000}}, false, 0, errInvalid},
		{"quantity negative", []line{{"a", 3, 1000}, {"b", -1, 1000}}, false, 0, errInvalid},
	} {
		got, err := total(t.lines, t.voucher, bug)
		c.ok(got == t.want && errors.Is(err, t.err), "price, %s: %d, %v", t.name, got, err)
	}

	now := voucherEnds
	p := &fakePayer{}
	s := &service{repo: &fakeRepo{map[string]order{}}, pay: p, now: func() time.Time { return now }, bug: bug}
	o, err := s.create(ctx, order{Customer: "c", ID: "1", Lines: []line{{"a", 1, 1000}}, Voucher: "XMAS"})
	c.ok(err == nil && o.Total == 1390 && o.Status == "open", "voucher on the last day: %+v, %v", o, err)
	now = now.Add(time.Second)
	o, err = s.create(ctx, order{Customer: "c", ID: "2", Lines: []line{{"a", 1, 1000}}, Voucher: "XMAS"})
	c.ok(err == nil && o.Total == 1490, "voucher one second too late: %+v, %v", o, err)
	_, err = s.create(ctx, order{Customer: "c", ID: "1", Lines: []line{{"a", 1, 1000}}})
	c.ok(errors.Is(err, errExists), "the same ID again: %v", err)

	o, err = s.payOrder(ctx, "c", "1")
	c.ok(err == nil && o.Status == "paid" && o.Payment == "ref-1", "pay: %+v, %v", o, err)
	_, err = s.payOrder(ctx, "c", "1")
	c.ok(errors.Is(err, errPaid) && p.calls == 1, "pay twice: %v, %d calls", err, p.calls)
	p.err = errRefused
	o, err = s.payOrder(ctx, "c", "2")
	c.ok(errors.Is(err, errRefused) && o.Status == "open", "refused: %+v, %v", o, err)
	p.err = context.DeadlineExceeded
	o, err = s.payOrder(ctx, "c", "2")
	c.ok(errors.Is(err, errUnknown) && o.Status == "unclear", "no answer: %+v, %v", o, err)
	_, err = s.payOrder(ctx, "c", "9")
	c.ok(errors.Is(err, errNotFound), "unknown order: %v", err)
}

// 2. Property: random orders, and rules that must hold for all of them.

func property(c *checker, _ *pgxpool.Pool, bug int) {
	r := rand.New(rand.NewPCG(1, 1))
	var split, more, less, sign bool
	for range 2000 {
		lines := make([]line, 1+r.IntN(4))
		for i := range lines {
			lines[i] = line{SKU: fmt.Sprint(i), Qty: 1 + r.IntN(5), Cents: r.Int64N([]int64{100, 10_000, 1_000_000_000}[r.IntN(3)])}
		}
		voucher := r.IntN(2) == 0
		sum, err := total(lines, voucher, bug)
		sign = sign || err != nil || sum <= 0
		// Whether somebody orders 3 pieces in one line or in three must not matter.
		var single []line
		for _, l := range lines {
			for range l.Qty {
				single = append(single, line{l.SKU, 1, l.Cents})
			}
		}
		other, _ := total(single, voucher, bug)
		split = split || other != sum
		// Another article never makes it cheaper, except by saving the shipping.
		bigger, _ := total(append(slices.Clone(lines), line{"x", 1, 1}), voucher, bug)
		more = more || bigger < sum-shipping
		// A voucher never makes it dearer, except by losing the free shipping.
		without, _ := total(lines, false, bug)
		with, _ := total(lines, true, bug)
		less = less || with > without+shipping
	}
	c.ok(!sign, "a price that isn't positive")
	c.ok(!split, "the price depends on how the lines are divided")
	c.ok(!more, "one article more, and it's cheaper")
	c.ok(!less, "the voucher makes it dearer")
}

// 3. Database: the SQL against a real PostgreSQL.

func database(c *checker, db *pgxpool.Pool, bug int) {
	s := &store{db, bug}
	at := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	mk := func(customer, id string) order {
		return order{Customer: customer, ID: id, Lines: []line{{"a", 1, 100}, {"b", 2, 200}}, Total: 990, Status: "open", Created: at}
	}
	want := mk("anna", "1")
	want.Voucher = "XMAS"
	c.ok(s.create(ctx, want) == nil, "create")
	got, err := s.get(ctx, "anna", "1")
	got.Created = got.Created.UTC()
	c.ok(err == nil && fmt.Sprint(got) == fmt.Sprint(want), "read what was written: %+v, %v", got, err)
	c.ok(errors.Is(s.create(ctx, want), errExists), "the same ID again")
	_, err = s.get(ctx, "bert", "1")
	c.ok(errors.Is(err, errNotFound), "the order of another customer: %v", err)

	plain := mk("anna", "2")
	c.ok(s.create(ctx, plain) == nil, "create without a voucher")
	_, err = s.get(ctx, "anna", "2")
	c.ok(err == nil, "read without a voucher: %v", err)
	large := mk("anna", "3")
	large.Total = 3_000_000_000
	c.ok(s.create(ctx, large) == nil, "a large sum")

	double := mk("anna", "4")
	double.Lines[1].SKU = "a"
	c.ok(errors.Is(s.create(ctx, double), errInvalid), "the same article twice")
	_, err = s.get(ctx, "anna", "4")
	c.ok(errors.Is(err, errNotFound), "half an order is left: %v", err)

	for i := range 5 {
		s.create(ctx, mk("carl", fmt.Sprint(i)))
	}
	var seen []string
	for after := ""; ; {
		page, err := s.list(ctx, "carl", after, 2)
		if err != nil || len(page) == 0 {
			c.ok(err == nil, "list: %v", err)
			break
		}
		for _, o := range page {
			seen, after = append(seen, o.ID), o.ID
		}
	}
	c.ok(fmt.Sprint(seen) == "[0 1 2 3 4]", "all pages together: %v", seen)

	var started atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.begin(ctx, "anna", "2"); err == nil {
				started.Add(1)
			}
		})
	}
	wg.Wait()
	c.ok(started.Load() == 1, "%d of 8 payments at once have started", started.Load())
	c.ok(s.finish(ctx, "anna", "2", "paid", "ref") == nil, "finish")
	got, _ = s.get(ctx, "anna", "2")
	c.ok(got.Status == "paid" && got.Payment == "ref", "after the payment: %+v", got)
}

// 4. Handler: HTTP on the outside, and a fake for everything behind it.

type fakeService struct{ err error }

func (f fakeService) create(_ context.Context, o order) (order, error) {
	o.Total, o.Status = 990, "open"
	return o, f.err
}
func (f fakeService) payOrder(_ context.Context, _, id string) (order, error) {
	return order{ID: id, Total: 990, Status: "paid"}, f.err
}
func (f fakeService) get(ctx context.Context, c, id string) (order, error) {
	return f.payOrder(ctx, c, id)
}
func (f fakeService) list(context.Context, string, string, int) ([]order, error) { return nil, f.err }

func handler(c *checker, _ *pgxpool.Pool, bug int) {
	do := func(err error, method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		f := fakeService{err}
		(&api{f, f, bug}).routes().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	w := do(nil, "POST", "/orders", `{"id":"1","lines":[{"sku":"a","qty":1,"cents":500}]}`)
	c.ok(w.Code == 201 && strings.Contains(w.Body.String(), `"total_cents":990`), "create: %d %s", w.Code, w.Body)
	c.ok(do(nil, "POST", "/orders", `{"id":`).Code == 400, "unreadable body")
	c.ok(do(nil, "POST", "/orders/1/payment", "").Code == 200, "pay")
	c.ok(do(nil, "GET", "/orders", "").Code == 200, "list")
	for _, t := range []struct {
		err  error
		code int
	}{{errInvalid, 422}, {errNotFound, 404}, {errExists, 409}, {errPaid, 409}, {errRefused, 402}, {errUnknown, 500}} {
		w := do(t.err, "GET", "/orders/1", "")
		c.ok(w.Code == t.code, "%v gives %d", t.err, w.Code)
	}
	w = do(errors.New("password=secret"), "GET", "/orders/1", "")
	c.ok(!strings.Contains(w.Body.String(), "secret"), "the answer contains: %s", w.Body)
}

// 5. End to end: the real program, a real database, a provider that is played by the test.

func endToEnd(c *checker, db *pgxpool.Pool, bug int) {
	var amount atomic.Value
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		amount.Store(r.FormValue("amount"))
		if strings.HasPrefix(r.FormValue("key"), "refuse") {
			w.WriteHeader(http.StatusPaymentRequired)
			return
		}
		fmt.Fprint(w, "ref-", r.FormValue("key"))
	}))
	defer bank.Close()
	app := httptest.NewServer(build(db, bank.URL, bug))
	defer app.Close()
	do := func(method, path, body string) (int, order) {
		req, _ := http.NewRequest(method, app.URL+path, strings.NewReader(body))
		req.Header.Set("Customer", "dora")
		res, err := app.Client().Do(req)
		if err != nil {
			return 0, order{}
		}
		defer res.Body.Close()
		var o order
		json.NewDecoder(res.Body).Decode(&o)
		return res.StatusCode, o
	}
	// Order, pay, look at it.
	code, o := do("POST", "/orders", `{"id":"e1","lines":[{"sku":"a","qty":2,"cents":1000}],"voucher":"XMAS"}`)
	c.ok(code == 201 && o.Total == 2290, "order: %d %+v", code, o)
	code, o = do("POST", "/orders/e1/payment", "")
	c.ok(code == 200 && o.Status == "paid", "pay: %d %+v", code, o)
	c.ok(amount.Load() == "2290", "the provider was asked for %v", amount.Load())
	code, o = do("GET", "/orders/e1", "")
	c.ok(code == 200 && o.Status == "paid" && o.Payment == "ref-e1", "read: %d %+v", code, o)
	// The card is refused.
	do("POST", "/orders", `{"id":"refuse","lines":[{"sku":"a","qty":1,"cents":1000}]}`)
	code, _ = do("POST", "/orders/refuse/payment", "")
	c.ok(code == 402, "refused: %d", code)
	code, o = do("GET", "/orders/refuse", "")
	c.ok(code == 200 && o.Status == "open", "read after the refusal: %d %+v", code, o)
	// The list.
	code, _ = do("GET", "/orders", "")
	c.ok(code == 200, "list: %d", code)
}
