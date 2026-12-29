// buildlab: what build flags change about the binary you ship -- its size, its
// reproducibility, whether it is static, and what it can tell you about itself.
//
//	go run ./06-go-production/buildlab
//
// The Docker section is skipped automatically if the daemon is unreachable.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The program under test: small, but it imports net/http so the binary is a
// realistic size rather than a hello-world.
const program = `package main

import (
	"fmt"
	"net/http"
	"runtime/debug"
)

// Version is set at link time with -ldflags "-X main.Version=...".
var Version = "dev"

func main() {
	info, _ := debug.ReadBuildInfo()
	fmt.Println(Version, http.StatusOK, info.GoVersion)
}
`

func main() {
	dir := setup()
	defer os.RemoveAll(dir)

	sizes(dir)
	reproducibility(dir)
	staticOrNot(dir)
	crossCompile(dir)
	buildInfo(dir)
	images(dir)
}

func setup() string {
	dir, err := os.MkdirTemp("", "buildlab-")
	if err != nil {
		panic(err)
	}
	write(filepath.Join(dir, "go.mod"), "module buildlab\n\ngo 1.26\n")
	write(filepath.Join(dir, "main.go"), program)
	return dir
}

func write(path, body string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		panic(err)
	}
}

// build compiles into out with the given extra args and environment, returning
// the binary's size.
func build(dir, out string, env []string, args ...string) int64 {
	full := append([]string{"build", "-o", out}, args...)
	cmd := exec.Command("go", full...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GOFLAGS=", "GOWORK=off"), env...)
	if b, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build %v failed: %v\n%s", args, err, b)
		os.Exit(1)
	}
	fi, err := os.Stat(out)
	if err != nil {
		panic(err)
	}
	return fi.Size()
}

func mib(n int64) string { return fmt.Sprintf("%.2f MiB", float64(n)/(1<<20)) }

