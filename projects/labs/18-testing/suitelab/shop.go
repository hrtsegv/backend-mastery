package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A small service for orders, with 24 errors that can be switched on one at a time.
// FLAWED: do not copy

type fault struct {
	where, what string
}

var faults = []fault{
	{}, // 0: none
	{"price", "discount is rounded per line, not on the sum"},
	{"price", "free shipping only above 50.00, not from 50.00"},
	{"price", "a negative quantity is accepted"},
	{"price", "the sum is calculated with 32 bits"},
	{"logic", "a paid order can be paid again"},
	{"logic", "a refused card counts as paid"},
	{"logic", "no answer from the provider counts as refused"},
	{"logic", "a voucher is valid one day longer"},
	{"logic", "the provider's reference isn't stored"},
	{"SQL", "the customer is missing in the WHERE"},
	{"SQL", "a wrong column name in the list"},
	{"SQL", "a duplicate isn't recognized as such"},
	{"SQL", "order and lines without a transaction"},
	{"SQL", "pages are sorted by time only"},
	{"SQL", "an order without a voucher can't be read"},
	{"SQL", "the column for the sum is too small"},
	{"SQL", "two payments at once both go through"},
	{"HTTP", "a field in the answer has the wrong name"},
	{"HTTP", "an unknown order gives 200"},
	{"HTTP", "an unreadable body is accepted"},
	{"HTTP", "an internal error text goes to the outside"},
	{"wiring", "the route for paying has the wrong method"},
	{"wiring", "the address of the provider isn't passed on"},
	{"provider", "the amount is sent in euros, not in cents"},
}

type line struct {
	SKU   string `json:"sku"`
	Qty   int    `json:"qty"`
	Cents int64  `json:"cents"`
}

type order struct {
	Customer string    `json:"-"`
	ID       string    `json:"id"`
	Lines    []line    `json:"lines"`
	Voucher  string    `json:"voucher,omitempty"`
	Total    int64     `json:"total_cents"`
	Status   string    `json:"status"`
	Payment  string    `json:"payment,omitempty"`
	Created  time.Time `json:"-"`
}

var (
	errInvalid  = errors.New("invalid order")
	errExists   = errors.New("order exists")
	errNotFound = errors.New("no such order")
	errPaid     = errors.New("order is already paid")
	errRefused  = errors.New("card refused")
	errUnknown  = errors.New("no answer from the provider")
)

// 1. The price: pure calculation.

const (
	shipping = 490
	freeFrom = 5000
)

// total returns the sum in cents. A voucher takes off ten percent, rounded down.
func total(lines []line, voucher bool, bug int) (int64, error) {
	if len(lines) == 0 {
		return 0, errInvalid
	}
	var sum int64
	for _, l := range lines {
		if l.Qty == 0 || l.Qty < 0 && bug != 3 || l.Cents < 0 {
			return 0, errInvalid
		}
		part := int64(l.Qty) * l.Cents
		if bug == 1 && voucher {
			part -= part / 10
		}
		sum += part
		if bug == 4 {
			sum = int64(int32(sum))
		}
	}
	if voucher && bug != 1 {
		sum -= sum / 10
	}
	if sum < freeFrom || bug == 2 && sum == freeFrom {
		sum += shipping
	}
	return sum, nil
}

// 2. The logic.

type repo interface {
	create(context.Context, order) error
	get(ctx context.Context, customer, id string) (order, error)
	list(ctx context.Context, customer, after string, limit int) ([]order, error)
	begin(ctx context.Context, customer, id string) (order, error) // open → paying
	finish(ctx context.Context, customer, id, status, payment string) error
}

type payer interface {
	pay(ctx context.Context, id string, cents int64) (reference string, err error)
}

type service struct {
	repo repo
	pay  payer
	now  func() time.Time
	bug  int
}

// voucherEnds is the last moment at which the voucher XMAS counts.
var voucherEnds = time.Date(2099, 12, 26, 23, 59, 59, 0, time.UTC)

func (s *service) create(ctx context.Context, o order) (order, error) {
	ends := voucherEnds
	if s.bug == 8 {
		ends = ends.AddDate(0, 0, 1)
	}
	sum, err := total(o.Lines, o.Voucher == "XMAS" && !s.now().After(ends), s.bug)
	if err != nil {
		return o, err
	}
	o.Total, o.Status, o.Created = sum, "open", s.now()
	return o, s.repo.create(ctx, o)
}

