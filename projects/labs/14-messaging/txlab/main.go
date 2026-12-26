// Command txlab tests what "exactly once" means in Kafka: lost answers with and without an
// idempotent producer, a program that reads, writes and crashes, with and without
// transactions, an effect outside of Kafka, and a transaction that stays open.
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
//	go run ./14-messaging/txlab      # 70 s
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

func main() {
	lostAnswers()
	crashes()
	open()
	price()
}

// A flaky connection delivers everything to the broker, but sometimes breaks before the
// answer is read.
type flaky struct {
	net.Conn
	wrote  bool
	broken *int
	mu     *sync.Mutex
}

func (f *flaky) Write(b []byte) (int, error) { f.wrote = true; return f.Conn.Write(b) }

func (f *flaky) Read(b []byte) (int, error) {
	if f.wrote && rand.IntN(100) == 0 {
		time.Sleep(5 * time.Millisecond) // the broker has it now
		f.Conn.Close()
		f.mu.Lock()
		*f.broken++
		f.mu.Unlock()
		return 0, io.ErrUnexpectedEOF
	}
	return f.Conn.Read(b)
}

func count(rs []*kgo.Record) (distinct, twice int) {
	seen := map[string]int{}
	for _, r := range rs {
		seen[string(r.Value)]++
		if seen[string(r.Value)] == 2 {
			twice++
		}
	}
	return len(seen), twice
}

func disorder(rs []*kgo.Record) (n int) {
	highest := -1
	for _, r := range rs {
		var i int
		fmt.Sscan(string(r.Value), &i)
		if i < highest {
			n++
		}
		highest = max(highest, i)
	}
	return n
}

func lostAnswers() {
	const n = 20_000
	fmt.Printf("1. %d records, and 1%% of the answers get lost. The client sends again\n", n)
	fmt.Printf("   %-40s %10s %8s %8s %14s\n", "", "answers", "missing", "twice", "out of order")
	for _, idempotent := range []bool{false, true} {
		lab.Topic("tx-lost", 1, 3, map[string]string{"min.insync.replicas": "2"})
		broken := 0
		var mu sync.Mutex
		opts := []kgo.Opt{kgo.DefaultProduceTopic("tx-lost"), kgo.ProducerBatchMaxBytes(600), kgo.ProducerLinger(0), kgo.RequiredAcks(kgo.AllISRAcks()),
			kgo.RetryBackoffFn(func(int) time.Duration { return 5 * time.Millisecond }), kgo.RecordRetries(1000),
			kgo.Dialer(func(ctx context.Context, network, host string) (net.Conn, error) {
				c, err := (&net.Dialer{}).DialContext(ctx, network, host)
				return &flaky{Conn: c, broken: &broken, mu: &mu}, err
			})}
		name := "idempotent producer (the default)"
		if !idempotent {
			name = "without, 5 requests at a time"
			opts = append(opts, kgo.DisableIdempotentWrite(), kgo.MaxProduceRequestsInflightPerBroker(5))
		}
		c := lab.Client(opts...)
		for i := range n {
			c.Produce(ctx, &kgo.Record{Value: fmt.Append(nil, i)}, func(_ *kgo.Record, err error) { lab.Check(err) })
		}
		lab.Check(c.Flush(ctx))
		c.Close()
		rs := lab.Read("tx-lost")
		distinct, twice := count(rs)
		fmt.Printf("   %-40s %7d lost %7d %8d %14d\n", name, broken, n-distinct, twice, disorder(rs))
	}
}

const events = 6000

