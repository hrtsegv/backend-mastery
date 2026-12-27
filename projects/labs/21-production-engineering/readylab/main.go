// Readylab reviews a service from the outside. The author of the example has answered sixteen
// questions with "yes", and believes it. The review doesn't ask. It starts the program, breaks
// something, and looks.
//
//	go run ./21-production-engineering/readylab                  the example, and its repaired form
//	go run ./21-production-engineering/readylab -each            which questions find which flaw?
//	go run ./21-production-engineering/readylab -target my.json  your own service
//	go run ./21-production-engineering/readylab -print           the description of the example
package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type check struct {
	flaw, question, answer string
	run                    func(target) (ok bool, seen string)
}

var checks = []check{
	{"early", "Does it say when it's ready?", "yes, /readyz", func(t target) (bool, string) {
		p := newProxy(t.Store)
		p.slow(500 * time.Millisecond)
		r := &review{target: t, store: p}
		start := time.Now()
		r.run()
		defer r.stop()
		if !within(5*time.Second, func() bool { return r.get(r.Ready) == 200 }) {
			return false, "never ready"
		}
		code := r.read(r.Known)
		return code == 200, fmt.Sprintf("ready after %.1f s, a flag then: %s", time.Since(start).Seconds(), status(code))
	}},
	{"once", "Does it start while the store is away?", "yes, it tries again", func(t target) (bool, string) {
		p := newProxy(t.Store)
		p.set(refuse)
		r := &review{target: t, store: p}
		r.run()
		defer r.stop()
		time.Sleep(time.Second)
		p.set(pass)
		start := time.Now()
		if !r.waitReady() {
			return false, "the store is back for 5 s, no flags"
		}
		return true, fmt.Sprintf("flags %.1f s after the store is back", time.Since(start).Seconds())
	}},
	{"ready", "What if the store is gone?", "readiness notices it", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.set(refuse)
		time.Sleep(300 * time.Millisecond)
		live, ready, read := r.get(r.Live), r.get(r.Ready), r.read(r.Known)
		return live == 200 && ready == 200 && read == 200,
			fmt.Sprintf("reads: %s, live: %s, ready: %s", status(read), status(live), status(ready))
	}},
	{"silent", "Is there a timeout for the store?", "yes, 1 second", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.set(silent)
		start := time.Now()
		code := r.write("a", strings.NewReader(r.Body), 5*time.Second)
		return code >= 500, fmt.Sprintf("a silent store: %s after %.1f s", status(code), time.Since(start).Seconds())
	}},
	{"conns", "Is the number of connections limited?", "yes, 10", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.slow(200 * time.Millisecond)
		r.writes(300, 5*time.Second)
		n := r.store.most.Load()
		return n <= 20, fmt.Sprintf("300 writes at once: %d connections", n)
	}},
	{"slowly", "Are there timeouts for clients?", "yes, two", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		c, err := net.Dial("tcp", strings.TrimPrefix(r.url, "http://"))
		if err != nil {
			return false, err.Error()
		}
		defer c.Close()
		fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\n", r.Ready) // and never the empty line
		start := time.Now()
		c.SetReadDeadline(start.Add(6 * time.Second))
		_, err = io.ReadAll(c)
		return err == nil, fmt.Sprintf("half a header: %s after %.0f s",
			map[bool]string{true: "closed", false: "still open"}[err == nil], time.Since(start).Seconds())
	}},
	{"body", "Is the body limited?", "yes, 1 MB", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		// A reader without a length: the client sends it in chunks, and announces no size.
		big := io.MultiReader(strings.NewReader(`{"key":"`), io.LimitReader(letters{}, 64<<20))
		code := r.write("a", big, 5*time.Second)
		mem := r.memory()
		return mem < 60, fmt.Sprintf("64 MB in chunks: %s, %d MB of memory", status(code), mem)
	}},
	{"typo", "Are settings checked at the start?", "yes, with a warning", func(t target) (bool, string) {
		r := t.start(t.Number + "=1O48576")
		defer r.stop()
		if within(2*time.Second, r.dead) {
			return r.cmd.ProcessState.ExitCode() != 0,
				fmt.Sprintf("%s=1O48576: ends with code %d", t.Number, r.cmd.ProcessState.ExitCode())
		}
		return false, t.Number + "=1O48576: runs"
	}},
	{"secret", "Are secrets kept out of the log?", "yes, we never log them", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.write("a", strings.NewReader(`{"key":`), time.Second)
		r.store.set(refuse)
		r.writes(5, 2*time.Second)
		time.Sleep(200 * time.Millisecond)
		n := strings.Count(r.out.String()+r.text(r.Metrics)+r.text(r.Version), r.Secret)
		return n == 0, fmt.Sprintf("5 failed writes: found %d times", n)
	}},
	{"uncounted", "Is every request counted?", "yes, by route and code", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.set(refuse)
		before := r.sum(`\S+\{.*code="5.*\}`)
		r.writes(50, 2*time.Second)
		n := r.sum(`\S+\{.*code="5.*\}`) - before
		return n >= 50, fmt.Sprintf("50 failed writes: %.0f counted", n)
	}},
	{"labels", "Do the metrics stay small?", "yes, one row per route", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		before := r.series()
		for i := range 2000 {
			r.read(fmt.Sprintf("flag%d", i))
		}
		n := r.series() - before
		return n < 50, fmt.Sprintf("2,000 keys: %d new series", n)
	}},
	{"leak", "Does it clean up after itself?", "yes, load-tested for 10 min", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		before := r.sum("go_goroutines")
		r.store.slow(300 * time.Millisecond)
		for range 10 {
			r.writes(20, 100*time.Millisecond) // clients who leave before the answer
		}
		time.Sleep(2 * time.Second)
		n := r.sum("go_goroutines") - before
		return n < 50, fmt.Sprintf("200 clients leave early: %+.0f goroutines", n)
	}},
	{"ack", "Is a write saved before the answer?", "yes, it's sent at once", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.slow(200 * time.Millisecond)
		r.store.mode.Store(silent) // The store takes its time, and the answer shouldn't come.
		acked := make(chan int)
		go func() { acked <- r.writes(20, 3*time.Second) }()
		time.Sleep(400 * time.Millisecond)
		r.cmd.Process.Kill()
		<-r.ended
		n := <-acked
		return n == 0, fmt.Sprintf("the store has confirmed 0, the service %d", n)
	}},
	{"stop", "Does it stop in an orderly way?", "yes, on SIGTERM", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		r.store.slow(500 * time.Millisecond)
		ok := make(chan int)
		go func() { ok <- r.writes(10, 5*time.Second) }()
		time.Sleep(200 * time.Millisecond)
		r.term()
		n := <-ok
		return n == 10, fmt.Sprintf("10 writes on their way: %d answered", n)
	}},
	{"panic", "Are panics caught?", "yes, by the server", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		r.waitReady()
		for i, body := range []string{"", "[]", `""`, "{", "0", strings.Repeat("[", 20000), "null"} {
			r.write("a", strings.NewReader(body), time.Second)
			if within(100*time.Millisecond, r.dead) {
				return false, fmt.Sprintf("the body %q ends the program", []string{"", "[]", `""`, "{", "0", "[[[", "null"}[i])
			}
		}
		return true, "7 strange bodies: still running"
	}},
	{"version", "Can you see which version runs?", "yes, /version", func(t target) (bool, string) {
		r := t.start()
		defer r.stop()
		says := strings.TrimSpace(r.text(r.Version))
		ids := []string{}
		if path, err := exec.LookPath(t.Cmd[0]); err == nil {
			b, _ := os.ReadFile(path)
			ids = append(ids, fmt.Sprintf("%x", sha256.Sum256(b)))
			if info, err := buildinfo.ReadFile(path); err == nil {
				for _, s := range info.Settings {
					if s.Key == "vcs.revision" {
						ids = append(ids, s.Value)
					}
				}
			}
		}
		for _, id := range ids {
			if strings.Contains(says, id[:12]) {
				return true, "it says " + cut(says) + ", as the file does"
			}
		}
		return false, fmt.Sprintf("it says %q", cut(says))
	}},
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "serve" {
		serve()
		return
	}
	each := flag.Bool("each", false, "all questions for each flaw")
	file := flag.String("target", "", "a JSON file that describes your service")
	show := flag.Bool("print", false, "print the description of the example")
	flag.Parse()
	start := time.Now()
	switch {
	case *file != "":
		b, err := os.ReadFile(*file)
		var t target
		if err == nil {
			err = json.Unmarshal(b, &t)
		}
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		good := 0
		for _, c := range checks { // one after the other, so that nothing disturbs the times
			r := c.review(t)
			fmt.Printf("%-40s %s\n", c.question, r)
			if r.ok {
				good++
			}
		}
		fmt.Printf("\nshown: %d of %d\n", good, len(checks))
	case *show:
		b, _ := json.MarshalIndent(example("127.0.0.1:1234", ""), "", "  ")
		fmt.Println(string(b))
	case *each:
		var jobs []job
		for _, f := range checks {
			for _, c := range checks {
				jobs = append(jobs, job{c, f.flaw})
			}
		}
		res := runAll(8, jobs)
		fmt.Printf("%-12s %s\n", "Flaw", "found by the question")
		for i, f := range checks {
			var red []string
			for j, c := range checks {
				if !res[i*len(checks)+j].ok {
					red = append(red, c.question)
				}
			}
			fmt.Printf("%-12s %s\n", f.flaw, strings.Join(red, " + "))
		}
	default:
		var jobs []job
		var all []string
		for _, c := range checks {
			all = append(all, c.flaw)
		}
		for _, c := range checks {
			jobs = append(jobs, job{c, c.flaw}, job{c, ""}, job{c, strings.Join(all, " ")})
		}
		res := runAll(6, jobs)
		var shown [3]int
		for i, c := range checks {
			for j := range shown {
				if res[3*i+j].ok {
					shown[j]++
				}
			}
			fmt.Printf("%s  %q\n    %s\n    %s  (repaired)\n", c.question, c.answer, res[3*i], res[3*i+1])
		}
		fmt.Printf("\nThe author said yes %d times. The program could show it %d times, the repaired one %d times\n",
			len(checks), shown[0], shown[1])
		fmt.Printf("All flaws in one program: %d of %d are found. These are hidden by others:\n",
			len(checks)-shown[2], len(checks))
		for i, c := range checks {
			if r := res[3*i+2]; r.ok {
				fmt.Printf("    %-40s %s\n", c.question, r)
			}
		}
	}
	fmt.Printf("\n%.0f s\n", time.Since(start).Seconds())
}

