//go:build linux

// Package sluicereal starts your brokers as real processes with real sockets and real files. It puts
// them under load and measures, or it kills them, stops them, cuts their network and takes away
// their power, and compares in the end what was confirmed with what's there.
//
// If a neighbour is dead, your broker has to wait a little before it connects again. Without a pause,
// it opens thousands of connections per second, and fills a table that the whole computer shares
// (nf_conntrack).
//
// It doesn't contain a broker. You write sluiced and a client, and describe both in a System.
package sluicereal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"backend-mastery/sluice/sluicesim"
)

// Start is what one broker has to know.
type Start struct {
	ID int
	// Cluster is a name that no other cluster has. When somebody connects, both sides should compare it.
	Cluster string
	Dir     string // use sluicesim.Dir for it, otherwise Power can't know what was synced
	Listen  string
	// Peers says how this broker reaches the others. These aren't the addresses on which they
	// listen: there's something in between that can delay and cut. What this broker says to
	// another one has to travel on a connection that it has opened itself.
	Peers                         map[int]string
	Partitions, Copies, MinInSync int
}

// System is your program.
type System struct {
	Command func(Start) *exec.Cmd
	Dial    func(brokers map[int]string) (Client, error)
}

// Client sends questions to brokers. Many goroutines use it at the same time.
type Client interface {
	// Send returns at once. Later it calls done, exactly once: with the answer, with one of the errors
	// in sluicesim, or with any other error, which means "no answer". That's after limit at the latest.
	// Questions to the same broker have to arrive in the order in which they were sent. done
	// returns quickly.
	Send(broker int, q sluicesim.Question, limit time.Duration, done func(sluicesim.Reply, error))
	Close() error
}

// ask waits for the answer.
func (c *Cluster) ask(broker int, q sluicesim.Question, limit time.Duration) (sluicesim.Reply, error) {
	type answer struct {
		r   sluicesim.Reply
		err error
	}
	ch := make(chan answer, 1)
	c.client.Send(broker, q, limit, func(r sluicesim.Reply, err error) { ch <- answer{r, err} })
	a := <-ch
	return a.r, a.err
}

type Size struct{ Brokers, Partitions, Copies, MinInSync int }

// Cluster is a set of running brokers.
type Cluster struct {
	Size
	dir     string
	host    string
	sys     System
	mu      sync.Mutex
	nodes   map[int]*node
	links   map[[2]int]*link
	Addrs   map[int]string
	client  Client
	history *History
	rnd     *rand.Rand
	stopped bool
}

type node struct {
	start Start
	make  func(Start) *exec.Cmd
	cmd   *exec.Cmd
	done  chan struct{} // closed when the process is gone
	log   *os.File
}

func New(dir string, sys System, size Size) (*Cluster, error) {
	c := &Cluster{Size: size, dir: dir, sys: sys, nodes: map[int]*node{}, links: map[[2]int]*link{}, Addrs: map[int]string{},
		rnd: rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 1))}
	// Every cluster has an address of its own. They all had 127.0.0.1 once, and a port that was free a
	// moment ago. Then two clusters got the same port, and a broker of one became a member of both.
	c.host = fmt.Sprintf("127.%d.%d.%d", 1+c.rnd.IntN(254), c.rnd.IntN(256), 1+c.rnd.IntN(254))
	for i := 1; i <= size.Brokers; i++ {
		c.Addrs[i] = fmt.Sprintf("%s:%d", c.host, 9000+i)
	}
	for i := 1; i <= size.Brokers; i++ {
		s := Start{ID: i, Cluster: c.host, Dir: filepath.Join(dir, fmt.Sprint("broker-", i)), Listen: c.Addrs[i], Peers: map[int]string{},
			Partitions: size.Partitions, Copies: size.Copies, MinInSync: size.MinInSync}
		for j := 1; j <= size.Brokers; j++ {
			if i == j {
				continue
			}
			k, err := newLink(c.host, c.Addrs[j])
			if err != nil {
				return nil, err
			}
			c.links[[2]int{i, j}], s.Peers[j] = k, k.l.Addr().String()
		}
		c.nodes[i] = &node{start: s, make: sys.Command}
	}
	for i := 1; i <= size.Brokers; i++ {
		if err := c.Start(i); err != nil {
			c.Close()
			return nil, err
		}
	}
	var err error
	if c.client, err = sys.Dial(c.Addrs); err != nil {
		c.Close()
	}
	return c, err
}

