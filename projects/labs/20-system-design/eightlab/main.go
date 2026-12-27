//go:build linux

// Command eightlab publishes the results of an exam at 8:00. It encrypts 800,000 of them the evening
// before, measures what one request for the key costs if it needs a new encrypted connection, and then
// plays the first half hour with impatient people. It belongs to the checkpoint: solve that first.
//
//	go run ./20-system-design/eightlab    # 12 s, Linux
package main

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	serve := flag.Bool("serve", false, "internal: this process is the server")
	flag.Parse()
	if *serve {
		server()
		return
	}
	evening()
	perSecond := morning()
	halfHour(perSecond)
}

// ---- 1. the evening before

type result struct {
	Name   string         `json:"name"`
	School string         `json:"school"`
	Points map[string]int `json:"points"`
	Text   string         `json:"text"`
}

// name and key come from the code on the paper that each pupil got weeks ago. The key also needs a
// second half that nobody has before 8:00.
func name(code string) string { return fmt.Sprintf("%x", mac([]byte(code), []byte("file"))[:16]) }

func key(code string, ofTheDay []byte) []byte { return mac([]byte(code), ofTheDay) }

func mac(k, text []byte) []byte {
	h := hmac.New(sha256.New, k)
	h.Write(text)
	return h.Sum(nil)
}

func box(k []byte) cipher.AEAD {
	b, err := aes.NewCipher(k)
	check(err)
	g, err := cipher.NewGCM(b)
	check(err)
	return g
}

func evening() {
	const pupils = 800_000
	ofTheDay := make([]byte, 32)
	rand.Read(ofTheDay)
	begin := time.Now()
	var size atomic.Int64
	var wg sync.WaitGroup
	var one struct{ code, file string }
	for w := range runtime.NumCPU() {
		wg.Go(func() {
			for i := w; i < pupils; i += runtime.NumCPU() {
				random := make([]byte, 10)
				rand.Read(random)
				code := base32.StdEncoding.EncodeToString(random) // 16 characters
				b, err := json.Marshal(result{fmt.Sprintf("Pupil %d", i), "School 12", map[string]int{"maths": i % 16, "biology": i % 13, "history": i % 11}, strings.Repeat("Remarks. ", 100)})
				check(err)
				g := box(key(code, ofTheDay))
				nonce := make([]byte, g.NonceSize()) // each key is used once, so this may stay zero
				file := g.Seal(nil, nonce, b, []byte(name(code)))
				size.Add(int64(len(file)))
				if i == 0 {
					one.code, one.file = code, string(file)
				}
			}
		})
	}
	wg.Wait()
	fmt.Printf("1. %s results are encrypted in %.1f s, %d MB. At a steady pace from 6:30 to 8:00, that's %.0f files per second.\n", group(pupils), time.Since(begin).Seconds(), size.Load()/1e6, pupils/5400.0)
	open := func(k []byte) string {
		g := box(k)
		_, err := g.Open(nil, make([]byte, g.NonceSize()), []byte(one.file), []byte(name(one.code)))
		if err != nil {
			return "can't be opened"
		}
		return "opens"
	}
	fmt.Printf("   With the code alone, a file %s. With the code and the key of the day, it %s.\n", open(key(one.code, make([]byte, 32))), open(key(one.code, ofTheDay)))
}

// ---- 2. what a request for the key costs

func server() {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	c, err := x509.CreateCertificate(rand.Reader, t, t, private.Public(), private)
	check(err)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{c}, PrivateKey: private}}})
	check(err)
	fmt.Println(l.Addr())
	k := make([]byte, 32)
	check(http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(k) })))
}

