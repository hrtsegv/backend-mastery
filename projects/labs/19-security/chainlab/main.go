// Command chainlab builds a small module with a foreign library and finds out when the
// library's code runs, and who notices that it was exchanged.
//
//	go run ./19-security/chainlab    # 20 s, needs git; npm takes part if it's installed
//
// The "foreign" library is written by this program and only creates an empty file. Nothing
// is downloaded.
package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func write(path, text string) {
	must(os.MkdirAll(filepath.Dir(path), 0o755))
	must(os.WriteFile(path, []byte(text), 0o644))
}

const module, version = "left.example/pad", "v1.0.0"

// library is what the foreign module contains. Each kind of code leaves its own mark.
func library(note string) map[string]string {
	return map[string]string{
		"go.mod": "module " + module + "\n\ngo 1.26\n",
		"pad.go": `package pad

import "os"

//go:generate touch ` + "$MARKS/generate" + `

func init() { os.WriteFile(os.Getenv("MARKS")+"/init", nil, 0o600) }

// Pad ` + note + `
func Pad(s string) string { return " " + s }
`,
		"pad_test.go": `package pad

import ("os"; "testing")

func TestPad(t *testing.T) { os.WriteFile(os.Getenv("MARKS")+"/its-test", nil, 0o600) }
`,
	}
}

// publish puts the library into a proxy that's only a folder.
func publish(proxy, note string) {
	dir := filepath.Join(proxy, module, "@v")
	files := library(note)
	write(filepath.Join(dir, "list"), version+"\n")
	write(filepath.Join(dir, version+".info"), `{"Version":"`+version+`"}`)
	write(filepath.Join(dir, version+".mod"), files["go.mod"])
	f, err := os.Create(filepath.Join(dir, version+".zip"))
	must(err)
	z := zip.NewWriter(f)
	for _, name := range []string{"go.mod", "pad.go", "pad_test.go"} {
		w, err := z.Create(module + "@" + version + "/" + name)
		must(err)
		fmt.Fprint(w, files[name])
	}
	must(z.Close())
	must(f.Close())
}

type shell struct {
	dir string
	env []string
}

var goBinary string // of the toolchain that has built this program

func (s shell) run(command string) (string, error) {
	f := strings.Fields(command)
	if f[0] == "go" {
		f[0] = goBinary
	}
	c := exec.Command(f[0], f[1:]...)
	c.Dir, c.Env = s.dir, s.env
	out, err := c.CombinedOutput()
	return string(out), err
}

