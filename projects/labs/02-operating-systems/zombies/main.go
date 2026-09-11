//go:build linux

// zombies demonstrates the PID 1 reaping problem. Each child shell starts a
// background grandchild and exits; the grandchild is orphaned and
// re-parented to PID 1. When it exits, PID 1 must wait(2) for it, or it
// stays a zombie. A Go program running as PID 1 does not do that unless it
// is written to; an init process (docker run --init) does.
//
//	docker run --rm ... /tmp/zombies          # zombies remain
//	docker run --rm --init ... /tmp/zombies   # tini is PID 1 and reaps them
package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

func main() {
	fmt.Printf("I am pid %d\n", os.Getpid())
	for range 5 {
		// The shell exits at once; its background `sleep` is orphaned.
		exec.Command("sh", "-c", "sleep 0.2 & exit 0").Run()
	}
	time.Sleep(time.Second) // let the orphaned sleeps finish
	out, _ := exec.Command("ps", "-o", "pid,ppid,stat,cmd").Output()
	fmt.Print(string(out))
}
