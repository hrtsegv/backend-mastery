// Package web serves orders over HTTP. It declares the storage interface it
// needs, at the point of use and no wider: two methods, not the store's whole
// surface.
package web

import (
	"context"
	"encoding/json"
	"net/http"

	"backend-mastery/labs/06-go-production/pkglab/layered/order"
)

// Repo is defined here, by the consumer, so web's tests need only a fake with
// two methods and store need not know web exists.
type Repo interface {
	Save(ctx context.Context, o *order.Order) error
	Get(ctx context.Context, id string) (*order.Order, error)
}

type Handler struct{ Repo Repo }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var o order.Order
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&o); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	total, err := o.TotalCents()
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err := h.Repo.Save(r.Context(), &o); err != nil {
		http.Error(w, "store unavailable", http.StatusBadGateway)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"id": o.ID, "total_cents": total})
}
