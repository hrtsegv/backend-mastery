// Command abuselab repeats, moves and changes signed messages, measures what a small request
// can cost, and calculates what limits do against leaked passwords.
//
//	go run ./19-security/abuselab    # 5 s, up to 1 GB of memory for a moment
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"
)

// ---- 1. signed messages

type message struct {
	path, id, body string
	sent           int64  // seconds
	sig            string // made by the sender
}

type receiver struct {
	name  string
	parts func(m message) string // what's signed
	fresh bool                   // not older than five minutes
	once  bool                   // every id only once
}

func sign(key, s string) string {
	h := hmac.New(sha256.New, []byte(key))
	io.WriteString(h, s)
	return hex.EncodeToString(h.Sum(nil))
}

func webhooks() {
	fmt.Println("1. \"Payment received\": which messages have an effect that they shouldn't have?")
	body := func(m message) string { return m.body }
	timed := func(m message) string { return fmt.Sprintf("%d.%s", m.sent, m.body) }
	full := func(m message) string { return fmt.Sprintf("%s.%s.%d.%s", m.path, m.id, m.sent, m.body) }
	receivers := []receiver{
		{"no signature", nil, false, false},
		{"body signed", body, false, false},
		{"id remembered", body, false, true},
		{"body, time", timed, true, false},
		{"all signed, time", full, true, false},
		{"... and once", full, true, true},
	}
	const now = 1_000_000
	attacks := []struct {
		name   string
		change func(m message) message
		at     int64
		wrong  bool
	}{
		{"the message itself", nil, now + 1, false},
		{"written by somebody else", func(m message) message { m.id, m.sig = "evt_9", "guess"; return m }, now + 1, true},
		{"the amount changed", func(m message) message { m.id, m.body = "evt_9", "paid 9999 for order 7"; return m }, now + 1, true},
		{"the same, a day later", func(m message) message { return m }, now + 86400, true},
		{"the same, a day later, with a new time", func(m message) message { m.sent = now + 86400; return m }, now + 86400, true},
		{"the same, a day later, with a new id", func(m message) message { m.id = "evt_9"; return m }, now + 86400, true},
		{"the same, ten seconds later", func(m message) message { return m }, now + 10, true},
		{"from the test system to the real one", func(m message) message { m.path, m.id = "/live", "evt_9"; return m }, now + 10, true},
	}
	fmt.Printf("\n  %-42s", "")
	for _, r := range receivers {
		fmt.Printf("%18s", r.name)
	}
	fmt.Println()
	for _, a := range attacks {
		fmt.Printf("  %-42s", a.name)
		for _, r := range receivers {
			seen := map[string]bool{}
			accept := func(m message, now int64) bool {
				if r.parts != nil && !hmac.Equal([]byte(m.sig), []byte(sign("key", r.parts(m)))) {
					return false
				}
				if r.fresh && (now-m.sent > 300 || m.sent-now > 300) {
					return false
				}
				if r.once && seen[m.id] {
					return false
				}
				seen[m.id] = true
				return true
			}
			m := message{path: "/test", id: "evt_1", body: "paid 100 for order 7", sent: now}
			if r.parts != nil {
				m.sig = sign("key", r.parts(m))
			}
			ok := accept(m, now)
			if a.change != nil {
				ok = accept(a.change(m), a.at)
			}
			s := "·"
			if ok {
				s = "ok"
				if a.wrong {
					s = "ACCEPTED"
				}
			}
			fmt.Printf("%18s", s)
		}
		fmt.Println()
	}
}

// ---- 2. small requests, big work

