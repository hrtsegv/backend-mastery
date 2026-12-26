// Command grouplab works on the partitions of a real Kafka topic with a consumer group. It
// kills consumers in the middle of a batch, looks for the limit of parallel work, and
// checks what happens to the order of the events of one customer.
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
//	go run ./14-messaging/grouplab      # 75 s
package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

func main() {
	deaths()
	parallel()
	resize()
}

func fill(topic string, n, keys int) {
	c := lab.Client(kgo.DefaultProduceTopic(topic))
	defer c.Close()
	next := make([]int, keys)
	for i := range n {
		k := i % keys
		c.Produce(ctx, &kgo.Record{Key: fmt.Appendf(nil, "customer-%d", k), Value: fmt.Appendf(nil, "%d", next[k])}, func(_ *kgo.Record, err error) { lab.Check(err) })
		next[k]++
	}
	lab.Check(c.Flush(ctx))
}

func groupOpts(topic, name string) []kgo.Opt {
	return []kgo.Opt{kgo.ConsumerGroup(name), kgo.ConsumeTopics(topic), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.FetchMaxWait(100 * time.Millisecond), kgo.SessionTimeout(3 * time.Second), kgo.HeartbeatInterval(300 * time.Millisecond)}
}

func records(c *kgo.Client, max int, wait time.Duration) []*kgo.Record {
	limit, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	f := c.PollRecords(limit, max)
	f.EachError(func(_ string, _ int32, err error) {
		if !errors.Is(err, context.DeadlineExceeded) {
			lab.Check(err)
		}
	})
	return f.Records()
}

// deaths: a consumer works on 4,000 records and dies in the middle of a batch, 10 times.
func deaths() {
	const n = 4000
	fmt.Printf("1. %d records, 200 per poll. The consumer dies 10 times, each time in the middle of a batch\n", n)
	fmt.Printf("   %-46s %14s %14s\n", "the position is committed ...", "not processed", "twice or more")
	for _, v := range []string{"before the work", "after the work", "by a timer, every 100 ms, as far as polled", "by a timer, only what is finished", "after every record"} {
		lab.Topic("group-deaths", 1, 3, nil)
		fill("group-deaths", n, 1)
		name := fmt.Sprintf("deaths-%d", time.Now().UnixNano())
		seen := map[int64]int{}
		for life := range 11 {
			opts := []kgo.Opt{kgo.InstanceID("one")} // keeps its place, so that nobody waits for the session timeout
			switch v {
			case "by a timer, every 100 ms, as far as polled":
				opts = append(opts, kgo.GreedyAutoCommit(), kgo.AutoCommitInterval(100*time.Millisecond))
			case "by a timer, only what is finished":
				opts = append(opts, kgo.AutoCommitMarks(), kgo.AutoCommitInterval(100*time.Millisecond))
			default:
				opts = append(opts, kgo.DisableAutoCommit())
			}
			c := lab.MortalClient(append(groupOpts("group-deaths", name), opts...)...)
			budget := 330 // records until death
			if life == 10 {
				budget = n
			}
			for budget > 0 {
				rs := records(c.Client, 200, 1500*time.Millisecond)
				if len(rs) == 0 {
					break
				}
				if v == "before the work" {
					lab.Check(c.CommitRecords(ctx, rs...))
				}
				for _, r := range rs {
					if budget == 0 {
						break
					}
					budget--
					seen[r.Offset]++
					time.Sleep(500 * time.Microsecond)
					switch v {
					case "after every record":
						lab.Check(c.CommitRecords(ctx, r))
					case "by a timer, only what is finished":
						c.MarkCommitRecords(r)
					}
				}
				if budget > 0 && v == "after the work" {
					lab.Check(c.CommitRecords(ctx, rs...))
				}
			}
			c.Kill()
		}
		twice := 0
		for _, k := range seen {
			if k > 1 {
				twice++
			}
		}
		fmt.Printf("   %-46s %14d %14d\n", v, n-len(seen), twice)
	}
}