// crashes: a program reads orders, writes an invoice for each, and commits its position.
// It is killed at random moments and started again.
func crashes() {
	fmt.Printf("\n2. For each of %d orders, one invoice. The program crashes again and again\n", events)
	fmt.Printf("   %-54s %8s %8s %8s %14s\n", "", "crashes", "missing", "twice", "mails sent")
	for _, v := range []struct {
		name          string
		first, tx     bool
		readCommitted bool
	}{
		{"commit the position, then write", true, false, false},
		{"write, then commit the position", false, false, false},
		{"both in one transaction, reader: read_committed", false, true, true},
		{"both in one transaction, reader: read_uncommitted", false, true, false},
	} {
		lab.Topic("tx-orders", 1, 3, nil)
		lab.Topic("tx-invoices", 1, 3, nil)
		group := fmt.Sprintf("tx-%d", time.Now().UnixNano())
		p := lab.Client(kgo.DefaultProduceTopic("tx-orders"))
		for i := range events {
			p.Produce(ctx, &kgo.Record{Value: fmt.Append(nil, i)}, nil)
		}
		lab.Check(p.Flush(ctx))
		p.Close()
		mails, n := map[string]int{}, 0
		for {
			crashed := life(group, v.first, v.tx, mails)
			if !crashed {
				break
			}
			n++
		}
		var opts []kgo.Opt
		if v.readCommitted {
			opts = append(opts, kgo.FetchIsolationLevel(kgo.ReadCommitted()))
		}
		distinct, twice := count(lab.Read("tx-invoices", opts...))
		sum := 0
		for _, m := range mails {
			sum += m
		}
		fmt.Printf("   %-54s %8d %8d %8d %8d for %d\n", v.name, n, events-distinct, twice, sum, len(mails))
	}
}

// life is one run of the program until it crashes or has nothing left to do.
func life(group string, first, tx bool, mails map[string]int) (crashed bool) {
	die := func() bool { return rand.IntN(200) == 0 }
	opts := []kgo.Opt{kgo.ConsumeTopics("tx-orders"), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()), kgo.DefaultProduceTopic("tx-invoices"),
		kgo.ConsumerGroup(group), kgo.InstanceID("the-only-one"), kgo.SessionTimeout(3 * time.Second), kgo.FetchMaxWait(200 * time.Millisecond), kgo.ProducerLinger(0)}
	work := func(rs []*kgo.Record, produce func(*kgo.Record)) bool {
		for _, r := range rs {
			mails[string(r.Value)]++ // an effect outside of Kafka: a mail for this order
			produce(&kgo.Record{Value: r.Value})
			if die() {
				return false
			}
		}
		return true
	}
	mortal, kill := lab.MortalOpts()
	opts = append(opts, mortal)
	if tx {
		s, err := kgo.NewGroupTransactSession(append([]kgo.Opt{kgo.SeedBrokers(lab.Brokers...), kgo.TransactionalID(group), kgo.TransactionTimeout(20 * time.Second),
			kgo.FetchIsolationLevel(kgo.ReadCommitted()), kgo.RequireStableFetchOffsets(), kgo.MetadataMinAge(100 * time.Millisecond)}, opts...)...)
		lab.Check(err)
		for {
			rs := poll(s.PollRecords)
			if len(rs) == 0 {
				s.Close()
				return false
			}
			lab.Check(s.Begin())
			if !work(rs, func(r *kgo.Record) { s.Produce(ctx, r, nil) }) {
				_ = s.Client().Flush(ctx) // what has been sent has been sent
				kill()
				go s.Client().CloseAllowingRebalance()
				return true
			}
			_, err := s.End(ctx, kgo.TryCommit)
			lab.Check(err)
		}
	}
	c := lab.Client(append(opts, kgo.DisableAutoCommit())...)
	for {
		rs := poll(c.PollRecords)
		if len(rs) == 0 {
			c.Close()
			return false
		}
		if first {
			lab.Check(c.CommitRecords(ctx, rs...))
		}
		ok := work(rs, func(r *kgo.Record) { c.Produce(ctx, r, nil) })
		lab.Check(c.Flush(ctx))
		if !ok {
			kill()
			go c.CloseAllowingRebalance()
			return true
		}
		if !first {
			lab.Check(c.CommitRecords(ctx, rs...))
		}
	}
}

func poll(f func(context.Context, int) kgo.Fetches) []*kgo.Record {
	limit, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	fs := f(limit, 100)
	fs.EachError(func(_ string, _ int32, err error) {
		if !errors.Is(err, context.DeadlineExceeded) {
			lab.Check(err)
		}
	})
	return fs.Records()
}

