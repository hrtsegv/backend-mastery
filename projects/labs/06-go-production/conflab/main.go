// conflab: the three ways configuration breaks a service -- a zero value that
// means something, a secret that reaches a log, and a reload that tears.
//
//	go run ./06-go-production/conflab
//	go run -race ./06-go-production/conflab -reload   # reports the mutate-in-place race
//
// Every number printed is measured in this process; nothing here is asserted.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var reloadOnly = flag.Bool("reload", false, "run only the reload section (use with -race)")

func main() {
	flag.Parse()
	if !*reloadOnly {
		secrets()
		validation()
	}
	reload()
}

// ---------------------------------------------------------------- 1. secrets

const secretValue = "s3cr3t-pa55word"

// Variants of the same secret-bearing type, each defending a different subset
// of the ways a value reaches an output stream.
type plain string

type withString string

func (withString) String() string { return "[REDACTED]" }

type withLogValue string

func (withLogValue) LogValue() slog.Value { return slog.StringValue("[REDACTED]") }

type withJSON string

func (withJSON) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }

type full string

func (full) String() string               { return "[REDACTED]" }
func (full) LogValue() slog.Value         { return slog.StringValue("[REDACTED]") }
func (full) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }

// unexported hides the string in a lower-case field. encoding/json can't see
// it. fmt can: it prints lower-case fields by reflection, and only the String
// method keeps it from doing so here.
type unexported struct{ v string }

func (unexported) String() string   { return "[REDACTED]" }
func (u unexported) Reveal() string { return u.v }

// pointed keeps the string behind a pointer. Where fmt can't call String, it
// prints an address.
type pointed struct{ v *string }

func (pointed) String() string   { return "[REDACTED]" }
func (p pointed) Reveal() string { return *p.v }

func secrets() {
	fmt.Println("=== 1. which printing paths leak a secret ===")
	paths := []string{"fmt %v", "fmt %+v struct", "json.Marshal", "slog json val", "slog json struct", "slog text val", "slog text struct"}
	fmt.Printf("  %-22s", "type")
	for _, p := range paths {
		fmt.Printf(" %-16s", p)
	}
	fmt.Println()

	check := func(name string, v any, inStruct any) {
		outs := []string{
			fmt.Sprintf("%v", v),
			fmt.Sprintf("%+v", inStruct),
			jsonOf(inStruct),
			slogOf(jsonHandler, "password", v),
			slogOf(jsonHandler, "config", inStruct),
			slogOf(textHandler, "password", v),
			slogOf(textHandler, "config", inStruct),
		}
		fmt.Printf("  %-22s", name)
		for _, o := range outs {
			verdict := "redacted"
			if strings.Contains(o, secretValue) {
				verdict = "LEAKED"
			}
			fmt.Printf(" %-16s", verdict)
		}
		fmt.Println()
	}

	check("plain string", plain(secretValue), struct{ Password plain }{plain(secretValue)})
	check("+ String()", withString(secretValue), struct{ Password withString }{withString(secretValue)})
	check("+ LogValue()", withLogValue(secretValue), struct{ Password withLogValue }{withLogValue(secretValue)})
	check("+ MarshalJSON()", withJSON(secretValue), struct{ Password withJSON }{withJSON(secretValue)})
	check("all three", full(secretValue), struct{ Password full }{full(secretValue)})
	check("unexported field", unexported{secretValue}, struct{ Password unexported }{unexported{secretValue}})
	sv := secretValue
	check("behind a pointer", pointed{&sv}, struct{ Password pointed }{pointed{&sv}})

	fmt.Println("  (A method defends only the paths that call it: fmt uses String, encoding/json uses")
	fmt.Println("   MarshalJSON, slog's text handler falls back to fmt and its JSON handler to")
	fmt.Println("   encoding/json, and LogValue is consulted only for a top-level attribute value,")
	fmt.Println("   never for a field inside a struct.)")
	fmt.Println()

	// Two paths that no method defends: %#v doesn't call String, and fmt can't
	// call any method on a value that it found in a lower-case field.
	fmt.Println("  where the methods don't help:")
	fmt.Printf("  %-22s %-16s %-26s %s\n", "type", "fmt %#v", "%+v, lower-case field", "slog text, the same")
	hidden := func(name string, v, inLower any) {
		fmt.Printf("  %-22s", name)
		for i, o := range []string{fmt.Sprintf("%#v", v), fmt.Sprintf("%+v", inLower), slogOf(textHandler, "client", inLower)} {
			verdict := "redacted"
			if strings.Contains(o, secretValue) {
				verdict = "LEAKED"
			}
			fmt.Printf(" %-*s", []int{16, 26, 10}[i], verdict)
		}
		fmt.Println()
	}
	hidden("all three", full(secretValue), struct{ password full }{full(secretValue)})
	hidden("unexported field", unexported{secretValue}, struct{ password unexported }{unexported{secretValue}})
	hidden("behind a pointer", pointed{&sv}, struct{ password pointed }{pointed{&sv}})
	fmt.Println()
}

func jsonOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "marshal error: " + err.Error()
	}
	return string(b)
}

type handlerKind int

const (
	jsonHandler handlerKind = iota
	textHandler
)

func slogOf(kind handlerKind, key string, v any) string {
	var buf strings.Builder
	var h slog.Handler
	if kind == jsonHandler {
		h = slog.NewJSONHandler(&buf, nil)
	} else {
		h = slog.NewTextHandler(&buf, nil)
	}
	slog.New(h).Info("msg", key, v)
	return buf.String()
}

// ------------------------------------------------------------- 2. validation

