// Command loglab looks at the log of a real Kafka partition: what batches are worth, how a
// reader finds an offset with a small index, and what compaction keeps and forgets.
//
//	cd 14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
//	go run ./14-messaging/loglab      # 40 s
package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"backend-mastery/labs/14-messaging/internal/lab"
)

var ctx = context.Background()

func main() {
	batches()
	index()
	compaction()
}

// event looks like the events of a shop: similar to each other, but not equal.
func event(i int) []byte {
	return fmt.Appendf(nil, `{"type":"order.placed","order_id":%d,"customer_id":%d,"currency":"EUR","amount_cents":%d,"created_at":"2026-12-26T10:%02d:%02d.%03dZ","items":[{"sku":"A-%05d","quantity":%d}]}`,
		10_000_000+i, rand.IntN(500_000), rand.IntN(20_000), i/60_000%60, i/1000%60, i%1000, rand.IntN(30_000), 1+rand.IntN(3))
}

func size(topic string) int64 {
	c := lab.Client()
	defer c.Close()
	d, err := kadm.NewClient(c).DescribeAllLogDirs(ctx, nil)
	lab.Check(err)
	var sum int64
	d.Each(func(l kadm.DescribedLogDir) {
		l.Topics.Each(func(p kadm.DescribedLogDirPartition) {
			if p.Topic == topic {
				sum += p.Size
			}
		})
	})
	return sum
}

func batches() {
	const n = 100_000
	fmt.Printf("1. %d events of %d bytes, sent in batches of different sizes, acks=all, one copy\n", n, len(event(0)))
	fmt.Printf("   %-28s %12s %18s %16s\n", "records per batch", "records/s", "bytes per record", "requests")
	for _, s := range []struct {
		n     int
		codec kgo.CompressionCodec
		name  string
	}{{1, kgo.NoCompression(), "1"}, {10, kgo.NoCompression(), "10"}, {100, kgo.NoCompression(), "100"}, {1000, kgo.NoCompression(), "1000"},
		{1, kgo.ZstdCompression(), "1, zstd"}, {100, kgo.ZstdCompression(), "100, zstd"}, {1000, kgo.ZstdCompression(), "1000, zstd"}} {
		lab.Topic("log-batches", 1, 1, nil)
		c := lab.Client(kgo.DefaultProduceTopic("log-batches"), kgo.ProducerBatchCompression(s.codec), kgo.ManualFlushing(), kgo.MaxBufferedRecords(10_000), kgo.ProducerBatchMaxBytes(1<<20))
		total := n
		if s.n == 1 {
			total = n / 10
		}
		start := time.Now()
		for i := 0; i < total; i += s.n {
			for j := range s.n {
				c.Produce(ctx, &kgo.Record{Value: event(i + j)}, func(_ *kgo.Record, err error) { lab.Check(err) })
			}
			lab.Check(c.Flush(ctx))
		}
		rate := float64(total) / time.Since(start).Seconds()
		c.Close()
		fmt.Printf("   %-28s %12.0f %18.1f %16d\n", s.name, rate, float64(size("log-batches"))/float64(total), total/s.n)
	}
}

