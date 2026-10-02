// Package order is the domain: the types an order is made of and the rules it
// obeys. It knows nothing about how an order is stored, served, or configured,
// which is what makes it testable without any of those things.
package order

import (
	"errors"
	"fmt"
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
	DiscountBPS int // basis points, 100 = 1%
}

// TotalCents is the rule most worth testing and the rule most often buried in a
// handler: discount applies to the subtotal, rounding half up, and never below
// zero.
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
