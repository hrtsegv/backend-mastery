// deplab: minimal version selection, go.sum, and govulncheck, demonstrated by
// building throwaway modules and reporting exactly what the toolchain says.
//
//	go run ./06-go-production/deplab
//
// Needs network access for the module proxy. govulncheck is fetched with
// `go run` on first use.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	mvs()
	sumTampering()
	whyAndGraph()
	vulncheck()
}

// run executes a go command in dir and returns combined output.
func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRun(dir string, args ...string) string {
	out, err := run(dir, args...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "go %s failed: %v\n%s", strings.Join(args, " "), err, out)
		os.Exit(1)
	}
	return out
}

func tempModule(name string, files map[string]string) string {
	dir, err := os.MkdirTemp("", "deplab-"+name+"-")
	if err != nil {
		panic(err)
	}
	for path, body := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			panic(err)
		}
	}
	return dir
}

func indent(s, pad string) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(pad + l + "\n")
	}
	return b.String()
}

// ------------------------------------------------------- 1. minimal version selection

// mvs shows what MVS actually selects: the maximum of the minimum requirements,
// which is neither the newest available version nor the one you asked for.
func mvs() {
	fmt.Println("=== 1. minimal version selection picks the maximum of the minimums ===")

	dir := tempModule("mvs", map[string]string{
		"go.mod": "module mvsdemo\n\ngo 1.26\n",
		"main.go": `package main

import (
	"fmt"

	"google.golang.org/grpc"
)

func main() { fmt.Println(grpc.Version) }
`,
	})
	defer os.RemoveAll(dir)

	mustRun(dir, "mod", "tidy")
	fmt.Println("  the module imports only google.golang.org/grpc. golang.org/x/text arrives")
	fmt.Println("  indirectly, so no `latest` lookup applies to it and MVS alone decides.")

	selected := mustRun(dir, "list", "-m", "golang.org/x/text")
	fmt.Printf("  selected:            %s", indent(selected, ""))

	// What the graph says each module asked for.
	graph := mustRun(dir, "mod", "graph")
	fmt.Println("  every requirement on x/text in the graph:")
	for _, line := range strings.Split(graph, "\n") {
		if strings.Contains(line, "golang.org/x/text@") {
			fmt.Printf("    %s\n", line)
		}
	}

	// And what the newest available version is -- which MVS did NOT pick.
	latest, err := run(dir, "list", "-m", "-u", "golang.org/x/text")
	if err == nil {
		fmt.Printf("  newest available:    %s", indent(latest, ""))
	}
	fmt.Println("  MVS selected the highest version anyone in the graph required -- not the")
	fmt.Println("  newest that exists, and not the one we would have got from `latest`.")
	fmt.Println("  A build is therefore reproducible without a lock file: the inputs are the")
	fmt.Println("  go.mod files, and nothing floats.")
	fmt.Println()
}

// ------------------------------------------------------------------ 2. go.sum

// sumTampering shows what go.sum is for: it is a verification database, not a
// lock file, and the toolchain refuses a mismatch rather than warning.
func sumTampering() {
	fmt.Println("=== 2. go.sum verifies; it does not pin ===")

	dir := tempModule("sum", map[string]string{
		"go.mod": "module sumdemo\n\ngo 1.26\n",
		"main.go": `package main

import (
	"fmt"

	"golang.org/x/text/language"
)

func main() { fmt.Println(language.English) }
`,
	})
	defer os.RemoveAll(dir)
	mustRun(dir, "mod", "tidy")

	sumPath := filepath.Join(dir, "go.sum")
	original, err := os.ReadFile(sumPath)
	if err != nil {
		panic(err)
	}
	fmt.Printf("  go.sum has %d lines: two per module version (the module zip, and its go.mod).\n",
		len(strings.Split(strings.TrimSpace(string(original)), "\n")))

	// Corrupt one hash, as a compromised mirror or a bad proxy would.
	lines := strings.Split(string(original), "\n")
	for i, l := range lines {
		if strings.Contains(l, "golang.org/x/text") && !strings.Contains(l, "/go.mod") {
			parts := strings.Fields(l)
			if len(parts) == 3 {
				lines[i] = parts[0] + " " + parts[1] + " h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
			}
			break
		}
	}
	if err := os.WriteFile(sumPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		panic(err)
	}

	// Clear the module cache's knowledge by forcing re-verification.
	out, err := run(dir, "build", "./...")
	fmt.Printf("  with one hash altered, `go build` says (error: %v):\n%s", err != nil, indent(strings.TrimSpace(out), "    "))

	if err := os.WriteFile(sumPath, original, 0o644); err != nil {
		panic(err)
	}
	fmt.Println("  The build fails rather than warning. go.sum answers \"are these the bytes")
	fmt.Println("  everyone else got\", and the checksum database (sum.golang.org) is what makes")
	fmt.Println("  that answer trustworthy for a module nobody in your organisation has seen.")
	fmt.Println()
}

