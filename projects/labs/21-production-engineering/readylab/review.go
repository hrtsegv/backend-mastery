package main

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// target says how to start a service and how to talk to it. In Env, {addr} and {store} are
// replaced. In Read and Write, {key} is.
type target struct {
	Cmd     []string          `json:"cmd"`
	Env     map[string]string `json:"env"`
	Store   string            `json:"store"`   // the address of its real store. A proxy goes in front
	Read    string            `json:"read"`    // GET, one that needs no store
	Write   string            `json:"write"`   // one that needs the store
	Method  string            `json:"method"`  // of the write
	Body    string            `json:"body"`    // of the write
	Known   string            `json:"known"`   // a key that exists
	Live    string            `json:"live"`    // the liveness check
	Ready   string            `json:"ready"`   // the readiness check
	Metrics string            `json:"metrics"` // in the format of Prometheus
	Version string            `json:"version"`
	Number  string            `json:"number"` // the name of a setting that must be a number
	Secret  string            `json:"secret"` // must not appear in any output
}

// review is one run of the program, with its own proxy.
type review struct {
	target
	store *proxy
	url   string
	cmd   *exec.Cmd
	out   lockedBuffer
	ended chan struct{}
}

func (t target) start(set ...string) *review {
	r := &review{target: t, store: newProxy(t.Store)}
	r.run(set...)
	return r
}

func (r *review) run(set ...string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	addr := l.Addr().String()
	l.Close()
	r.url = "http://" + addr
	r.cmd = exec.Command(r.Cmd[0], r.Cmd[1:]...)
	r.cmd.Stdout, r.cmd.Stderr = &r.out, &r.out
	for k, v := range r.Env {
		v = strings.NewReplacer("{addr}", addr, "{store}", r.store.addr).Replace(v)
		r.cmd.Env = append(r.cmd.Env, k+"="+v)
	}
	r.cmd.Env = append(r.cmd.Env, set...)
	if err := r.cmd.Start(); err != nil {
		panic(err)
	}
	r.ended = make(chan struct{})
	go func(c *exec.Cmd, ended chan struct{}) { c.Wait(); close(ended) }(r.cmd, r.ended)
	within(5*time.Second, func() bool { return r.get(r.Live) != 0 || r.dead() })
}

func (r *review) stop() {
	r.cmd.Process.Kill()
	<-r.ended
	r.store.close()
}

func (r *review) dead() bool {
	select {
	case <-r.ended:
		return true
	default:
		return false
	}
}

// Every request gets a connection of its own, as if each came from somebody else.
var client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}

// get returns the status, or 0 if there was no answer.
func (r *review) get(path string) int {
	resp, err := client.Get(r.url + path)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (r *review) text(path string) string {
	resp, err := client.Get(r.url + path)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func (r *review) read(key string) int { return r.get(strings.ReplaceAll(r.Read, "{key}", key)) }

func (r *review) write(key string, body io.Reader, patience time.Duration) int {
	req, err := http.NewRequest(r.Method, r.url+strings.ReplaceAll(r.Write, "{key}", key), body)
	if err != nil {
		return 0
	}
	c := *client
	c.Timeout = patience
	resp, err := c.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// writes sends n writes at once and returns how many were accepted.
func (r *review) writes(n int, patience time.Duration) int {
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if r.write(fmt.Sprintf("new%d", i), strings.NewReader(r.Body), patience)/100 == 2 {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	return int(ok.Load())
}

func (r *review) waitReady() bool {
	return within(5*time.Second, func() bool { return r.get(r.Ready) == 200 && r.read(r.Known) == 200 })
}

// sum adds up all metrics whose name and labels match.
func (r *review) sum(rx string) (total float64) {
	for _, m := range regexp.MustCompile(`(?m)^(`+rx+`) (\S+)$`).FindAllStringSubmatch(r.text(r.Metrics), -1) {
		v, _ := strconv.ParseFloat(m[len(m)-1], 64)
		total += v
	}
	return total
}

func (r *review) series() int { return strings.Count(r.text(r.Metrics), "\n") }

func within(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return true
		}
	}
	return false
}

func (r *review) term() { r.cmd.Process.Signal(syscall.SIGTERM) }

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// proxy stands between the service and its store. It works with every protocol over TCP.
type proxy struct {
	addr string
	l    net.Listener
	mode atomic.Int32
	wait atomic.Int64 // before each piece of an answer, in nanoseconds
	open atomic.Int32
	most atomic.Int32

	mu    sync.Mutex
	conns map[net.Conn]bool
}

const (
	pass int32 = iota
	refuse
	silent // takes everything, answers nothing
)

func newProxy(store string) *proxy {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	p := &proxy{addr: l.Addr().String(), l: l, conns: map[net.Conn]bool{}}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go p.serve(c, store)
		}
	}()
	return p
}

func (p *proxy) serve(c net.Conn, store string) {
	defer c.Close()
	if p.mode.Load() == refuse {
		return
	}
	up, err := net.Dial("tcp", store)
	if err != nil {
		return
	}
	defer up.Close()
	n := p.open.Add(1)
	defer p.open.Add(-1)
	for m := p.most.Load(); n > m && !p.most.CompareAndSwap(m, n); m = p.most.Load() {
	}
	p.mu.Lock()
	p.conns[c] = true
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.conns, c); p.mu.Unlock() }()
	go func() { io.Copy(up, c); up.Close() }()
	for buf := make([]byte, 32<<10); ; {
		n, err := up.Read(buf)
		if err != nil {
			return
		}
		time.Sleep(time.Duration(p.wait.Load()))
		for p.mode.Load() == silent {
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := c.Write(buf[:n]); err != nil {
			return
		}
	}
}

// set changes the behavior. With refuse, the open connections end as well.
func (p *proxy) set(mode int32) {
	p.mode.Store(mode)
	if mode == refuse {
		p.mu.Lock()
		defer p.mu.Unlock()
		for c := range p.conns {
			c.Close()
		}
	}
}

func (p *proxy) slow(d time.Duration) { p.wait.Store(int64(d)) }

func (p *proxy) close() { p.l.Close(); p.set(refuse) }