func (s *service) payOrder(ctx context.Context, customer, id string) (order, error) {
	o, err := s.repo.begin(ctx, customer, id)
	if errors.Is(err, errPaid) && s.bug == 5 {
		o, err = s.repo.get(ctx, customer, id)
	}
	if err != nil {
		return o, err
	}
	ref, err := s.pay.pay(ctx, id, o.Total)
	switch {
	case err == nil:
		o.Status, o.Payment = "paid", ref
	case errors.Is(err, errRefused):
		o.Status = "open"
		if s.bug == 6 {
			o.Status, err = "paid", nil
		}
	default:
		o.Status, err = "unclear", errUnknown // somebody has to ask the provider later
		if s.bug == 7 {
			o.Status, err = "open", errRefused
		}
	}
	if s.bug == 9 {
		o.Payment = ""
	}
	if e := s.repo.finish(ctx, customer, id, o.Status, o.Payment); e != nil {
		return o, e
	}
	return o, err
}

// 3. The database.

func migrations(bug int) string {
	size := "bigint"
	if bug == 16 {
		size = "int"
	}
	return `
CREATE TABLE orders (customer text NOT NULL, id text NOT NULL, voucher text, total ` + size + ` NOT NULL,
  status text NOT NULL, payment text NOT NULL DEFAULT '', created timestamptz NOT NULL, PRIMARY KEY (customer, id));
CREATE TABLE lines (customer text NOT NULL, id text NOT NULL, sku text NOT NULL, qty int NOT NULL CHECK (qty > 0),
  cents bigint NOT NULL, PRIMARY KEY (customer, id, sku), FOREIGN KEY (customer, id) REFERENCES orders ON DELETE CASCADE);`
}

type store struct {
	db  *pgxpool.Pool
	bug int
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (s *store) create(ctx context.Context, o order) error {
	insert := func(db execer) error {
		var voucher *string
		if o.Voucher != "" {
			voucher = &o.Voucher
		}
		_, err := db.Exec(ctx, `INSERT INTO orders VALUES ($1, $2, $3, $4, $5, '', $6)`, o.Customer, o.ID, voucher, o.Total, o.Status, o.Created)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" && s.bug != 12 {
			return errExists
		}
		if err != nil {
			return err
		}
		for _, l := range o.Lines {
			if _, err := db.Exec(ctx, `INSERT INTO lines VALUES ($1, $2, $3, $4, $5)`, o.Customer, o.ID, l.SKU, l.Qty, l.Cents); err != nil {
				return fmt.Errorf("%w: %v", errInvalid, err)
			}
		}
		return nil
	}
	if s.bug == 13 {
		return insert(s.db)
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return insert(tx) })
}

func (s *store) scan(row pgx.Row) (o order, err error) {
	var voucher *string
	if s.bug == 15 {
		err = row.Scan(&o.Customer, &o.ID, &o.Voucher, &o.Total, &o.Status, &o.Payment, &o.Created)
	} else {
		err = row.Scan(&o.Customer, &o.ID, &voucher, &o.Total, &o.Status, &o.Payment, &o.Created)
	}
	if voucher != nil {
		o.Voucher = *voucher
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	return o, err
}

func (s *store) get(ctx context.Context, customer, id string) (order, error) {
	where := "customer = $1 AND id = $2"
	if s.bug == 10 {
		where = "$1 <> '' AND id = $2"
	}
	o, err := s.scan(s.db.QueryRow(ctx, "SELECT * FROM orders WHERE "+where, customer, id))
	if err != nil {
		return o, err
	}
	rows, err := s.db.Query(ctx, `SELECT sku, qty, cents FROM lines WHERE customer = $1 AND id = $2 ORDER BY sku`, o.Customer, id)
	if err != nil {
		return o, err
	}
	o.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (l line, err error) { return l, r.Scan(&l.SKU, &l.Qty, &l.Cents) })
	return o, err
}

// list returns the next orders after the one with the ID `after`, oldest first.
func (s *store) list(ctx context.Context, customer, after string, limit int) ([]order, error) {
	q := `SELECT o.* FROM orders o WHERE customer = $1 AND ($2 = '' OR
	  (created, id) > (SELECT created, id FROM orders WHERE customer = $1 AND id = $2)) ORDER BY created, id LIMIT $3`
	switch s.bug {
	case 11:
		q = strings.Replace(q, "ORDER BY created", "ORDER BY created_at", 1)
	case 14:
		q = strings.Replace(q, "(created, id) > (SELECT created, id", "created > (SELECT created", 1)
	}
	rows, err := s.db.Query(ctx, q, customer, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (order, error) { return s.scan(r) })
}

