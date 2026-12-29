package refunds

import (
	"context"
	"errors"
	"testing"
)

type memory struct {
	order       Order
	failsCommit int
	inside      bool
}

func (m *memory) Update(_ context.Context, _ string, change func(*Order) error) error {
	o := m.order
	m.inside = true
	defer func() { m.inside = false }()
	if err := change(&o); err != nil {
		return err
	}
	if m.failsCommit > 0 {
		m.failsCommit--
		return errors.New("commit: the connection broke")
	}
	m.order = o
	return nil
}

type provider struct {
	paid    map[string]int64
	refuses int // the next answers: 503, and nothing happened
	loses   int // the next answers get lost, but the money has moved
	store   *memory
	locked  int
}

func (p *provider) Refund(_ context.Context, key, _ string, cents int64) (string, error) {
	if p.store.inside {
		p.locked++
	}
	if p.refuses > 0 {
		p.refuses--
		return "", errors.New("503")
	}
	p.paid[key] = cents
	if p.loses > 0 {
		p.loses--
		return "", context.DeadlineExceeded
	}
	return "r-" + key[:4], nil
}

func (p *provider) sum() (cents int64) {
	for _, c := range p.paid {
		cents += c
	}
	return cents
}

func setup(state string) (*Service, *memory, *provider) {
	m := &memory{order: Order{ID: "o-1", State: state, Cents: 5000}}
	p := &provider{paid: map[string]int64{}, store: m}
	return &Service{Store: m, Provider: p}, m, p
}

// The test that came with the pull request.
func TestRepeatsAfter503(t *testing.T) {
	s, m, p := setup("paid")
	p.refuses = 2
	if err := s.Cancel(t.Context(), "o-1"); err != nil || m.order.State != "cancelled" || p.sum() != 5000 {
		t.Fatal(err, m.order, p.sum())
	}
}

func TestProofALostAnswerPaysTwice(t *testing.T) {
	s, _, p := setup("paid")
	p.loses = 1
	if err := s.Cancel(t.Context(), "o-1"); err != nil || p.sum() != 10000 {
		t.Fatal("the finding isn't true any more:", err, p.sum())
	}
	t.Log("one answer got lost, and of an order for 5000 cents, the customer got back", p.sum())
}

func TestProofAFailedCommitPaysTwice(t *testing.T) {
	s, m, p := setup("paid")
	m.failsCommit = 1
	first := s.Cancel(t.Context(), "o-1")
	second := s.Cancel(t.Context(), "o-1") // the queue
	if first == nil || second != nil || p.sum() != 10000 {
		t.Fatal("the finding isn't true any more:", first, second, p.sum())
	}
	t.Log("the commit failed once, the queue repeated, and the customer got back", p.sum())
}

func TestProofAShippedOrderIsRefunded(t *testing.T) {
	s, m, p := setup("shipped")
	if err := s.Cancel(t.Context(), "o-1"); err != nil || m.order.State != "cancelled" {
		t.Fatal("the finding isn't true any more:", err, m.order)
	}
	t.Log("the parcel is on its way, and the customer got back", p.sum())
}

func TestProofTheRowIsLockedMeanwhile(t *testing.T) {
	s, _, p := setup("paid")
	p.refuses = 2
	s.Cancel(t.Context(), "o-1")
	if p.locked != 3 {
		t.Fatal("the finding isn't true any more:", p.locked)
	}
	t.Log(p.locked, "calls to the provider while the transaction was open")
}
