// Command locklab uses the locks of a real etcd cluster: a holder that stands still for
// longer than its lease, and what happens when many clients wait for the same lock.
//
//	cd 13-consensus-and-coordination && docker compose up -d --wait e1 e2 e3 && cd ..
//	go run ./13-consensus-and-coordination/locklab      # 10 s
package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
	"go.uber.org/zap"
)

const prefix = "locklab/"

var ctx = context.Background()

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	c, err := clientv3.New(clientv3.Config{Endpoints: []string{"127.0.0.1:52379", "127.0.0.1:52380", "127.0.0.1:52381"}, DialTimeout: 5 * time.Second, Logger: zap.NewNop()})
	check(err)
	defer c.Close()
	_, err = c.Delete(ctx, prefix, clientv3.WithPrefix())
	check(err)
	pause(c)
	herd(c)
	_, _ = c.Delete(ctx, prefix, clientv3.WithPrefix())
}

// storage is something outside of etcd that is protected by the lock.
type storage struct {
	mu      sync.Mutex
	highest int64
	value   string
}

func (s *storage) write(token int64, value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if token < s.highest {
		return false
	}
	s.highest, s.value = token, value
	return true
}

func pause(c *clientv3.Client) {
	fmt.Println("1. A holds a lock with a lease of 2 s and then stands still for 4 s")
	start := time.Now()
	say := func(format string, args ...any) {
		fmt.Printf("   %4.1f s  %s\n", time.Since(start).Seconds(), fmt.Sprintf(format, args...))
	}
	var files storage

	a, err := concurrency.NewSession(c, concurrency.WithTTL(2))
	check(err)
	lockA := concurrency.NewMutex(a, prefix+"files")
	check(lockA.Lock(ctx))
	tokenA := lockA.Header().Revision
	say("A has the lock, token %d", tokenA)
	files.write(tokenA, "written by A")
	a.Orphan() // from now on, nobody renews the lease: the process stands still

	b, err := concurrency.NewSession(c, concurrency.WithTTL(10))
	check(err)
	lockB := concurrency.NewMutex(b, prefix+"files")
	check(lockB.Lock(ctx))
	tokenB := lockB.Header().Revision
	say("B has the lock, token %d", tokenB)
	files.write(tokenB, "written by B")

	time.Sleep(time.Until(start.Add(4 * time.Second)))
	say("A wakes up. It believes that it still has the lock, and writes")
	say("   the storage compares tokens. Accepted: %v. Content: %q", files.write(tokenA, "written by A, too late"), files.value)
	r, err := c.Txn(ctx).If(lockA.IsOwner()).Then(clientv3.OpPut(prefix+"data", "written by A, too late")).Commit()
	check(err)
	say("   the data is in etcd itself, \"if I am the owner, then put\". Accepted: %v", r.Succeeded)
	_, err = c.Put(ctx, prefix+"data", "written by A, too late")
	check(err)
	say("   a plain put to etcd, without the condition. Accepted: true")
	check(lockB.Unlock(ctx))
	b.Close()
}

// herd: many clients wait for one lock. Each holder gives it back at once.
func herd(c *clientv3.Client) {
	fmt.Println("\n2. N clients want the same lock at the same moment, and each gives it back at once")
	fmt.Printf("   %6s %-44s %10s %12s %10s\n", "N", "", "requests", "woken up", "time")
	for _, n := range []int{10, 50, 100} {
		for _, queue := range []bool{false, true} {
			var requests, woken atomic.Int64
			key := fmt.Sprintf("%sherd-%d-%v", prefix, n, queue)
			start := time.Now()
			var wg sync.WaitGroup
			for i := range n {
				wg.Go(func() {
					if queue {
						inLine(c, key, i, &requests, &woken)
					} else {
						everybody(c, key, i, &requests, &woken)
					}
				})
			}
			wg.Wait()
			name := "all watch the lock"
			if queue {
				name = "each watches the one before (as etcd does)"
			}
			fmt.Printf("   %6d %-44s %10d %12d %7.0f ms\n", n, name, requests.Load(), woken.Load(), float64(time.Since(start).Milliseconds()))
		}
	}
}

func everybody(c *clientv3.Client, key string, me int, requests, woken *atomic.Int64) {
	for {
		requests.Add(1)
		r, err := c.Txn(ctx).If(clientv3.Compare(clientv3.CreateRevision(key), "=", 0)).
			Then(clientv3.OpPut(key, fmt.Sprint(me))).Else(clientv3.OpGet(key)).Commit()
		check(err)
		if r.Succeeded {
			requests.Add(1)
			_, err := c.Delete(ctx, key)
			check(err)
			return
		}
		wait(c, key, r.Header.Revision+1, requests)
		woken.Add(1)
	}
}

func inLine(c *clientv3.Client, key string, me int, requests, woken *atomic.Int64) {
	mine := fmt.Sprintf("%s/%d", key, me)
	requests.Add(1)
	p, err := c.Put(ctx, mine, "")
	check(err)
	for {
		// Is there a key that was created before mine? Take the last one of these.
		requests.Add(1)
		r, err := c.Get(ctx, key+"/", append(clientv3.WithLastCreate(), clientv3.WithMaxCreateRev(p.Header.Revision-1))...)
		check(err)
		if len(r.Kvs) == 0 {
			break
		}
		wait(c, string(r.Kvs[0].Key), r.Header.Revision+1, requests)
		woken.Add(1)
	}
	requests.Add(1)
	_, err = c.Delete(ctx, mine)
	check(err)
}

// wait returns when the key has been deleted after the given revision.
func wait(c *clientv3.Client, key string, from int64, requests *atomic.Int64) {
	w, cancel := context.WithCancel(ctx)
	defer cancel()
	requests.Add(1)
	for r := range c.Watch(w, key, clientv3.WithRev(from), clientv3.WithFilterPut()) {
		check(r.Err())
		for _, e := range r.Events {
			if e.Type == clientv3.EventTypeDelete {
				return
			}
		}
	}
}