// Start starts a broker that isn't running.
func (c *Cluster) Start(id int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.nodes[id]
	if n.running() || c.stopped {
		return nil
	}
	if err := os.MkdirAll(n.start.Dir, 0o755); err != nil {
		return err
	}
	if err := evict(n.start.Dir); err != nil {
		return err
	}
	n.cmd = n.make(n.start)
	n.cmd.Env = append(n.cmd.Environ(), sluicesim.RecordSyncs+"="+n.start.Dir+".syncs")
	if n.log == nil {
		f, err := os.OpenFile(n.start.Dir+".log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		n.log = f
	}
	n.cmd.Stdout, n.cmd.Stderr = n.log, n.log
	n.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // it must not outlive a test
	if err := n.cmd.Start(); err != nil {
		return err
	}
	n.done = make(chan struct{})
	go func() { n.cmd.Wait(); close(n.done) }()
	return nil
}

func (n *node) running() bool {
	if n.done == nil {
		return false
	}
	select {
	case <-n.done:
		return false
	default:
		return true
	}
}

// Running says whether the process of this broker exists.
func (c *Cluster) Running(id int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nodes[id].running()
}

// Log returns the end of what a broker has printed.
func (c *Cluster) Log(id, bytes int) string {
	p, _ := os.ReadFile(c.nodes[id].start.Dir + ".log")
	return string(p[max(0, len(p)-bytes):])
}

// Use gives a broker another program, or other flags. It counts from its next start on.
func (c *Cluster) Use(id int, command func(Start) *exec.Cmd) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nodes[id].make = command
}

// Kill is kill -9. The operating system stays alive, and so does everything that the broker has
// written, whether it was synced or not.
func (c *Cluster) Kill(id int) { c.signal(id, syscall.SIGKILL, true) }

// Terminate is SIGTERM, and waits for the end.
func (c *Cluster) Terminate(id int) { c.signal(id, syscall.SIGTERM, true) }

// Stop freezes a broker, and Continue wakes it up. It doesn't know that time has passed.
func (c *Cluster) Stop(id int)     { c.signal(id, syscall.SIGSTOP, false) }
func (c *Cluster) Continue(id int) { c.signal(id, syscall.SIGCONT, false) }

func (c *Cluster) signal(id int, s syscall.Signal, wait bool) {
	c.mu.Lock()
	n := c.nodes[id]
	running := n.running()
	if running {
		n.cmd.Process.Signal(s)
	}
	c.mu.Unlock()
	if running && wait {
		<-n.done
	}
}

// Power kills brokers and then takes away what they haven't synced: files get shorter, and new names
// disappear. It isn't a real power failure. Bytes that were cut off never come back here, and the
// disk is honest.
func (c *Cluster) Power(ids ...int) error {
	for _, id := range ids {
		c.signal(id, syscall.SIGKILL, false)
	}
	for _, id := range ids {
		c.signal(id, syscall.SIGKILL, true)
		if err := c.forget(c.nodes[id].start.Dir); err != nil {
			return err
		}
	}
	return nil
}

