// Command rebalancelab deploys a new version of a consumer group while events keep coming:
// four consumers are replaced one after the other. How long does each partition stand still?
// Then one consumer dies without a word. All groups run at the same time, each with its own
// topic.
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
//	go run ./14-messaging/rebalancelab      # 50 s
package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

const (
	partitions = 12
	members    = 4
	session    = 6 * time.Second
	loading    = 300 * time.Millisecond // what a consumer needs to load the state of new partitions
)

type variant struct {
	name string
	id   string
	opts func(member int) []kgo.Opt
}

func main() {
	variants := []variant{
		{"eager (range)", "eager", func(int) []kgo.Opt { return []kgo.Opt{kgo.Balancers(kgo.RangeBalancer())} }},
		{"cooperative (cooperative-sticky)", "coop", func(int) []kgo.Opt { return []kgo.Opt{kgo.Balancers(kgo.CooperativeStickyBalancer())} }},
		{"new protocol, server decides (KIP-848)", "server", func(int) []kgo.Opt { return []kgo.Opt{kgo.ServerSideBalancer()} }},
		{"cooperative with static members", "static", func(m int) []kgo.Opt {
			return []kgo.Opt{kgo.Balancers(kgo.CooperativeStickyBalancer()), kgo.InstanceID("m" + strconv.Itoa(m))}
		}},
	}
	for _, x := range []struct {
		title string
		crash bool
	}{{"1. Rolling deployment: 4 consumers, one after the other, each back after 1 s. 12 partitions", false},
		{fmt.Sprintf("2. One consumer of 4 dies without a word, and isn't replaced. Session timeout %.0f s", session.Seconds()), true}} {
		fmt.Println(x.title)
		fmt.Printf("   %-40s %10s %13s %13s %13s %10s\n", "", "partitions", "standstill,", "standstill,", "standstill,", "events")
		fmt.Printf("   %-40s %10s %13s %13s %13s %10s\n", "", "handed out", "median", "longest", "all together", "read twice")
		out := make([]string, len(variants))
		var wg sync.WaitGroup
		for i, v := range variants {
			wg.Go(func() { out[i] = run(v, x.crash) })
		}
		wg.Wait()
		for _, l := range out {
			fmt.Print(l)
		}
		fmt.Println()
	}
}

type measure struct {
	mu    sync.Mutex
	last  [partitions]time.Time     // when the last event of this partition was handled
	pause [partitions]time.Duration // the longest time without one
	sum   time.Duration             // all pauses that are longer than they should be
	seen  map[string]bool
	twice int
	moved int
	on    bool
}

func (m *measure) handle(r *kgo.Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, p := time.Now(), r.Partition
	if m.on {
		d := now.Sub(m.last[p])
		m.pause[p] = max(m.pause[p], d)
		if d > 150*time.Millisecond {
			m.sum += d
		}
	}
	m.last[p] = now
	k := fmt.Sprint(p, "/", r.Offset)
	if m.seen[k] {
		m.twice++
	}
	m.seen[k] = true
}

func run(v variant, crash bool) string {
	topic := "rebalance-" + v.id
	lab.Topic(topic, partitions, 3, nil)
	group := fmt.Sprintf("%s-%d", topic, time.Now().UnixNano())
	m := &measure{seen: map[string]bool{}}
	if v.id == "server" { // with the new protocol, the timeouts are settings of the group
		configure(group, map[string]string{"consumer.session.timeout.ms": strconv.Itoa(int(session.Milliseconds())), "consumer.heartbeat.interval.ms": "500"})
	}

	stop, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	p := lab.Client(kgo.DefaultProduceTopic(topic), kgo.RecordPartitioner(kgo.ManualPartitioner()), kgo.ProducerLinger(0))
	wg.Go(func() { // 20 events per second for each partition
		for t := time.NewTicker(50 * time.Millisecond); stop.Err() == nil; <-t.C {
			for i := range int32(partitions) {
				p.Produce(ctx, &kgo.Record{Partition: i}, nil)
			}
		}
	})

	start := func(member int) *lab.Mortal {
		var stopped atomic.Bool
		opts := []kgo.Opt{kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic), kgo.SessionTimeout(session), kgo.HeartbeatInterval(500 * time.Millisecond),
			kgo.FetchMaxWait(50 * time.Millisecond), kgo.AutoCommitMarks(), kgo.AutoCommitInterval(500 * time.Millisecond), kgo.BlockRebalanceOnPoll(),
			kgo.OnPartitionsAssigned(func(_ context.Context, _ *kgo.Client, a map[string][]int32) {
				if n := len(a[topic]); n > 0 {
					m.mu.Lock()
					if m.on {
						m.moved += n
					}
					m.mu.Unlock()
					time.Sleep(loading)
				}
			}),
			kgo.OnPartitionsRevoked(func(_ context.Context, c *kgo.Client, _ map[string][]int32) {
				_ = c.CommitMarkedOffsets(ctx)
			})}
		c := lab.MortalClient(append(opts, v.opts(member)...)...)
		go func() {
			for !stopped.Load() {
				f := c.PollFetches(ctx)
				if f.IsClientClosed() {
					return
				}
				f.EachRecord(func(r *kgo.Record) { m.handle(r); c.MarkCommitRecords(r) })
				c.AllowRebalance()
			}
		}()
		return c
	}
	var cs [members]*lab.Mortal
	for i := range cs {
		cs[i] = start(i)
	}
	time.Sleep(7 * time.Second)
	m.mu.Lock()
	m.on = true
	m.mu.Unlock()

	if crash {
		cs[0].Kill()
		time.Sleep(session + 8*time.Second)
	} else {
		for i := range cs {
			_ = cs[i].CommitMarkedOffsets(ctx)
			cs[i].CloseAllowingRebalance()
			time.Sleep(time.Second)
			cs[i] = start(i)
			time.Sleep(4 * time.Second)
		}
	}
	cancel()
	wg.Wait()
	m.mu.Lock()
	pauses := slices.Clone(m.pause[:])
	for i := range pauses {
		pauses[i] = max(pauses[i], time.Since(m.last[i]))
	}
	moved, twice, sum := m.moved, m.twice, m.sum
	m.mu.Unlock()
	for _, c := range cs {
		c.Kill()
	}
	p.Close()
	slices.Sort(pauses)
	return fmt.Sprintf("   %-40s %10d %11.1f s %11.1f s %11.1f s %10d\n", v.name, moved, pauses[len(pauses)/2].Seconds(), pauses[len(pauses)-1].Seconds(), sum.Seconds(), twice)
}

func configure(group string, values map[string]string) {
	c := lab.Client()
	defer c.Close()
	req := kmsg.NewPtrIncrementalAlterConfigsRequest()
	res := kmsg.NewIncrementalAlterConfigsRequestResource()
	res.ResourceType, res.ResourceName = kmsg.ConfigResourceTypeGroupConfig, group
	for k, v := range values {
		e := kmsg.NewIncrementalAlterConfigsRequestResourceConfig()
		e.Name, e.Value = k, &v
		res.Configs = append(res.Configs, e)
	}
	req.Resources = append(req.Resources, res)
	resp, err := req.RequestWith(ctx, c)
	lab.Check(err)
	if m := resp.Resources[0].ErrorMessage; m != nil {
		lab.Check(fmt.Errorf("group config: %s", *m))
	}
}
