// Command parselab gives the same bytes to several programs and compares what they have read.
//
//	go run ./19-security/parselab    # 10 s; Node and Python take part if they're installed
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const nodeServer = `
const s = require('http').createServer((q, a) => {
  let n = 0; q.on('data', d => n += d.length); q.on('end', () => a.end('<' + q.url + ' ' + n + '>')) })
s.listen(0, '127.0.0.1', () => console.log(s.address().port))`

const pythonServer = `
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def do_POST(self):
        n = len(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        b = ("<%s %d>" % (self.path, n)).encode()
        self.send_response(200); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    do_GET = do_POST
    def log_message(self, *a): pass
s = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
print(s.server_address[1], flush=True); s.serve_forever()`

type reader struct{ name, addr string }

func servers(dir string) (list []reader, stop func()) {
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "<%s %d>", r.RequestURI, len(b))
	}))
	list = append(list, reader{"Go", g.Listener.Addr().String()})
	var running []*exec.Cmd
	for _, s := range []struct{ name, command, file, code string }{
		{"Node", "node", "s.js", nodeServer}, {"Python", "python3", "s.py", pythonServer},
	} {
		f := filepath.Join(dir, s.file)
		os.WriteFile(f, []byte(s.code), 0o600)
		c := exec.Command(s.command, f)
		out, _ := c.StdoutPipe()
		if err := c.Start(); err != nil {
			continue
		}
		running = append(running, c)
		port, _ := bufio.NewReader(out).ReadString('\n')
		list = append(list, reader{s.name, "127.0.0.1:" + strings.TrimSpace(port)})
	}
	return list, func() {
		g.CloseClientConnections()
		g.Close()
		for _, c := range running {
			c.Process.Kill()
			c.Wait()
		}
	}
}

// send returns the requests that the server has seen, and the status if it has refused one.
func send(addr, raw string) string {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return "?"
	}
	defer c.Close()
	io.WriteString(c, raw)
	c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	b, _ := io.ReadAll(c)
	var out []string
	for s := string(b); ; {
		_, after, ok := strings.Cut(s, "HTTP/1.1 ")
		if !ok {
			break
		}
		status := after[:3]
		s = after
		body, _, _ := strings.Cut(after, "HTTP/1.1 ")
		if _, seen, ok := strings.Cut(body, "<"); ok && status == "200" {
			seen, _, _ = strings.Cut(seen, " ")
			out = append(out, seen)
		} else {
			out = append(out, status)
		}
	}
	if len(out) == 0 {
		return "no answer"
	}
	return strings.Join(out, " ")
}

const hidden = "GET /admin HTTP/1.1\r\nHost: shop\r\n\r\n"

func framing(list []reader) {
	fmt.Print("1. One message to /a. Its body contains the text of a second request, to /admin.\n   Which requests does each server see?\n\n")
	n := len("0\r\n\r\n" + hidden)
	post := func(headers, body string) string {
		return "POST /a HTTP/1.1\r\nHost: shop\r\n" + headers + "\r\n" + body
	}
	cases := []struct{ name, raw string }{
		{"Content-Length", post(fmt.Sprintf("Content-Length: %d\r\n", len(hidden)), hidden)},
		{"chunked", post("Transfer-Encoding: chunked\r\n", "0\r\n\r\n"+hidden)},
		{"both", post(fmt.Sprintf("Content-Length: %d\r\nTransfer-Encoding: chunked\r\n", n), "0\r\n\r\n"+hidden)},
		{"Content-Length twice, 0 and all", post(fmt.Sprintf("Content-Length: 0\r\nContent-Length: %d\r\n", len(hidden)), hidden)},
		{"Content-Length with a plus sign", post(fmt.Sprintf("Content-Length: +%d\r\n", len(hidden)), hidden)},
		{"length, and \"xchunked\"", post(fmt.Sprintf("Content-Length: %d\r\nTransfer-Encoding: xchunked\r\n", n), "0\r\n\r\n"+hidden)},
		{"length, and \"chunked\" before the colon a space", post(fmt.Sprintf("Content-Length: %d\r\nTransfer-Encoding : chunked\r\n", n), "0\r\n\r\n"+hidden)},
		{"length, and \"chunked\" after a bare line feed", post(fmt.Sprintf("Content-Length: %d\r\nX: y\nTransfer-Encoding: chunked\r\n", n), "0\r\n\r\n"+hidden)},
	}
	fmt.Printf("  %-50s", "")
	for _, s := range list {
		fmt.Printf("%-14s", s.name)
	}
	fmt.Println()
	for _, c := range cases {
		fmt.Printf("  %-50s", c.name)
		for _, s := range list {
			fmt.Printf("%-14s", send(s.addr, c.raw))
		}
		fmt.Println()
	}
}

