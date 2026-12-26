// Package lab contains what the labs with a real Kafka cluster have in common: clients,
// fresh topics, and control over the containers of this module's compose project.
package lab

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Brokers are the ports from compose.yaml. Broker 1 listens on the first one.
var Brokers = []string{"127.0.0.1:59092", "127.0.0.1:59093", "127.0.0.1:59094"}

func Check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// Client connects to the cluster. It learns about changes faster than a client in
// production would, so that a lab doesn't measure the age of its metadata.
func Client(opts ...kgo.Opt) *kgo.Client {
	c, err := kgo.NewClient(append([]kgo.Opt{
		kgo.SeedBrokers(Brokers...),
		kgo.MetadataMinAge(100 * time.Millisecond),
		kgo.DisableClientMetrics(),
		kgo.UnknownTopicRetries(-1), // a new topic isn't known to all brokers at once
	}, opts...)...)
	Check(err)
	return c
}

// Mortal is a client that can die without saying goodbye. Close would commit the position
// and leave the group. After Kill, the brokers hear nothing any more, as after kill -9.
type Mortal struct {
	*kgo.Client
	line *line
}

type line struct {
	mu    sync.Mutex
	conns []net.Conn
	cut   bool
}

func (l *line) dial(ctx context.Context, network, host string) (net.Conn, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, network, host)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cut {
		if c != nil {
			c.Close()
		}
		return nil, errors.New("this process is dead")
	}
	if err == nil {
		l.conns = append(l.conns, c)
	}
	return c, err
}

func MortalClient(opts ...kgo.Opt) *Mortal {
	l := &line{}
	return &Mortal{Client(append(opts, kgo.Dialer(l.dial))...), l}
}

// MortalOpts is the same for clients that are created in another way.
func MortalOpts() (kgo.Opt, func()) {
	l := &line{}
	return kgo.Dialer(l.dial), l.kill
}

func (l *line) kill() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = true
	for _, c := range l.conns {
		c.Close()
	}
}

func (m *Mortal) Kill() {
	m.line.kill()
	go m.CloseAllowingRebalance() // only frees the memory. It can't tell anybody
}

// Topic deletes a topic if it exists and creates it again.
func Topic(name string, partitions int32, replicas int16, configs map[string]string) {
	c := Client()
	defer c.Close()
	a := kadm.NewClient(c)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := a.DeleteTopic(ctx, name)
	if err != nil && !errors.Is(err, kerr.UnknownTopicOrPartition) {
		Check(err)
	}
	m := map[string]*string{}
	for k, v := range configs {
		m[k] = &v
	}
	for {
		_, err = a.CreateTopic(ctx, partitions, replicas, m, name)
		if !errors.Is(err, kerr.TopicAlreadyExists) {
			break // the deletion takes a moment
		}
		time.Sleep(50 * time.Millisecond)
	}
	Check(err)
	for { // until every partition has a leader
		d, err := a.ListTopics(ctx, name)
		Check(err)
		ready := len(d[name].Partitions) == int(partitions)
		for _, p := range d[name].Partitions {
			ready = ready && p.Err == nil && p.Leader >= 0 && len(p.ISR) == int(replicas)
		}
		if ready {
			ends, err := a.ListEndOffsets(ctx, name) // do the leaders know that they are leaders?
			if err == nil && ends.Error() == nil {
				time.Sleep(200 * time.Millisecond)
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Read returns everything in a topic that is visible to a consumer with these options, up
// to the present end.
func Read(topic string, opts ...kgo.Opt) []*kgo.Record {
	c := Client(append([]kgo.Opt{kgo.ConsumeTopics(topic), kgo.ConsumeStartOffset(kgo.NewOffset().AtStart())}, opts...)...)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ends, err := kadm.NewClient(c).ListCommittedOffsets(ctx, topic)
	Check(err)
	left := map[int32]int64{}
	ends.Each(func(o kadm.ListedOffset) {
		Check(o.Err)
		if o.Offset > 0 {
			left[o.Partition] = o.Offset
		}
	})
	starts, err := kadm.NewClient(c).ListStartOffsets(ctx, topic)
	Check(err)
	starts.Each(func(o kadm.ListedOffset) {
		if o.Offset >= left[o.Partition] {
			delete(left, o.Partition)
		}
	})
	var all []*kgo.Record
	idle := time.Now()
	for len(left) > 0 && time.Since(idle) < 2*time.Second {
		poll, stop := context.WithTimeout(ctx, 500*time.Millisecond)
		f := c.PollFetches(poll)
		stop()
		f.EachRecord(func(r *kgo.Record) {
			idle = time.Now()
			if r.Offset >= left[r.Partition] {
				return
			}
			all = append(all, r)
			if r.Offset == left[r.Partition]-1 {
				delete(left, r.Partition)
			}
		})
	}
	return all
}

// Docker runs a docker command for one of this module's containers, such as "kill", "k1".
func Docker(args ...string) {
	args[len(args)-1] = "bem-messaging-" + args[len(args)-1] + "-1"
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		log.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// Leader says which broker leads a partition, and which replicas are in sync. The leader
// is -1 if there is none.
func Leader(topic string, partition int32) (leader int32, isr []int32) {
	c := Client()
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := kadm.NewClient(c).ListTopics(ctx, topic)
	if err != nil {
		return -1, nil
	}
	p := d[topic].Partitions[partition]
	return p.Leader, p.ISR
}

// WaitForISR waits until the replicas of all partitions are in sync.
func WaitForISR(topic string, n int) {
	for start := time.Now(); time.Since(start) < 60*time.Second; time.Sleep(200 * time.Millisecond) {
		if l, isr := Leader(topic, 0); l > 0 && len(isr) >= n {
			return
		}
	}
	log.Fatalf("%s: the replicas don't get in sync", topic)
}

// Ms prints a duration in milliseconds.
func Ms(d time.Duration) string { return fmt.Sprintf("%.2f ms", float64(d.Microseconds())/1000) }