// open: one program begins a transaction, writes one record and stands still.
func open() {
	fmt.Println("\n3. A program writes one record in a transaction (timeout 8 s) and stands still.")
	fmt.Println("   Another one writes 10 records per second to the same partition, without a transaction")
	lab.Topic("tx-open", 1, 3, nil)
	late := func(level kgo.IsolationLevel) chan []time.Duration {
		out := make(chan []time.Duration)
		c := lab.Client(kgo.ConsumeTopics("tx-open"), kgo.FetchIsolationLevel(level), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()), kgo.FetchMaxWait(100*time.Millisecond))
		go func() {
			defer c.Close()
			var d []time.Duration
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && len(d) < 100; {
				limit, cancel := context.WithTimeout(ctx, time.Second)
				c.PollFetches(limit).EachRecord(func(r *kgo.Record) {
					if string(r.Value) != "open" {
						d = append(d, time.Since(r.Timestamp))
					}
				})
				cancel()
			}
			out <- d
		}()
		return out
	}
	unc, com := late(kgo.ReadUncommitted()), late(kgo.ReadCommitted())
	time.Sleep(500 * time.Millisecond)
	t := lab.Client(kgo.DefaultProduceTopic("tx-open"), kgo.TransactionalID("tx-open"), kgo.TransactionTimeout(8*time.Second))
	lab.Check(t.BeginTransaction())
	lab.Check(t.ProduceSync(ctx, &kgo.Record{Value: []byte("open")}).FirstErr())
	p := lab.Client(kgo.DefaultProduceTopic("tx-open"))
	for i := range 100 {
		lab.Check(p.ProduceSync(ctx, &kgo.Record{Value: fmt.Append(nil, i), Timestamp: time.Now()}).FirstErr())
		time.Sleep(100 * time.Millisecond)
	}
	for _, x := range []struct {
		name string
		c    chan []time.Duration
	}{{"read_uncommitted", unc}, {"read_committed", com}} {
		d := <-x.c
		var m time.Duration
		for _, v := range d {
			m = max(m, v)
		}
		fmt.Printf("   %-20s %4d records, the slowest arrived after %8.0f ms\n", x.name, len(d), float64(m.Milliseconds()))
	}
	p.Close()
	t.CloseAllowingRebalance()
}

func price() {
	const n = 20_000
	fmt.Printf("\n4. What transactions cost: %d records of 100 bytes\n", n)
	fmt.Printf("   %-26s %12s %18s %14s\n", "records per transaction", "records/s", "one transaction", "its commit")
	for _, size := range []int{0, 10, 100, 1000, 10_000} {
		lab.Topic("tx-price", 1, 3, map[string]string{"min.insync.replicas": "2"})
		opts := []kgo.Opt{kgo.DefaultProduceTopic("tx-price"), kgo.ProducerLinger(0)}
		if size > 0 {
			opts = append(opts, kgo.TransactionalID("tx-price"))
		}
		c := lab.Client(opts...)
		value := make([]byte, 100)
		total := n
		if size == 10 {
			total = n / 10
		}
		var commit time.Duration
		start := time.Now()
		for i := range total {
			if size > 0 && i%size == 0 {
				lab.Check(c.BeginTransaction())
			}
			c.Produce(ctx, &kgo.Record{Value: value}, func(_ *kgo.Record, err error) { lab.Check(err) })
			if size > 0 && i%size == size-1 {
				lab.Check(c.Flush(ctx))
				s := time.Now()
				lab.Check(c.EndTransaction(ctx, kgo.TryCommit))
				commit += time.Since(s)
			}
		}
		lab.Check(c.Flush(ctx))
		rate := float64(total) / time.Since(start).Seconds()
		c.Close()
		if size == 0 {
			fmt.Printf("   %-26s %12.0f\n", "no transactions", rate)
		} else {
			fmt.Printf("   %-26d %12.0f %18s %14s\n", size, rate, lab.Ms(time.Duration(float64(size)/rate*1e9)), lab.Ms(commit/time.Duration(total/size)))
		}
	}
}