func cpu() time.Duration {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func costs() {
	fmt.Println("\n2. What does one request cost the server?")
	fmt.Printf("\n  %-50s%14s%12s%16s%26s\n", "", "sent", "CPU time", "allocated", "requests/s for 16 threads")

	var bomb bytes.Buffer
	z, _ := gzip.NewWriterLevel(&bomb, 9)
	zeros := make([]byte, 1<<20)
	for range 200 {
		z.Write(zeros)
	}
	z.Close()
	var picture bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 12000, 12000), color.Palette{color.White, color.Black})
	png.Encode(&picture, img)
	img = nil
	list := append([]byte("["), bytes.Repeat([]byte("[],"), 350_000)...)
	list = append(list, "[]]"...)
	normal := []byte(`{"customer":7,"items":[{"id":1,"count":2},{"id":5,"count":1}]}`)

	for _, c := range []struct {
		name string
		sent []byte
		f    func(b []byte) error
	}{
		{"an order as JSON", normal, func(b []byte) error { var v any; return json.Unmarshal(b, &v) }},
		{"a login (Argon2id, 19 MiB)", []byte("name=a&password=b"), func(b []byte) error { argon2.IDKey(b, b, 2, 19*1024, 1, 32); return nil }},
		{"1 MB of [],[],[] as JSON", list, func(b []byte) error { var v any; return json.Unmarshal(b, &v) }},
		{"200 MiB of zeros, packed with gzip", bomb.Bytes(), func(b []byte) error {
			r, _ := gzip.NewReader(bytes.NewReader(b))
			_, err := io.ReadAll(r)
			return err
		}},
		{"... at most 1 MiB is unpacked", bomb.Bytes(), func(b []byte) error {
			r, _ := gzip.NewReader(bytes.NewReader(b))
			_, err := io.ReadAll(io.LimitReader(r, 1<<20))
			return err
		}},
		{"a white picture, 12,000 × 12,000", picture.Bytes(), func(b []byte) error { _, err := png.Decode(bytes.NewReader(b)); return err }},
		{"... its size is looked at first", picture.Bytes(), func(b []byte) error { _, err := png.DecodeConfig(bytes.NewReader(b)); return err }},
	} {
		runtime.GC()
		var m1, m2 runtime.MemStats
		runtime.ReadMemStats(&m1)
		n, start := 0, cpu()
		for begin := time.Now(); n < 3 || n < 2000 && time.Since(begin) < 200*time.Millisecond; n++ {
			if err := c.f(c.sent); err != nil {
				panic(err)
			}
		}
		took := (cpu() - start) / time.Duration(n)
		runtime.ReadMemStats(&m2)
		mem := float64(m2.TotalAlloc-m1.TotalAlloc) / float64(n)
		fmt.Printf("  %-50s%14s%12s%16s%26s\n", c.name, size(float64(len(c.sent))), short(took), size(mem), number(16/took.Seconds()))
	}
}

func short(d time.Duration) string {
	switch {
	case d < 10*time.Microsecond:
		return d.Round(100 * time.Nanosecond).String()
	case d < time.Millisecond:
		return d.Round(time.Microsecond).String()
	}
	return d.Round(100 * time.Microsecond).String()
}

func size(b float64) string {
	switch {
	case b < 1000:
		return fmt.Sprintf("%.0f B", b)
	case b < 1e6:
		return fmt.Sprintf("%.1f KB", b/1e3)
	}
	return fmt.Sprintf("%.1f MB", b/1e6)
}

func number(f float64) string {
	s := strconv.Itoa(int(math.Round(f)))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ---- 3. leaked passwords

func stuffing() {
	const (
		pairs  = 1_000_000 // names and passwords from somebody else's leak
		works  = 0.002     // the same password is used here
		normal = 50_000    // real logins per day
	)
	fmt.Println("\n3. A list of 1,000,000 leaked names and passwords; 0.2 % also work here. After one day:")
	fmt.Printf("\n  %-46s%18s%18s%18s%28s\n", "accounts taken over, with", "1 address", "100 addresses", "20,000 addresses", "who else is hit?")
	for _, l := range []struct {
		name                   string
		perIP, perName, global float64 // attempts per day; 0: no limit
		second                 float64 // share of accounts with a second factor or a passkey
		other                  string
	}{
		{"no limit", 0, 0, 0, 0, "nobody"},
		{"5 attempts per name and hour", 0, 120, 0, 0, "nobody"},
		{"20 attempts per address and hour", 480, 0, 0, 0, "an office with 200 people"},
		{"both", 480, 120, 0, 0, "an office with 200 people"},
		{"both, and 200,000 per day for all", 480, 120, 200_000, 0, "everybody, once it's reached"},
		{"known leaked passwords are refused (90 %)", 0, 0, 0, 0.9, "whoever uses one"},
		{"second factor for 60 % of the accounts", 0, 0, 0, 0.6, "nobody"},
	} {
		fmt.Printf("  %-46s", l.name)
		for _, ips := range []float64{1, 100, 20_000} {
			tried := float64(pairs) // one attempt per name: the limit per name never notices
			if l.perIP > 0 {
				tried = min(tried, ips*l.perIP)
			}
			if l.global > 0 {
				tried = min(tried, l.global-normal)
			}
			fmt.Printf("%18s", number(tried*works*(1-l.second)))
		}
		fmt.Printf("%30s\n", l.other)
	}
}

func main() { webhooks(); costs(); stuffing() }
