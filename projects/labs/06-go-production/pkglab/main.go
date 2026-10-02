// pkglab: what a dependency direction costs, measured.
//
// Two designs of the same service sit side by side: layered/ splits it into a
// domain package, a store, an HTTP layer and a wiring package; tangled/ puts
// the identical rules, SQL and handlers in one package. Both compile, both pass
// vet, both have the same tests for the money arithmetic.
//
// This program measures the difference the compiler can see: how many packages
// each one's dependency set pulls in, whether the domain's test binary links
// net/http and database/sql, how long that test binary takes to build from a
// cold cache, and which packages a change recompiles. It also provokes the two
// errors the toolchain gives you for free -- an import cycle and an internal/
// violation -- in a throwaway module, and prints them verbatim.
//
// Run:
//
//	go run ./06-go-production/pkglab
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const base = "backend-mastery/labs/06-go-production/pkglab"

var designs = map[string][]string{
	"layered": {
		base + "/layered/order",
		base + "/layered/store",
		base + "/layered/web",
		base + "/layered/app",
	},
	"tangled": {
		base + "/tangled/shop",
	},
}

// domain names the package whose business rules are under test in each design.
var domain = map[string]string{
	"layered": base + "/layered/order",
	"tangled": base + "/tangled/shop",
}

func golist(args ...string) []string {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "go list %s: %v\n%s", strings.Join(args, " "), err, out)
		os.Exit(1)
	}
	var pkgs []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			pkgs = append(pkgs, l)
		}
	}
	return pkgs
}

func has(pkgs []string, want string) string {
	if slices.Contains(pkgs, want) {
		return "yes"
	}
	return "no"
}

// coldBuild builds a package's test binary with an empty build cache, so the
// time includes compiling everything the test links.
func coldBuild(pkg string) time.Duration {
	cache, err := os.MkdirTemp("", "pkglab-cache-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(cache)
	out, err := os.MkdirTemp("", "pkglab-bin-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(out)

	cmd := exec.Command("go", "test", "-c", "-o", filepath.Join(out, "x.test"), pkg)
	cmd.Env = append(os.Environ(), "GOCACHE="+cache, "GOFLAGS=")
	start := time.Now()
	if b, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "cold build %s: %v\n%s", pkg, err, b)
		os.Exit(1)
	}
	return time.Since(start)
}

