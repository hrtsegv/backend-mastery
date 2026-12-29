// Package refunds is pull request 2 of the chapter about code review, after the change.
//
// FLAWED: do not copy. The proofs are in refunds_test.go. Review it first.
package refunds

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"
)

type Order struct {
	ID     string
	State  string // "paid", "shipped", "cancelled"
	Cents  int64
	Refund string // the provider's number
}

// Store is the database. Update runs change in a transaction and commits if it returns nil.
type Store interface {
	Update(ctx context.Context, id string, change func(o *Order) error) error
}

// Provider moves money. The same key twice is one refund.
type Provider interface {
	Refund(ctx context.Context, key, order string, cents int64) (string, error)
}

type Service struct {
	Store    Store
	Provider Provider
	Pause    time.Duration
}

var ErrAlreadyCancelled = errors.New("already cancelled")

// Cancel gives the money back and cancels the order. The queue calls it again if it returns an error.
func (s *Service) Cancel(ctx context.Context, id string) error {
	err := s.Store.Update(ctx, id, func(o *Order) error {
		if o.State == "cancelled" {
			return ErrAlreadyCancelled
		}
		refund, err := s.refund(ctx, o)
		if err != nil {
			return fmt.Errorf("refund %s: %w", id, err)
		}
		o.State, o.Refund = "cancelled", refund
		return nil
	})
	if errors.Is(err, ErrAlreadyCancelled) {
		return nil // a repetition from the queue
	}
	return err
}

// refund tries up to three times. The provider often answers with 503 at the end of the month.
func (s *Service) refund(ctx context.Context, o *Order) (string, error) {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-time.After(s.Pause << i):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		key := rand.Text() // protects from paying twice
		var number string
		if number, err = s.Provider.Refund(ctx, key, o.ID, o.Cents); err == nil {
			return number, nil
		}
	}
	return "", err
}
