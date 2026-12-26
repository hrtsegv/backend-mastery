// Command ackslab writes to a replicated partition of a real Kafka cluster and lets brokers
// fail. How many records are missing that the producer had confirmation for? And what does
// each kind of confirmation cost?
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
//	go run ./14-messaging/ackslab      # 4 min, stops and kills its own containers
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"backend-mastery/labs/14-messaging/internal/lab"
)

func main() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	go func() { <-stop; repair(); os.Exit(1) }()

	cost()
	fmt.Println("\n2. The leader is killed. What is missing afterwards, of the confirmed records?")
	fmt.Printf("   %-66s %9s %8s %9s %12s\n", "", "confirmed", "missing", "duplicate", "longest gap")
	for _, s := range []scenario{
		{"acks=1, the followers are 2 s behind", kgo.LeaderAck(), 2, false, false},
		{"acks=all, min.insync=2, the followers are 2 s behind", kgo.AllISRAcks(), 2, false, false},
		{"acks=all, min.insync=1, the followers are away", kgo.AllISRAcks(), 1, false, true},
		{"the same, unclean.leader.election.enable=true", kgo.AllISRAcks(), 1, true, true},
		{"acks=all, min.insync=2, the followers are away", kgo.AllISRAcks(), 2, false, true},
	} {
		s.run()
	}
}

func repair() {
	for _, k := range []string{"k1", "k2", "k3"} {
		lab.Docker("start", k)
	}
}

func cost() {
	fmt.Println("1. What a confirmation costs: one record of 1 KB at a time, and 100,000 as fast as possible")
	fmt.Println("   (median of three rounds)")
	fmt.Printf("   %-10s %12s %12s %16s\n", "acks", "p50", "p99", "records/s")
	// The last line: each broker calls fsync before it confirms a batch (flush.messages=1).
	names := []string{"0", "1", "all", "all, fsync"}
	acks := []kgo.Acks{kgo.NoAck(), kgo.LeaderAck(), kgo.AllISRAcks(), kgo.AllISRAcks()}
	var p50, p99 [4][]time.Duration
	var rate [4][]float64
	for range 3 {
		for i := range acks {
			a, b, r := measure(acks[i], i == 3)
			p50[i], p99[i], rate[i] = append(p50[i], a), append(p99[i], b), append(rate[i], r)
		}
	}
	for i := range acks {
		slices.Sort(p50[i])
		slices.Sort(p99[i])
		slices.Sort(rate[i])
		fmt.Printf("   %-10s %12s %12s %16.0f\n", names[i], lab.Ms(p50[i][1]), lab.Ms(p99[i][1]), rate[i][1])
	}
}

func measure(acks kgo.Acks, fsync bool) (p50, p99 time.Duration, rate float64) {
	config := map[string]string{"min.insync.replicas": "2"}
	if fsync {
		config["flush.messages"] = "1"
	}
	lab.Topic("acks-cost", 1, 3, config)
	c := lab.Client(kgo.DefaultProduceTopic("acks-cost"), kgo.RequiredAcks(acks), kgo.DisableIdempotentWrite(),
		kgo.ProducerBatchCompression(kgo.NoCompression()), kgo.MaxBufferedRecords(20_000), kgo.ProducerLinger(0))
	defer c.Close()
	value := make([]byte, 1000)
	one := func() time.Duration {
		start := time.Now()
		lab.Check(c.ProduceSync(context.Background(), &kgo.Record{Value: value}).FirstErr())
		return time.Since(start)
	}
	for range 200 {
		one()
	}
	var d []time.Duration
	for range 700 {
		d = append(d, one())
	}
	slices.Sort(d)
	const n = 100_000
	start := time.Now()
	for range n {
		c.Produce(context.Background(), &kgo.Record{Value: value}, func(_ *kgo.Record, err error) { lab.Check(err) })
	}
	lab.Check(c.Flush(context.Background()))
	return d[len(d)/2], d[len(d)*99/100], n / time.Since(start).Seconds()
}

