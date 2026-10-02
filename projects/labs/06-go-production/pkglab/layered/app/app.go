// Package app is the only package that knows every other one exists: it wires
// concrete types into the interfaces their consumers declared. Nothing imports
// app, so changing the wiring recompiles nothing else.
package app

import (
	"database/sql"
	"net/http"

	"backend-mastery/labs/06-go-production/pkglab/layered/store"
	"backend-mastery/labs/06-go-production/pkglab/layered/web"
)

func Mux(db *sql.DB) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /orders", &web.Handler{Repo: store.New(db)})
	return mux
}