// parallel: every record needs 5 ms. How many can be done at once, and in which order?
func parallel() {
	const n, keys = 6000, 100
	fmt.Printf("\n2. %d records of %d customers, 5 ms of work each, topic with 6 partitions\n", n, keys)
	for i, v := range []struct {
		name            string
		members, worker int
		keyed           bool
	}{
		{"1 consumer, one record after the other", 1, 1, false},
		{"6 consumers", 6, 1, false},
		{"12 consumers", 12, 1, false},
		{"6 consumers with 16 goroutines each, any", 6, 16, false},
		{"6 consumers with 16 goroutines each, by customer", 6, 16, true},
	} {
		lab.Topic("group-parallel", 6, 3, nil)
		name := fmt.Sprintf("parallel-%d", time.Now().UnixNano())
		var mu sync.Mutex
		last, wrong := map[string]int{}, 0
		var done atomic.Int64
		work := func(r *kgo.Record) {
			time.Sleep(5 * time.Millisecond)
			var i int
			fmt.Sscan(string(r.Value), &i)
			mu.Lock()
			if k := string(r.Key); i < last[k] {
				wrong++
			} else {
				last[k] = i
			}
			mu.Unlock()
			done.Add(1)
		}
		var clients []*kgo.Client
		for range v.members {
			clients = append(clients, lab.Client(append(groupOpts("group-parallel", name), kgo.DisableAutoCommit())...))
		}
		limit := int64(n)
		if v.members*v.worker == 1 {
			limit = 1000
		}
		time.Sleep(3 * time.Second) // everybody has joined, and the partitions are distributed
		fill("group-parallel", n, keys)
		if i == 0 {
			var size [6]int
			for _, r := range lab.Read("group-parallel") {
				size[r.Partition]++
			}
			fmt.Printf("   records per partition: %v\n", size)
			fmt.Printf("   %-52s %10s %14s\n", "", "records/s", "out of order")
		}
		var once sync.Once
		var start time.Time
		var wg sync.WaitGroup
		for _, c := range clients {
			wg.Go(func() {
				for done.Load() < limit {
					rs := records(c, 200, 200*time.Millisecond)
					if len(rs) == 0 {
						continue
					}
					once.Do(func() { start = time.Now() })
					lanes := make([]chan *kgo.Record, v.worker)
					var all sync.WaitGroup
					shared := make(chan *kgo.Record, len(rs))
					for w := range lanes {
						lanes[w] = shared
						if v.keyed {
							lanes[w] = make(chan *kgo.Record, len(rs))
						}
						all.Go(func() {
							for r := range lanes[w] {
								work(r)
							}
						})
					}
					for _, r := range rs {
						if v.keyed {
							h := fnv.New32a()
							h.Write(r.Key)
							lanes[h.Sum32()%uint32(v.worker)] <- r
						} else {
							shared <- r
						}
					}
					close(shared)
					for _, l := range lanes {
						if v.keyed {
							close(l)
						}
					}
					all.Wait() // before the next batch, and before a commit
				}
			})
		}
		wg.Wait()
		fmt.Printf("   %-52s %10.0f %14d\n", v.name, float64(done.Load())/time.Since(start).Seconds(), wrong)
		for _, c := range clients {
			c.Close()
		}
	}
}

// resize: more partitions for a topic that is in use.
func resize() {
	fmt.Println("\n3. A topic gets 9 instead of 6 partitions, while its events are still waiting to be read")
	part := func(p kgo.Partitioner, partitions int, key string) int {
		return p.ForTopic("t").Partition(&kgo.Record{Key: []byte(key)}, partitions)
	}
	p := kgo.StickyKeyPartitioner(nil)
	moved := 0
	const keys = 100_000
	for i := range keys {
		k := fmt.Sprintf("customer-%d", i)
		if part(p, 6, k) != part(p, 9, k) {
			moved++
		}
	}
	fmt.Printf("   %.1f%% of the customers have their old events in one partition and their new ones in another\n", 100*float64(moved)/keys)
}
