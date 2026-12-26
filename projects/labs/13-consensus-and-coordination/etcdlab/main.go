// Command etcdlab measures a real etcd cluster: what writes and reads cost, how long it
// can't be used when its leader crashes or hands over, and what is left without a majority.
//
//	cd 13-consensus-and-coordination && docker compose up -d --wait e1 e2 e3 && cd ..
//	go run ./13-consensus-and-coordination/etcdlab      # 90 s
//
// It kills and restarts containers of this compose project, and nothing else.
package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"
)

var endpoints = []string{"127.0.0.1:52379", "127.0.0.1:52380", "127.0.0.1:52381"}

const prefix = "etcdlab/"

func main() {
	c := client(endpoints...)
	defer c.Close()
	ctx := context.Background()
	if _, err := c.Delete(ctx, prefix, clientv3.WithPrefix()); err != nil {
		log.Fatal("is the cluster running? ", err)
	}
	costs(ctx, c)
	limits(ctx, c)
	failover(ctx, c)
	minority(ctx, c)
	_, _ = c.Delete(ctx, prefix, clientv3.WithPrefix())
}

func client(to ...string) *clientv3.Client {
	c, err := clientv3.New(clientv3.Config{Endpoints: to, DialTimeout: 5 * time.Second, Logger: zap.NewNop()})
	if err != nil {
		log.Fatal(err)
	}
	return c
}

