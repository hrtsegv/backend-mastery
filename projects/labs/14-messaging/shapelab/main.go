// Command shapelab asks four kinds of broker the same questions: a queue (RabbitMQ), a
// partitioned log (Kafka with a consumer group), the same log used as a queue (Kafka with a
// share group), and a stream with a consumer that the server keeps (NATS JetStream).
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 nats rabbit && cd ..
//	go run ./14-messaging/shapelab      # 70 s
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

const (
	consumers = 4
	timeout   = 5 * time.Second // after which a silent consumer loses its messages, where there is such a time
)

// A system is one kind of broker. Every message has a customer and a number.
type system interface {
	name() string
	fresh() // empty, and ready for the group "first"
	publish(customer, n int)
	flush()
	// consume starts one consumer. A message is confirmed when handle returns.
	consume(group string, handle func(customer, n int)) (kill func())
}

func main() {
	systems := []system{&rabbit{}, &kafka{}, &kafka{share: true}, &jet{}}
	fmt.Printf("   %-34s %14s %18s %16s %14s\n", "", "a new service", "one message takes", "a consumer dies", "wrong order")
	fmt.Printf("   %-34s %14s %18s %16s %14s\n", "", "sees, of 400", "3 s: others wait", "its work waits", "per customer")
	out := make([]string, len(systems))
	for i, s := range systems {
		late := newService(s)
		waiting := slow(s)
		back := death(s)
		wrong := order(s)
		out[i] = fmt.Sprintf("   %-34s %14d %18s %16s %14d\n", s.name(), late, waiting, back, wrong)
		fmt.Print(out[i])
	}
}

func until(limit time.Duration, f func() bool) bool {
	for start := time.Now(); time.Since(start) < limit; time.Sleep(5 * time.Millisecond) {
		if f() {
			return true
		}
	}
	return false
}

// newService: the first service handles 400 messages. Then a second one connects.
func newService(s system) int64 {
	s.fresh()
	var first, second atomic.Int64
	defer s.consume("first", func(int, int) { first.Add(1) })()
	for i := range 400 {
		s.publish(i%20, i/20)
	}
	s.flush()
	until(20*time.Second, func() bool { return first.Load() >= 400 })
	defer s.consume("second", func(int, int) { second.Add(1) })()
	until(4*time.Second, func() bool { return second.Load() >= 400 })
	return second.Load()
}

// slow: 4 consumers, 400 messages with 2 ms of work. The first one needs 3 s.
func slow(s system) string {
	s.fresh()
	var done atomic.Int64
	var stuck atomic.Int64
	stuck.Store(-1)
	var started atomic.Bool
	for range consumers {
		defer s.consume("first", func(customer, n int) {
			if customer == 0 && n == 0 && started.CompareAndSwap(false, true) {
				time.Sleep(2900 * time.Millisecond)
				stuck.Store(399 - done.Load()) // all others that could have been finished by now
				time.Sleep(100 * time.Millisecond)
			} else {
				time.Sleep(2 * time.Millisecond)
			}
			done.Add(1)
		})()
	}
	time.Sleep(4 * time.Second) // everybody has joined
	for i := range 400 {
		s.publish(i%20, i/20)
	}
	s.flush()
	until(20*time.Second, func() bool { return done.Load() >= 400 })
	return fmt.Sprintf("%d of 399", stuck.Load())
}

// death: a consumer dies while it works on a message. When does somebody else get it?
func death(s system) string {
	s.fresh()
	var kill [consumers]func()
	var died atomic.Int64
	back := make(chan time.Duration, 100)
	for i := range consumers {
		kill[i] = s.consume("first", func(int, int) {
			if died.CompareAndSwap(0, time.Now().UnixNano()) {
				kill[i]()
				select {}
			}
			back <- time.Since(time.Unix(0, died.Load()))
		})
	}
	time.Sleep(4 * time.Second)
	s.publish(1, 1)
	s.flush()
	defer func() {
		for _, k := range kill {
			k()
		}
	}()
	select {
	case d := <-back:
		return fmt.Sprintf("%.1f s", d.Seconds())
	case <-time.After(20 * time.Second):
		return "> 20 s"
	}
}