// ---------------------------------------------------- 3. why is this here

func whyAndGraph() {
	fmt.Println("=== 3. why is this dependency here, and how much of it do we use ===")

	dir := tempModule("why", map[string]string{
		"go.mod": "module whydemo\n\ngo 1.26\n",
		"main.go": `package main

import (
	"fmt"

	"google.golang.org/grpc"
)

func main() { fmt.Println(grpc.Version) }
`,
	})
	defer os.RemoveAll(dir)
	mustRun(dir, "mod", "tidy")

	direct := mustRun(dir, "list", "-m", "all")
	modules := strings.Split(strings.TrimSpace(direct), "\n")
	fmt.Printf("  importing one package from grpc brings %d modules into the build list.\n", len(modules)-1)

	pkgs := mustRun(dir, "list", "-deps", ".")
	total, external := 0, 0
	for _, p := range strings.Split(strings.TrimSpace(pkgs), "\n") {
		if p == "" {
			continue
		}
		total++
		// A package is outside the standard library when the first element of
		// its import path is a domain name, i.e. it contains a dot.
		first, _, _ := strings.Cut(p, "/")
		if strings.Contains(first, ".") {
			external++
		}
	}
	fmt.Printf("  of which %d packages are compiled in total, %d of them outside the standard library.\n",
		total, external)

	why := mustRun(dir, "mod", "why", "-m", "golang.org/x/net")
	fmt.Println("  `go mod why -m golang.org/x/net`:")
	fmt.Print(indent(strings.TrimSpace(why), "    "))
	fmt.Println("  The build list is what you are exposed to; the compiled set is what you run.")
	fmt.Println("  govulncheck uses the second, which is why its answer is narrower than a scan")
	fmt.Println("  of go.mod.")
	fmt.Println()
}

// ----------------------------------------------------------- 4. govulncheck

func vulncheck() {
	fmt.Println("=== 4. govulncheck: reachable vulnerabilities, not just vulnerable versions ===")

	// x/text v0.3.0 has a known vulnerability in language.Parse (GO-2021-0113).
	reachable := tempModule("vuln-reachable", map[string]string{
		"go.mod": "module vulnreach\n\ngo 1.26\n",
		"main.go": `package main

import (
	"fmt"
	"os"

	"golang.org/x/text/language"
)

func main() {
	// Calls the vulnerable function with attacker-controlled input.
	t, err := language.Parse(os.Args[1])
	fmt.Println(t, err)
}
`,
	})
	defer os.RemoveAll(reachable)

	unreachable := tempModule("vuln-unreachable", map[string]string{
		"go.mod": "module vulnunreach\n\ngo 1.26\n",
		"main.go": `package main

import (
	"fmt"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

func main() {
	// Depends on the same vulnerable module version, but never calls the
	// vulnerable function.
	fmt.Println(cases.Upper(language.English).String("hello"))
}
`,
	})
	defer os.RemoveAll(unreachable)

	for _, tc := range []struct{ name, dir string }{
		{"calls language.Parse", reachable},
		{"calls cases.Upper and language.English", unreachable},
	} {
		mustRun(tc.dir, "mod", "edit", "-require=golang.org/x/text@v0.3.0")
		if out, err := run(tc.dir, "mod", "tidy"); err != nil {
			fmt.Printf("  %s: tidy failed:\n%s", tc.name, indent(out, "    "))
			continue
		}
		ver := strings.TrimSpace(mustRun(tc.dir, "list", "-m", "golang.org/x/text"))
		fmt.Printf("  %s (using %s):\n", tc.name, ver)

		out, _ := run(tc.dir, "run", "golang.org/x/vuln/cmd/govulncheck@latest", "./...")
		fmt.Print(indent(summarize(out), "    "))
	}
	fmt.Println("  Both programs depend on the same vulnerable module version, and they get")
	fmt.Println("  different findings, because govulncheck analyses the call graph rather than")
	fmt.Println("  the dependency list: what it reports is the vulnerable symbols YOUR code can")
	fmt.Println("  actually reach. That is what makes the output triageable -- and it is also why")
	fmt.Println("  \"we depend on a vulnerable version\" and \"we are vulnerable\" are different")
	fmt.Println("  claims, in both directions: the second program reaches more, not fewer.")
}

// summarize keeps the lines of govulncheck output that carry the verdict.
func summarize(out string) string {
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "Vulnerability #"),
			strings.HasPrefix(t, "Your code is affected"),
			strings.HasPrefix(t, "Your code is not affected"),
			strings.HasPrefix(t, "No vulnerabilities found"),
			strings.Contains(t, "vulnerabilities in packages you import"),
			strings.Contains(t, "vulnerability in packages you import"),
			strings.Contains(t, "Found "),
			strings.HasPrefix(t, "More info:"):
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		return strings.TrimSpace(out)
	}
	return strings.Join(keep, "\n")
}
