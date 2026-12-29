// Package webhook sends events to the servers of our customers.
//
// It is the pull request of the seventh graduation assessment. It is FLAWED
// on purpose: do not copy it. Review it before you look at anything else in
// this directory. The proofs are in proof_test.go, behind a build tag.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Errors that callers can check for.
var (
	ErrNotFound = errors.New("webhook: endpoint not found")
	ErrFull     = errors.New("webhook: queue is full")
	ErrClosed   = errors.New("webhook: dispatcher is closed")
)

// Endpoint is a server of a customer that wants to receive events.
type Endpoint struct {
	ID       string
	Customer string
	URL      string
	Secret   []byte
	Events   []string

	// Failures counts failed deliveries in a row. At MaxFailures, the
	// endpoint is disabled.
	Failures int
	Disabled bool
}

func (e Endpoint) wants(kind string) bool {
	return !e.Disabled && slices.Contains(e.Events, kind)
}

// Store keeps endpoints. MemoryStore is for tests, and PostgresStore (in the
// next pull request) writes one row per endpoint.
type Store interface {
	Get(ctx context.Context, id string) (Endpoint, error)
	Put(ctx context.Context, e Endpoint) error
	ByCustomer(ctx context.Context, customer string) ([]Endpoint, error)
}

// MemoryStore is a Store in memory. It is safe for concurrent use.
type MemoryStore struct {
	mu        sync.RWMutex
	endpoints map[string]Endpoint
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{endpoints: make(map[string]Endpoint)}
}

// Get returns a copy of the endpoint.
func (s *MemoryStore) Get(_ context.Context, id string) (Endpoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.endpoints[id]
	if !ok {
		return Endpoint{}, ErrNotFound
	}
	return clone(e), nil
}

// Put creates or replaces an endpoint.
func (s *MemoryStore) Put(_ context.Context, e Endpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endpoints[e.ID] = clone(e)
	return nil
}