func morning() (perSecond float64) {
	warm := time.Now() // this laptop is slow for the first seconds
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for x := 1.0; time.Since(warm) < 5*time.Second; {
				x *= 1.0000001
			}
		})
	}
	wg.Wait()

	c := exec.Command(os.Args[0], "-serve")
	out, err := c.StdoutPipe()
	check(err)
	c.Stderr = io.Discard // it complains about connections that end early
	check(c.Start())
	defer func() { c.Process.Kill(); c.Wait() }()
	address, err := bufio.NewReader(out).ReadString('\n')
	check(err)
	cpu := func() float64 {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", c.Process.Pid))
		check(err)
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		user, _ := strconv.Atoi(f[11])
		system, _ := strconv.Atoi(f[12])
		return float64(user+system) / 100
	}
	// Each request comes from a phone that has never been here before.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	var n atomic.Int64
	from := cpu()
	begin := time.Now()
	for range 32 {
		wg.Go(func() {
			for time.Since(begin) < 4*time.Second {
				resp, err := client.Get("https://" + strings.TrimSpace(address) + "/key")
				check(err)
				_, err = io.Copy(io.Discard, resp.Body)
				check(err)
				resp.Body.Close()
				n.Add(1)
			}
		})
	}
	wg.Wait()
	each := (cpu() - from) / float64(n.Load())
	perSecond = 16 / each
	fmt.Printf("\n2. A phone that has never been here gets 32 bytes: a new connection, encryption, one request.\n")
	fmt.Printf("   It costs the server %.0f µs of CPU time. 16 processors can do that %s times per second.\n", each*1e6, group(int(perSecond)))
	return perSecond
}

// ---- 3. the first half hour

const (
	waitingAlready = 0.2  // of the people press "reload" exactly at 8:00
	mean           = 120  // seconds until the others come, on average
	patience       = 8    // seconds. Then they reload, again and again
	pageCosts      = 2e-3 // seconds of CPU time for a page with a login and a result (our assumption)
)

type kind struct {
	name      string
	perSecond float64
	honest    bool // says "try again in ten seconds" at once if there's work for more than four seconds
}

func halfHour(keys float64) {
	fmt.Printf("\n3. Who has their result? %d%% are waiting at 8:00, the others come within minutes. After %d seconds, they reload.\n", int(waitingAlready*100), patience)
	fmt.Printf("   %-50s %10s %9s %9s %9s %18s\n", "", "answers", "after", "after", "after", "answers that")
	fmt.Printf("   %-50s %10s %9s %9s %9s %18s\n", "", "per second", "1 min", "5 min", "30 min", "nobody waits for")
	one := 16 / pageCosts
	for _, people := range []float64{800_000, 12_000_000} {
		fmt.Printf("   %s pupils\n", group(int(people)))
		for _, k := range []kind{
			{"a page for each, one server with 16 processors", one, false},
			{"the same, and it says \"later\" when it's full", one, true},
			{"a page for each, ten servers", 10 * one, false},
			{"ten servers that say \"later\"", 10 * one, true},
			{"the files are there, one server gives out the key", keys, false},
			{"the same, and it says \"later\"", keys, true},
		} {
			have, nobody := play(people, k)
			fmt.Printf("     %-48s %10s %8.0f%% %8.0f%% %8.0f%% %18s\n", k.name, group(int(k.perSecond)), 100*have[60]/people, 100*have[300]/people, 100*have[1800]/people, group(int(nobody)))
		}
	}
}

// play goes through half an hour in steps of a second. The people who come in the same second are
// treated together.
func play(people float64, k kind) (have [1801]float64, nobody float64) {
	type group struct {
		at   int
		left float64 // requests that the server hasn't answered yet
		gone bool    // the people have reloaded, and these requests are for nobody
	}
	var line []group
	var later [2000]float64
	inLine, got := 0.0, 0.0
	for t := range have {
		come := later[t]
		if t == 0 {
			come += people * waitingAlready
		}
		come += people * (1 - waitingAlready) * (math.Exp(-float64(t)/mean) - math.Exp(-float64(t+1)/mean))
		for i := range line {
			if !line[i].gone && t-line[i].at >= patience {
				line[i].gone = true
				come += line[i].left
			}
		}
		if k.honest {
			in := min(come, max(0, 4*k.perSecond-inLine))
			later[t+10] += come - in
			come = in
		}
		if come > 0 {
			line = append(line, group{at: t, left: come})
			inLine += come
		}
		for can := k.perSecond; can > 0 && len(line) > 0; {
			n := min(can, line[0].left)
			line[0].left -= n
			inLine -= n
			can -= n
			if line[0].gone {
				nobody += n
			} else {
				got += n
			}
			if line[0].left < 1e-9 {
				line = line[1:]
			}
		}
		have[t] = got
	}
	return have, nobody
}

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
