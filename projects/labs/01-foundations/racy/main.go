// racy has a data race on purpose. Run it with and without -race.
package main

import (
	"fmt"
	"sync"
)

func main() {
	var wg sync.WaitGroup
	hits := 0 // FLAWED: do not copy — shared without synchronization
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				hits++
			}
		})
	}
	wg.Wait()
	fmt.Println("hits:", hits)
}
