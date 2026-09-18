// dnslookup shows what Go's resolver does: which resolver it chose (set
// GODEBUG=netdns=go+2 or cgo+2 to see the decision), how long a lookup takes,
// and that repeated lookups are repeated round trips — the net package does
// not cache.
//
//	go run ./03-networking/dnslookup -host example.com
//	GODEBUG=netdns=go+2 go run ./03-networking/dnslookup -host example.com
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	host := flag.String("host", "example.com", "name to resolve")
	n := flag.Int("n", 10, "lookups to perform")
	flag.Parse()

	if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		fmt.Printf("/etc/resolv.conf:\n%s\n", b)
	}
	r := &net.Resolver{PreferGo: true}
	var total time.Duration
	for i := range *n {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		start := time.Now()
		addrs, err := r.LookupHost(ctx, *host)
		el := time.Since(start)
		cancel()
		total += el
		if i < 3 || i == *n-1 {
			fmt.Printf("lookup %2d: %-8v addrs=%v err=%v\n", i+1, el.Round(100*time.Microsecond), addrs, err)
		}
	}
	fmt.Printf("%d lookups, mean %v — every one a network round trip\n", *n, (total / time.Duration(*n)).Round(100*time.Microsecond))
}
