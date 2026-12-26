//go:build linux

// Command copylab sends the same file in five ways and measures CPU and memory of the server.
// Then it asks when compressing an answer makes it arrive sooner, and what small answers and
// high levels are good for.
//
//	go run ./16-performance/copylab      # about 40 s, no server needed
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"

	"backend-mastery/labs/16-performance/internal/load"
)

const fileSize = 32 << 20

func serve(file string) {
	open := func() *os.File {
		f, err := os.Open(file)
		if err != nil {
			log.Fatal(err)
		}
		return f
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/readall", func(w http.ResponseWriter, r *http.Request) {
		b, _ := os.ReadFile(file)
		w.Write(b)
	})
	mux.HandleFunc("/copy", func(w http.ResponseWriter, r *http.Request) {
		f := open()
		defer f.Close()
		w.Header().Set("Content-Length", fmt.Sprint(fileSize))
		io.Copy(w, f)
	})
	mux.HandleFunc("/wrapped", func(w http.ResponseWriter, r *http.Request) {
		f := open()
		defer f.Close()
		w.Header().Set("Content-Length", fmt.Sprint(fileSize))
		io.Copy(&logged{ResponseWriter: w}, f)
	})
	mux.HandleFunc("/repaired", func(w http.ResponseWriter, r *http.Request) {
		f := open()
		defer f.Close()
		w.Header().Set("Content-Length", fmt.Sprint(fileSize))
		io.Copy(&loggedReaderFrom{logged{ResponseWriter: w}}, f)
	})
	mux.HandleFunc("/cpu", func(w http.ResponseWriter, r *http.Request) {
		var u syscall.Rusage
		syscall.Getrusage(syscall.RUSAGE_SELF, &u)
		fmt.Fprint(w, time.Duration(u.Utime.Nano()).Seconds(), " ", time.Duration(u.Stime.Nano()).Seconds(), " ", u.Maxrss>>10)
	})
	go func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			log.Fatal(err)
		}
		mux.HandleFunc("/tls", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "https://"+l.Addr().String()) })
		log.Fatal((&http.Server{Handler: mux, TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate()}}, TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}}).ServeTLS(l, "", ""))
	}()
	time.Sleep(100 * time.Millisecond)
	load.Serve(mux)
}

// logged is the usual wrapper of a middleware that wants to know the status and the size.
type logged struct {
	http.ResponseWriter
	status, bytes int
}

func (l *logged) WriteHeader(s int) { l.status = s; l.ResponseWriter.WriteHeader(s) }
func (l *logged) Write(b []byte) (int, error) {
	n, err := l.ResponseWriter.Write(b)
	l.bytes += n
	return n, err
}

// loggedReaderFrom passes on the ability to take a file directly.
type loggedReaderFrom struct{ logged }

func (l *loggedReaderFrom) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(l.ResponseWriter, r)
	l.bytes += int(n)
	return n, err
}

func certificate() tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func files() {
	dir, err := os.MkdirTemp("", "copylab")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "video")
	if err := os.WriteFile(file, bytes.Repeat([]byte("0123456789abcdef"), fileSize/16), 0o600); err != nil {
		log.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 16, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, WriteBufferSize: 1 << 16, ReadBufferSize: 1 << 18}}
	fmt.Printf("1. A file of %d MB, 16 clients at the same time, 160 downloads\n", fileSize>>20)
	fmt.Printf("   %-40s %14s %14s %16s\n", "", "CPU per GB", "of it kernel", "peak memory")
	for _, v := range []struct{ name, path string }{
		{"os.ReadFile, then Write", "/readall"},
		{"io.Copy(w, file)", "/copy"},
		{"the same, w wrapped by a middleware", "/wrapped"},
		{"the wrapper has ReadFrom", "/repaired"},
		{"io.Copy(w, file), over TLS", "tls"},
	} {
		s := load.Start(8, "-serve", file)
		state := func() (user, sys, rss float64) {
			resp, err := http.Get(s.URL + "/cpu")
			if err != nil {
				log.Fatal(err)
			}
			defer resp.Body.Close()
			fmt.Fscan(resp.Body, &user, &sys, &rss)
			return
		}
		url := s.URL + v.path
		if v.path == "tls" {
			resp, err := http.Get(s.URL + "/tls")
			if err != nil {
				log.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			url = string(b) + "/copy"
		}
		u0, s0, _ := state()
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				buf := make([]byte, 256<<10)
				for range 10 {
					resp, err := client.Get(url)
					if err != nil {
						log.Fatal(err)
					}
					n, err := io.CopyBuffer(struct{ io.Writer }{io.Discard}, resp.Body, buf)
					if err != nil || n != fileSize {
						log.Fatalf("%s: %d bytes, %v", v.name, n, err)
					}
					resp.Body.Close()
				}
			})
		}
		wg.Wait()
		u1, s1, rss := state()
		gb := 160 * fileSize / float64(1<<30)
		fmt.Printf("   %-40s %11.0f ms %11.0f ms %13.0f MB\n", v.name, 1000*(u1-u0+s1-s0)/gb, 1000*(s1-s0)/gb, rss)
		s.Stop()
	}
}

// ---------------------------------------------------------------- compression

