// Command secretlab changes a key in several ways, and looks for a secret that a process
// has already forgotten.
//
//	go run ./19-security/secretlab    # 10 s, Linux
package main

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	mrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func must[T any](v T, err error) T {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return v
}

// ---- 1. envelope encryption

func gcm(key []byte) cipher.AEAD {
	return must(cipher.NewGCMWithRandomNonce(must(aes.NewCipher(key))))
}

// A kms has a master key that never leaves it. It only wraps and unwraps small keys.
type kms struct {
	key   cipher.AEAD
	calls int
}

func newKMS() *kms                    { return &kms{key: gcm([]byte(rand.Text() + rand.Text())[:32])} }
func (k *kms) wrap(b []byte) []byte   { k.calls++; return k.key.Seal(nil, nil, b, nil) }
func (k *kms) unwrap(b []byte) []byte { k.calls++; return must(k.key.Open(nil, nil, b, nil)) }

func envelopes() {
	const rows, perKey = 200_000, 200
	fmt.Printf("1. A new master key for %d rows of 300 bytes\n\n", rows)
	fmt.Printf("  %-34s%14s%16s%12s%22s\n", "", "KMS calls", "bytes to write", "CPU time", "KMS at 5 ms, 20 lines")
	text := make([]byte, 300)
	rand.Read(text)
	line := func(name string, calls, size int, took time.Duration) {
		fmt.Printf("  %-34s%14d%13.1f MB%12s%22s\n", name, calls, float64(size)/1e6, took.Round(time.Millisecond), (time.Duration(calls) * 5 * time.Millisecond / 20).Round(100*time.Millisecond))
	}

	// The KMS encrypts every row itself.
	old, next := newKMS(), newKMS()
	data := make([][]byte, rows)
	for i := range data {
		data[i] = old.wrap(text)
	}
	old.calls = 0
	start, size := time.Now(), 0
	for i := range data {
		data[i] = next.wrap(old.unwrap(data[i]))
		size += len(data[i])
	}
	line("every row by the KMS", old.calls+next.calls, size, time.Since(start))

	for _, share := range []int{1, perKey} {
		old, next = newKMS(), newKMS()
		keys := make([][]byte, rows/share)
		for i := range keys {
			k := make([]byte, 32)
			rand.Read(k)
			keys[i] = old.wrap(k)
			c := gcm(k)
			for j := range share {
				data[i*share+j] = c.Seal(nil, nil, text, nil)
			}
		}
		old.calls = 0
		start, size = time.Now(), 0
		for i := range keys {
			keys[i] = next.wrap(old.unwrap(keys[i]))
			size += len(keys[i])
		}
		name := "a data key per row"
		if share > 1 {
			name = fmt.Sprintf("a data key per customer (%d rows)", share)
		}
		line(name, old.calls+next.calls, size, time.Since(start))
	}
}

// ---- 2. a new key while everything goes on

func rotation() {
	const (
		instances = 40
		poll      = 60.0  // seconds between two looks at the configuration
		lifetime  = 900.0 // a token is used up to 15 minutes after it was signed
		rate      = 1000  // requests per second
		end       = 3600
	)
	// signNew, acceptNew, dropOld: when the configuration changes.
	plans := []struct {
		name                        string
		signNew, acceptNew, dropOld float64
	}{
		{"old out, new in, at the same moment", 600, 600, 600},
		{"accept both, sign new at once", 600, 600, 600 + poll + lifetime},
		{"accept both, wait, sign new, drop old", 600 + poll, 600, 600 + 2*poll},
		{"accept both, wait, sign new, wait, drop old", 600 + poll, 600, 600 + 2*poll + lifetime},
	}
	fmt.Println("\n2. A new signing key: 40 instances look at the configuration every 60 s, tokens live for 15 min, 1,000 requests/s")
	fmt.Printf("\n  %-46s%14s%18s\n", "", "refused", "for")
	r := mrand.New(mrand.NewPCG(1, 1))
	phase := make([]float64, instances)
	for i := range phase {
		phase[i] = r.Float64() * poll
	}
	// seen is when an instance notices a change: at its next look.
	seen := func(i int, change float64) float64 {
		n := (change - phase[i]) / poll
		k := float64(int(n))
		if k < n {
			k++
		}
		return phase[i] + k*poll
	}
	for _, p := range plans {
		refused, first, last := 0, 0.0, 0.0
		for n := range end * rate {
			t := float64(n) / rate
			signed := t - r.Float64()*lifetime
			signer, checker := r.IntN(instances), r.IntN(instances)
			ok := false
			if signed >= seen(signer, p.signNew) {
				ok = t >= seen(checker, p.acceptNew)
			} else {
				ok = t < seen(checker, p.dropOld)
			}
			if !ok {
				if refused == 0 {
					first = t
				}
				refused, last = refused+1, t
			}
		}
		fmt.Printf("  %-46s%14d%15.1f min\n", p.name, refused, (last-first)/60)
	}
}

