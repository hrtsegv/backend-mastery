// takeoverlab lets a broker die that led many partitions, and measures how long the controllers need
// until each partition has a new leader. The controllers are three servers with etcd's Raft library
// and a real log on this disk, in one process and without a network.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"go.etcd.io/raft/v3"
	pb "go.etcd.io/raft/v3/raftpb"
	"google.golang.org/protobuf/proto"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// partition is what the controllers know about one partition.
type partition struct {
	leader, epoch uint32
	copies        [3]uint32
}

const (
	oneMoves = 1 // partition, new leader, epoch, list
	dies     = 2 // broker. Everybody can work out the rest
	entry    = 40
	brokers  = 10
)

type server struct {
	raw     *raft.RawNode
	storage *raft.MemoryStorage
	f       *os.File
	parts   []partition
	moved   int
	written int64
}

type cluster struct {
	servers [3]*server
	syncs   int
}

func newCluster(dir string, partitions int) *cluster {
	c := &cluster{}
	for i := range c.servers {
		s := &server{storage: raft.NewMemoryStorage()}
		must(s.storage.ApplySnapshot(&pb.Snapshot{Metadata: &pb.SnapshotMetadata{
			Index: proto.Uint64(1), Term: proto.Uint64(1), ConfState: &pb.ConfState{Voters: []uint64{1, 2, 3}}}}))
		var err error
		s.raw, err = raft.NewRawNode(&raft.Config{ID: uint64(i + 1), ElectionTick: 10, HeartbeatTick: 1, Storage: s.storage,
			Applied: 1, MaxSizePerMsg: 1 << 20, MaxInflightMsgs: 256, MaxUncommittedEntriesSize: 1 << 30})
		must(err)
		s.f, err = os.Create(filepath.Join(dir, fmt.Sprint("controller-", i)))
		must(err)
		for p := range uint32(partitions) {
			s.parts = append(s.parts, partition{leader: p % brokers, copies: [3]uint32{p % brokers, (p + 1) % brokers, (p + 2) % brokers}})
		}
		c.servers[i] = s
	}
	must(c.servers[0].raw.Campaign())
	c.settle()
	return c
}

// settle works until nobody has anything to do. The three disks are written one after the other
// here, so real servers would be faster, and a real network would make them slower again.
func (c *cluster) settle() {
	for busy := true; busy; {
		busy = false
		for _, s := range c.servers {
			for s.raw.HasReady() {
				busy = true
				rd := s.raw.Ready()
				must(s.storage.Append(rd.Entries))
				if len(rd.Entries) > 0 {
					var p []byte
					for _, e := range rd.Entries {
						b, err := proto.Marshal(e)
						must(err)
						p = append(p, b...)
					}
					_, err := s.f.Write(p)
					must(err)
					must(s.f.Sync())
					c.syncs++
					s.written += int64(len(p))
				}
				for _, m := range rd.Messages {
					must(c.servers[m.GetTo()-1].raw.Step(m))
				}
				for _, e := range rd.CommittedEntries {
					s.apply(e.GetData())
				}
				s.raw.Advance(rd)
			}
		}
	}
}

func (s *server) apply(d []byte) {
	if len(d) == 0 {
		return
	}
	switch d[0] {
	case oneMoves:
		p := &s.parts[binary.BigEndian.Uint32(d[1:])]
		p.leader, p.epoch = binary.BigEndian.Uint32(d[5:]), p.epoch+1
		s.moved++
	case dies:
		dead := binary.BigEndian.Uint32(d[1:])
		for i := range s.parts {
			if p := &s.parts[i]; p.leader == dead {
				p.leader, p.epoch = p.copies[1], p.epoch+1
				s.moved++
			}
		}
	}
}

func move(p int, to uint32) []byte {
	d := make([]byte, entry)
	d[0] = oneMoves
	binary.BigEndian.PutUint32(d[1:], uint32(p))
	binary.BigEndian.PutUint32(d[5:], to)
	return d
}

func main() {
	dir := flag.String("dir", "", "where the logs are. It has to be a real disk, not a tmpfs")
	flag.Parse()
	raft.SetLogger(&raft.DefaultLogger{Logger: log.New(io.Discard, "", 0)})
	tmp, err := os.MkdirTemp(*dir, "takeoverlab")
	must(err)
	defer os.RemoveAll(tmp)
	newCluster(tmp, 10) // the first files

	fmt.Printf("one of %d brokers dies. It led a tenth of all partitions\n\n", brokers)
	fmt.Printf("%-44s %12s %12s %10s %8s %12s\n", "", "partitions", "to move", "time", "Syncs", "bytes of log")
	run := func(name string, partitions int, work func(*cluster)) {
		c := newCluster(tmp, partitions)
		c.syncs = 0
		before := c.servers[0].written
		begin := time.Now()
		work(c)
		d := time.Since(begin)
		for i, s := range c.servers {
			if want := partitions / brokers; s.moved != want {
				log.Fatalf("controller %d has moved %d partitions, want %d", i, s.moved, want)
			}
		}
		fmt.Printf("%-44s %12d %12d %7.0f ms %8d %12d\n", name, partitions, partitions/brokers, float64(d.Microseconds())/1000, c.syncs/3,
			c.servers[0].written-before)
	}
	each := func(c *cluster, after func()) {
		s := c.servers[0]
		for p := range s.parts {
			if s.parts[p].leader == 0 && p%brokers == 0 {
				must(s.raw.Propose(move(p, s.parts[p].copies[1])))
				after()
			}
		}
	}
	for _, partitions := range []int{1_000, 10_000, 100_000} {
		if partitions <= 10_000 {
			run("one entry per partition, one after the other", partitions, func(c *cluster) { each(c, c.settle) })
		}
		run("one entry per partition, all at once", partitions, func(c *cluster) { each(c, func() {}); c.settle() })
		run("one entry: broker 0 is dead", partitions, func(c *cluster) {
			must(c.servers[0].raw.Propose([]byte{dies, 0, 0, 0, 0}))
			c.settle()
		})
	}
}
