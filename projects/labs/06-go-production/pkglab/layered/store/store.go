// Package store persists orders. It imports the domain; the domain does not
// import it. The dependency points inward, so the SQL driver never appears in
// the domain's test binary.
package store

import (
	"context"
	"database/sql"

	"backend-mastery/labs/06-go-production/pkglab/layered/order"
)

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Save(ctx context.Context, o *order.Order) error {
	total, err := o.TotalCents()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO orders (id, status, total_cents) VALUES ($1, $2, $3)
		 ON CONFLICT (id) DO UPDATE SET status = $2, total_cents = $3`,
		o.ID, string(o.Status), total)
	return err
}

func (s *Store) Get(ctx context.Context, id string) (*order.Order, error) {
	var o order.Order
	err := s.db.QueryRowContext(ctx,
		`SELECT id, status FROM orders WHERE id = $1`, id).Scan(&o.ID, &o.Status)
	if err != nil {
		return nil, err
	}
	return &o, nil
}
