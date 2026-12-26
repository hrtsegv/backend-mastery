// Command cryptolab breaks cryptography that's used wrongly. The algorithms themselves are
// fine in every case.
//
//	go run ./19-security/cryptolab    # 20 s
package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	mrand "math/rand"
	"runtime"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func xor(a, b []byte) []byte {
	out := make([]byte, min(len(a), len(b)))
	for i := range out {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func changed() {
	fmt.Println("1. Encrypted, but not protected against changes")
	key, iv := random(32), random(16)
	text := []byte(`{"to":"DE07","cents":0000100}`)
	box := make([]byte, len(text))
	block := must(aes.NewCipher(key))
	cipher.NewCTR(block, iv).XORKeyStream(box, text)
	// The attacker knows the form of the message, and not the key.
	at := bytes.Index(text, []byte("0000100"))
	copy(box[at:], xor(box[at:], xor([]byte("0000100"), []byte("9999100"))))
	out := make([]byte, len(box))
	cipher.NewCTR(block, iv).XORKeyStream(out, box)
	fmt.Printf("  AES-CTR, 4 bytes changed on the way:  %s\n", out)
	g := must(cipher.NewGCMWithRandomNonce(block))
	sealed := g.Seal(nil, nil, text, nil)
	sealed[len(sealed)-20] ^= 1
	_, err := g.Open(nil, nil, sealed, nil)
	fmt.Printf("  AES-GCM, one bit changed on the way:  %v\n", err)
	// Additional data: what isn't secret, but belongs to it.
	sealed = g.Seal(nil, nil, []byte("4111 1111"), []byte("customer 7"))
	_, err = g.Open(nil, nil, sealed, []byte("customer 8"))
	fmt.Printf("  AES-GCM, moved to another customer:   %v\n", err)
}

func twice() {
	fmt.Println("\n2. The same nonce twice")
	g := must(cipher.NewGCM(must(aes.NewCipher(random(32)))))
	nonce := make([]byte, 12) // "a counter", which starts at 0 again after every restart
	mine := []byte("Hello, this is my own message, which I have sent.")
	theirs := []byte("The new password for the database is: tr0ub4dor&3")
	a, b := g.Seal(nil, nonce, mine, nil), g.Seal(nil, nonce, theirs, nil)
	fmt.Printf("  known: my message and both encrypted ones. Calculated: %q\n", xor(xor(a, b), mine)[:len(theirs)])
	fmt.Println("  random nonces of 96 bits: how likely is it that one comes twice?")
	for _, n := range []float64{1e6, 1e9, math.Pow(2, 32), 1e12, 1e14} {
		fmt.Printf("    after %.1e messages with one key: %.0e\n", n, -math.Expm1(-n*n/2/math.Pow(2, 96)))
	}
}

// longer continues a SHA-256 without knowing what has been hashed so far.
func longer(sum [32]byte, length int, more []byte) (glue []byte, forged [32]byte) {
	glue = append(glue, 0x80)
	for (length+len(glue))%64 != 56 {
		glue = append(glue, 0)
	}
	glue = binary.BigEndian.AppendUint64(glue, uint64(length)*8)
	// The result of SHA-256 is its internal state. crypto/sha256 lets us put one in.
	h := sha256.New()
	state := must(h.(encoding.BinaryMarshaler).MarshalBinary())
	copy(state[4:], sum[:])
	binary.BigEndian.PutUint64(state[len(state)-8:], uint64(length+len(glue)))
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(state); err != nil {
		panic(err)
	}
	h.Write(more)
	copy(forged[:], h.Sum(nil))
	return glue, forged
}

func extended() {
	fmt.Println("\n3. A home-made signature: SHA-256(secret + message)")
	secret := random(24)
	text := []byte("file=report.pdf&user=7")
	sum := sha256.Sum256(append(slices.Clone(secret), text...))
	glue, forged := longer(sum, len(secret)+len(text), []byte("&user=1"))
	message := append(append(slices.Clone(text), glue...), "&user=1"...)
	real := sha256.Sum256(append(slices.Clone(secret), message...))
	fmt.Printf("  known: message, signature, length of the secret. New message: %q ... %q\n", text, "&user=1")
	fmt.Printf("  forged signature %s, the server calculates %s: accepted=%v\n", hex.EncodeToString(forged[:4]), hex.EncodeToString(real[:4]), forged == real)
	m := hmac.New(sha256.New, secret)
	m.Write(text)
	var mac [32]byte
	copy(mac[:], m.Sum(nil))
	_, forged = longer(mac, len(secret)+len(text), []byte("&user=1"))
	m.Reset()
	m.Write(message)
	fmt.Printf("  the same attack on HMAC-SHA-256: accepted=%v\n", hmac.Equal(forged[:], m.Sum(nil)))
}

func loop(a, b []byte) bool { // FLAWED: do not copy. It stops at the first difference.
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var sink bool

func timing() {
	fmt.Println("\n4. Does comparing 32 bytes tell how many of them were right? Nanoseconds, median")
	want := random(32)
	fmt.Printf("\n  %-22s", "first bytes right:")
	at := []int{0, 8, 16, 24, 31}
	for _, n := range at {
		fmt.Printf("%8d", n)
	}
	fmt.Println()
	for _, f := range []struct {
		name string
		f    func(a, b []byte) bool
	}{{"loop with return", loop}, {"bytes.Equal, ==", bytes.Equal}, {"hmac.Equal", hmac.Equal}} {
		took := make([][]float64, len(at))
		for range 41 { // the candidates take turns
			for i, n := range at {
				guess := slices.Clone(want)
				guess[n] ^= 1
				start := time.Now()
				for range 20000 {
					sink = f.f(want, guess)
				}
				took[i] = append(took[i], float64(time.Since(start).Nanoseconds())/20000)
			}
		}
		fmt.Printf("  %-22s", f.name)
		for i := range at {
			slices.Sort(took[i])
			fmt.Printf("%8.1f", took[i][20])
		}
		fmt.Println()
	}
}

func passwords() {
	cores := runtime.NumCPU()
	fmt.Printf("\n5. What does a guess cost? All %d threads of this computer, a list of 1 billion leaked passwords\n", cores)
	fmt.Printf("\n  %-34s%14s%12s%16s%22s\n", "", "one login", "memory", "guesses/s", "list tried after")
	word, salt := []byte("correct horse battery"), random(16)
	for _, h := range []struct {
		name string
		mb   int
		f    func()
	}{
		{"SHA-256 with salt", 0, func() { sha256.Sum256(append(slices.Clone(salt), word...)) }},
		{"PBKDF2-SHA-256, 600,000", 0, func() { pbkdf2.Key(sha256.New, string(word), salt, 600_000, 32) }},
		{"bcrypt, cost 10", 0, func() { bcrypt.GenerateFromPassword(word, 10) }},
		{"bcrypt, cost 12", 0, func() { bcrypt.GenerateFromPassword(word, 12) }},
		{"Argon2id, 19 MiB, t=2, p=1", 19, func() { argon2.IDKey(word, salt, 2, 19*1024, 1, 32) }},
		{"Argon2id, 64 MiB, t=3, p=4", 64, func() { argon2.IDKey(word, salt, 3, 64*1024, 4, 32) }},
	} {
		var one []time.Duration
		for begin := time.Now(); len(one) < 5 || time.Since(begin) < 300*time.Millisecond && len(one) < 1000; {
			start := time.Now()
			h.f()
			one = append(one, time.Since(start))
		}
		slices.Sort(one)
		// All threads at once, for a second: that's what the attacker does.
		var wg sync.WaitGroup
		var mu sync.Mutex
		total := 0
		start := time.Now()
		for range cores {
			wg.Go(func() {
				n := 0
				for time.Since(start) < time.Second {
					h.f()
					n++
				}
				mu.Lock()
				total += n
				mu.Unlock()
			})
		}
		wg.Wait()
		rate := float64(total) / time.Since(start).Seconds()
		mb := "-"
		if h.mb > 0 {
			mb = fmt.Sprintf("%d MiB", h.mb)
		}
		fmt.Printf("  %-34s%14v%12s%16.0f%22s\n", h.name, one[len(one)/2].Round(100*time.Nanosecond), mb, rate, span(1e9/rate))
	}
	_, err := bcrypt.GenerateFromPassword(bytes.Repeat([]byte("x"), 73), 10)
	fmt.Printf("  bcrypt with a password of 73 bytes: %v\n", err)
}

func span(s float64) string {
	switch {
	case s < 120:
		return fmt.Sprintf("%.0f s", s)
	case s < 2*86400:
		return fmt.Sprintf("%.1f h", s/3600)
	}
	return fmt.Sprintf("%.0f days", s/86400)
}

func guessed() {
	fmt.Println("\n6. A token for \"reset password\" from math/rand, seeded with the time")
	token := func(seed int64) string {
		r := mrand.New(mrand.NewSource(seed))
		b := make([]byte, 16)
		r.Read(b)
		return hex.EncodeToString(b)
	}
	sent := time.Now().Add(-37 * time.Second)
	mail := token(sent.UnixMilli())
	start, tried := time.Now(), 0
	for ms := time.Now().UnixMilli(); ; ms-- { // the attacker knows about when it was sent
		tried++
		if token(ms) == mail {
			break
		}
	}
	fmt.Printf("  32 characters, found after %d attempts in %v\n", tried, time.Since(start).Round(time.Millisecond))
	fmt.Printf("  crypto/rand.Text(): %s, 130 bits\n", rand.Text())
}

func main() {
	changed()
	twice()
	extended()
	timing()
	passwords()
	guessed()
}
