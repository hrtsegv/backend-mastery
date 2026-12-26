// Package fault is a TCP proxy that can misbehave. Put it between a client and a server, and
// switch faults on and off while both are running:
//
//	p := fault.New("127.0.0.1:5432")
//	db := connect(p.Addr)
//	p.Set(fault.Fault{Delay: 50 * time.Millisecond})
//	p.Set(fault.Fault{Silent: true})
//	p.Set(fault.Fault{}) // healthy again
//
// It is small enough to be read, and it's allowed to be copied into your own projects.
package fault

import (
	"log"
	"net"
	"sync"
	"time"
)

// Fault says what's wrong at the moment. The zero value is a healthy connection.
type Fault struct {
	Refuse bool          // nobody listens: new connections are closed at once, and old ones break
	Silent bool          // connections stay open, and no byte arrives. Like a cut cable or a frozen server
	Delay  time.Duration // for each piece of data from the server to the client
	Rate   int           // bytes per second from the server to the client, 0 is unlimited
}

type Proxy struct {
	Addr string // connect to this one

	target string
	l      net.Listener
	mu     sync.Mutex
	fault  Fault
	change chan struct{} // closed when the fault changes
	conns  map[net.Conn]bool
}

func New(target string) *Proxy {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	p := &Proxy{Addr: l.Addr().String(), target: target, l: l, change: make(chan struct{}), conns: map[net.Conn]bool{}}
	go p.accept()
	return p
}

func (p *Proxy) Set(f Fault) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fault = f
	close(p.change)
	p.change = make(chan struct{})
	if f.Refuse {
		p.breakAll()
	}
}

func (p *Proxy) Close() {
	p.l.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.breakAll()
}

func (p *Proxy) breakAll() {
	for c := range p.conns {
		c.Close()
	}
}

func (p *Proxy) now() (Fault, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fault, p.change
}

func (p *Proxy) track(c net.Conn, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if on {
		p.conns[c] = true
	} else {
		delete(p.conns, c)
	}
}

func (p *Proxy) accept() {
	for {
		client, err := p.l.Accept()
		if err != nil {
			return
		}
		if f, _ := p.now(); f.Refuse {
			client.(*net.TCPConn).SetLinger(0) // the client sees "connection reset"
			client.Close()
			continue
		}
		go p.serve(client)
	}
}

func (p *Proxy) serve(client net.Conn) {
	server, err := net.Dial("tcp", p.target)
	if err != nil {
		client.Close()
		return
	}
	p.track(client, true)
	p.track(server, true)
	var wg sync.WaitGroup
	wg.Go(func() { p.copy(server, client, false) })
	wg.Go(func() { p.copy(client, server, true) })
	wg.Wait()
	p.track(client, false)
	p.track(server, false)
}

// copy passes data on, piece by piece, and applies the fault that's active when a piece arrives.
func (p *Proxy) copy(to, from net.Conn, answer bool) {
	defer to.Close()
	defer from.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			f, change := p.now()
			for f.Silent { // hold the data until the fault is over, as TCP would by repeating it
				<-change
				f, change = p.now()
			}
			if answer {
				time.Sleep(f.Delay)
				if f.Rate > 0 {
					time.Sleep(time.Duration(float64(n) / float64(f.Rate) * float64(time.Second)))
				}
			}
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