// ---- 3. what's left in memory

// count looks for the secret in everything that the process may write to. That's what a core
// dump contains.
func count(pid int, secret []byte) (n int, where map[string]int) {
	where = map[string]int{}
	maps := must(os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid)))
	mem := must(os.Open(fmt.Sprintf("/proc/%d/mem", pid)))
	defer mem.Close()
	for l := range strings.Lines(string(maps)) {
		f := strings.Fields(l)
		if !strings.HasPrefix(f[1], "rw") {
			continue
		}
		var from, to int64
		fmt.Sscanf(f[0], "%x-%x", &from, &to)
		name := "heap"
		if len(f) > 5 && !strings.HasPrefix(f[5], "[anon") { // Go names its heap "[anon: Go: heap]"
			name = strings.Trim(filepath.Base(f[5]), "[]")
		}
		b := make([]byte, to-from)
		k, _ := mem.ReadAt(b, from)
		if c := bytes.Count(b[:k], secret); c > 0 {
			where[name] += c
			n += c
		}
	}
	return n, where
}

func memory() {
	dir := must(os.MkdirTemp("", "secretlab"))
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "holder")
	build := exec.Command("go", "build", "-o", bin, "./19-security/secretlab/holder")
	build.Env = append(os.Environ(), "GOEXPERIMENT=runtimesecret")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Printf("\n3. skipped: %s\n", out)
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	fmt.Println("\n3. A process uses a secret once and forgets it. How many copies are in its memory?")
	fmt.Printf("\n  %-52s%16s%22s\n", "", "directly after", "3 collections later")
	for _, w := range []struct{ way, name string }{
		{"env", "environment variable, then Unsetenv"},
		{"json", "from a JSON file into a struct"},
		{"http", "as Authorization header of a request"},
		{"string", "file, converted to a string"},
		{"clear", "file as []byte, clear() after use"},
		{"secret.Do", "the same in secret.Do (experiment in Go 1.26)"},
	} {
		secret := rand.Text() + rand.Text()
		path := filepath.Join(dir, "secret")
		os.WriteFile(path, []byte(secret), 0o600)
		os.WriteFile(path+".json", []byte(`{"Password":"`+secret+`"}`), 0o600)
		c := exec.Command(bin, w.way, path, server.URL)
		c.Env = []string{}
		if w.way == "env" {
			c.Env = []string{"SECRET=" + secret}
		}
		in, out := must(c.StdinPipe()), must(c.StdoutPipe())
		if err := c.Start(); err != nil {
			panic(err)
		}
		r := bufio.NewReader(out)
		r.ReadString('\n')
		first, _ := count(c.Process.Pid, []byte(secret))
		fmt.Fprintln(in)
		r.ReadString('\n')
		second, where := count(c.Process.Pid, []byte(secret))
		fmt.Fprintln(in)
		c.Wait()
		s := ""
		if second > 0 {
			s = fmt.Sprint(where)
		}
		fmt.Printf("  %-52s%16d%22d  %s\n", w.name, first, second, s)
	}
}

func main() { envelopes(); rotation(); memory() }
