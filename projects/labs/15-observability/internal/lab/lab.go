// Package lab has a few helpers for the labs of Module 15: questions to Prometheus and Jaeger.
package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	Prometheus = "http://127.0.0.1:59090"
	Jaeger     = "http://127.0.0.1:56686"
	Collector  = "127.0.0.1:54317"
)

// NeedServers ends the program if the servers of compose.yaml do not run.
func NeedServers() {
	for _, addr := range []string{"127.0.0.1:59090", "127.0.0.1:56686", Collector} {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			log.Fatalf("nothing answers on %s. Start the servers first:\n\n    cd 15-observability && docker compose up -d --wait\n", addr)
		}
		c.Close()
	}
}

type Series struct {
	Metric map[string]string
	Value  [2]any   // for a query
	Values [][2]any // for a range
}

func (s Series) Float() float64 { return number(s.Value[1]) }

func number(v any) float64 {
	f, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
	return f
}

// Query asks Prometheus for the present value.
func Query(expr string) []Series { return ask("/api/v1/query", url.Values{"query": {expr}}) }

// Value is the first result of a query, and false if there is none.
func Value(expr string) (float64, bool) {
	r := Query(expr)
	if len(r) == 0 {
		return 0, false
	}
	return r[0].Float(), true
}

// Max is the highest value of an expression in the last d, looked at every second.
func Max(expr string, d time.Duration) float64 {
	now := time.Now()
	best := 0.0
	for _, s := range ask("/api/v1/query_range", url.Values{"query": {expr}, "step": {"1"},
		"start": {fmt.Sprint(now.Add(-d).Unix())}, "end": {fmt.Sprint(now.Unix())}}) {
		for _, v := range s.Values {
			best = max(best, number(v[1]))
		}
	}
	return best
}

func ask(path string, q url.Values) []Series {
	var out struct {
		Error string
		Data  struct{ Result []Series }
	}
	GetJSON(Prometheus+path+"?"+q.Encode(), &out)
	if out.Error != "" {
		log.Fatalf("%s: %s", q.Get("query"), out.Error)
	}
	return out.Data.Result
}

func GetJSON(u string, out any) {
	resp, err := http.Get(u)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		log.Fatalf("%s: %v: %.200s", u, err, b)
	}
}

// Serve starts an HTTP server on 127.0.0.1 and returns a function that stops it at once.
func Serve(addr string, h http.Handler) (stop func()) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	s := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go s.Serve(l)
	return func() { s.Close(); s.Shutdown(context.Background()) }
}
