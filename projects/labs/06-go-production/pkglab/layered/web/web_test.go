package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend-mastery/labs/06-go-production/pkglab/layered/order"
)

// fakeRepo is the whole reason Repo is declared in this package: two methods,
// no database, no driver, no container.
type fakeRepo struct {
	saved *order.Order
	err   error
}

func (f *fakeRepo) Save(_ context.Context, o *order.Order) error {
	f.saved = o
	return f.err
}

func (f *fakeRepo) Get(context.Context, string) (*order.Order, error) {
	return f.saved, f.err
}

func TestHandlerSaves(t *testing.T) {
	repo := &fakeRepo{}
	h := &Handler{Repo: repo}
	body := `{"ID":"o1","Lines":[{"SKU":"a","Qty":2,"UnitCents":150}]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if repo.saved == nil || repo.saved.ID != "o1" {
		t.Fatalf("saved = %+v", repo.saved)
	}
	if !strings.Contains(rec.Body.String(), `"total_cents":300`) {
		t.Fatalf("body = %s", rec.Body)
	}
}

func TestHandlerRejectsUnprocessable(t *testing.T) {
	h := &Handler{Repo: &fakeRepo{}}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{"ID":"o2"}`)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}