type row struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Email   string   `json:"email"`
	City    string   `json:"city"`
	Amount  float64  `json:"amount"`
	Created string   `json:"created"`
	Tags    []string `json:"tags"`
}

func answer(rows int) []byte {
	r := mrand.New(mrand.NewPCG(1, 2))
	first, last := strings.Fields("Ana Ben Chloe David Elif Farid Grace Hugo Ines Jonas Kaya Lina Marco Nora Omar Petra"), strings.Fields("Abadi Berger Costa Dubois Eriksen Fischer Garcia Haddad Ivanov Jansen Khoury Lopez Meyer Novak")
	city, tag := strings.Fields("Berlin Paris Beirut Madrid Oslo Vienna Lisbon Prague"), strings.Fields("new vip web app gift returned")
	out := make([]row, rows)
	for i := range out {
		f, l := first[r.IntN(len(first))], last[r.IntN(len(last))]
		out[i] = row{fmt.Sprintf("%016x", r.Uint64()), f + " " + l, strings.ToLower(f+"."+l) + fmt.Sprint(r.IntN(1000)) + "@example.com", city[r.IntN(len(city))],
			float64(r.IntN(100_000)) / 100, time.Unix(1.79e9+int64(r.IntN(1e7)), 0).UTC().Format(time.RFC3339), []string{tag[r.IntN(len(tag))], tag[r.IntN(len(tag))]}}
	}
	b, _ := json.Marshal(out)
	return b
}

type codec struct {
	name   string
	pack   func([]byte) []byte
	unpack func([]byte) []byte
}

func gz(level int) codec {
	w, _ := gzip.NewWriterLevel(io.Discard, level)
	var out bytes.Buffer
	r := new(gzip.Reader)
	return codec{fmt.Sprintf("gzip %d", level), func(b []byte) []byte {
		out.Reset()
		w.Reset(&out)
		w.Write(b)
		w.Close()
		return out.Bytes()
	}, func(b []byte) []byte {
		r.Reset(bytes.NewReader(b))
		x, _ := io.ReadAll(r)
		return x
	}}
}

func zs(name string, level zstd.EncoderLevel) codec {
	e, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(1))
	d, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
	var out []byte
	return codec{name, func(b []byte) []byte { out = e.EncodeAll(b, out[:0]); return out }, func(b []byte) []byte { x, _ := d.DecodeAll(b, nil); return x }}
}

func timed(f func()) time.Duration {
	best := time.Hour
	for end := time.Now().Add(250 * time.Millisecond); time.Now().Before(end); {
		began := time.Now()
		f()
		best = min(best, time.Since(began))
	}
	return best
}

func compression() {
	body := answer(1200)
	codecs := []codec{{"nothing", func(b []byte) []byte { return b }, func(b []byte) []byte { return b }}, gz(1), gz(6), gz(9), zs("zstd fastest", zstd.SpeedFastest), zs("zstd default", zstd.SpeedDefault), zs("zstd best", zstd.SpeedBestCompression)}
	speeds := []struct {
		name string
		bits float64
	}{{"5 Mbit/s", 5e6}, {"50 Mbit/s", 50e6}, {"1 Gbit/s", 1e9}, {"10 Gbit/s", 10e9}}
	fmt.Printf("\n2. An answer of %d KB of JSON. Time to compress, send and decompress, by the speed of the connection\n", len(body)>>10)
	fmt.Printf("   %-14s %9s %10s %10s |", "", "size", "compress", "unpack")
	for _, s := range speeds {
		fmt.Printf(" %11s", s.name)
	}
	fmt.Println(" | pays off below")
	for i, c := range codecs {
		packed := bytes.Clone(c.pack(body))
		if !bytes.Equal(c.unpack(packed), body) {
			log.Fatal(c.name, ": not the same after unpacking")
		}
		in, out := timed(func() { c.pack(body) }), timed(func() { c.unpack(packed) })
		if i == 0 {
			in, out = 0, 0
		}
		fmt.Printf("   %-14s %6.0f KB %7.2f ms %7.2f ms |", c.name, float64(len(packed))/1024, load.Ms(in), load.Ms(out))
		for _, s := range speeds {
			fmt.Printf(" %8.1f ms", load.Ms(in+out)+1000*8*float64(len(packed))/s.bits)
		}
		if i > 0 {
			fmt.Printf(" | %8.0f Mbit/s", 8*float64(len(body)-len(packed))/(in+out).Seconds()/1e6)
		}
		fmt.Println()
	}
	fmt.Println("\n3. Small answers, gzip 6")
	for _, n := range []int{1, 2, 5, 20, 100} {
		b := answer(n)
		c := gz(6)
		p := len(c.pack(b))
		fmt.Printf("   %6d bytes → %5d (%3.0f%%), %4.0f µs; and with a new gzip.Writer each time: %4.0f µs\n", len(b), p, 100*float64(p)/float64(len(b)), 1000*load.Ms(timed(func() { c.pack(b) })), 1000*load.Ms(timed(func() { gz(6).pack(b) })))
	}
}

func main() {
	file := flag.String("serve", "", "internal")
	flag.Parse()
	load.CheckPower()
	if *file != "" {
		serve(*file)
		return
	}
	files()
	compression()
}
