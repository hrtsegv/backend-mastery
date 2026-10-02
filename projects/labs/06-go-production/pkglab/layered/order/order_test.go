package order

import "testing"

func TestTotalCents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		o     Order
		want  int64
		isErr bool
	}{
		{"single line", Order{Lines: []Line{{SKU: "a", Qty: 2, UnitCents: 150}}}, 300, false},
		{"discount rounds half up", Order{Lines: []Line{{SKU: "a", Qty: 1, UnitCents: 999}}, DiscountBPS: 1550}, 844, false},
		{"no lines", Order{}, 0, true},
		{"zero quantity", Order{Lines: []Line{{SKU: "a", Qty: 0, UnitCents: 1}}}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.o.TotalCents()
			if (err != nil) != tc.isErr {
				t.Fatalf("err = %v, want error: %v", err, tc.isErr)
			}
			if !tc.isErr && got != tc.want {
				t.Fatalf("total = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestTransition(t *testing.T) {
	o := Order{Status: StatusDraft}
	if err := o.Transition(StatusPaid); err == nil {
		t.Fatal("draft -> paid should be rejected")
	}
	if err := o.Transition(StatusSubmitted); err != nil {
		t.Fatalf("draft -> submitted: %v", err)
	}
	if err := o.Transition(StatusPaid); err != nil {
		t.Fatalf("submitted -> paid: %v", err)
	}
}
