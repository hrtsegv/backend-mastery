// Package cachelab holds what the Module 09 labs share: server addresses,
// percentiles, and a Zipf sampler.
package cachelab

import (
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"sort"
	"time"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Addresses of the servers in compose.yaml. addr.sh overrides them.
var (
	Redis     = env("CACHELAB_REDIS", "127.0.0.1:56379")
	Memcached = env("CACHELAB_MEMCACHED", "127.0.0.1:51211")
	DB        = env("CACHELAB_DB", "postgres://postgres:lab@127.0.0.1:55439/lab")
)

// Check stops the lab on an error that the experiment does not expect.
func Check(err error) {
	if err != nil {
		panic(err)
	}
}

// Must is Check for calls that return a value.
func Must[T any](v T, err error) T {
	Check(err)
	return v
}

// Pct returns the p-th quantile (0..1) of d. It sorts d.
func Pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	slices.Sort(d)
	return d[min(int(p*float64(len(d))), len(d)-1)]
}

// Zipf draws keys 0..n-1 where key k has a weight of 1/(k+1)^s. The standard
// library's version requires s > 1, and most measured cache workloads are below.
type Zipf struct{ cum []float64 }

func NewZipf(n int, s float64) *Zipf {
	cum, sum := make([]float64, n), 0.0
	for k := range n {
		sum += math.Pow(float64(k+1), -s)
		cum[k] = sum
	}
	for k := range cum {
		cum[k] /= sum
	}
	return &Zipf{cum}
}

// Share is the part of all requests that the k most popular keys receive.
func (z *Zipf) Share(k int) float64 { return z.cum[min(k, len(z.cum))-1] }

func (z *Zipf) Next(r *rand.Rand) int {
	return min(sort.SearchFloat64s(z.cum, r.Float64()), len(z.cum)-1)
}

// Rand returns a generator with a fixed seed, so that runs can be compared.
func Rand(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 9)) }