// index reads the files of the partition itself: *.log and *.index.
func index() {
	fmt.Println("\n2. The files of a partition with 200,000 events, segments of 16 MB")
	lab.Topic("log-index", 1, 1, map[string]string{"segment.bytes": "16777216"})
	c := lab.Client(kgo.DefaultProduceTopic("log-index"), kgo.ProducerBatchCompression(kgo.NoCompression()), kgo.ManualFlushing(), kgo.MaxBufferedRecords(10_000))
	for i := range 200_000 {
		c.Produce(ctx, &kgo.Record{Value: event(i)}, func(_ *kgo.Record, err error) { lab.Check(err) })
		if i%20 == 19 {
			if i%5000 == 4999 {
				lab.Check(c.Flush(ctx))
			}
			c.Flush(ctx)
		}
	}
	lab.Check(c.Flush(ctx))
	c.Close()
	leader, _ := lab.Leader("log-index", 0)
	dir, err := os.MkdirTemp("", "loglab")
	lab.Check(err)
	defer os.RemoveAll(dir)
	from := fmt.Sprintf("bem-messaging-k%d-1:/var/lib/kafka/data/log-index-0", leader)
	if out, err := exec.Command("docker", "cp", from, dir).CombinedOutput(); err != nil {
		lab.Check(fmt.Errorf("%v: %s", err, out))
	}
	files, err := filepath.Glob(dir + "/log-index-0/*.log")
	lab.Check(err)
	sort.Strings(files)
	fmt.Printf("   %-28s %12s %14s %14s\n", "segment", "log", "index entries", "one entry per")
	for _, f := range files {
		log, err := os.ReadFile(f)
		lab.Check(err)
		idx := entries(strings.TrimSuffix(f, ".log") + ".index")
		if len(idx) == 0 {
			continue
		}
		fmt.Printf("   %-28s %9.1f MB %14d %11.1f KB\n", filepath.Base(f), float64(len(log))/1e6, len(idx), float64(len(log))/float64(len(idx))/1000)
	}

	// Find offset 123,456 as the broker does.
	const want = 123_456
	at := sort.Search(len(files), func(i int) bool { return base(files[i]) > want }) - 1
	log, err := os.ReadFile(files[at])
	lab.Check(err)
	idx := entries(strings.TrimSuffix(files[at], ".log") + ".index")
	steps := 0
	k := sort.Search(len(idx), func(i int) bool { steps++; return base(files[at])+int64(idx[i][0]) > want }) - 1
	pos, read := int(idx[k][1]), 0
	for {
		first := int64(binary.BigEndian.Uint64(log[pos:]))
		length := int(binary.BigEndian.Uint32(log[pos+8:])) + 12
		last := first + int64(binary.BigEndian.Uint32(log[pos+23:]))
		if want <= last {
			fmt.Printf("   offset %d: segment %s, %d comparisons in the index, jump to byte %d,\n", want, filepath.Base(files[at]), steps, idx[k][1])
			fmt.Printf("   skip %d bytes, found the batch %d to %d (%d bytes)\n", read, first, last, length)
			return
		}
		pos, read = pos+length, read+length
	}
}

func base(file string) (n int64) {
	fmt.Sscanf(strings.TrimLeft(strings.TrimSuffix(filepath.Base(file), ".log"), "0")+" ", "%d", &n)
	return n
}

// entries reads an index: pairs of (offset relative to the segment, position in the file).
func entries(file string) (e [][2]uint32) {
	b, err := os.ReadFile(file)
	lab.Check(err)
	for i := 0; i+8 <= len(b); i += 8 {
		p := [2]uint32{binary.BigEndian.Uint32(b[i:]), binary.BigEndian.Uint32(b[i+4:])}
		if p[1] == 0 && i > 0 {
			break // the rest of the active index is reserved space
		}
		e = append(e, p)
	}
	return e
}

func compaction() {
	fmt.Println("\n3. Compaction: 5 customers change their address 2,000 times each, then customer 3 is deleted")
	lab.Topic("log-compact", 1, 1, map[string]string{"cleanup.policy": "compact", "segment.ms": "1500", "min.cleanable.dirty.ratio": "0.01", "delete.retention.ms": "6000"})
	c := lab.Client(kgo.DefaultProduceTopic("log-compact"))
	put := func(key, value string) {
		r := &kgo.Record{Key: []byte(key)}
		if value != "" {
			r.Value = []byte(value)
		}
		c.Produce(ctx, r, func(_ *kgo.Record, err error) { lab.Check(err) })
	}
	defer c.Close()
	start := time.Now()
	show := func(what string) {
		rs := lab.Read("log-compact", kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()))
		var last []string
		for _, r := range rs[max(0, len(rs)-6):] {
			v := string(r.Value)
			if r.Value == nil {
				v = "deleted"
			}
			last = append(last, fmt.Sprintf("%d:%s=%s", r.Offset, r.Key, v))
		}
		fmt.Printf("   %4.1f s  %-34s %6d records, the last ones: %s\n", time.Since(start).Seconds(), what, len(rs), strings.Join(last, " "))
	}
	for i := range 2000 {
		for k := range 5 {
			put(fmt.Sprintf("c%d", k+1), fmt.Sprintf("v%d", i+1))
		}
	}
	lab.Check(c.Flush(ctx))
	put("c3", "")
	lab.Check(c.Flush(ctx))
	show("written")
	time.Sleep(2 * time.Second)
	put("c1", "v2001") // a new record starts a new segment. The old one may now be cleaned
	lab.Check(c.Flush(ctx))
	time.Sleep(2500 * time.Millisecond)
	show("a new segment has begun")
	time.Sleep(7 * time.Second)
	put("c1", "v2002")
	lab.Check(c.Flush(ctx))
	time.Sleep(3 * time.Second)
	show("after delete.retention.ms")
}