// order: 4 consumers, 20 customers, work between 0 and 4 ms.
func order(s system) int {
	s.fresh()
	var mu sync.Mutex
	last := map[int]int{}
	wrong, done := 0, 0
	for range consumers {
		defer s.consume("first", func(customer, n int) {
			time.Sleep(time.Duration((customer*7+n*13)%5) * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if n < last[customer] {
				wrong++
			}
			last[customer] = max(last[customer], n)
			done++
		})()
	}
	time.Sleep(4 * time.Second)
	for i := range 2000 {
		s.publish(i%20, i/20)
	}
	s.flush()
	until(20*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return done >= 2000 })
	mu.Lock()
	defer mu.Unlock()
	return wrong
}

func text(customer, n int) []byte { return []byte(strconv.Itoa(customer) + "/" + strconv.Itoa(n)) }
func parse(b []byte) (customer, n int) {
	fmt.Sscanf(string(b), "%d/%d", &customer, &n)
	return
}

// RabbitMQ: an exchange that copies every message into all queues that exist at that
// moment. One durable, replicated ("quorum") queue per group.
type rabbit struct {
	ch   *amqp.Channel
	last *amqp.DeferredConfirmation
}

func (*rabbit) name() string { return "RabbitMQ 4.4, quorum queue" }

func dialRabbit(dial func(network, addr string) (net.Conn, error)) *amqp.Connection {
	c, err := amqp.DialConfig("amqp://lab:lab@127.0.0.1:55672/", amqp.Config{Dial: dial})
	lab.Check(err)
	return c
}

func (r *rabbit) queue(group string) {
	_, err := r.ch.QueueDeclare("shape-"+group, true, false, false, false, amqp.Table{"x-queue-type": "quorum"})
	lab.Check(err)
	lab.Check(r.ch.QueueBind("shape-"+group, "", "shape", false, nil))
}

func (r *rabbit) fresh() {
	if r.ch == nil {
		ch, err := dialRabbit(nil).Channel()
		lab.Check(err)
		lab.Check(ch.Confirm(false))
		r.ch = ch
	}
	for _, g := range []string{"first", "second"} {
		_, err := r.ch.QueueDelete("shape-"+g, false, false, false)
		lab.Check(err)
	}
	lab.Check(r.ch.ExchangeDeclare("shape", "fanout", true, false, false, false, nil))
	r.queue("first")
}

func (r *rabbit) publish(customer, n int) {
	c, err := r.ch.PublishWithDeferredConfirm("shape", "", false, false, amqp.Publishing{DeliveryMode: amqp.Persistent, Body: text(customer, n)})
	lab.Check(err)
	r.last = c
}
func (r *rabbit) flush() { r.last.Wait() }

func (r *rabbit) consume(group string, handle func(int, int)) func() {
	r.queue(group)
	var conn net.Conn
	c := dialRabbit(func(network, addr string) (net.Conn, error) {
		var err error
		conn, err = net.Dial(network, addr)
		return conn, err
	})
	ch, err := c.Channel()
	lab.Check(err)
	lab.Check(ch.Qos(10, 0, false)) // prefetch
	ds, err := ch.Consume("shape-"+group, "", false, false, false, false, nil)
	lab.Check(err)
	go func() {
		for d := range ds {
			handle(parse(d.Body))
			_ = d.Ack(false)
		}
	}()
	return func() { conn.Close() }
}

// Kafka: the customer is the key. 8 partitions, or 2 with a share group.
type kafka struct {
	share bool
	p     *kgo.Client
	round int
	topic string
}

func (k *kafka) name() string {
	if k.share {
		return "Kafka 4.4, share group, 2 part."
	}
	return "Kafka 4.4, consumer group, 8 part."
}

func (k *kafka) fresh() {
	if k.p == nil {
		k.p = lab.Client(kgo.ProducerLinger(0))
	}
	k.round++
	k.topic = fmt.Sprintf("shape-%v-%d", k.share, k.round)
	partitions := int32(8)
	if k.share {
		partitions = 2 // fewer than consumers: here, they can share a partition
	}
	lab.Topic(k.topic, partitions, 3, nil)
}

