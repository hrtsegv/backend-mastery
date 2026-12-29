package sluicesim

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"testing"
	"time"
)

// SPOILER. This turns the reference broker into a real server: a loop, sockets, and a client.

const asServer = "SLUICE_REFERENCE"

func TestMain(m *testing.M) {
	if s := os.Getenv(asServer); s != "" {
		var o serverOptions
		must(json.Unmarshal([]byte(s), &o))
		if err := o.serve(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

type serverOptions struct {
	ID                            int
	Dir, Listen                   string
	Peers                         map[int]string
	Partitions, Copies, MinInSync int
	Broken                        string // a name from planted or rare
	Fast                          string // names from fastBy, with commas
	Pprof                         string
	Cluster, Certs                string // Certs is a directory. Empty: no TLS
	Stats                         bool   // one line per second in the log
}

// Command starts this test program again, as a broker.
func (o serverOptions) command() *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	b, err := json.Marshal(o)
	must(err)
	cmd.Env = append(os.Environ(), asServer+"="+string(b))
	return cmd
}

func init() {
	for _, v := range []any{Produce{}, Fetch{}, Join{}, Leave{}, Commit{}, Position{}, Describe{},
		Appended{}, Fetched{}, Joined{}, Done{}, Positioned{}, Described{}} {
		gob.Register(v)
	}
}

// ask and told travel between clients and brokers.
type ask struct {
	ID uint64
	Q  Question
}

type told struct {
	ID    uint64
	Reply Reply
	Kind  byte // 0 no error, 1 Moved, 2 OutOfRange, 3 ErrMaybe, 4 ErrGap, 5 ErrStale
	A, B  int64
}

func (t *told) set(err error) {
	var m Moved
	var o OutOfRange
	switch {
	case err == nil:
	case errors.As(err, &m):
		t.Kind, t.A = 1, int64(m.To)
	case errors.As(err, &o):
		t.Kind, t.A, t.B = 2, o.First, o.High
	case errors.Is(err, ErrGap):
		t.Kind = 4
	case errors.Is(err, ErrStale):
		t.Kind = 5
	default:
		t.Kind = 3
	}
}

func (t *told) err() error {
	return []error{nil, Moved{int(t.A)}, OutOfRange{t.A, t.B}, ErrMaybe, ErrGap, ErrStale}[t.Kind]
}

type incoming struct {
	at   time.Time
	from int // another broker
	data []byte
	id   uint64
	q    Question
}

type clientConn struct {
	out  chan told
	gone chan struct{}
}

func (o serverOptions) serve() error {
	if o.Pprof != "" {
		go func() { log.Println(http.ListenAndServe(o.Pprof, nil)) }()
	}
	fs, err := Dir(o.Dir)
	if err != nil {
		return err
	}
	cfg := Config{ID: o.ID, Disk: fs, Rand: rand.New(rand.NewPCG(rand.Uint64(), 1)), Partitions: o.Partitions, Copies: o.Copies, MinInSync: o.MinInSync,
		SegmentBytes: 64 << 20, SessionTicks: 100, LagTicks: 80, KeepProducers: 360_000, Log: func(f string, a ...any) { log.Printf(f, a...) }}
	for i := 1; i <= len(o.Peers)+1; i++ {
		cfg.Brokers = append(cfg.Brokers, i)
	}
	clock := &clockedFS{FS: fs}
	cfg.Disk = clock
	peers := map[int]chan []byte{}
	for id, addr := range o.Peers {
		peers[id] = make(chan []byte, 1024)
		go talk(o, id, addr, peers[id])
	}
	send := func(messages []Message) {
		for _, m := range messages {
			select {
			case peers[m.To] <- m.Data:
			default: // whoever is so far behind asks again
			}
		}
	}
	f := fastBy(o.Fast)
	f.send, f.talks, knowsFormat2 = send, true, f.format2
	b, err := New(reference(brokenBy(o.Broken), f))(cfg)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", o.Listen)
	if err != nil {
		return err
	}
	who := identity{o.Certs, o.Cluster}
	secure, err := who.config(fmt.Sprint("broker-", o.ID))
	if err != nil {
		return err
	}
	if secure != nil {
		l = tls.NewListener(l, secure)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	events := make(chan incoming, 4096)
	var mu sync.Mutex
	waiting := map[uint64]struct {
		c  *clientConn
		id uint64
	}{}
	next := uint64(0)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReaderSize(c, 256<<10)
				said, err := r.ReadByte() // with TLS, this is after the handshake
				if err != nil {
					if secure != nil && !errors.Is(err, io.EOF) {
						log.Println("refused:", err)
					}
					return
				}
				from, err := who.caller(c, int(said))
				if err != nil {
					log.Println("refused:", err)
					return
				}
				if from > 0 {
					for {
						p, err := readFrame(r)
						if err != nil {
							return
						}
						events <- incoming{from: from, data: p}
					}
				}
				cc := &clientConn{out: make(chan told, 1024), gone: make(chan struct{})}
				defer close(cc.gone)
				go func() {
					w := bufio.NewWriterSize(c, 256<<10)
					enc := gob.NewEncoder(w)
					for {
						select {
						case t := <-cc.out:
							if enc.Encode(t) != nil {
								return
							}
							if len(cc.out) == 0 && w.Flush() != nil {
								return
							}
						case <-cc.gone:
							return
						}
					}
				}()
				dec := gob.NewDecoder(r)
				for {
					var a ask
					if dec.Decode(&a) != nil {
						return
					}
					mu.Lock()
					next++
					id := next
					waiting[id] = struct {
						c  *clientConn
						id uint64
					}{cc, a.ID}
					mu.Unlock()
					events <- incoming{at: time.Now(), id: id, q: a.Q}
				}
			}()
		}
	}()
	var leaving time.Time
	tick := time.NewTicker(10 * time.Millisecond)
	st := &stats{print: o.Stats, since: time.Now(), clock: clock, way: map[uint64]*[3]time.Time{}}
	for {
		handle := func(e incoming) {
			if e.q != nil {
				if _, ok := e.q.(Produce); ok {
					st.taken(e.id, e.at)
				}
				b.Ask(e.id, e.q)
			} else {
				b.Step(e.from, e.data)
			}
		}
		waited := time.Now()
		select {
		case e := <-events:
			st.idle += time.Since(waited)
			handle(e)
		case <-tick.C:
			st.idle += time.Since(waited)
			b.Tick()
		case <-stop:
			if !f.leaves {
				return errors.New("terminated")
			}
			leaving = time.Now()
			signal.Stop(stop)
		}
		if !leaving.IsZero() && (b.(*broker).leave() && time.Since(leaving) > 100*time.Millisecond || time.Since(leaving) > 3*time.Second) {
			return errors.New("terminated, after " + time.Since(leaving).String())
		}
		for n := len(events); n > 0; n-- {
			handle(<-events)
		}
		began := time.Now()
		out := b.Output()
		st.round(began, out)
		if out.Stop != nil {
			return out.Stop
		}
		send(out.Messages)
		mu.Lock()
		for _, a := range out.Answers {
			w := waiting[a.ID]
			delete(waiting, a.ID)
			t := told{ID: w.id, Reply: a.Reply}
			t.set(a.Err)
			select {
			case w.c.out <- t:
			case <-w.c.gone:
			}
		}
		mu.Unlock()
	}
}