// Config is the shape that causes an outage on deploy: every field is optional
// looking, and every zero value is a legal number that means something.
type Config struct {
	Addr            string
	MaxConns        int
	RequestTimeout  time.Duration
	ShutdownTimeout time.Duration
	RateLimitPerSec int
}

// Validate is what turns "started with a nonsense value" into "did not start".
// Each rule reports the field, and all failures are reported at once -- a
// service that fails on the first of six bad values takes six deploys to fix.
func (c Config) Validate() error {
	var errs []error
	if c.Addr == "" {
		errs = append(errs, errors.New("addr: required, no sensible default"))
	}
	if c.MaxConns < 1 {
		errs = append(errs, fmt.Errorf("maxConns: must be at least 1, got %d", c.MaxConns))
	}
	if c.RequestTimeout <= 0 {
		errs = append(errs, fmt.Errorf("requestTimeout: must be positive, got %s", c.RequestTimeout))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, fmt.Errorf("shutdownTimeout: must be positive, got %s", c.ShutdownTimeout))
	}
	if c.RateLimitPerSec < 1 {
		errs = append(errs, fmt.Errorf("rateLimitPerSec: must be at least 1, got %d", c.RateLimitPerSec))
	}
	return errors.Join(errs...)
}

// serve is a stand-in for the service: it shows what each zero value does if
// nothing validated it.
func serve(c Config, requests int) (accepted, rejected int, timeout time.Duration) {
	for i := 0; i < requests; i++ {
		if i >= c.RateLimitPerSec || i >= c.MaxConns {
			rejected++
			continue
		}
		accepted++
	}
	return accepted, rejected, c.RequestTimeout
}

func validation() {
	fmt.Println("=== 2. what a zero value does if nothing validates it ===")

	// Exactly one field was misspelled in the deployment manifest, so one
	// field is zero. Everything else is correct.
	partial := Config{Addr: ":8080", RequestTimeout: 2 * time.Second, ShutdownTimeout: 20 * time.Second, RateLimitPerSec: 500}
	accepted, rejected, _ := serve(partial, 1000)
	fmt.Printf("  MaxConns unset (one typo in a manifest key):\n")
	fmt.Printf("    service starts happily, then: %d accepted, %d rejected of 1000\n", accepted, rejected)

	// And the timeout case, which fails the other way: no bound at all.
	noTimeout := Config{Addr: ":8080", MaxConns: 100, ShutdownTimeout: 20 * time.Second, RateLimitPerSec: 500}
	_, _, to := serve(noTimeout, 10)
	fmt.Printf("  RequestTimeout unset: it is %s. http.Client.Timeout reads that as \"no limit\", which is\n", to)
	fmt.Printf("    chapter 1's collapse, and context.WithTimeout as \"already over\": every request fails\n")

	fmt.Printf("  Validate() on the same config reports all of it, at startup:\n")
	for _, line := range strings.Split(Config{}.Validate().Error(), "\n") {
		fmt.Printf("    %s\n", line)
	}
	fmt.Println()
}

// ----------------------------------------------------------------- 3. reload

type liveConfig struct {
	Host string
	Port int
}

// consistent reports whether a snapshot is one that was ever actually
// configured: host "alpha" always goes with port 1, "beta" with 2.
func consistent(host string, port int) bool {
	return (host == "alpha" && port == 1) || (host == "beta" && port == 2)
}

func reload() {
	fmt.Println("=== 3. reloading configuration: mutate in place vs. swap a pointer ===")
	const readers = 8
	const dur = 300 * time.Millisecond

	// --- mutate in place: readers see fields from two different generations.
	{
		cfg := &liveConfig{Host: "alpha", Port: 1}
		var stop atomic.Bool
		var reads, torn atomic.Int64
		var wg sync.WaitGroup

		for i := 0; i < readers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for !stop.Load() {
					h, p := cfg.Host, cfg.Port // two reads, no snapshot
					reads.Add(1)
					if !consistent(h, p) {
						torn.Add(1)
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for gen := 0; !stop.Load(); gen++ {
				if gen%2 == 0 {
					cfg.Host, cfg.Port = "beta", 2
				} else {
					cfg.Host, cfg.Port = "alpha", 1
				}
			}
		}()
		time.Sleep(dur)
		stop.Store(true)
		wg.Wait()
		fmt.Printf("  mutate in place: %d reads, %d of them a mix of two generations (%.2f%%)\n",
			reads.Load(), torn.Load(), 100*float64(torn.Load())/float64(reads.Load()))
	}

	// --- swap a pointer: a reader gets one immutable snapshot, always whole.
	{
		var cfg atomic.Pointer[liveConfig]
		cfg.Store(&liveConfig{Host: "alpha", Port: 1})
		var stop atomic.Bool
		var reads, torn atomic.Int64
		var wg sync.WaitGroup

		for i := 0; i < readers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for !stop.Load() {
					c := cfg.Load() // one load, then read freely
					reads.Add(1)
					if !consistent(c.Host, c.Port) {
						torn.Add(1)
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for gen := 0; !stop.Load(); gen++ {
				if gen%2 == 0 {
					cfg.Store(&liveConfig{Host: "beta", Port: 2})
				} else {
					cfg.Store(&liveConfig{Host: "alpha", Port: 1})
				}
			}
		}()
		time.Sleep(dur)
		stop.Store(true)
		wg.Wait()
		fmt.Printf("  swap a pointer:  %d reads, %d of them a mix of two generations (%.2f%%)\n",
			reads.Load(), torn.Load(), 100*float64(torn.Load())/float64(reads.Load()))
	}

	fmt.Println("  Run this section under -race to see the first version reported as a data race;")
	fmt.Println("  the torn reads above are what it costs when the detector is not watching.")
	_ = io.Discard
}