type scenario struct {
	name    string
	acks    kgo.Acks
	min     int
	unclean bool
	away    bool // the followers are stopped properly, instead of only being cut off for a moment
}

func (s scenario) run() {
	const topic = "acks"
	lab.Topic(topic, 1, 3, map[string]string{"min.insync.replicas": strconv.Itoa(s.min), "unclean.leader.election.enable": strconv.FormatBool(s.unclean)})
	leader, _ := lab.Leader(topic, 0)
	name := func(id int32) string { return "k" + strconv.Itoa(int(id)) }
	var followers []string
	for id := int32(1); id <= 3; id++ {
		if id != leader {
			followers = append(followers, name(id))
		}
	}

	// A client for each record that isn't confirmed yet, up to 100. No batching tricks:
	// every record is confirmed on its own, and an error counts as "not confirmed".
	c := lab.Client(kgo.DefaultProduceTopic(topic), kgo.RequiredAcks(s.acks), kgo.DisableIdempotentWrite(),
		kgo.RecordDeliveryTimeout(40*time.Second), kgo.ProduceRequestTimeout(2*time.Second), kgo.RequestTimeoutOverhead(time.Second),
		kgo.ProducerLinger(0), kgo.MaxBufferedRecords(100))
	var mu sync.Mutex
	confirmed, last, gap := map[int]bool{}, time.Now(), time.Duration(0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() {
		defer close(done)
		for i := 0; ctx.Err() == nil; i++ {
			c.Produce(ctx, &kgo.Record{Value: []byte(strconv.Itoa(i))}, func(r *kgo.Record, err error) {
				if err != nil {
					return
				}
				n, _ := strconv.Atoi(string(r.Value))
				mu.Lock()
				defer mu.Unlock()
				confirmed[n] = true
				gap, last = max(gap, time.Since(last)), time.Now()
			})
			time.Sleep(time.Millisecond)
		}
	}()

	again := func(limit time.Duration) bool { // is anything confirmed again?
		mu.Lock()
		before := len(confirmed)
		mu.Unlock()
		for start := time.Now(); time.Since(start) < limit; time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			n := len(confirmed)
			mu.Unlock()
			if n > before+20 {
				return true
			}
		}
		return false
	}
	time.Sleep(2 * time.Second)
	alone := true
	if s.away {
		lab.Docker("stop", followers[0])
		lab.Docker("stop", followers[1])
		time.Sleep(2 * time.Second)
		lab.Docker("kill", name(leader))
		var wg sync.WaitGroup
		for _, f := range followers {
			wg.Go(func() { lab.Docker("start", f) })
		}
		wg.Wait()
		alone = again(30 * time.Second)
	} else {
		lab.Docker("pause", followers[0])
		lab.Docker("pause", followers[1])
		time.Sleep(2 * time.Second)
		lab.Docker("kill", name(leader))
		lab.Docker("unpause", followers[0])
		lab.Docker("unpause", followers[1])
		alone = again(25 * time.Second)
	}
	state := ""
	if !alone {
		state = "   not without the old leader"
	}
	lab.Docker("start", name(leader))
	if !alone {
		again(25 * time.Second)
	}
	lab.WaitForISR(topic, 3)
	cancel()
	<-done
	c.Close()

	seen := map[int]int{}
	for _, r := range lab.Read(topic) {
		n, _ := strconv.Atoi(string(r.Value))
		seen[n]++
	}
	missing, twice := 0, 0
	for n := range confirmed {
		if seen[n] == 0 {
			missing++
		}
	}
	for _, k := range seen {
		if k > 1 {
			twice++
		}
	}
	fmt.Printf("   %-66s %9d %8d %9d %10.1f s%s\n", s.name, len(confirmed), missing, twice, gap.Seconds(), state)
}
