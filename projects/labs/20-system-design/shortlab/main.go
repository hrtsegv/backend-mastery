// Command shortlab makes codes for short links in five ways and lets somebody guess them.
//
//	go run ./20-system-design/shortlab           # 6 s
//	go run ./20-system-design/shortlab -serve    # an experiment for your browser
package main

import (
	"crypto/aes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"math/big"
	"math/bits"
	mrand "math/rand/v2"
	"net/http"
	"strings"
	"sync"
)

const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var space7 = pow62(7)

func pow62(n int) uint64 {
	x := uint64(1)
	for range n {
		x *= 62
	}
	return x
}

func encode(x uint64, length int) string {
	b := make([]byte, length)
	for i := length - 1; i >= 0; i-- {
		b[i] = alphabet[x%62]
		x /= 62
	}
	return string(b)
}

// ---- 1. five generators. Each returns a number below 62^7 (or 62^10).

// scramble maps the numbers below 62^7 onto each other in an order that only the owner of
// the key knows: a Feistel network over 42 bits. A result that's too large goes through once
// more, so every number is hit exactly once.
type scramble struct{ keys [4]uint32 }

func (s scramble) at(x uint64) uint64 {
	for {
		l, r := uint32(x>>21), uint32(x&(1<<21-1))
		for _, k := range s.keys {
			// any function will do here, as long as nobody can predict it without the key
			f := uint32((uint64(r)*0x9E3779B1 ^ uint64(k)*0x85EBCA6B) * 0xC2B2AE3D27D4EB4F >> 40)
			l, r = r, (l^f)&(1<<21-1)
		}
		x = uint64(l)<<21 | uint64(r)
		if x < space7 {
			return x
		}
	}
}

func secureBelow(n uint64) uint64 {
	x, err := rand.Int(rand.Reader, new(big.Int).SetUint64(n))
	if err != nil {
		log.Fatal(err)
	}
	return x.Uint64()
}

type generator struct {
	name   string
	length int
	code   func(i, target int) uint64        // link i leads to address number target
	guess  func(mine uint64, try int) uint64 // what somebody tries who owns one link
}

func codes() {
	const links, tries = 3_000_000, 1_000_000
	keys := scramble{}
	for i := range keys.keys {
		keys.keys[i] = uint32(secureBelow(1 << 32))
	}
	// Fast random numbers from AES in counter mode; crypto/rand would do, but takes longer here.
	seed := make([]byte, 16)
	rand.Read(seed)
	block, _ := aes.NewCipher(seed)
	var ctr, out [16]byte
	n := uint64(0)
	random := func(below uint64) uint64 {
		n++
		binary.LittleEndian.PutUint64(ctr[:], n)
		block.Encrypt(out[:], ctr[:])
		hi, _ := bits.Mul64(binary.LittleEndian.Uint64(out[:]), below)
		return hi
	}
	any7 := func(uint64, int) uint64 { return random(space7) }
	any10 := func(uint64, int) uint64 { return random(pow62(10)) }
	generators := []generator{
		{"a counter", 7, func(i, _ int) uint64 { return 1_000_000_000 + uint64(i) },
			func(mine uint64, try int) uint64 { return mine - 1 - uint64(try) }},
		{"a counter, scrambled", 7, func(i, _ int) uint64 { return keys.at(1_000_000_000 + uint64(i)) }, any7},
		{"hash of the address, 7", 7, func(_, target int) uint64 {
			h := sha256.Sum256(fmt.Appendf(nil, "https://shop.example/invoices/%d", target))
			return binary.BigEndian.Uint64(h[:]) % space7
		}, any7},
		{"random, 7 characters", 7, func(int, int) uint64 { return random(space7) }, any7},
		{"random, 10 characters", 10, func(int, int) uint64 { return random(pow62(10)) }, any10},
	}
	fmt.Printf("1. %d million links, made in five ways. Every tenth address is shortened twice.\n", links/1_000_000)
	fmt.Println("   Then somebody with one link of their own tries a million others.")
	fmt.Printf("   %-26s %-11s %-11s %12s %12s\n", "", "one link", "the next", "used twice", "found")
	for _, g := range generators {
		seen := make(map[uint64]struct{}, links)
		twice := 0
		var first, second uint64
		for i := range links {
			// link 10 k + 9 has the same address as link 10 k
			target := i
			if i%10 == 9 {
				target = i - 9
			}
			c := g.code(i, target)
			if _, ok := seen[c]; ok {
				twice++
			}
			seen[c] = struct{}{}
			switch i {
			case links - 2:
				first = c
			case links - 1:
				second = c
			}
		}
		found := 0
		for t := range tries {
			if _, ok := seen[g.guess(first, t)]; ok {
				found++
			}
		}
		fmt.Printf("   %-26s %-11s %-11s %12d %12d\n", g.name, encode(first, g.length), encode(second, g.length), twice, found)
	}
}