func main() {
	fmt.Println("=== the standard library's own dependency sets (transitive, including runtime internals) ===")
	for _, p := range []string{"errors", "io", "encoding/json", "database/sql", "log/slog", "net/http"} {
		deps := golist("-deps", p)
		fmt.Printf("  %-16s %3d packages\n", p, len(deps))
	}
	fmt.Println("  (errors' 33 are the floor: every Go binary links the runtime. What a package")
	fmt.Println("   adds over that floor is what importing it costs you.)")

	fmt.Println("\n=== each design's packages ===")
	fmt.Printf("  %-10s %-14s %5s  %-9s %-13s\n", "design", "package", "deps", "net/http?", "database/sql?")
	for _, d := range []string{"layered", "tangled"} {
		for _, p := range designs[d] {
			deps := golist("-deps", p)
			fmt.Printf("  %-10s %-14s %5d  %-9s %-13s\n", d, path(p), len(deps),
				has(deps, "net/http"), has(deps, "database/sql"))
		}
	}

	fmt.Println("\n=== what a test of the money arithmetic links ===")
	for _, d := range []string{"layered", "tangled"} {
		deps := golist("-test", "-deps", domain[d])
		fmt.Printf("  %-10s %-14s %3d packages in the test binary; net/http: %-3s database/sql: %-3s\n",
			d, path(domain[d]), len(deps), has(deps, "net/http"), has(deps, "database/sql"))
	}
	fmt.Println("\n  cold build of that test binary (empty GOCACHE, so the time is the compile).")
	fmt.Println("  Three alternating rounds after a discarded warm-up; the minimum is the")
	fmt.Println("  figure to compare, since noise only ever adds time:")
	coldBuild(domain["layered"]) // warm-up: discarded
	samples := map[string][]time.Duration{}
	for round := 0; round < 3; round++ {
		for _, d := range []string{"layered", "tangled"} {
			samples[d] = append(samples[d], coldBuild(domain[d]))
		}
	}
	for _, d := range []string{"layered", "tangled"} {
		ss := samples[d]
		fmt.Printf("  %-10s min %s   (samples:", d, slices.Min(ss).Round(10*time.Millisecond))
		for _, s := range ss {
			fmt.Printf(" %s", s.Round(10*time.Millisecond))
		}
		fmt.Println(")")
	}

	fmt.Println("\n=== blast radius: which packages recompile when one changes ===")
	for _, d := range []string{"layered", "tangled"} {
		pkgs := designs[d]
		deps := map[string][]string{}
		for _, p := range pkgs {
			deps[p] = golist("-deps", p)
		}
		for _, changed := range pkgs {
			var affected []string
			for _, p := range pkgs {
				if p == changed || slices.Contains(deps[p], changed) {
					affected = append(affected, path(p))
				}
			}
			fmt.Printf("  %-10s edit %-14s -> recompile %d of %d: %s\n",
				d, path(changed), len(affected), len(pkgs), strings.Join(affected, " "))
		}
	}

	fmt.Println("\n  The package count is a misleading denominator on its own: a one-package")
	fmt.Println("  design always recompiles \"1 of 1\". What it costs is measured next.")

	fmt.Println("\n=== test invalidation: edit the HTTP handler, see whose tests must re-run ===")
	fmt.Println("    (Go's cache is content-based: an edit that changes no generated code, or")
	fmt.Println("     whose code the linker prunes from the test binary, invalidates nothing.)")
	testInvalidation()

	fmt.Println("\n=== three errors the toolchain gives you for free ===")
	fmt.Println("  import cycle:")
	indent(provoke(cycleModule))
	fmt.Println("  internal/ violation:")
	indent(provoke(internalModule))
	fmt.Println("  the fake you want to inject does not fit the field you declared")
	fmt.Println("  (the tangled design's handler reaches for *sql.DB directly):")
	indent(provoke(untestableModule))
}

func path(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func indent(s string) {
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		fmt.Printf("    %s\n", l)
	}
}

// provoke writes a throwaway module and returns what `go build` says about it.
func provoke(files map[string]string) string {
	dir, err := os.MkdirTemp("", "pkglab-provoke-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			panic(err)
		}
	}
	cmd := exec.Command("go", "vet", "./...") // vet type-checks tests too
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	out, _ := cmd.CombinedOutput()
	if len(out) == 0 {
		return "(it compiled -- the provocation failed)"
	}
	return string(out)
}

