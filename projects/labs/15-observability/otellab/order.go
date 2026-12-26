package main

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var errDeclined = errors.New("card declined")

// orders is a small service, so that order_test.go has something to test. It gets its tracer
// from outside, and doesn't use the global one.
type orders struct {
	tracer trace.Tracer
	charge func(ctx context.Context, cents int) error
}

func (o *orders) place(ctx context.Context, items, cents int) error {
	ctx, span := o.tracer.Start(ctx, "place order", trace.WithAttributes(attribute.Int("order.items", items)))
	defer span.End()
	err := o.charge(ctx, cents)
	switch {
	case errors.Is(err, errDeclined):
		span.SetAttributes(attribute.String("order.outcome", "declined")) // an answer, not a failure of ours
	case err != nil:
		span.RecordError(err)
		span.SetStatus(codes.Error, "charge")
		span.SetAttributes(attribute.String("order.outcome", "failed"))
	default:
		span.SetAttributes(attribute.String("order.outcome", "ok"))
	}
	return err
}