// ---- 2. how long must a code be?

func scan() {
	const links = 30_000_000 * 36 // three years
	const perSecond = 1000
	fmt.Printf("\n2. %.2f billion links exist. Somebody tries %d random codes per second.\n", float64(links)/1e9, perSecond)
	fmt.Printf("   %-11s %22s %15s %23s\n", "characters", "one code of ... works", "found per day", "with a limit on misses")
	// The limit: 30 wrong codes per hour and address, against somebody with 10,000 addresses.
	const limited = 30 * 24 * 10_000
	for n := 5; n <= 12; n++ {
		density := math.Min(1, links/math.Pow(62, float64(n)))
		fmt.Printf("   %-11d %22s %15s %23s\n", n, group(1/density), rate(perSecond*86400*density), rate(limited*density))
	}
	// Check the formula in a small world: 62^4 codes, filled as densely as 62^6 with these links.
	size := pow62(4)
	density := links / math.Pow(62, 6)
	r := mrand.New(mrand.NewPCG(20, 3))
	used := map[uint64]bool{}
	for len(used) < int(density*float64(size)) {
		used[r.Uint64N(size)] = true
	}
	hit := 0
	const tries = 3_000_000
	for range tries {
		if used[r.Uint64N(size)] {
			hit++
		}
	}
	fmt.Printf("   (check for 6 characters, in a small copy: one of %.1f)\n", float64(tries)/float64(hit))
}

func rate(perDay float64) string {
	switch {
	case perDay >= 10:
		return group(perDay)
	case perDay >= 0.5:
		return fmt.Sprintf("%.1f", perDay)
	case perDay >= 1.0/365:
		return fmt.Sprintf("one in %.0f days", 1/perDay)
	}
	return fmt.Sprintf("one in %s years", group(1/perDay/365))
}

func group(x float64) string {
	s := fmt.Sprintf("%.0f", x)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ---- 3. what does somebody wait for?

func waiting() {
	fmt.Println("\n3. A new visitor clicks. How long until the browser knows the real address?")
	fmt.Println("   (one round trip each for TCP, TLS 1.3 and the request; without DNS)")
	fmt.Printf("   %-34s %9s %9s %9s\n", "", "database", "Redis", "edge")
	const database, cache = 0.24, 0.06 // ms, measured by blocklab
	for _, u := range []struct {
		name      string
		rtt, edge float64
	}{{"same country, 15 ms away", 15, 10}, {"other coast, 70 ms", 70, 12}, {"other continent, 250 ms", 250, 15}} {
		fmt.Printf("   %-34s %6.1f ms %6.1f ms %6.1f ms\n", u.name, 3*u.rtt+database, 3*u.rtt+cache, 3*u.edge+cache)
	}
}

// ---- the experiment for the browser

func serve() {
	var mu sync.Mutex
	asked := map[string]int{}
	kinds := []string{"301", "301-private-90s", "302", "307", "308"}
	http.HandleFunc("/s/", func(w http.ResponseWriter, r *http.Request) {
		kind := strings.TrimPrefix(r.URL.Path, "/s/")
		mu.Lock()
		asked[kind]++
		mu.Unlock()
		log.Println("asked for", r.URL.Path)
		status := 0
		fmt.Sscanf(kind, "%d", &status)
		if status < 300 || status > 399 {
			http.NotFound(w, r)
			return
		}
		if kind == "301-private-90s" {
			w.Header().Set("Cache-Control", "private, max-age=90")
		}
		http.Redirect(w, r, "/target?from="+kind, status)
	})
	http.HandleFunc("/target", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "<p>You've arrived from <b>%s</b>. <a href=\"/\">Back</a>", kinds[max(0, index(kinds, r.URL.Query().Get("from")))])
	})
	http.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, "<h1>Click each link three times</h1><table border=1 cellpadding=8><tr><th>link<th>the server was asked")
		mu.Lock()
		defer mu.Unlock()
		for _, k := range kinds {
			fmt.Fprintf(w, "<tr><td><a href=\"/s/%s\">/s/%s</a><td>%d times", k, k, asked[k])
		}
		fmt.Fprint(w, "</table>")
	})
	log.Println("open http://127.0.0.1:8320")
	log.Fatal(http.ListenAndServe("127.0.0.1:8320", nil))
}

func index(s []string, x string) int {
	for i, y := range s {
		if x == y {
			return i
		}
	}
	return -1
}

func main() {
	browser := flag.Bool("serve", false, "start a server with five kinds of redirects")
	flag.Parse()
	if *browser {
		serve()
	}
	codes()
	scan()
	waiting()
}