func documents(dir string) {
	fmt.Print("\n2. One JSON document, several readers: role and amount\n\n")
	v2 := filepath.Join(dir, "v2")
	build := exec.Command("go", "build", "-o", v2, "./19-security/parselab/v2")
	build.Env = append(os.Environ(), "GOEXPERIMENT=jsonv2")
	build.Run()
	run := func(name string, arg ...string) string {
		b, err := exec.Command(name, arg...).Output()
		if err != nil {
			return "error"
		}
		return strings.TrimSpace(string(b))
	}
	readers := []struct {
		name string
		f    func(s string) string
	}{
		{"Go", func(s string) string {
			var m struct {
				Role   string `json:"role"`
				Amount int64  `json:"amount"`
			}
			if json.Unmarshal([]byte(s), &m) != nil {
				return "error"
			}
			return fmt.Sprintf("%s %d", m.Role, m.Amount)
		}},
		{"Go, Decoder", func(s string) string {
			var m struct {
				Role   string `json:"role"`
				Amount int64  `json:"amount"`
			}
			if json.NewDecoder(strings.NewReader(s)).Decode(&m) != nil {
				return "error"
			}
			return fmt.Sprintf("%s %d", m.Role, m.Amount)
		}},
		{"Go, json/v2", func(s string) string { return run(v2, s) }},
		{"Node", func(s string) string {
			return run("node", "-e", "const m = JSON.parse(process.argv[1]); console.log(m.role ?? '', m.amount ?? 0)", s)
		}},
		{"Python", func(s string) string {
			return run("python3", "-c", "import json, sys; m = json.loads(sys.argv[1]); print(m.get('role', ''), m.get('amount', 0))", s)
		}},
	}
	fmt.Printf("  %-44s", "")
	for _, r := range readers {
		fmt.Printf("%-25s", r.name)
	}
	fmt.Println()
	for _, d := range []string{
		`{"role":"user","amount":1}`,
		`{"role":"user","role":"admin"}`,
		`{"role":"user","ROLE":"admin"}`,
		`{"role":"user","amount":9007199254740993}`,
		`{"role":"user","amount":1.0}`,
		`{"role":"user"}{"role":"admin"}`,
	} {
		fmt.Printf("  %-44s", d)
		for _, r := range readers {
			fmt.Printf("%-25s", r.f(d))
		}
		fmt.Println()
	}
}

func paths() {
	fmt.Print("\n3. In front: \"no /admin from outside\". Behind it: a service that looks at the path itself.\n   Which paths reach the admin page?\n\n")
	type front struct {
		name string
		stop func(raw string, u *url.URL) bool
	}
	fronts := []front{
		{"raw text", func(raw string, _ *url.URL) bool { return strings.HasPrefix(raw, "/admin") }},
		{"decoded", func(_ string, u *url.URL) bool { return strings.HasPrefix(u.Path, "/admin") }},
		{"decoded, cleaned", func(_ string, u *url.URL) bool { return strings.HasPrefix(path.Clean(u.Path), "/admin") }},
		{"also small letters", func(_ string, u *url.URL) bool {
			return strings.HasPrefix(strings.ToLower(path.Clean(u.Path)), "/admin")
		}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/{rest...}", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "admin") })
	backs := []struct {
		name string
		f    func(raw string) bool
	}{
		{"Go's ServeMux", func(raw string) bool {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", raw, nil))
			return w.Body.String() == "admin"
		}},
		{"decodes, cleans, any case", func(raw string) bool { // like many frameworks and file systems
			p, err := url.PathUnescape(raw)
			return err == nil && strings.HasPrefix(strings.ToLower(path.Clean(p)), "/admin/")
		}},
	}
	fmt.Printf("  %-26s", "")
	for _, b := range backs {
		fmt.Printf("%-76s", b.name)
	}
	fmt.Printf("\n  %-26s", "")
	for range backs {
		for _, f := range fronts {
			fmt.Printf("%-19s", f.name)
		}
	}
	fmt.Println()
	for _, raw := range []string{"/admin/users", "/%61dmin/users", "//admin/users", "/shop/../admin/users", "/shop/%2e%2e/admin/users", "/shop/..%2fadmin/users", "/ADMIN/users"} {
		fmt.Printf("  %-26s", raw)
		u, err := url.ParseRequestURI(raw)
		if err != nil {
			fmt.Println(err)
			continue
		}
		for _, b := range backs {
			for _, f := range fronts {
				s := "·"
				if !f.stop(raw, u) && b.f(raw) {
					s = "IN"
				}
				fmt.Printf("%-19s", s)
			}
		}
		fmt.Println()
	}
}

func forwarded() {
	fmt.Print("\n4. X-Forwarded-For. The client is 198.51.100.7, behind it are two proxies of ours (10.0.0.1, 10.0.0.2)\n\n")
	first := func(h []string) string { return h[0] }
	right := func(h []string) string { // from the right, as long as it's one of ours
		for i := len(h) - 1; i >= 0; i-- {
			if !strings.HasPrefix(h[i], "10.0.0.") {
				return h[i]
			}
		}
		return "?"
	}
	for _, c := range []struct{ name, sent string }{
		{"the client sends nothing", ""},
		{"the client sends \"127.0.0.1\"", "127.0.0.1"},
		{"the client sends \"127.0.0.1, 10.0.0.9\"", "127.0.0.1, 10.0.0.9"},
	} {
		h := strings.Trim(c.sent+", 198.51.100.7, 10.0.0.1", ", ")
		l := strings.Split(h, ", ")
		fmt.Printf("  %-44s%-48s first: %-16s from the right: %s\n", c.name, h, first(l), right(l))
	}
}

func main() {
	dir, _ := os.MkdirTemp("", "parselab")
	defer os.RemoveAll(dir)
	list, stop := servers(dir)
	defer stop()
	framing(list)
	documents(dir)
	paths()
	forwarded()
}
