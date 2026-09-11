//go:build linux

// noterm installs no signal handling at all and sleeps. Use it to see what
// the Go runtime does with SIGTERM by default, including when the program
// is PID 1 inside a container.
//
//	docker run -d --name n ... /tmp/noterm ; time docker stop n ; docker logs n
package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	fmt.Printf("pid %d: sleeping with no signal handlers\n", os.Getpid())
	for {
		time.Sleep(time.Second)
	}
}
