// Command countlab shows four ways in which a correct counter leads to a wrong number. Two
// small services are scraped by a real Prometheus every second.
//
//	go run ./15-observability/countlab      # 45 s, needs compose.yaml
package main

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"backend-mastery/labs/15-observability/internal/lab"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type instance struct {
	requests prometheus.Counter
	errors   *prometheus.CounterVec
	inFlight prometheus.Gauge
	waited   prometheus.Counter
	scraped  chan struct{} // receives a signal after each scrape
	stop     func()
}

func newInstance(addr string, requestsSoFar float64) *instance {
	reg := prometheus.NewRegistry()
	i := &instance{
		requests: prometheus.NewCounter(prometheus.CounterOpts{Name: "lab_requests_total"}),
		errors:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "lab_errors_total"}, []string{"kind"}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{Name: "lab_in_flight"}),
		waited:   prometheus.NewCounter(prometheus.CounterOpts{Name: "lab_waited_total"}),
		scraped:  make(chan struct{}, 1),
	}
	reg.MustRegister(i.requests, i.errors, i.inFlight, i.waited)
	i.requests.Add(requestsSoFar)
	h := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	i.stop = lab.Serve(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		select {
		case i.scraped <- struct{}{}:
		default:
		}
	}))
	return i
}

func main() {
	lab.NeedServers()
	began := time.Now()

	// The first has run for days. The second will be restarted.
	a := newInstance("127.0.0.1:52111", 1_000_000)
	b := newInstance("127.0.0.1:52112", 50_000)
	a.errors.WithLabelValues("prepared").Add(0) // exists from the start, with the value 0
	a.waited.Add(0)

	var truth atomic.Int64 // requests of both, since the start of the lab
	var second atomic.Pointer[instance]
	second.Store(b)
	go func() {
		for range time.Tick(10 * time.Millisecond) { // 100 per second for each
			a.requests.Inc()
			truth.Add(1)
			if i := second.Load(); i != nil {
				i.requests.Inc()
				truth.Add(1)
			}
		}
	}()

	time.Sleep(8 * time.Second)
	fmt.Println("1. Five errors happen at once. One label value existed before with 0, the other did not")
	for range 5 {
		a.errors.WithLabelValues("prepared").Inc()
		a.errors.WithLabelValues("late").Inc()
	}
	time.Sleep(6 * time.Second)
	for _, kind := range []string{"prepared", "late"} {
		now, _ := lab.Value(`lab_errors_total{kind="` + kind + `"}`)
		inc, _ := lab.Value(`increase(lab_errors_total{kind="` + kind + `"}[10s])`)
		fmt.Printf("   %-10s counter: %.0f    increase(…[10s]): %.2f\n", kind, now, inc)
	}

	fmt.Println("\n2. For 300 ms, 500 requests are in progress at the same time, and 480 of them wait")
	<-a.scraped
	<-a.scraped
	time.Sleep(300 * time.Millisecond)
	a.inFlight.Set(500)
	a.waited.Add(480)
	time.Sleep(300 * time.Millisecond)
	a.inFlight.Set(20)
	time.Sleep(3 * time.Second)
	g, _ := lab.Value(`max_over_time(lab_in_flight{instance="127.0.0.1:52111"}[10s])`)
	w, _ := lab.Value(`increase(lab_waited_total{instance="127.0.0.1:52111"}[10s])`)
	fmt.Printf("   the highest value of the gauge that Prometheus saw: %.0f\n   the counter of requests that waited, increase(…[10s]): %.0f\n", g, w)

	fmt.Println("\n3. The second instance restarts. Its counter begins at 0 again")
	<-b.scraped
	<-b.scraped
	time.Sleep(700 * time.Millisecond) // requests that nobody will ever scrape
	second.Store(nil)
	b.stop()
	lost := truth.Load()
	time.Sleep(2 * time.Second)
	second.Store(newInstance("127.0.0.1:52112", 0))
	time.Sleep(9 * time.Second)
	fmt.Printf("   both together make at most 200 requests per second. The highest rate in the last 12 s:\n")
	fmt.Printf("   %-52s %10.0f per second\n", "sum(rate(lab_requests_total[4s]))", lab.Max("sum(rate(lab_requests_total[4s]))", 12*time.Second))
	fmt.Printf("   %-52s %10.0f per second\n", "rate(job:lab_requests:sum[4s])   (added first)", lab.Max("rate(job:lab_requests:sum[4s])", 12*time.Second))

	total := time.Since(began).Truncate(time.Second)
	inc, _ := lab.Value(fmt.Sprintf("sum(increase(lab_requests_total[%ds]))", int(total.Seconds())+5))
	fmt.Printf("\n4. How many requests were there? (%d of them before the restart)\n", lost)
	fmt.Printf("   counted in the program: %d\n   sum(increase(…)) over the whole time: %.1f\n", truth.Load(), inc)
}