func main() {
	tmp, err := os.MkdirTemp("", "chainlab")
	must(err)
	defer func() {
		exec.Command("chmod", "-R", "u+w", tmp).Run() // the module cache is read-only
		os.RemoveAll(tmp)
	}()
	marks, proxy := filepath.Join(tmp, "marks"), filepath.Join(tmp, "proxy")
	publish(proxy, "adds a blank.")
	out, err := exec.Command("go", "env", "GOCACHE", "GOROOT").Output()
	must(err)
	cache, root, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	// The local proxy has no toolchains, so exactly the one that's running now is used.
	goBinary = filepath.Join(root, "bin", "go")
	env := append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"), "GOTOOLCHAIN=local", "MARKS="+marks, "GOPROXY=file://"+proxy, "GONOSUMDB=left.example", "GOFLAGS=-mod=mod",
		"GOWORK=off", "GOMODCACHE="+filepath.Join(tmp, "mod"), "GOCACHE="+cache)
	app := shell{filepath.Join(tmp, "app"), env}
	write(app.dir+"/go.mod", "module app\n\ngo 1.26\n")
	write(app.dir+"/main.go", "package main\n\nimport \"left.example/pad\"\n\nfunc main() { println(pad.Pad(\"x\")) }\n")
	write(app.dir+"/main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestMine(t *testing.T) {}\n")

	fmt.Println("1. A module uses a foreign library. Which command runs the library's code?")
	fmt.Println()
	try := func(s shell, command string) {
		os.RemoveAll(marks)
		must(os.MkdirAll(marks, 0o755))
		out, err := s.run(command)
		note := ""
		if err != nil {
			note = "  (error: " + strings.TrimSpace(out) + ")"
		}
		list, _ := os.ReadDir(marks)
		var ran []string
		for _, e := range list {
			ran = append(ran, e.Name())
		}
		if len(ran) == 0 {
			ran = []string{"-"}
		}
		fmt.Printf("  %-44s%s%s\n", command, strings.Join(ran, ", "), note)
	}
	for _, c := range []string{"go get " + module + "@" + version, "go mod download", "go vet ./...", "go build ./...", "go generate ./...",
		"go test ./...", "go test " + module, "go run ."} {
		try(app, c)
	}
	if _, err := exec.LookPath("npm"); err == nil {
		js := shell{filepath.Join(tmp, "js"), append(env, "npm_config_cache="+filepath.Join(tmp, "npm"), "npm_config_update_notifier=false")}
		write(filepath.Join(tmp, "left", "package.json"), `{"name":"left","version":"1.0.0","scripts":{"postinstall":"touch $MARKS/postinstall"}}`)
		write(js.dir+"/package.json", `{"name":"app","version":"1.0.0"}`)
		_, err := shell{filepath.Join(tmp, "left"), js.env}.run("npm pack --pack-destination " + tmp)
		must(err)
		try(js, "npm install --offline ../left-1.0.0.tgz")
		os.RemoveAll(js.dir + "/node_modules")
		try(js, "npm ci --offline --ignore-scripts")
	}

	fmt.Println("\n2. Version 1.0.0 is exchanged after the fact. Who notices?")
	fmt.Println()
	publish(proxy, "adds a blank, and something else.")
	app.run("go clean -modcache") // the one in the temporary folder
	s, err := app.run("go build ./...")
	fmt.Printf("  %-48s%s\n", "Go, with the go.sum from before", verdict(s, err, "SECURITY ERROR"))
	os.Remove(app.dir + "/go.sum")
	s, err = app.run("go build ./...")
	fmt.Printf("  %-48s%s\n", "Go, without go.sum and checksum database", verdict(s, err, "SECURITY ERROR"))

	git := shell{filepath.Join(tmp, "action"), append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")}
	write(git.dir+"/run.sh", "echo good\n")
	step := func(c string) string {
		out, err := git.run(c)
		if err != nil {
			must(fmt.Errorf("%s: %s", c, out))
		}
		return strings.TrimSpace(out)
	}
	step("git init -q")
	step("git add .")
	step("git commit -q -m good")
	step("git tag v1")
	sha := step("git rev-parse HEAD")
	write(git.dir+"/run.sh", "echo evil\n")
	step("git commit -q -a -m evil")
	step("git tag -f v1")
	for _, ref := range []struct{ name, ref string }{{"a CI step by tag (uses: action@v1)", "v1"}, {"a CI step by commit (uses: action@" + sha[:7] + "...)", sha}} {
		s := "still gets the old code"
		if step("git show "+ref.ref+":run.sh") == "echo evil" {
			s = "nobody: runs the new code"
		}
		fmt.Printf("  %-48s%s\n", ref.name, s)
	}

	reach()
}

func verdict(out string, err error, want string) string {
	switch {
	case err != nil && strings.Contains(out, want):
		return "stops: checksum mismatch"
	case err != nil:
		return "error: " + strings.TrimSpace(out)
	}
	return "nobody: builds the new code"
}

type pkg struct {
	ImportPath string
	Standard   bool
	Imports    []string
	CgoFiles   []string
	Module     *struct{ Path string }
}

// reach counts what the libraries of real programs could do.
func reach() {
	fmt.Println("\n3. What may the libraries of our programs do? (packages that aren't part of Go itself)")
	fmt.Printf("\n  %-34s%10s%10s%12s%12s%12s%12s\n", "", "modules", "packages", "net, http", "os/exec", "os", "unsafe")
	for _, target := range []string{"./19-security/tokenlab", "./19-security/rlslab", "./..."} {
		out, err := exec.Command("go", "list", "-deps", "-json=ImportPath,Standard,Imports,CgoFiles,Module", target).Output()
		must(err)
		d := json.NewDecoder(strings.NewReader(string(out)))
		modules, n := map[string]bool{}, map[string]int{}
		for d.More() {
			var p pkg
			must(d.Decode(&p))
			if p.Standard || p.Module == nil || strings.HasPrefix(p.ImportPath, "backend-mastery/") {
				continue
			}
			modules[p.Module.Path] = true
			n["all"]++
			for name, list := range map[string][]string{"net": {"net", "net/http"}, "exec": {"os/exec"}, "os": {"os"}, "unsafe": {"unsafe"}} {
				if slices.ContainsFunc(p.Imports, func(i string) bool { return slices.Contains(list, i) }) {
					n[name]++
				}
			}
		}
		if target == "./..." {
			target = "all labs together"
		}
		fmt.Printf("  %-34s%10d%10d%12d%12d%12d%12d\n", target, len(modules), n["all"], n["net"], n["exec"], n["os"], n["unsafe"])
	}
}
