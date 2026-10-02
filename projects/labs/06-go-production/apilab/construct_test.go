// apilab: what API shapes cost, and which API changes break a caller.
//
// The benchmarks compare four ways to construct the same configured type:
// positional arguments, a config struct, functional options, and functional
// options on a type whose zero value is already usable. Run:
//
//	go test -bench . -benchmem ./06-go-production/apilab
package apilab

import (
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

type Server struct {
	addr      string
	timeout   time.Duration
	maxConns  int
	log       io.Writer
	keepalive bool
}

// --- positional: every caller passes everything, and adding a parameter is a
// breaking change for every caller.

func NewPositional(addr string, timeout time.Duration, maxConns int, log io.Writer, keepalive bool) *Server {
	return &Server{addr: addr, timeout: timeout, maxConns: maxConns, log: log, keepalive: keepalive}
}

// --- config struct: one parameter, additive fields, but every field is
// optional-looking and the zero value of each must mean something.

type Config struct {
	Addr      string
	Timeout   time.Duration
	MaxConns  int
	Log       io.Writer
	KeepAlive bool
}

func NewConfig(c Config) *Server {
	if c.Timeout == 0 {
		c.Timeout = 30 * time.Second
	}
	if c.MaxConns == 0 {
		c.MaxConns = 100
	}
	return &Server{addr: c.Addr, timeout: c.Timeout, maxConns: c.MaxConns, log: c.Log, keepalive: c.KeepAlive}
}

// --- functional options: additive, self-documenting, can validate and can
// return errors; costs a closure per option and a slice per call.

type Option func(*Server)

func WithTimeout(d time.Duration) Option { return func(s *Server) { s.timeout = d } }
func WithMaxConns(n int) Option          { return func(s *Server) { s.maxConns = n } }
func WithLog(w io.Writer) Option         { return func(s *Server) { s.log = w } }
func WithKeepAlive(on bool) Option       { return func(s *Server) { s.keepalive = on } }

func New(addr string, opts ...Option) *Server {
	s := &Server{addr: addr, timeout: 30 * time.Second, maxConns: 100}
	for _, o := range opts {
		o(s)
	}
	return s
}

//go:noinline
func NewNoInline(addr string, opts ...Option) *Server {
	s := &Server{addr: addr, timeout: 30 * time.Second, maxConns: 100}
	for _, o := range opts {
		o(s)
	}
	return s
}

// OptionE is the option shape that can reject its input. An option that cannot
// fail pushes validation to the field's first use, which is usually a request.
type OptionE func(*Server) error

func WithTimeoutE(d time.Duration) OptionE {
	return func(s *Server) error {
		if d <= 0 {
			return fmt.Errorf("timeout must be positive, got %s", d)
		}
		s.timeout = d
		return nil
	}
}

func WithMaxConnsE(n int) OptionE {
	return func(s *Server) error {
		if n < 1 {
			return fmt.Errorf("maxConns must be at least 1, got %d", n)
		}
		s.maxConns = n
		return nil
	}
}

func WithLogE(w io.Writer) OptionE {
	return func(s *Server) error {
		if w == nil {
			return errors.New("log writer must not be nil")
		}
		s.log = w
		return nil
	}
}

func WithKeepAliveE(on bool) OptionE {
	return func(s *Server) error { s.keepalive = on; return nil }
}

func NewValidating(addr string, opts ...OptionE) (*Server, error) {
	if addr == "" {
		return nil, errors.New("addr is required")
	}
	s := &Server{addr: addr, timeout: 30 * time.Second, maxConns: 100}
	for i, o := range opts {
		if err := o(s); err != nil {
			return nil, fmt.Errorf("option %d: %w", i, err)
		}
	}
	return s, nil
}

// --- the fourth shape: no constructor at all. The zero value is usable and
// fields are set by the caller or by methods. bytes.Buffer, sync.Mutex and
// http.Server are all this shape.

type ZeroServer struct {
	Addr      string
	Timeout   time.Duration // 0 means 30s, decided at use
	MaxConns  int           // 0 means 100
	Log       io.Writer     // nil means discard
	KeepAlive bool
}

func (z *ZeroServer) timeoutOrDefault() time.Duration {
	if z.Timeout == 0 {
		return 30 * time.Second
	}
	return z.Timeout
}

var sink *Server
var zsink *ZeroServer

func BenchmarkPositional(b *testing.B) {
	for b.Loop() {
		sink = NewPositional("localhost:8080", 5*time.Second, 256, io.Discard, true)
	}
}

func BenchmarkConfigStruct(b *testing.B) {
	for b.Loop() {
		sink = NewConfig(Config{Addr: "localhost:8080", Timeout: 5 * time.Second, MaxConns: 256, Log: io.Discard, KeepAlive: true})
	}
}

func BenchmarkOptions(b *testing.B) {
	for b.Loop() {
		sink = New("localhost:8080", WithTimeout(5*time.Second), WithMaxConns(256), WithLog(io.Discard), WithKeepAlive(true))
	}
}

// BenchmarkOptionsPrebuilt is the shape a server actually uses: options built
// once at startup, not per call. It separates the closure cost from the
// per-construction cost.
func BenchmarkOptionsPrebuilt(b *testing.B) {
	opts := []Option{WithTimeout(5 * time.Second), WithMaxConns(256), WithLog(io.Discard), WithKeepAlive(true)}
	for b.Loop() {
		sink = New("localhost:8080", opts...)
	}
}

func BenchmarkZeroValue(b *testing.B) {
	for b.Loop() {
		zsink = &ZeroServer{Addr: "localhost:8080", Timeout: 5 * time.Second, MaxConns: 256, Log: io.Discard, KeepAlive: true}
	}
}

// BenchmarkOptionsNoInline is the same option chain against a constructor the
// compiler will not inline. Every real constructor that validates its input,
// builds sub-objects, or logs is past the inlining budget, so this is the
// version most services actually run.
func BenchmarkOptionsNoInline(b *testing.B) {
	for b.Loop() {
		sink = NewNoInline("localhost:8080", WithTimeout(5*time.Second), WithMaxConns(256), WithLog(io.Discard), WithKeepAlive(true))
	}
}

// BenchmarkOptionsValidating is a constructor of the shape production code
// actually has: options that can fail, and validation that reports which one.
func BenchmarkOptionsValidating(b *testing.B) {
	for b.Loop() {
		sink, _ = NewValidating("localhost:8080", WithTimeoutE(5*time.Second), WithMaxConnsE(256), WithLogE(io.Discard), WithKeepAliveE(true))
	}
}