func hash(path string) string {
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		panic(err)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// crasher profiles itself, then panics.
const crasher = `package main

import (
	"os"
	"runtime/pprof"
	"time"
)

//go:noinline
func applyDiscount(xs []int) (sum int) {
	for start := time.Now(); time.Since(start) < 300*time.Millisecond; {
		for i := range 1000 {
			sum += i * len(xs)
		}
	}
	return sum / len(xs)
}

func main() {
	f, _ := os.Create(os.Args[1])
	pprof.StartCPUProfile(f)
	applyDiscount([]int{1})
	pprof.StopCPUProfile()
	f.Close()
	applyDiscount(nil)
}
`

// strippedTrace shows what is left of a panic and of a CPU profile in a binary
// without symbol table and DWARF.
func strippedTrace() {
	fmt.Println("=== 1b. a binary built with -s -w panics and is profiled ===")
	dir, err := os.MkdirTemp("", "buildlab-crash-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	write(filepath.Join(dir, "go.mod"), "module crasher\n\ngo 1.26\n")
	write(filepath.Join(dir, "main.go"), crasher)
	bin, prof := filepath.Join(dir, "crasher"), filepath.Join(dir, "cpu.prof")
	build(dir, bin, nil, "-trimpath", "-ldflags", "-s -w")

	out, _ := exec.Command(bin, prof).CombinedOutput()
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fmt.Println("  " + l)
	}
	top, _ := exec.Command("go", "tool", "pprof", "-top", "-nodecount=3", prof).CombinedOutput()
	fmt.Println("  go tool pprof -top:")
	show := false
	for _, l := range strings.Split(strings.TrimSpace(string(top)), "\n") {
		if show = show || strings.Contains(l, "flat%"); show {
			fmt.Println("  " + l)
		}
	}
	nm, _ := exec.Command("go", "tool", "nm", bin).CombinedOutput()
	first, _, _ := strings.Cut(strings.TrimSpace(string(nm)), "\n")
	fmt.Println("  go tool nm:", strings.ReplaceAll(first, bin, "crasher"))
}

// ------------------------------------------------------------------ 1. size

func sizes(dir string) {
	fmt.Println("=== 1. what each flag costs or saves in binary size ===")
	base := filepath.Join(dir, "out")
	type row struct {
		name string
		args []string
	}
	rows := []row{
		{"default", nil},
		{`-ldflags "-s -w"`, []string{"-ldflags", "-s -w"}},
		{"-trimpath", []string{"-trimpath"}},
		{`-trimpath -ldflags "-s -w"`, []string{"-trimpath", "-ldflags", "-s -w"}},
		{"-buildvcs=false", []string{"-buildvcs=false"}},
	}
	var first int64
	for i, r := range rows {
		out := fmt.Sprintf("%s-%d", base, i)
		n := build(dir, out, nil, r.args...)
		if i == 0 {
			first = n
		}
		fmt.Printf("  %-30s %12s  %+5.1f%%\n", r.name, mib(n), 100*(float64(n)-float64(first))/float64(first))
	}
	fmt.Println("  -s -w drop the symbol table and DWARF debug info. A debugger, perf and")
	fmt.Println("  go tool nm need them. Panics and pprof don't: the runtime has its own table of")
	fmt.Println("  functions and lines, and it stays in the binary. Section 1b proves it.")
	fmt.Println()
	strippedTrace()
	fmt.Println()
}

// --------------------------------------------------------- 2. reproducibility

func reproducibility(dir string) {
	fmt.Println("=== 2. is the same source the same binary? ===")

	a := filepath.Join(dir, "repro-a")
	b := filepath.Join(dir, "repro-b")
	build(dir, a, nil, "-trimpath")
	build(dir, b, nil, "-trimpath")
	fmt.Printf("  two builds, same directory, -trimpath:        %s vs %s  -> %s\n",
		hash(a), hash(b), same(hash(a) == hash(b)))

	// The same source in a different directory, which is what a different
	// machine or CI workspace looks like.
	other, err := os.MkdirTemp("", "buildlab-elsewhere-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(other)
	write(filepath.Join(other, "go.mod"), "module buildlab\n\ngo 1.26\n")
	write(filepath.Join(other, "main.go"), program)

	c := filepath.Join(dir, "repro-c")
	build(other, c, nil, "-trimpath")
	fmt.Printf("  same source, different directory, -trimpath:   %s vs %s  -> %s\n",
		hash(a), hash(c), same(hash(a) == hash(c)))

	d := filepath.Join(dir, "repro-d")
	e := filepath.Join(dir, "repro-e")
	build(dir, d, nil)
	build(other, e, nil)
	fmt.Printf("  same source, different directory, no trimpath: %s vs %s  -> %s\n",
		hash(d), hash(e), same(hash(d) == hash(e)))

	// A version stamp changes the binary, which is the point of stamping.
	f1 := filepath.Join(dir, "repro-f")
	g := filepath.Join(dir, "repro-g")
	build(dir, f1, nil, "-trimpath", "-ldflags", "-X main.Version=1.0.0")
	build(dir, g, nil, "-trimpath", "-ldflags", "-X main.Version=1.0.1")
	fmt.Printf("  -X main.Version differing:                     %s vs %s  -> %s\n",
		hash(f1), hash(g), same(hash(f1) == hash(g)))

	fmt.Println("  -trimpath removes the absolute build directory from the binary, which is the")
	fmt.Println("  usual reason two machines produce different bytes from one commit. A")
	fmt.Println("  reproducible build needs: the same source, the same toolchain version, the")
	fmt.Println("  same flags, -trimpath, and no timestamp baked in.")
	fmt.Println()
}

func same(ok bool) string {
	if ok {
		return "identical"
	}
	return "DIFFERENT"
}

// ------------------------------------------------------------- 3. static?

func staticOrNot(dir string) {
	fmt.Println("=== 3. static or dynamic, and what decides it ===")
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"CGO_ENABLED=0", []string{"CGO_ENABLED=0"}},
		{"CGO_ENABLED=1 (default here)", []string{"CGO_ENABLED=1"}},
	} {
		out := filepath.Join(dir, "static-"+strings.ReplaceAll(tc.name, " ", "_"))
		n := build(dir, out, tc.env, "-trimpath")
		kind := fileType(out)
		fmt.Printf("  %-30s %12s  %s\n", tc.name, mib(n), kind)
	}
	fmt.Println("  Importing net or os/user makes a build cgo on Linux when a C compiler is")
	fmt.Println("  present (Module 05, chapter 7 bisected this). A dynamically linked binary needs")
	fmt.Println("  a matching libc in the image, which is what breaks a scratch container.")
	fmt.Println()
}