func (s *store) begin(ctx context.Context, customer, id string) (order, error) {
	o, err := s.get(ctx, customer, id)
	if err != nil {
		return o, err
	}
	if o.Status != "open" {
		return o, errPaid
	}
	q := `UPDATE orders SET status = 'paying' WHERE customer = $1 AND id = $2 AND status = 'open'`
	if s.bug == 17 {
		q = strings.TrimSuffix(q, " AND status = 'open'")
	}
	tag, err := s.db.Exec(ctx, q, customer, id)
	if err == nil && tag.RowsAffected() == 0 {
		err = errPaid
	}
	return o, err
}

func (s *store) finish(ctx context.Context, customer, id, status, payment string) error {
	_, err := s.db.Exec(ctx, `UPDATE orders SET status = $3, payment = $4 WHERE customer = $1 AND id = $2`, customer, id, status, payment)
	return err
}

// 4. The provider's client.

type provider struct {
	url  string
	http *http.Client
	bug  int
}

func (p *provider) pay(ctx context.Context, id string, cents int64) (string, error) {
	amount := fmt.Sprint(cents)
	if p.bug == 24 {
		amount = fmt.Sprint(cents / 100)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.url+"/charges?key="+id+"&amount="+amount, nil)
	if err != nil {
		return "", err
	}
	res, err := p.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	switch {
	case err != nil:
		return "", err
	case res.StatusCode == http.StatusPaymentRequired:
		return "", errRefused
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("the provider answers %d", res.StatusCode)
	}
	return string(b), nil
}

// 5. HTTP.

type api struct {
	service interface {
		create(context.Context, order) (order, error)
		payOrder(ctx context.Context, customer, id string) (order, error)
	}
	repo interface {
		get(ctx context.Context, customer, id string) (order, error)
		list(ctx context.Context, customer, after string, limit int) ([]order, error)
	}
	bug int
}

func (a *api) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /orders", func(w http.ResponseWriter, r *http.Request) {
		var o order
		if err := json.NewDecoder(r.Body).Decode(&o); err != nil && a.bug != 20 {
			http.Error(w, "unreadable", http.StatusBadRequest)
			return
		}
		o.Customer = r.Header.Get("Customer")
		o, err := a.service.create(r.Context(), o)
		a.answer(w, o, err, http.StatusCreated)
	})
	method := "POST"
	if a.bug == 22 {
		method = "PUT"
	}
	m.HandleFunc(method+" /orders/{id}/payment", func(w http.ResponseWriter, r *http.Request) {
		o, err := a.service.payOrder(r.Context(), r.Header.Get("Customer"), r.PathValue("id"))
		a.answer(w, o, err, http.StatusOK)
	})
	m.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		o, err := a.repo.get(r.Context(), r.Header.Get("Customer"), r.PathValue("id"))
		a.answer(w, o, err, http.StatusOK)
	})
	m.HandleFunc("GET /orders", func(w http.ResponseWriter, r *http.Request) {
		o, err := a.repo.list(r.Context(), r.Header.Get("Customer"), r.URL.Query().Get("after"), 2)
		a.answer(w, o, err, http.StatusOK)
	})
	return m
}

func (a *api) answer(w http.ResponseWriter, v any, err error, status int) {
	switch {
	case err == nil:
	case errors.Is(err, errNotFound) && a.bug == 19:
		v = nil
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid", http.StatusUnprocessableEntity)
		return
	case errors.Is(err, errNotFound):
		http.Error(w, "no such order", http.StatusNotFound)
		return
	case errors.Is(err, errExists), errors.Is(err, errPaid):
		http.Error(w, "conflict", http.StatusConflict)
		return
	case errors.Is(err, errRefused):
		http.Error(w, "card refused", http.StatusPaymentRequired)
		return
	default:
		text := "internal error"
		if a.bug == 21 {
			text = err.Error()
		}
		http.Error(w, text, http.StatusInternalServerError)
		return
	}
	b, _ := json.Marshal(v)
	if a.bug == 18 {
		b = []byte(strings.ReplaceAll(string(b), "total_cents", "total"))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}

// 6. The wiring, as in main.

func build(db *pgxpool.Pool, providerURL string, bug int) http.Handler {
	if bug == 23 {
		providerURL = ""
	}
	st := &store{db, bug}
	s := &service{repo: st, pay: &provider{providerURL, &http.Client{Timeout: 500 * time.Millisecond}, bug}, now: time.Now, bug: bug}
	return (&api{s, st, bug}).routes()
}