func (c *Cluster) forget(dir string) error {
	size, names, _, err := syncs(dir + ".syncs")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil {
			return err
		}
		c.mu.Lock()
		lucky, part := c.rnd.IntN(2) == 0, c.rnd.Float64()
		c.mu.Unlock()
		if !names[e.Name()] && !lucky {
			if err := os.Remove(path); err != nil {
				return err
			}
			continue
		}
		if safe := size[e.Name()]; info.Size() > safe { // some of it may have reached the disk anyway
			if lucky {
				safe += int64(part * float64(info.Size()-safe))
			}
			if err := os.Truncate(path, safe); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncs reads what sluicesim.Dir has written down. After a failed Sync, there's a hole in the file:
// what was there isn't on the disk, and no later Sync brings it back.
func syncs(path string) (size map[string]int64, names map[string]bool, holes map[string]int64, err error) {
	size, names, holes = map[string]int64{}, map[string]bool{}, map[string]int64{}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return size, names, holes, err
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		what, rest, _ := strings.Cut(s.Text(), " ")
		var n int64
		var name string
		switch what {
		case "file":
			if _, err := fmt.Sscanf(rest, "%d %s", &n, &name); err != nil {
				continue
			}
			if at, ok := holes[name]; ok && n > at {
				n = at // everything behind the hole is worthless
			} else {
				delete(holes, name) // it was cut off
			}
			size[name] = n
		case "hole":
			if _, err := fmt.Sscanf(rest, "%d %s", &n, &name); err == nil {
				n = min(n, size[name])
				holes[name], size[name] = n, n
			}
		case "dir":
			clear(names)
			for _, n := range strings.Fields(rest) {
				names[n] = true
			}
		}
	}
	return size, names, holes, nil
}

// evict makes holes visible: a program that starts now reads from the disk, and not from memory.
func evict(dir string) error {
	_, _, holes, err := syncs(dir + ".syncs")
	if err != nil || len(holes) == 0 {
		return err
	}
	f, err := os.OpenFile(dir+".syncs", os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for name, at := range holes {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Size() > at {
			if err := os.Truncate(path, at); err != nil {
				return err
			}
		}
		fmt.Fprintf(f, "file %d %s\n", at, name)
	}
	return nil
}

// Cut stops everything that one broker says to another one. Nobody gets an error.
func (c *Cluster) Cut(from, to int) { c.links[[2]int{from, to}].set(true) }

// Isolate cuts a broker off from all others, in both directions.
func (c *Cluster) Isolate(id int) {
	for k, l := range c.links {
		if k[0] == id || k[1] == id {
			l.set(true)
		}
	}
}

// Misdirect is an address that somebody else has now. The broker can't start, and whoever looks for
// it, brokers and clients, finds the broker with the same number in the other cluster. Call it before
// Run. Heal doesn't repair it.
func (c *Cluster) Misdirect(id int, other *Cluster) error {
	c.Kill(id)
	for pair, l := range c.links {
		if pair[1] != id {
			continue
		}
		l.mu.Lock()
		l.to = other.Addrs[id]
		for x := range l.conns {
			x.Close()
		}
		l.mu.Unlock()
	}
	c.client.Close()
	addrs := maps.Clone(c.Addrs)
	addrs[id] = other.Addrs[id]
	var err error
	c.client, err = c.sys.Dial(addrs)
	return err
}

// Heal repairs the network.
func (c *Cluster) Heal() {
	for _, l := range c.links {
		l.set(false)
	}
}

// Delay lets every message between brokers travel for so long.
func (c *Cluster) Delay(d time.Duration) {
	for _, l := range c.links {
		l.mu.Lock()
		l.delay = d
		l.mu.Unlock()
	}
}

// Bytes says how much a broker has on its disk.
func (c *Cluster) Bytes(id int) (n int64) {
	entries, _ := os.ReadDir(c.nodes[id].start.Dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			n += info.Size()
		}
	}
	return n
}

// CPU says how much computing time this process of a broker has used so far.
func (c *Cluster) CPU(id int) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.nodes[id]
	if n.cmd == nil || n.cmd.Process == nil {
		return 0
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", n.cmd.Process.Pid))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	if len(fields) < 13 {
		return 0
	}
	var user, system int64 // in hundredths of a second
	fmt.Sscan(fields[11], &user)
	fmt.Sscan(fields[12], &system)
	return time.Duration(user+system) * 10 * time.Millisecond
}

