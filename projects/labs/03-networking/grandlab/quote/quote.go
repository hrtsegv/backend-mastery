// Package quote is the service of the Stage 1 grand checkpoint in miniature: it
// answers GET /quote?cur=EUR by asking a rates service, through a bounded
// connection pool. Flawed is the code that caused the incident, Fixed the code
// that replaced it.
//
// SPOILER: read it only after Part 1 of the checkpoint.
package quote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrUnknownCurrency is the rates service's 404: a normal answer, not a failure.
var ErrUnknownCurrency = errors.New("unknown currency")

// Rates returns the exchange rate of one currency.
type Rates interface {
	Rate(ctx context.Context, currency string) (float64, error)
}

// NewClient returns the HTTP client that both versions use. pool is the largest
// number of connections, busy or idle, that it may hold to the rates service.
func NewClient(pool int) *http.Client {
	return &http.Client{Transport: &http.Transport{
		MaxConnsPerHost:     pool,
		MaxIdleConnsPerHost: pool,
		IdleConnTimeout:     90 * time.Second,
	}}
}

type rateBody struct {
	Rate float64 `json:"rate"`
}

// Flawed is the client before the incident.
type Flawed struct {
	Base string
	HTTP *http.Client
}

// FLAWED: do not copy
func (c *Flawed) Rate(_ context.Context, currency string) (float64, error) {
	resp, err := c.HTTP.Get(c.Base + "/rates/" + url.PathEscape(currency))
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return 0, ErrUnknownCurrency
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("rates: status %d", resp.StatusCode)
	}
	var out rateBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	return out.Rate, nil
}

// Fixed is the client after the incident.
type Fixed struct {
	Base    string
	HTTP    *http.Client
	Timeout time.Duration // the whole call: waiting for a connection, and reading the body
}

func (c *Fixed) Rate(ctx context.Context, currency string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/rates/"+url.PathEscape(currency), nil)
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	defer release(resp.Body) // before any return that could skip it

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return 0, ErrUnknownCurrency
	default:
		return 0, fmt.Errorf("rates: status %d", resp.StatusCode)
	}
	var out rateBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	return out.Rate, nil
}

// release reads what is left of a small body, so that the connection can serve
// the next request, and closes it. The limit stops a huge body from costing more
// than a new connection would.
func release(body io.ReadCloser) {
	io.Copy(io.Discard, io.LimitReader(body, 4<<10))
	body.Close()
}

// Handler serves GET /quote?cur=EUR.
func Handler(rates Rates) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /quote", func(w http.ResponseWriter, r *http.Request) {
		rate, err := rates.Rate(r.Context(), r.URL.Query().Get("cur"))
		switch {
		case errors.Is(err, ErrUnknownCurrency):
			http.Error(w, "unknown currency", http.StatusNotFound)
		case errors.Is(err, context.DeadlineExceeded):
			http.Error(w, "rates did not answer in time", http.StatusServiceUnavailable)
		case err != nil:
			http.Error(w, "rates failed", http.StatusBadGateway)
		default:
			fmt.Fprintf(w, "{\"rate\":%g}\n", rate)
		}
	})
	return mux
}
