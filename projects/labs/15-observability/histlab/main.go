// Command histlab compares percentiles from histograms with the true ones. The observations go
// into real histograms of the Prometheus client library, and the percentile is calculated from
// the buckets in the same way as Prometheus does it: linearly inside a classic bucket, and
// exponentially inside a native one.
//
//	go run ./15-observability/histlab      # 3 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const n = 1_000_000

func main() {
	r := rand.New(rand.NewPCG(1, 17))
	shapes := []struct {
		name string
		draw func() float64
	}{
		{"typical: median 40 ms, long tail", func() float64 { return 0.040 * math.Exp(r.NormFloat64()*0.8) }},
		{"narrow: all between 255 and 295 ms", func() float64 { return 0.255 + 0.040*r.Float64() }},
		{"two paths: 98% cache 5 ms, 2% database 700 ms", func() float64 {
			if r.Float64() < 0.02 {
				return 0.700 * math.Exp(r.NormFloat64()*0.1)
			}
			return 0.005 * math.Exp(r.NormFloat64()*0.3)
		}},
		{"timeouts: 97% 80 ms, 3% stop after 30 s", func() float64 {
			if r.Float64() < 0.03 {
				return 30
			}
			return 0.080 * math.Exp(r.NormFloat64()*0.3)
		}},
	}
	kinds := []struct {
		name string
		opts prometheus.HistogramOpts
	}{
		{"client_golang default", prometheus.HistogramOpts{Buckets: prometheus.DefBuckets}},
		{"with a bound at 300 ms", prometheus.HistogramOpts{Buckets: []float64{.01, .025, .05, .1, .2, .3, .4, .6, 1, 3, 10}}},
		{"native, factor 1.1", prometheus.HistogramOpts{NativeHistogramBucketFactor: 1.1, NativeHistogramMaxBucketNumber: 160}},
	}
	fmt.Println("1. A percentile from a histogram (ms), and the share of requests under 300 ms")
	for _, s := range shapes {
		v := make([]float64, n)
		for i := range v {
			v[i] = s.draw()
		}
		hists := make([]*dto.Histogram, len(kinds))
		for i, k := range kinds {
			k.opts.Name = "x"
			h := prometheus.NewHistogram(k.opts)
			for _, x := range v {
				h.Observe(x)
			}
			m := &dto.Metric{}
			if err := h.Write(m); err != nil {
				panic(err)
			}
			hists[i] = m.Histogram
		}
		slices.Sort(v)
		under, _ := slices.BinarySearch(v, 0.3)
		fmt.Printf("\n   %s\n   %-26s %9s %9s %9s %12s %9s\n", s.name, "", "p50", "p95", "p99", "< 300 ms", "buckets")
		fmt.Printf("   %-26s %9.1f %9.1f %9.1f %11.2f%% %9s\n", "the truth", v[n/2]*1000, v[n*95/100]*1000, v[n*99/100]*1000, 100*float64(under)/n, "")
		for i, k := range kinds {
			b := buckets(hists[i])
			fmt.Printf("   %-26s %9.1f %9.1f %9.1f %11.2f%% %9d\n", k.name, quantile(b, .5)*1000, quantile(b, .95)*1000, quantile(b, .99)*1000, 100*fraction(b, 0.3), len(b))
		}
	}

	fmt.Println("\n2. The same service all the time: median 40 ms, true p99 257 ms. What a p99 shows, depending on the requests per window")
	fmt.Printf("   %10s %12s %12s %12s   (exact percentiles, 2,000 windows)\n", "requests", "5% below", "middle", "5% above")
	for _, size := range []int{20, 100, 1000, 10_000} {
		p99 := make([]float64, 2000)
		w := make([]float64, size)
		for i := range p99 {
			for j := range w {
				w[j] = shapes[0].draw()
			}
			slices.Sort(w)
			p99[i] = w[int(math.Ceil(0.99*float64(size)))-1] * 1000
		}
		slices.Sort(p99)
		fmt.Printf("   %10d %9.0f ms %9.0f ms %9.0f ms\n", size, p99[100], p99[1000], p99[1900])
	}
}

type bucket struct {
	lower, upper float64
	count        float64
	native       bool
}

// buckets turns both kinds of histograms into a list of intervals with counts.
func buckets(h *dto.Histogram) (out []bucket) {
	if h.Schema == nil {
		lower, before := 0.0, uint64(0)
		for _, b := range h.Bucket {
			out = append(out, bucket{lower, b.GetUpperBound(), float64(b.GetCumulativeCount() - before), false})
			lower, before = b.GetUpperBound(), b.GetCumulativeCount()
		}
		return append(out, bucket{lower, math.Inf(1), float64(h.GetSampleCount() - before), false})
	}
	// Native: only buckets that are not empty are listed. Spans say where they are, and the
	// counts are written as differences to the bucket before.
	base := math.Exp2(math.Exp2(-float64(h.GetSchema())))
	index, count, d := 0, int64(0), 0
	for i, span := range h.PositiveSpan {
		if index += int(span.GetOffset()); i == 0 {
			index = int(span.GetOffset())
		}
		for range span.GetLength() {
			count += h.PositiveDelta[d]
			d++
			if count > 0 {
				out = append(out, bucket{math.Pow(base, float64(index-1)), math.Pow(base, float64(index)), float64(count), true})
			}
			index++
		}
	}
	return out
}

func quantile(b []bucket, q float64) float64 {
	total := 0.0
	for _, x := range b {
		total += x.count
	}
	rank := q * total
	for i, x := range b {
		if rank > x.count {
			rank -= x.count
			continue
		}
		if math.IsInf(x.upper, 1) {
			return b[i-1].upper // Prometheus knows no more than "above the last bound"
		}
		return x.at(rank / x.count)
	}
	return math.NaN()
}

func (b bucket) at(part float64) float64 {
	if b.native {
		return b.lower * math.Pow(b.upper/b.lower, part)
	}
	return b.lower + (b.upper-b.lower)*part
}

// fraction is the estimated share of observations below limit.
func fraction(b []bucket, limit float64) float64 {
	total, below := 0.0, 0.0
	for _, x := range b {
		total += x.count
		switch {
		case x.upper <= limit:
			below += x.count
		case x.lower < limit && x.native:
			below += x.count * math.Log(limit/x.lower) / math.Log(x.upper/x.lower)
		case x.lower < limit && !math.IsInf(x.upper, 1):
			below += x.count * (limit - x.lower) / (x.upper - x.lower)
		}
	}
	return below / total
}