// testInvalidation copies both designs into a throwaway module, warms the test
// cache, then changes one line in the HTTP handler and reports which packages'
// tests Go considers still valid. The build cache is keyed by content, so this
// is the real question "what do I have to re-run after touching a handler?"
func testInvalidation() {
	dir, err := os.MkdirTemp("", "pkglab-cache-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	root, err := filepath.Abs("labs/06-go-production/pkglab")
	if err != nil {
		panic(err)
	}
	if _, err := os.Stat(root); err != nil {
		root, _ = filepath.Abs(".") // already inside the lab directory
	}
	const newmod = "pkglabtmp"
	for _, sub := range []string{"layered", "tangled"} {
		copyTree(filepath.Join(root, sub), filepath.Join(dir, sub), base, newmod)
	}
	write(filepath.Join(dir, "go.mod"), "module "+newmod+"\n\ngo 1.26\n")

	cache, err := os.MkdirTemp("", "pkglab-tc-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(cache)
	run := func() string {
		cmd := exec.Command("go", "test", "./...")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOCACHE="+cache)
		out, _ := cmd.CombinedOutput() // a failing test is a result, not an error
		return string(out)
	}
	run() // populate the cache
	if out := run(); !strings.Contains(out, "(cached)") {
		fmt.Println("    (the test cache did not engage; results below are not meaningful)")
	}

	type edit struct {
		label    string
		old, new string
	}
	for _, design := range []struct {
		name, file string
		edits      []edit
	}{
		{"layered", "layered/web/web.go", []edit{
			{"cosmetic (a comment)", "", "\n// one line of comment added.\n"},
			{"behavioural (422 -> 400)", "http.StatusUnprocessableEntity", "http.StatusBadRequest"},
		}},
		{"tangled", "tangled/shop/shop.go", []edit{
			{"cosmetic (a comment)", "", "\n// one line of comment added.\n"},
			{"behavioural (422 -> 400)", "http.StatusUnprocessableEntity", "http.StatusBadRequest"},
		}},
	} {
		path := filepath.Join(dir, design.file)
		original, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		for _, e := range design.edits {
			if e.old == "" {
				write(path, string(original)+e.new)
			} else {
				edited := strings.Replace(string(original), e.old, e.new, 1)
				if edited == string(original) {
					panic("edit did not apply: " + e.old)
				}
				write(path, edited)
			}
			fmt.Printf("    %s, %s edit in %s:\n", design.name, e.label, design.file)
			for _, line := range strings.Split(strings.TrimSpace(run()), "\n") {
				if !strings.HasPrefix(line, "ok") && !strings.HasPrefix(line, "FAIL\t") {
					continue
				}
				state := "RE-RAN"
				if strings.Contains(line, "(cached)") {
					state = "cached"
				}
				f := strings.Fields(line)
				note := ""
				if strings.HasPrefix(line, "FAIL") {
					note = "  <- now failing"
				}
				fmt.Printf("      %-8s %s%s\n", state, f[1], note)
			}
			write(path, string(original)) // restore before the next edit
			run()
		}
	}
}

func write(path, body string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		panic(err)
	}
}

// copyTree copies .go files, rewriting the module path so the copy compiles as
// its own module.
func copyTree(src, dst, oldmod, newmod string) {
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		write(filepath.Join(dst, rel), strings.ReplaceAll(string(b), oldmod, newmod))
		return nil
	})
	if err != nil {
		panic(err)
	}
}

// untestableModule is the test a developer would want to write against the
// tangled design: assert the handler's status code with a fake store and no
// database. The design does not permit it, and the type checker says so.
var untestableModule = map[string]string{
	"go.mod": "module unt\n\ngo 1.26\n",
	"shop/shop.go": `package shop

import (
	"context"
	"database/sql"
	"net/http"
)

type Order struct{ ID string }

type Server struct{ DB *sql.DB }

func (s *Server) Save(ctx context.Context, o *Order) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO orders (id) VALUES ($1)", o.ID)
	return err
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.Save(r.Context(), &Order{ID: r.URL.Query().Get("id")}); err != nil {
		http.Error(w, "store unavailable", http.StatusBadGateway)
	}
}
`,
	"shop/shop_test.go": `package shop

import (
	"context"
	"testing"
)

type fakeStore struct{}

func (fakeStore) ExecContext(context.Context, string, ...any) (any, error) { return nil, nil }

func TestHandler(t *testing.T) {
	s := &Server{DB: fakeStore{}} // the fake is the right shape and the wrong type
	_ = s
}
`,
}

var cycleModule = map[string]string{
	"go.mod":         "module cyc\n\ngo 1.26\n",
	"order/order.go": "package order\n\nimport \"cyc/store\"\n\ntype Order struct{ ID string }\n\nfunc Load(id string) *Order { return store.Load(id) }\n",
	"store/store.go": "package store\n\nimport \"cyc/order\"\n\nfunc Load(id string) *order.Order { return &order.Order{ID: id} }\n",
}

var internalModule = map[string]string{
	"go.mod":                        "module intl\n\ngo 1.26\n",
	"lib/internal/secret/secret.go": "package secret\n\nfunc Key() string { return \"k\" }\n",
	"other/other.go":                "package other\n\nimport \"intl/lib/internal/secret\"\n\nfunc Use() string { return secret.Key() }\n",
}