func readFrame(r io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n > 64<<20 {
		return nil, errors.New("too long")
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return p, err
}

// talk sends messages to another broker, and connects again when it has to.
func talk(o serverOptions, to int, addr string, out <-chan []byte) {
	last := ""
	for {
		c, err := identity{o.Certs, o.Cluster}.dial(fmt.Sprint("broker-", o.ID), addr, to)
		if err != nil {
			if err.Error() != last && o.Certs != "" {
				last = err.Error()
				log.Printf("whoever is at the address of broker %d isn't it: %v", to, err)
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		w := bufio.NewWriterSize(c, 256<<10)
		w.WriteByte(byte(o.ID))
		broke := make(chan struct{})
		go func() { io.Copy(io.Discard, c); close(broke) }()
		for ok := true; ok; {
			select {
			case p := <-out:
				var h [4]byte
				binary.BigEndian.PutUint32(h[:], uint32(len(p)))
				w.Write(h[:])
				w.Write(p)
				if len(out) == 0 {
					c.SetWriteDeadline(time.Now().Add(time.Second))
					ok = w.Flush() == nil
				}
			case <-broke:
				ok = false
			}
		}
		c.Close()
		time.Sleep(50 * time.Millisecond) // without it, a dead neighbour costs thousands of connections per second
	}
}

// client is a sluicereal.Client. It has one connection to each broker.
type client struct {
	addrs map[int]string
	mu    sync.Mutex
	conns map[int]*conn
	who   identity
}

type conn struct {
	mu   sync.Mutex
	next uint64
	wait map[uint64]pending
	out  chan ask
	gone bool
	quit chan struct{}
}

type pending struct {
	done  func(Reply, error)
	until time.Time
}

func dialReference(addrs map[int]string, certs, cluster string) *client {
	return &client{addrs: addrs, conns: map[int]*conn{}, who: identity{certs, cluster}}
}

func (c *client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.conns {
		x.end()
	}
	return nil
}

func (c *client) Send(broker int, q Question, limit time.Duration, done func(Reply, error)) {
	c.mu.Lock()
	x := c.conns[broker]
	if x == nil || x.broken() {
		x = &conn{wait: map[uint64]pending{}, out: make(chan ask, 4096), quit: make(chan struct{})}
		c.conns[broker] = x
		go x.run(c.who, c.addrs[broker], broker)
	}
	c.mu.Unlock()
	x.mu.Lock()
	if x.gone {
		x.mu.Unlock()
		done(nil, errBroken)
		return
	}
	x.next++
	x.wait[x.next] = pending{done, time.Now().Add(limit)}
	select {
	case x.out <- ask{x.next, q}: // while we hold the lock: this is the order
		x.mu.Unlock()
	default:
		delete(x.wait, x.next)
		x.mu.Unlock()
		done(nil, errors.New("too much is waiting for this broker"))
	}
}

func (x *conn) broken() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.gone
}

// end tells everybody who's still waiting.
func (x *conn) end() {
	x.mu.Lock()
	wait := x.wait
	if !x.gone {
		close(x.quit)
	}
	x.gone, x.wait = true, nil
	x.mu.Unlock()
	for _, p := range wait {
		p.done(nil, errBroken)
	}
}

func (x *conn) run(who identity, addr string, broker int) {
	defer x.end()
	n, err := who.dial("client", addr, broker)
	if err != nil {
		time.Sleep(50 * time.Millisecond)
		return
	}
	defer n.Close()
	go func() {
		defer n.Close()
		w := bufio.NewWriterSize(n, 256<<10)
		w.WriteByte(0)
		enc := gob.NewEncoder(w)
		late := time.NewTicker(50 * time.Millisecond)
		defer late.Stop()
		for {
			select {
			case a := <-x.out:
				if enc.Encode(a) != nil || len(x.out) == 0 && w.Flush() != nil {
					return
				}
			case now := <-late.C:
				x.expire(now)
			case <-x.quit:
				return
			}
		}
	}()
	dec := gob.NewDecoder(bufio.NewReaderSize(n, 256<<10))
	for {
		var t told
		if err := dec.Decode(&t); err != nil {
			return
		}
		x.mu.Lock()
		p, ok := x.wait[t.ID]
		delete(x.wait, t.ID)
		x.mu.Unlock()
		if ok {
			p.done(t.Reply, t.err())
		}
	}
}

func (x *conn) expire(now time.Time) {
	var late []pending
	x.mu.Lock()
	for id, p := range x.wait {
		if now.After(p.until) {
			late = append(late, p)
			delete(x.wait, id)
		}
	}
	x.mu.Unlock()
	for _, p := range late {
		p.done(nil, errNothing)
	}
}

func brokenBy(name string) broken {
	for _, x := range planted {
		if x.name == name {
			return x.broken
		}
	}
	for _, x := range rare {
		if x.name == name {
			return x.broken
		}
	}
	if name != "" {
		panic("there's no error with the name " + name)
	}
	return broken{}
}

// clockedFS measures how long Sync and ReadAt take.
type clockedFS struct {
	FS
	syncs, reads       int
	syncTime, readTime time.Duration
	mu                 sync.Mutex
}

type clockedFile struct {
	File
	c *clockedFS
}

func (c *clockedFS) Open(name string) (File, error) {
	f, err := c.FS.Open(name)
	return clockedFile{f, c}, err
}

func (f clockedFile) Sync() error {
	t := time.Now()
	err := f.File.Sync()
	f.c.mu.Lock()
	f.c.syncs++
	f.c.syncTime += time.Since(t)
	f.c.mu.Unlock()
	return err
}

func (f clockedFile) ReadAt(p []byte, off int64) (int, error) {
	t := time.Now()
	n, err := f.File.ReadAt(p, off)
	f.c.reads++
	f.c.readTime += time.Since(t)
	return n, err
}

// stats says what the loop does with its time, once per second.
type stats struct {
	since                  time.Time
	clock                  *clockedFS
	print                  bool
	rounds, answers, notes int
	idle, output           time.Duration
	way                    map[uint64]*[3]time.Time // of a batch: arrived, taken, on our disk
	fresh                  []uint64
	sums                   [3]time.Duration
	batches                int
}

func (s *stats) taken(id uint64, arrived time.Time) {
	s.way[id] = &[3]time.Time{arrived, time.Now()}
	s.fresh = append(s.fresh, id)
}

func (s *stats) round(began time.Time, out Output) {
	now := time.Now()
	for _, id := range s.fresh {
		s.way[id][2] = now
	}
	s.fresh = s.fresh[:0]
	for _, a := range out.Answers {
		if w := s.way[a.ID]; w != nil {
			delete(s.way, a.ID)
			if a.Err == nil {
				s.sums[0] += w[1].Sub(w[0])
				s.sums[1] += w[2].Sub(w[1])
				s.sums[2] += now.Sub(w[2])
				s.batches++
			}
		}
	}
	s.rounds++
	s.output += time.Since(began)
	s.answers += len(out.Answers)
	s.notes += len(out.Messages)
	d := time.Since(s.since)
	if d < time.Second || !s.print {
		return
	}
	c := s.clock
	part := func(x time.Duration) float64 { return 100 * x.Seconds() / d.Seconds() }
	log.Printf("STATS rounds %d, answers %d, messages %d, syncs %d, reads %d; time: waiting %.0f%%, taking in %.0f%%, sync %.0f%%, reading %.0f%%, the rest of Output %.0f%%",
		s.rounds, s.answers, s.notes, c.syncs, c.reads, part(s.idle), 100-part(s.idle)-part(s.output), part(c.syncTime), part(c.readTime), max(0, part(s.output-c.syncTime-c.readTime)))
	if n := time.Duration(s.batches); n > 0 {
		log.Printf("STATS a batch, on average: %.2f ms until the loop takes it, %.2f ms until it's on our disk, %.2f ms until the others have it",
			(s.sums[0]/n).Seconds()*1000, (s.sums[1]/n).Seconds()*1000, (s.sums[2]/n).Seconds()*1000)
	}
	c.syncs, c.reads, c.syncTime, c.readTime = 0, 0, 0, 0
	*s = stats{print: true, since: time.Now(), clock: c, way: s.way, fresh: s.fresh}
}