func fileType(path string) string {
	out, err := exec.Command("file", "-b", path).Output()
	if err != nil {
		return "(file(1) unavailable)"
	}
	s := strings.TrimSpace(string(out))
	for _, k := range []string{"statically linked", "dynamically linked"} {
		if strings.Contains(s, k) {
			return k
		}
	}
	return s
}

// -------------------------------------------------------- 4. cross-compiling

func crossCompile(dir string) {
	fmt.Println("=== 4. cross-compiling is a pair of environment variables ===")
	for _, t := range []struct{ goos, goarch string }{
		{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}, {"windows", "amd64"},
	} {
		out := filepath.Join(dir, "x-"+t.goos+"-"+t.goarch)
		n := build(dir, out, []string{"GOOS=" + t.goos, "GOARCH=" + t.goarch, "CGO_ENABLED=0"}, "-trimpath", "-ldflags", "-s -w")
		fmt.Printf("  GOOS=%-8s GOARCH=%-6s %12s\n", t.goos, t.goarch, mib(n))
	}
	fmt.Println("  No toolchain to install, because the Go toolchain carries every target. This")
	fmt.Println("  stops being true the moment cgo is involved, which is the strongest practical")
	fmt.Println("  argument for CGO_ENABLED=0 in a service.")
	fmt.Println()
}

// ------------------------------------------------------------ 5. build info

func buildInfo(dir string) {
	fmt.Println("=== 5. the binary describes itself ===")
	out := filepath.Join(dir, "info")
	build(dir, out, nil, "-trimpath", "-ldflags", "-X main.Version=1.4.2")

	cmd := exec.Command("go", "version", "-m", out)
	b, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Printf("  go version -m failed: %v\n", err)
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		fmt.Printf("    %s\n", strings.TrimSpace(line))
	}
	fmt.Println("  Every dependency version, every build flag and the toolchain are embedded, so")
	fmt.Println("  `go version -m` on a running artifact answers chapter 13's question -- what is")
	fmt.Println("  actually deployed -- without trusting a build log. govulncheck -mode=binary")
	fmt.Println("  reads the same data.")
	fmt.Println()
}

// ---------------------------------------------------------------- 6. images

func images(dir string) {
	fmt.Println("=== 6. base image choice, measured ===")
	if err := exec.Command("docker", "info").Run(); err != nil {
		fmt.Println("  docker is not reachable; skipping. Start it and re-run for image sizes.")
		return
	}

	out := filepath.Join(dir, "app")
	build(dir, out, []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}, "-trimpath", "-ldflags", "-s -w")

	for _, base := range []string{"scratch", "alpine:3.21", "debian:bookworm-slim"} {
		tag := "buildlab-" + strings.NewReplacer(":", "-", ".", "-").Replace(base)
		df := "FROM " + base + "\nCOPY app /app\nENTRYPOINT [\"/app\"]\n"
		write(filepath.Join(dir, "Dockerfile."+tag), df)

		cmd := exec.Command("docker", "build", "-q", "-f", "Dockerfile."+tag, "-t", tag, ".")
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			fmt.Printf("  %-22s build failed: %s\n", base, strings.TrimSpace(string(b)))
			continue
		}
		sz, err := exec.Command("docker", "image", "inspect", tag, "--format", "{{.Size}}").Output()
		if err != nil {
			fmt.Printf("  %-22s inspect failed\n", base)
			continue
		}
		fmt.Printf("  %-22s %s\n", base, strings.TrimSpace(string(sz)))
		exec.Command("docker", "image", "rm", "-f", tag).Run()
	}
	fmt.Println("  Sizes are bytes. A statically linked Go binary needs nothing from the base")
	fmt.Println("  image, so scratch is the whole binary and nothing else -- no shell, no package")
	fmt.Println("  manager, and no CVEs from either. The cost is that there is also no shell when")
	fmt.Println("  you need to debug, and no CA certificates unless you copy them in.")
}
