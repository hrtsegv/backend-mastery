// Package shop is the same service as ../../layered, with the same rules and
// the same SQL, in one package. This is not a straw man: it is what a service
// looks like after a year of "it's all shop logic anyway", and it compiles,
// passes vet, and works.
//
// The cost is not aesthetic. The domain rules now live in a package whose
// dependency set includes net/http and database/sql, so every test of
// TotalCents links them, and every change to a handler invalidates the test
// binary that checks the money arithmetic.
package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

type Status string

const (
	StatusDraft     Status = "draft"
	StatusSubmitted Status = "submitted"
	StatusPaid      Status = "paid"
	StatusCancelled Status = "cancelled"
)

var (
	ErrNoLines       = errors.New("order: no lines")
	ErrBadQuantity   = errors.New("order: quantity must be positive")
	ErrBadTransition = errors.New("order: illegal status transition")
)

type Line struct {
	SKU       string
	Qty       int
	UnitCents int64
}

type Order struct {
	ID          string
	Status      Status
	Lines       []Line
	DiscountBPS int
}

func (o *Order) TotalCents() (int64, error) {
	if len(o.Lines) == 0 {
		return 0, ErrNoLines
	}
	var subtotal int64
	for _, l := range o.Lines {
		if l.Qty <= 0 {
			return 0, fmt.Errorf("%w: sku %s", ErrBadQuantity, l.SKU)
		}
		subtotal += int64(l.Qty) * l.UnitCents
	}
	discount := (subtotal*int64(o.DiscountBPS) + 5000) / 10000
	total := subtotal - discount
	if total < 0 {
		total = 0
	}
	return total, nil
}

var allowed = map[Status][]Status{
	StatusDraft:     {StatusSubmitted, StatusCancelled},
	StatusSubmitted: {StatusPaid, StatusCancelled},
	StatusPaid:      {},
	StatusCancelled: {},
}

func (o *Order) Transition(to Status) error {
	for _, s := range allowed[o.Status] {
		if s == to {
			o.Status = to
			return nil
		}
	}
	return fmt.Errorf("%w: %s -> %s", ErrBadTransition, o.Status, to)
}

type Server struct{ DB *sql.DB }

func (s *Server) Save(ctx context.Context, o *Order) error {
	total, err := o.TotalCents()
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx,
		`INSERT INTO orders (id, status, total_cents) VALUES ($1, $2, $3)
		 ON CONFLICT (id) DO UPDATE SET status = $2, total_cents = $3`,
		o.ID, string(o.Status), total)
	return err
}

func (s *Server) Get(ctx context.Context, id string) (*Order, error) {
	var o Order
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, status FROM orders WHERE id = $1`, id).Scan(&o.ID, &o.Status)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var o Order
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&o); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	total, err := o.TotalCents()
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err := s.Save(r.Context(), &o); err != nil {
		http.Error(w, "store unavailable", http.StatusBadGateway)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"id": o.ID, "total_cents": total})
}

func Mux(db *sql.DB) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /orders", &Server{DB: db})
	return mux
}