// Disk makes the next Sync of a broker slow or wrong: see sluicesim.Trouble.
func (c *Cluster) Disk(id int, what string) error {
	return os.WriteFile(c.nodes[id].start.Dir+".syncs.trouble", []byte(what), 0o644)
}

func (c *Cluster) Close() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	if c.client != nil {
		c.client.Close()
	}
	for id, n := range c.nodes {
		c.signal(id, syscall.SIGKILL, true)
		if n.log != nil {
			n.log.Close()
		}
	}
	for _, l := range c.links {
		l.l.Close()
		l.set(false)
	}
}

// remember returns the history of this cluster. All loads share it, so check all of them or none.
func (c *Cluster) remember() *History {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.history == nil {
		c.history = newHistory(c.Partitions)
	}
	return c.history
}

// Describe asks a broker what it knows.
func (c *Cluster) Describe(id int) (sluicesim.Described, error) {
	r, err := c.ask(id, sluicesim.Describe{}, time.Second)
	d, _ := r.(sluicesim.Described)
	return d, err
}

// Ready waits until every broker says that every partition has a leader and Copies members in sync.
func (c *Cluster) Ready(limit time.Duration) error {
	what := ""
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		what = ""
		for _, id := range c.all() {
			d, err := c.Describe(id)
			if err != nil || len(d.Partitions) != c.Partitions {
				what = fmt.Sprintf("B%d doesn't describe the cluster: %v", id, err)
			}
			for p, x := range d.Partitions {
				if x.Leader == 0 || len(x.InSync) != c.Copies {
					what = fmt.Sprintf("B%d says that partition %d has leader %d, in sync: %v", id, p, x.Leader, x.InSync)
				}
			}
		}
		if what == "" {
			return nil
		}
	}
	return fmt.Errorf("not ready after %v: %s", limit, what)
}

// link is what's between two brokers: it passes on bytes, later or not at all.
type link struct {
	l     net.Listener
	to    string
	mu    sync.Mutex
	cut   bool
	delay time.Duration
	conns map[net.Conn]bool
}

func newLink(host, to string) (*link, error) {
	l, err := net.Listen("tcp", host+":0")
	if err != nil {
		return nil, err
	}
	k := &link{l: l, to: to, conns: map[net.Conn]bool{}}
	go func() {
		for {
			a, err := l.Accept()
			if err != nil {
				return
			}
			go k.pass(a)
		}
	}()
	return k, nil
}

// set cuts the link, or repairs it. Old connections end with the repair, not with the cut: whoever
// is cut off gets no error, only silence.
func (k *link) set(cut bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.cut && !cut {
		for c := range k.conns {
			c.Close()
		}
	}
	k.cut = cut
}

func (k *link) state() (cut bool, delay time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.cut, k.delay
}

func (k *link) track(c net.Conn, on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if on {
		k.conns[c] = true
	} else {
		delete(k.conns, c)
		c.Close()
	}
}

func (k *link) pass(a net.Conn) {
	k.track(a, true)
	defer k.track(a, false)
	k.mu.Lock()
	to := k.to
	k.mu.Unlock()
	b, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	k.track(b, true)
	defer k.track(b, false)
	go func() { io.Copy(a, b); a.Close() }() // answers on the same connection aren't delayed
	type piece struct {
		data []byte
		at   time.Time
	}
	way := make(chan piece, 1024)
	go func() {
		defer close(way)
		for {
			p := make([]byte, 64<<10)
			n, err := a.Read(p)
			if n > 0 {
				_, d := k.state()
				way <- piece{p[:n], time.Now().Add(d)}
			}
			if err != nil {
				return
			}
		}
	}()
	for p := range way {
		time.Sleep(time.Until(p.at))
		if cut, _ := k.state(); cut {
			for range way { // the rest is lost. The connection ends when the link is repaired
			}
			return
		}
		if _, err := b.Write(p.data); err != nil {
			a.Close()
			for range way {
			}
			return
		}
	}
}
