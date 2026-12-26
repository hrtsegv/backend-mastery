// Command laglab looks at consumers that can't keep up: how many messages a RabbitMQ
// consumer should hold at a time, and what happens to a Kafka consumer that is away for
// longer than the topic keeps its events.
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 rabbit && cd ..
//	go run ./14-messaging/laglab      # 45 s
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

const queue = "laglab"

func main() {
	fast()
	unfair()
	retention()
}

// distance is a connection on which everything arrives 1 ms later, in both directions.
type distance struct {
	net.Conn
	in  *io.PipeReader
	out chan packet
}

type packet struct {
	at time.Time
	b  []byte
}

func far(network, addr string) (net.Conn, error) {
	c, err := net.Dial(network, addr)
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	d := &distance{Conn: c, in: r, out: make(chan packet, 1<<16)}
	received := make(chan packet, 1<<16)
	go func() {
		defer close(received)
		for {
			b := make([]byte, 32<<10)
			n, err := c.Read(b)
			if err != nil {
				return
			}
			received <- packet{time.Now().Add(time.Millisecond), b[:n]}
		}
	}()
	go func() {
		for p := range received {
			time.Sleep(time.Until(p.at))
			if _, err := w.Write(p.b); err != nil {
				return
			}
		}
		w.CloseWithError(io.EOF)
	}()
	go func() {
		for p := range d.out {
			time.Sleep(time.Until(p.at))
			if _, err := c.Write(p.b); err != nil {
				return
			}
		}
	}()
	return d, nil
}

func (d *distance) Read(b []byte) (int, error) { return d.in.Read(b) }
func (d *distance) Write(b []byte) (int, error) {
	d.out <- packet{time.Now().Add(time.Millisecond), append([]byte(nil), b...)}
	return len(b), nil
}
func (d *distance) SetReadDeadline(time.Time) error  { return nil }
func (d *distance) SetWriteDeadline(time.Time) error { return nil }
func (d *distance) SetDeadline(time.Time) error      { return nil }

func connect(dial func(network, addr string) (net.Conn, error)) (*amqp.Connection, *amqp.Channel) {
	c, err := amqp.DialConfig("amqp://lab:lab@127.0.0.1:55672/", amqp.Config{Dial: dial, Heartbeat: time.Minute})
	lab.Check(err)
	ch, err := c.Channel()
	lab.Check(err)
	return c, ch
}

func empty() {
	c, ch := connect(nil)
	defer c.Close()
	_, err := ch.QueueDelete(queue, false, false, false)
	lab.Check(err)
	_, err = ch.QueueDeclare(queue, true, false, false, false, amqp.Table{"x-queue-type": "quorum"})
	lab.Check(err)
}

func fill(n int) {
	c, ch := connect(nil)
	defer c.Close()
	lab.Check(ch.Confirm(false))
	var last *amqp.DeferredConfirmation
	var err error
	for range n {
		last, err = ch.PublishWithDeferredConfirm("", queue, false, false, amqp.Publishing{DeliveryMode: amqp.Persistent, Body: make([]byte, 200)})
		lab.Check(err)
	}
	last.Wait()
}

func consume(ch *amqp.Channel, prefetch int) <-chan amqp.Delivery {
	lab.Check(ch.Qos(prefetch, 0, false))
	ds, err := ch.Consume(queue, "", false, false, false, false, nil)
	lab.Check(err)
	return ds
}

func fast() {
	fmt.Println("1. RabbitMQ, 2 ms away (there and back). One consumer, no work, one ack per message")
	fmt.Printf("   %-12s %14s\n", "prefetch", "messages/s")
	for _, x := range []struct{ prefetch, n int }{{1, 400}, {3, 1000}, {10, 3000}, {30, 10_000}, {100, 30_000}, {300, 30_000}, {1000, 30_000}} {
		empty()
		fill(x.n)
		c, ch := connect(far)
		start := time.Now()
		i := 0
		for d := range consume(ch, x.prefetch) {
			lab.Check(d.Ack(false))
			if i++; i == x.n {
				break
			}
		}
		fmt.Printf("   %-12d %14.0f\n", x.prefetch, float64(i)/time.Since(start).Seconds())
		c.Close()
	}
}

