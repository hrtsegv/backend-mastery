// Command doorlab lets strangers send wrong tokens to a gateway. Every wrong signature costs the
// gateway time and the stranger nothing. Four orders of the same checks: what does each cost, and
// how many honest customers are refused?
//
//	go run ./22-advanced-projects/doorlab    # 12 s
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"time"
)

func main() {
	warm()
	verify, known, bucket := costs()
	attacks(verify, known, bucket)
}

// ---- 1. what a check costs

func costs() (verify, known, bucket time.Duration) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		panic(err)
	}
	const n = 4096
	tokens := make([]string, n)
	remembered := map[[32]byte]string{}
	for i := range tokens {
		text := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"sub":"customer-%d","exp":1798000000,"scope":"orders"}`, i))
		sig := ed25519.Sign(priv, []byte(text))
		tokens[i] = text + "." + base64.RawURLEncoding.EncodeToString(sig)
		remembered[sha256.Sum256([]byte(tokens[i]))] = "customer"
	}
	best := func(f func(i int)) time.Duration {
		took := time.Hour
		for range 5 {
			start := time.Now()
			for i := range n {
				f(i)
			}
			took = min(took, time.Since(start)/n)
		}
		return took
	}
	good := 0
	verify = best(func(i int) {
		text, s, _ := strings.Cut(tokens[i], ".")
		sig, _ := base64.RawURLEncoding.DecodeString(s)
		sig[3]++ // a wrong one costs as much as a right one
		if ed25519.Verify(pub, []byte(text), sig) {
			good++
		}
	})
	known = best(func(i int) {
		if remembered[sha256.Sum256([]byte(tokens[i]))] != "" {
			good++
		}
	})
	type b struct {
		tokens float64
		at     int64
	}
	var mu sync.Mutex
	buckets := map[string]*b{}
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("198.51.%d.%d", i/250, i%250)
		buckets[names[i]] = &b{}
	}
	bucket = best(func(i int) {
		now := time.Now().UnixNano()
		mu.Lock()
		x := buckets[names[i]]
		x.tokens = min(40, x.tokens+float64(now-x.at)*20/1e9)
		x.at = now
		if x.tokens >= 1 {
			x.tokens--
			good++
		}
		mu.Unlock()
	})
	runtime.KeepAlive(good)
	fmt.Println("1. One check, on one processor:")
	fmt.Printf("   %-44s %8.1f µs\n", "the signature of a token (Ed25519)", verify.Seconds()*1e6)
	fmt.Printf("   %-44s %8.1f µs\n", "a token that's remembered: hash, look up", known.Seconds()*1e6)
	fmt.Printf("   %-44s %8.1f µs\n", "count in the bucket of an address", bucket.Seconds()*1e6)
	return verify, known, bucket
}

// ---- 2. the attack

type bucket struct{ tokens, at float64 }

func (b *bucket) take(now, rate, burst, n float64) bool {
	if b.at == 0 {
		b.tokens = burst
	}
	b.tokens = min(burst, b.tokens+(now-b.at)*rate)
	b.at = now
	if b.tokens < n {
		return false
	}
	b.tokens -= n
	return true
}

func attacks(verify, known, count time.Duration) {
	const (
		seconds  = 6
		honest   = 10_000  // requests per second from 5,000 homes with one customer each
		office   = 300     // requests per second from one address with 600 customers
		strange  = 200_000 // wrong tokens per second
		newToken = 0.01    // of the honest requests: a token that isn't remembered yet
	)
	fmt.Printf("\n2. %d honest requests per second, %d more from an office with one address, and %d wrong tokens per second.\n", honest, office, strange)
	fmt.Printf("   One address may send 20 requests per second, or, where only failures count, 5 wrong tokens per second.\n")
	fmt.Printf("   %-44s %-18s %12s %10s %10s %10s\n", "", "strangers from", "processors", "homes", "office", "new tokens")
	fmt.Printf("   %-44s %-18s %12s %10s %10s %10s\n", "the order", "", "busy", "refused", "refused", "refused")
	for _, from := range []int{500, 200_000} {
		for _, order := range []string{"signature first", "address first, all requests count", "remembered, address by failures, signature", "... and at most 2 processors for signatures"} {
			r := rand.New(rand.NewPCG(22, 9))
			by := map[int]*bucket{}
			get := func(a int) *bucket {
				b := by[a]
				if b == nil {
					b = &bucket{}
					by[a] = b
				}
				return b
			}
			var work time.Duration
			var all, refused [3]int // homes, office, everybody with a new token
			signatures := bucket{}  // for the last order: time for signatures
			total := seconds * (honest + office + strange)
			for i := range total {
				now := 1 + float64(i)/float64(total)*seconds
				who, address, wrong := 0, 0, false
				switch x := r.IntN(honest + office + strange); {
				case x < honest:
					address = 1_000_000 + r.IntN(5000)
				case x < honest+office:
					who, address = 1, 2_000_000
				default:
					address, wrong = r.IntN(from), true
				}
				fresh := !wrong && r.Float64() < newToken
				no := false
				switch order {
				case "signature first":
					if wrong || fresh {
						work += verify
					}
					work += known
				case "address first, all requests count":
					work += count
					if no = !get(address).take(now, 20, 40, 1); !no {
						work += known
						if wrong || fresh {
							work += verify
						}
					}
				default:
					work += known
					if !wrong && !fresh {
						break
					}
					work += count
					b := get(address)
					if no = !b.take(now, 5, 10, 0) || b.tokens < 1; no {
						break
					}
					if strings.HasPrefix(order, "...") && !signatures.take(now, 2, 0.2, verify.Seconds()) {
						no = true
						break
					}
					work += verify
					if wrong {
						b.tokens--
					}
				}
				if !wrong {
					all[who]++
					if no {
						refused[who]++
					}
					if fresh {
						all[2]++
						if no {
							refused[2]++
						}
					}
				}
			}
			share := func(k int) string { return fmt.Sprintf("%.1f%%", 100*float64(refused[k])/float64(all[k])) }
			fmt.Printf("   %-44s %-18s %12.2f %10s %10s %10s\n", order, fmt.Sprintf("%d addresses", from), work.Seconds()/seconds, share(0), share(1), share(2))
		}
	}
}

func warm() {
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			x := uint32(1)
			for start := time.Now(); time.Since(start) < 8*time.Second; {
				for range 1_000_000 {
					x ^= x << 13
					x ^= x >> 17
				}
			}
			runtime.KeepAlive(x)
		})
	}
	wg.Wait()
}