func (k *kafka) publish(customer, n int) {
	k.p.Produce(ctx, &kgo.Record{Topic: k.topic, Key: []byte(strconv.Itoa(customer)), Value: text(customer, n)}, func(_ *kgo.Record, err error) { lab.Check(err) })
}
func (k *kafka) flush() { lab.Check(k.p.Flush(ctx)) }

func (k *kafka) consume(group string, handle func(int, int)) func() {
	group = k.topic + "-" + group
	opts := []kgo.Opt{kgo.ConsumeTopics(k.topic), kgo.FetchMaxWait(50 * time.Millisecond)}
	if k.share {
		settings(group, map[string]string{"share.auto.offset.reset": "earliest", "share.heartbeat.interval.ms": "500", "share.session.timeout.ms": strconv.Itoa(int(timeout.Milliseconds()))})
		opts = append(opts, kgo.ShareGroup(group), kgo.ShareMaxRecords(10), kgo.ShareMaxRecordsStrict())
	} else {
		opts = append(opts, kgo.ConsumerGroup(group), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()), kgo.SessionTimeout(timeout), kgo.HeartbeatInterval(500*time.Millisecond), kgo.DisableAutoCommit())
	}
	c := lab.MortalClient(opts...)
	var dead atomic.Bool
	go func() {
		for {
			f := c.PollRecords(ctx, 10)
			if f.IsClientClosed() || dead.Load() {
				return
			}
			rs := f.Records()
			for _, r := range rs {
				handle(parse(r.Value))
				if k.share {
					r.Ack(kgo.AckAccept)
				}
			}
			if k.share {
				_ = c.FlushAcks(ctx)
			} else if len(rs) > 0 {
				_ = c.CommitRecords(ctx, rs...)
			}
		}
	}()
	return func() {
		if dead.CompareAndSwap(false, true) {
			c.Kill()
		}
	}
}

func settings(group string, values map[string]string) {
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
		lab.Check(errors.New(*m))
	}
}

// NATS JetStream: one stream. The server keeps a cursor and the open messages per group.
type jet struct {
	js   jetstream.JetStream
	last jetstream.PubAckFuture
}

func (*jet) name() string { return "NATS 2.15, JetStream consumer" }

func (j *jet) fresh() {
	if j.js == nil {
		c, err := nats.Connect("nats://127.0.0.1:54222")
		lab.Check(err)
		j.js, err = jetstream.New(c)
		lab.Check(err)
	}
	if err := j.js.DeleteStream(ctx, "SHAPE"); err != nil && !errors.Is(err, jetstream.ErrStreamNotFound) {
		lab.Check(err)
	}
	_, err := j.js.CreateStream(ctx, jetstream.StreamConfig{Name: "SHAPE", Subjects: []string{"shape.*"}, Storage: jetstream.FileStorage})
	lab.Check(err)
}

func (j *jet) publish(customer, n int) {
	f, err := j.js.PublishAsync("shape."+strconv.Itoa(customer), text(customer, n))
	lab.Check(err)
	j.last = f
}
func (j *jet) flush() { <-j.js.PublishAsyncComplete() }

func (j *jet) consume(group string, handle func(int, int)) func() {
	conn, err := nats.Connect("nats://127.0.0.1:54222", nats.NoReconnect())
	lab.Check(err)
	js, err := jetstream.New(conn)
	lab.Check(err)
	c, err := js.CreateOrUpdateConsumer(ctx, "SHAPE", jetstream.ConsumerConfig{Durable: group, AckWait: timeout, AckPolicy: jetstream.AckExplicitPolicy})
	lab.Check(err)
	it, err := c.Messages(jetstream.PullMaxMessages(10))
	lab.Check(err)
	go func() {
		for {
			m, err := it.Next()
			if err != nil {
				return
			}
			handle(parse(m.Data()))
			_ = m.Ack()
		}
	}()
	return conn.Close
}
