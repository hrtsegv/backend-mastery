// answerlab calculates the example of the second graduation assessment in
// Chapter 8, so that nobody has to believe the numbers in its solution.
package main

import (
	"fmt"
	"math"
)

const (
	peak      = 1600.0 // requests per second
	queries   = 3.0    // per request
	cpuSec    = 0.002  // of the database, per query
	cores     = 16
	instances = 8
	pool      = 10
	payShare  = 0.10  // of the requests call the payment provider
	paySec    = 0.120 // normally, inside the transaction
	txSec     = 0.008 // the rest of the transaction
)

// waits is Erlang C: the probability that a job has to wait for one of c
// servers at the utilization u.
func waits(c int, u float64) float64 {
	a := float64(c) * u
	term, sum := 1.0, 1.0
	for k := 1; k < c; k++ {
		term *= a / float64(k)
		sum += term
	}
	top := term * a / float64(c) / (1 - u)
	return top / (sum + top)
}

// wait99 is the time that 99% of the jobs wait at most (M/M/c, in order).
func wait99(c int, u, service float64) float64 {
	p := waits(c, u)
	if p <= 0.01 {
		return 0
	}
	return math.Log(p/0.01) * service / (float64(c) * (1 - u))
}

func main() {
	fmt.Printf("database: %.0f%% busy at the peak, full at %.0f requests/s\n",
		100*peak*queries*cpuSec/cores, cores/(queries*cpuSec))
	fmt.Println("\n  busy   a query waits   on average   99% wait at most")
	for _, u := range []float64{0.50, 0.60, 0.80, 0.95} {
		p := waits(cores, u)
		fmt.Printf("  %3.0f%%   %11.1f%%   %7.2f ms   %13.1f ms\n", u*100, p*100,
			1000*p*cpuSec/(cores*(1-u)), 1000*wait99(cores, u, cpuSec))
	}
	fmt.Println("\n  payment takes   connection held   needed of", instances*pool, "  most requests/s")
	for _, pay := range []float64{paySec, 0.5, 2, 30} {
		hold := txSec + payShare*pay
		fmt.Printf("  %10.2f s   %12.0f ms   %12.0f   %15.0f\n", pay, hold*1000, peak*hold, instances*pool/hold)
	}
	fmt.Printf("\npayment outside the transaction: %.0f of %d connections, however slow it is\n", peak*txSec, instances*pool)
}