type result struct {
	ok   bool
	seen string
}

func (r result) String() string { return map[bool]string{true: "ok  ", false: "NO  "}[r.ok] + r.seen }

func (c check) review(t target) result {
	ok, seen := c.run(t)
	return result{ok, seen}
}

type job struct {
	check
	flaws string
}

// runAll answers one question for each job, n at a time. Each has a program and a store of its own.
func runAll(n int, jobs []job) []result {
	res := make([]result, len(jobs))
	slots := make(chan struct{}, n)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			store := httptest.NewServer(newStore())
			defer store.Close()
			res[i] = j.review(example(store.Listener.Addr().String(), j.flaws))
		})
	}
	wg.Wait()
	return res
}

func example(store, flaws string) target {
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return target{
		Cmd: []string{self, "serve"}, Store: store,
		Env: map[string]string{"ADDR": "{addr}", "STORE": "{store}", "STORE_KEY": "s3cr3t-7f3a",
			"MAX_BODY": "1048576", "FLAWS": flaws},
		Read: "/flags/{key}", Write: "/flags/{key}", Method: "PUT", Body: `{"on":true}`, Known: "checkout",
		Live: "/healthz", Ready: "/readyz", Metrics: "/metrics", Version: "/version",
		Number: "MAX_BODY", Secret: "s3cr3t-7f3a",
	}
}

// newStore is the database of the example: a map behind HTTP.
func newStore() http.Handler {
	var mu sync.Mutex
	all := map[string]json.RawMessage{"/checkout": json.RawMessage(`{"key":"checkout","on":true}`)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PUT" {
			b, _ := io.ReadAll(r.Body)
			all[r.URL.Path] = b
			return
		}
		byKey := map[string]json.RawMessage{}
		for k, v := range all {
			byKey[k[1:]] = v
		}
		json.NewEncoder(w).Encode(byKey)
	})
}

// memory is the most that the process has used, in MB.
func (r *review) memory() (mb int) {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", r.cmd.Process.Pid))
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, "VmHWM:") {
			fmt.Sscanf(line, "VmHWM: %d kB", &mb)
		}
	}
	return mb / 1024
}

type letters struct{}

func (letters) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func status(code int) string {
	if code == 0 {
		return "no answer"
	}
	return fmt.Sprint(code)
}

func cut(s string) string {
	if len(s) > 19 {
		return s[:19] + "…"
	}
	return s
}