// run calls f from a number of clients for d, each one after its last call has ended.
func run(clients int, d time.Duration, f func(i int) error) (perSecond float64, p50, p99 time.Duration) {
	var mu sync.Mutex
	var all []time.Duration
	var wg sync.WaitGroup
	start := time.Now()
	for i := range clients {
		wg.Go(func() {
			var mine []time.Duration
			for time.Since(start) < d {
				t := time.Now()
				if err := f(i); err != nil {
					log.Fatal(err)
				}
				mine = append(mine, time.Since(t))
			}
			mu.Lock()
			all = append(all, mine...)
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.Sort(all)
	return float64(len(all)) / time.Since(start).Seconds(), all[len(all)/2], all[len(all)*99/100]
}

func costs(ctx context.Context, c *clientv3.Client) {
	fmt.Println("1. Costs, with values of 256 bytes. All servers share this machine and its disk")
	value := strings.Repeat("x", 256)
	fmt.Printf("   %-46s %8s %10s %10s %10s\n", "", "clients", "per second", "p50", "p99")
	for _, t := range []struct {
		name    string
		clients []int
		f       func(i int) error
	}{
		{"put", []int{1, 100}, func(i int) error {
			_, err := c.Put(ctx, fmt.Sprintf("%sk%d", prefix, i), value)
			return err
		}},
		{"get (linearizable, the default)", []int{1, 100}, func(i int) error {
			_, err := c.Get(ctx, fmt.Sprintf("%sk%d", prefix, i))
			return err
		}},
		{"get (serializable: one server, maybe old)", []int{1, 100}, func(i int) error {
			_, err := c.Get(ctx, fmt.Sprintf("%sk%d", prefix, i), clientv3.WithSerializable())
			return err
		}},
	} {
		for _, n := range t.clients {
			rate, p50, p99 := run(n, 3*time.Second, t.f)
			fmt.Printf("   %-46s %8d %10.0f %7.2f ms %7.2f ms\n", t.name, n, rate, ms(p50), ms(p99))
		}
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func limits(ctx context.Context, c *clientv3.Client) {
	fmt.Println("\n2. What etcd refuses")
	_, err := c.Put(ctx, prefix+"big", strings.Repeat("x", 2_000_000))
	fmt.Printf("   a value of 2 MB: %v\n", err)

	first, _ := c.Put(ctx, prefix+"config", "v1")
	last, _ := c.Put(ctx, prefix+"config", "v2")
	if _, err := c.Compact(ctx, last.Header.Revision); err != nil {
		log.Fatal(err)
	}
	for r := range c.Watch(ctx, prefix+"config", clientv3.WithRev(first.Header.Revision)) {
		fmt.Printf("   a watch from a revision that has been compacted: %v (oldest available: +%d)\n", r.Err(), r.CompactRevision-first.Header.Revision)
		break
	}
}

func leader(ctx context.Context, c *clientv3.Client) (index int, id uint64) {
	for {
		for i, e := range endpoints {
			t, cancel := context.WithTimeout(ctx, time.Second)
			s, err := c.Status(t, e)
			cancel()
			if err == nil && s.Leader == s.Header.MemberId {
				return i, s.Header.MemberId
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func docker(args ...string) {
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		log.Fatalf("docker %v: %v: %s", args, err, out)
	}
}

func container(i int) string { return fmt.Sprintf("bem-consensus-e%d-1", i+1) }

// gap writes all the time, does something to the cluster, and returns the longest time
// between two confirmed writes.
func gap(ctx context.Context, c *clientv3.Client, watch time.Duration, hurt func()) time.Duration {
	stop := make(chan struct{})
	longest := make(chan time.Duration)
	go func() {
		last, worst := time.Now(), time.Duration(0)
		for {
			select {
			case <-stop:
				longest <- worst
				return
			default:
			}
			t, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			_, err := c.Put(t, prefix+"beat", "x")
			cancel()
			if err == nil {
				worst = max(worst, time.Since(last))
				last = time.Now()
			}
		}
	}()
	time.Sleep(500 * time.Millisecond)
	hurt()
	time.Sleep(watch)
	close(stop)
	return <-longest
}

func failover(ctx context.Context, c *clientv3.Client) {
	const times = 5
	fmt.Println("\n3. The longest time without a confirmed write. A client tries again after 200 ms")
	var crash, handover []time.Duration
	for range times {
		i, _ := leader(ctx, c)
		crash = append(crash, gap(ctx, c, 4*time.Second, func() { docker("kill", container(i)) }))
		docker("start", container(i))
		time.Sleep(time.Second)
	}
	for range times {
		i, id := leader(ctx, c)
		members, err := c.MemberList(ctx)
		if err != nil {
			log.Fatal(err)
		}
		to := uint64(0)
		for _, m := range members.Members {
			if m.ID != id {
				to = m.ID
			}
		}
		direct := client(endpoints[i]) // only the leader accepts this request
		handover = append(handover, gap(ctx, c, time.Second, func() {
			if _, err := direct.MoveLeader(ctx, to); err != nil {
				log.Print("move: ", err)
			}
		}))
		direct.Close()
	}
	show := func(name string, d []time.Duration) {
		slices.Sort(d)
		fmt.Printf("   %-40s", name)
		for _, x := range d {
			fmt.Printf(" %7.0f ms", ms(x))
		}
		fmt.Println()
	}
	show("the leader is killed", crash)
	show("the leader hands over (MoveLeader)", handover)
}

func minority(ctx context.Context, c *clientv3.Client) {
	fmt.Println("\n4. Two of three servers are gone")
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	_, err := c.Put(ctx, prefix+"stock", "17")
	must(err)
	time.Sleep(200 * time.Millisecond) // so that the last server has it, too
	docker("kill", container(0), container(1))
	alone := client(endpoints[2])
	defer alone.Close()
	try := func(name string, f func(ctx context.Context) (string, error)) {
		t, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		start := time.Now()
		v, err := f(t)
		result := "ok, " + v
		if err != nil {
			result = "failed: " + err.Error()
		}
		fmt.Printf("   %-40s after %4.0f ms: %s\n", name, ms(time.Since(start)), result)
	}
	time.Sleep(2 * time.Second)
	try("put stock=16", func(ctx context.Context) (string, error) {
		_, err := alone.Put(ctx, prefix+"stock", "16")
		return "", err
	})
	get := func(o ...clientv3.OpOption) func(ctx context.Context) (string, error) {
		return func(ctx context.Context) (string, error) {
			r, err := alone.Get(ctx, prefix+"stock", o...)
			if err != nil {
				return "", err
			}
			return "stock=" + string(r.Kvs[0].Value), nil
		}
	}
	try("get stock (linearizable)", get())
	try("get stock (serializable)", get(clientv3.WithSerializable()))
	docker("start", container(0), container(1))
	leader(ctx, c)
	time.Sleep(time.Second)
	try("get stock, all servers are back", get())
}