// ByCustomer returns the customer's endpoints, sorted by ID.
func (s *MemoryStore) ByCustomer(_ context.Context, customer string) ([]Endpoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Endpoint
	for _, e := range s.endpoints {
		if e.Customer == customer {
			out = append(out, clone(e))
		}
	}
	slices.SortFunc(out, func(a, b Endpoint) int {
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	return out, nil
}

func clone(e Endpoint) Endpoint {
	e.Secret = bytes.Clone(e.Secret)
	e.Events = slices.Clone(e.Events)
	return e
}

// Event is something that happened to a customer's data.
type Event struct {
	ID       string          `json:"id"`
	Customer string          `json:"-"`
	Kind     string          `json:"kind"`
	At       time.Time       `json:"at"`
	Data     json.RawMessage `json:"data"`
}

// Config are the settings of a Dispatcher. Zero values get defaults.
type Config struct {
	Workers     int           // default 16
	Queue       int           // default 10,000
	Attempts    int           // per delivery, default 5
	FirstWait   time.Duration // before the second attempt, doubles, default 1s
	Timeout     time.Duration // per attempt, default 10s
	MaxFailures int           // in a row, default 20

	// Client must refuse private addresses. The one from internal/egress
	// does. http.DefaultClient does not.
	Client *http.Client
	Log    *slog.Logger
	Now    func() time.Time
}

func (c Config) withDefaults() Config {
	c.Workers = or(c.Workers, 16)
	c.Queue = or(c.Queue, 10_000)
	c.Attempts = or(c.Attempts, 5)
	c.FirstWait = or(c.FirstWait, time.Second)
	c.Timeout = or(c.Timeout, 10*time.Second)
	c.MaxFailures = or(c.MaxFailures, 20)
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

func or[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

type delivery struct {
	endpoint string
	event    Event
}

// Dispatcher delivers events in the background.
type Dispatcher struct {
	cfg   Config
	store Store
	queue chan delivery
	wg    sync.WaitGroup

	// ctx ends when Close runs out of time.
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.RWMutex // protects closed, and sending to queue
	closed bool
}

// NewDispatcher starts the workers. Call Close to stop them.
func NewDispatcher(store Store, cfg Config) (*Dispatcher, error) {
	cfg = cfg.withDefaults()
	if cfg.Client == nil {
		return nil, errors.New("webhook: Config.Client is missing")
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Dispatcher{
		cfg:    cfg,
		store:  store,
		queue:  make(chan delivery, cfg.Queue),
		ctx:    ctx,
		cancel: cancel,
	}
	for range cfg.Workers {
		d.wg.Go(d.work)
	}
	return d, nil
}

// Publish queues the event for all endpoints that want it. If it returns
// ErrFull, some endpoints may already have been queued. The caller may
// publish again: receivers must ignore an event ID that they already know.
func (d *Dispatcher) Publish(ctx context.Context, ev Event) error {
	endpoints, err := d.store.ByCustomer(ctx, ev.Customer)
	if err != nil {
		return fmt.Errorf("webhook: find endpoints: %w", err)
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return ErrClosed
	}
	for _, e := range endpoints {
		if !e.wants(ev.Kind) {
			continue
		}
		select {
		case d.queue <- delivery{endpoint: e.ID, event: ev}:
		default:
			return ErrFull
		}
	}
	return nil
}

// Close takes no more events, and waits for the queued ones until ctx ends.
func (d *Dispatcher) Close(ctx context.Context) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return ErrClosed
	}
	d.closed = true
	close(d.queue)
	d.mu.Unlock()

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	defer d.cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Dispatcher) work() {
	for dl := range d.queue {
		if d.ctx.Err() != nil {
			return
		}
		d.deliver(dl)
	}
}

// deliver tries to deliver one event and records the result.
func (d *Dispatcher) deliver(dl delivery) {
	log := d.cfg.Log.With("endpoint", dl.endpoint, "event", dl.event.ID)

	e, err := d.store.Get(d.ctx, dl.endpoint)
	if err != nil {
		log.Error("load endpoint", "error", err)
		return
	}
	if e.Disabled {
		return
	}

	err = d.send(e, dl.event)
	if d.ctx.Err() != nil {
		return // we are stopping, that's not the customer's fault
	}
	if err == nil {
		return
	}

	log.Warn("delivery failed", "error", err)
	e.Failures++
	if e.Failures >= d.cfg.MaxFailures {
		e.Disabled = true
		log.Warn("endpoint disabled", "failures", e.Failures)
	}
	if err := d.store.Put(d.ctx, e); err != nil {
		log.Error("save endpoint", "error", err)
	}
}

// send makes up to Attempts attempts, with doubling pauses between them.
func (d *Dispatcher) send(e Endpoint, ev Event) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	now := strconv.FormatInt(d.cfg.Now().Unix(), 10)
	req, err := http.NewRequestWithContext(d.ctx, http.MethodPost, e.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Event-Id", ev.ID)
	req.Header.Set("X-Timestamp", now)
	req.Header.Set("X-Signature", Sign(e.Secret, now, body))

	wait := d.cfg.FirstWait
	for attempt := 1; ; attempt++ {
		err = d.once(req)
		if err == nil || attempt == d.cfg.Attempts {
			return err
		}
		select {
		case <-time.After(wait):
			wait *= 2
		case <-d.ctx.Done():
			return d.ctx.Err()
		}
	}
}

// once makes a single attempt. Every status outside of 2xx is a failure.
func (d *Dispatcher) once(req *http.Request) error {
	ctx, cancel := context.WithTimeout(req.Context(), d.cfg.Timeout)
	defer cancel()
	res, err := d.cfg.Client.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// Read a little, so that the connection can be used again.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}

// Sign returns the signature that receivers compare with X-Signature. It
// covers the timestamp, so that an old request can't be sent again later.
func Sign(secret []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// ValidateURL checks the URL that a customer enters.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("webhook: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("webhook: the URL must begin with https and have no password")
	}
	return nil
}