func unfair() {
	const n = 1000
	fmt.Printf("\n2. %d messages arrive at once, for two consumers. One needs 1 ms per message, the other one 10 ms\n", n)
	fmt.Printf("   %-12s %16s %16s %18s\n", "prefetch", "done by fast one", "done by slow one", "all done after")
	for _, prefetch := range []int{1, 10, 100, 1000} {
		empty()
		var done [2]int
		var wg sync.WaitGroup
		stop := make(chan bool)
		var mu sync.Mutex
		for i, work := range []time.Duration{time.Millisecond, 10 * time.Millisecond} {
			c, ch := connect(nil)
			defer c.Close()
			ds := consume(ch, prefetch)
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					case d := <-ds:
						time.Sleep(work)
						lab.Check(d.Ack(false))
						mu.Lock()
						done[i]++
						if done[0]+done[1] == n {
							close(stop)
						}
						mu.Unlock()
					}
				}
			})
		}
		start := time.Now()
		fill(n)
		wg.Wait()
		fmt.Printf("   %-12d %16d %16d %16.1f s\n", prefetch, done[0], done[1], time.Since(start).Seconds())
	}
}

// retention: a topic keeps its events for 4 s. A consumer is away for 8 s.
func retention() {
	fmt.Println("\n3. Kafka, a topic keeps events for 4 s. 100 events per second. The consumers are away for 8 s")
	lab.Topic("lag", 1, 3, map[string]string{"retention.ms": "4000", "segment.ms": "1000"})
	p := lab.Client(kgo.DefaultProduceTopic("lag"), kgo.ProducerLinger(0))
	stop := make(chan bool)
	var producer sync.WaitGroup
	total := 0
	producer.Go(func() {
		for t := time.NewTicker(10 * time.Millisecond); ; <-t.C {
			select {
			case <-stop:
				return
			default:
				p.Produce(ctx, &kgo.Record{Value: fmt.Append(nil, total)}, nil)
				total++
			}
		}
	})
	type reader struct {
		name  string
		reset kgo.Offset
		group string
		seen  map[int64]bool
		err   error
	}
	rs := []*reader{{name: "earliest", reset: kgo.NewOffset().AtStart()}, {name: "latest", reset: kgo.NewOffset().AtEnd()}, {name: "none", reset: kgo.NoResetOffset()}}
	read := func(r *reader, d time.Duration) {
		c := lab.Client(kgo.ConsumerGroup(r.group), kgo.ConsumeTopics("lag"), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()), kgo.ConsumeResetOffset(r.reset),
			kgo.DisableAutoCommit(), kgo.FetchMaxWait(100*time.Millisecond), kgo.KeepRetryableFetchErrors())
		defer c.Close()
		limit, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		for limit.Err() == nil {
			f := c.PollFetches(limit)
			f.EachError(func(_ string, _ int32, err error) {
				if !errors.Is(err, context.DeadlineExceeded) {
					r.err = err
				}
			})
			if r.err != nil {
				return
			}
			f.EachRecord(func(x *kgo.Record) { r.seen[x.Offset] = true })
			_ = c.CommitRecords(ctx, f.Records()...)
		}
	}
	all := func(d time.Duration) {
		var wg sync.WaitGroup
		for _, r := range rs {
			wg.Go(func() { read(r, d) })
		}
		wg.Wait()
	}
	for _, r := range rs {
		r.group, r.seen = fmt.Sprintf("lag-%s-%d", r.name, time.Now().UnixNano()), map[int64]bool{}
	}
	all(4 * time.Second)
	position := len(rs[0].seen)
	time.Sleep(8 * time.Second)
	c := lab.Client()
	first, err := kadm.NewClient(c).ListStartOffsets(ctx, "lag")
	lab.Check(err)
	c.Close()
	o, _ := first.Lookup("lag", 0)
	fmt.Printf("   when they come back: position about %d, the log now begins at %d\n", position, o.Offset)
	all(4 * time.Second)
	close(stop)
	producer.Wait()
	p.Close()
	for _, r := range rs {
		most := int64(0)
		for off := range r.seen {
			most = max(most, off)
		}
		result := fmt.Sprintf("%d events were never read. No error", int(most)+1-len(r.seen))
		if r.err != nil {
			result = "stops: " + r.err.Error()
		}
		fmt.Printf("   auto.offset.reset=%-10s %s\n", r.name, result)
	}
}
