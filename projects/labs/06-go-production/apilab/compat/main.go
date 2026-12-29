// compat: which changes to a published API break a caller, decided by the
// compiler rather than by opinion.
//
// A throwaway module holds a library and a consumer. Each case applies one
// change to the library and reports whether the consumer still builds, and --
// for the changes that do still build -- whether it still behaves the same.
// The last case is the interesting one: a change that the compiler and the
// tests accept. What go vet says about the consumer is printed at the end.
//
// Run:
//
//	go run ./06-go-production/apilab/compat
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const libBase = `package lib

import "fmt"

// Config is deliberately the shape a real one has: two string fields next to
// each other, which is what makes the last case in this table possible.
type Config struct {
	Host string
	Name string
	Port int
}

type Store interface {
	Get(key string) string
}

type Conn struct{ cfg Config }

func Connect(c Config) *Conn { return &Conn{cfg: c} }

func (c *Conn) Describe() string {
	return fmt.Sprintf("host=%s name=%s port=%d", c.cfg.Host, c.cfg.Name, c.cfg.Port)
}
`

const consumer = `package main

import (
	"fmt"

	"compatx/lib"
)

// myStore implements the library's interface from outside it.
type myStore struct{}

func (myStore) Get(key string) string { return "value:" + key }

func main() {
	// An unkeyed composite literal: legal, common in older code, and the thing
	// that makes adding or reordering a field a breaking change.
	cfg := lib.Config{"localhost", "orders", 8080}
	conn := lib.Connect(cfg)

	var s lib.Store = myStore{}
	// Reading a field by name: what makes a rename visible to a caller, and
	// what an unkeyed literal on its own would hide.
	fmt.Println(conn.Describe(), s.Get("k"), "name="+cfg.Name)
}
`

type change struct {
	name     string
	apply    func(string) string
	expected string // "breaks" or "compiles"
}

func replace(old, new string) func(string) string {
	return func(s string) string {
		out := strings.Replace(s, old, new, 1)
		if out == s {
			panic("change did not apply: " + old)
		}
		return out
	}
}

var changes = []change{
	{"baseline, no change", func(s string) string { return s }, "compiles"},
	{"add a field to an exported struct", replace("\tPort int\n", "\tPort int\n\tTLS  bool\n"), "breaks"},
	{"add a method to an exported interface", replace("\tGet(key string) string\n", "\tGet(key string) string\n\tSet(key, val string)\n"), "breaks"},
	{"add a parameter to an exported func", replace("func Connect(c Config) *Conn { return &Conn{cfg: c} }", "func Connect(c Config, retries int) *Conn { return &Conn{cfg: c} }"), "breaks"},
	{"add a variadic parameter to an exported func", replace("func Connect(c Config) *Conn { return &Conn{cfg: c} }", "func Connect(c Config, opts ...string) *Conn { return &Conn{cfg: c} }"), "compiles"},
	{"add a method to an exported concrete type", replace("func (c *Conn) Describe()", "func (c *Conn) Close() error { return nil }\n\nfunc (c *Conn) Describe()"), "compiles"},
	{"add a new exported function", replace("func Connect(", "func MustConnect(c Config) *Conn { return Connect(c) }\n\nfunc Connect("), "compiles"},
	{"return an interface instead of a concrete type", replace("func Connect(c Config) *Conn { return &Conn{cfg: c} }", "type Describer interface{ Describe() string }\n\nfunc Connect(c Config) Describer { return &Conn{cfg: c} }"), "compiles"},
	{"rename an exported field (library kept consistent)", func(s string) string {
		s = replace("\tName string\n", "\tService string\n")(s)
		return replace("c.cfg.Name", "c.cfg.Service")(s)
	}, "breaks"},
	{"swap two same-typed exported fields", replace("\tHost string\n\tName string\n", "\tName string\n\tHost string\n"), "compiles"},
}

func main() {
	dir, err := os.MkdirTemp("", "compat-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	write(filepath.Join(dir, "go.mod"), "module compatx\n\ngo 1.26\n")
	write(filepath.Join(dir, "consumer", "main.go"), consumer)

	fmt.Printf("%-46s %-9s %s\n", "change to the library", "consumer", "what the caller sees")
	fmt.Println(strings.Repeat("-", 110))

	var baselineOut string
	for _, c := range changes {
		write(filepath.Join(dir, "lib", "lib.go"), c.apply(libBase))

		build := exec.Command("go", "build", "./...")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		buildOut, buildErr := build.CombinedOutput()

		status, detail := "compiles", ""
		if buildErr != nil {
			status = "BREAKS"
			detail = firstError(string(buildOut))
		} else {
			run := exec.Command("go", "run", "./consumer")
			run.Dir = dir
			run.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
			runOut, _ := run.CombinedOutput()
			got := strings.TrimSpace(string(runOut))
			if baselineOut == "" {
				baselineOut = got
				detail = got
			} else if got != baselineOut {
				status = "compiles"
				detail = "SILENT CHANGE: " + got
			} else {
				detail = "same behaviour"
			}
		}
		mark := " "
		if (status == "BREAKS") != (c.expected == "breaks") {
			mark = "?" // the table's expectation did not hold; investigate
		}
		fmt.Printf("%s%-45s %-9s %s\n", mark, c.name, status, detail)
	}

	// go vet looks at the consumer's code and not at the change, so its answer
	// is the same before and after the swap.
	fmt.Println()
	for _, c := range []change{changes[0], changes[len(changes)-1]} {
		write(filepath.Join(dir, "lib", "lib.go"), c.apply(libBase))
		vet := exec.Command("go", "vet", "./consumer")
		vet.Dir = dir
		vet.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		out, _ := vet.CombinedOutput()
		fmt.Printf("go vet, %s:\n  %s\n", c.name, firstError(string(out)))
	}
}

func firstError(out string) string {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		return l
	}
	return "(no message)"
}

func write(path, body string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		panic(err)
	}
}
