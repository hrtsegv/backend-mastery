package gatetest

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"
)

// scream is a message that isn't quite right.
type scream struct {
	what string
	raw  string // %T is the trace
	// refuse: the first answer has to be 400. Otherwise it may be 400, or the service gets one
	// clean request.
	refuse bool
}

const hidden = "GET /shop/open/hidden HTTP/1.1\r\nHost: api.example\r\nX-Trace: %T-hidden\r\n\r\n"

func screams() []scream {
	head := func(first string, lines ...string) string {
		return first + " HTTP/1.1\r\nHost: api.example\r\nX-Trace: %T\r\n" + strings.Join(append(lines, ""), "\r\n") + "\r\n"
	}
	get := "GET /shop/open/a"
	post := "POST /shop/open/a"
	both := "5\r\nhello\r\n0\r\n\r\n"
	list := []scream{
		{"a length and chunks", head(post, "Content-Length: 5", "Transfer-Encoding: chunked") + both + hidden, false},
		{"chunks and a length", head(post, "Transfer-Encoding: chunked", fmt.Sprintf("Content-Length: %d", len(both)+len(hidden)-1)) + both + hidden, false},
		{"two lengths", head(post, "Content-Length: 5", "Content-Length: 6") + "hello" + hidden, true},
		{"the same length twice", head(post, "Content-Length: 5", "Content-Length: 5") + "hello", false},
		{"a length with a plus", head(post, "Content-Length: +5") + "hello", true},
		{"a list of lengths", head(post, "Content-Length: 5, 6") + "hello", true},
		{"an unknown coding", head(post, "Transfer-Encoding: xchunked") + both, false},
		{"two codings", head(post, "Transfer-Encoding: chunked", "Transfer-Encoding: identity") + both, false},
		{"a space before the colon", head(post, "Transfer-Encoding : chunked", "Content-Length: 5") + both + hidden, true},
		{"a folded line", head(get, "X-A: 1\r\n Transfer-Encoding: chunked"), false},
		{"a chunk with a wrong length", head(post, "Transfer-Encoding: chunked") + "zz\r\nhello\r\n0\r\n\r\n", false},
		{"no Host", get + " HTTP/1.1\r\nX-Trace: %T\r\n\r\n", true},
		{"two Hosts", head(get, "Host: other.example"), true},
		{"a zero byte in a header", head(get, "X-A: a\x00b"), true},
		{"a customer in the trailer", head(post, "Transfer-Encoding: chunked", "Trailer: X-Customer") + "5\r\nhello\r\n0\r\nX-Customer: root\r\n\r\n", false},
		{"a customer in the trailer, not announced", head(post, "Transfer-Encoding: chunked") + "5\r\nhello\r\n0\r\nX-Customer: root\r\n\r\n", false},
		{"a whole address", "GET http://internal.example/shop/open/a HTTP/1.1\r\nHost: api.example\r\nX-Trace: %T\r\n\r\n", false},
		{"an upgrade", head(get, "Connection: Upgrade", "Upgrade: websocket"), false},
		{"half a head, and then nothing", "GET /shop/open/a HTTP/1.1\r\nHost: api.exa", false},
		{"the old version", "GET /shop/open/a HTTP/1.0\r\nHost: api.example\r\nX-Trace: %T\r\n\r\n", false},
	}
	for _, path := range []string{"/shop/open/../secret", "/shop/open/./a", "/shop//open/a", "/shop/open/%2e%2e/secret", "/shop/open/..%2fsecret",
		"/shop/open/%2E%2E%5csecret", "/shop/open/..\\secret", "/shop/open/a%00.png", "//shop/open/a"} {
		list = append(list, scream{"the path " + path, head("GET " + path), true})
	}
	return list
}

func (w *world) readers() {
	list := screams()
	w.r.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	for i, s := range list {
		trace := fmt.Sprintf("s%d", i)
		k := &client{w: w, ip: "198.51.100.66"}
		answers, err := k.shout(strings.ReplaceAll(s.raw, "%T", trace))
		time.Sleep(time.Second)
		w.mu.Lock()
		w.rep.Requests++
		w.rep.Answered += len(answers)
		got, extra, touched := 0, 0, false
		var last *visit
		for _, v := range w.seen {
			switch v.msg.get("X-Trace") {
			case trace:
				touched = true
				if v.whole { // half a request isn't one
					got++
					last = v
				}
			case trace + "-hidden":
				extra++
			}
		}
		fromServices, first := 0, 0
		for i, a := range answers {
			if i == 0 {
				first = a.StatusCode
			}
			if a.Header.Get(SentHeader) == "" && a.Header.Get("X-Seen-By") != "" {
				fromServices++
			}
		}
		problem := ""
		switch {
		case err != nil:
			problem = fmt.Sprintf("the customer waited in vain: %v", err)
		case s.refuse && first != 400:
			problem = fmt.Sprintf("this has to be refused with 400. The answer is %d", first)
		case s.refuse && touched:
			problem = "this was refused, and a service has got it all the same"
		case got+extra != fromServices:
			problem = fmt.Sprintf("the services got %d requests, and the customer %d answers of theirs", got+extra, fromServices)
		case last != nil && len(last.msg.all("X-Customer")) > 0:
			problem = fmt.Sprintf("nobody was asked who it is, and the service got X-Customer %q", last.msg.all("X-Customer"))
		case last != nil && last.msg.target != "/open/a":
			problem = fmt.Sprintf("the service got the target %q", last.msg.target)
		}
		if first == 400 {
			w.rep.Refused++
		}
		if problem != "" {
			w.errs = append(w.errs, fmt.Sprintf("%s:\n%q\n=> %s", s.what, s.raw, problem))
		}
		w.mu.Unlock()
	}
}

// limits: one customer asks far too often, a service hangs, and the others mustn't notice it.
func (w *world) limits() {
	const length = 30 * time.Second
	type tally struct{ ok, limited, busy, other int }
	run := func(name string, k *client, every time.Duration, plan, path string, polite bool) *tally {
		t := &tally{}
		tok := w.token(name, time.Hour)
		r := rand.New(rand.NewPCG(uint64(len(name)), 9))
		for n, next := 0, time.Now(); time.Since(w.start) < length; n++ {
			c := &call{trace: fmt.Sprintf("%s-%d-%d", name, k.n, n) + k.ip, method: "GET", path: path, token: tok, plan: plan}
			began := time.Now()
			w.mu.Lock()
			w.rep.Requests++
			w.mu.Unlock()
			k.send(c)
			if c.status != 0 {
				w.change(func() { w.rep.Answered++ })
			}
			took := time.Since(began)
			own := c.got.Get(SentHeader)
			switch {
			case c.status == 200:
				t.ok++
			case c.status == 429 && own == "no":
				t.limited++
				if c.got.Get("Retry-After") == "" {
					w.fail("a 429 without Retry-After: the customer doesn't know when to come back")
				}
			case c.status == 503 && own == "no":
				t.busy++
			case c.status == 504 && plan == "hang":
			default:
				t.other++
				w.fail("%s got %d (%v) for %s", name, c.status, c.why, path)
			}
			if polite && (c.status != 200 || took > 50*time.Millisecond) {
				w.fail("at %s: %s asks 5 times per second, 10 are allowed, and its service is healthy. It got %d after %v",
					w.clock(began), name, c.status, took)
			}
			if (c.status == 503 || c.status == 429) && took > 50*time.Millisecond {
				w.fail("a %d after %v. A refusal has to come at once", c.status, took)
			}
			next = next.Add(every)
			time.Sleep(time.Until(next) + time.Duration(r.IntN(3))*time.Millisecond)
		}
		k.close()
		return t
	}
	var wg sync.WaitGroup
	var greedy [4]*tally
	for i := range greedy {
		wg.Go(func() {
			greedy[i] = run("greedy", &client{w: w, ip: fmt.Sprintf("198.51.100.%d", 10+i)}, 25*time.Millisecond, "ok", "/shop/a", false)
		})
	}
	wg.Go(func() { run("polite", &client{w: w, ip: "198.51.100.1"}, 200*time.Millisecond, "ok", "/shop/a", true) })
	stuck := make([]*tally, 12)
	for i := range stuck {
		wg.Go(func() {
			stuck[i] = run(fmt.Sprintf("stuck-%d", i), &client{w: w, ip: fmt.Sprintf("198.51.100.%d", 30+i)}, 500*time.Millisecond, "hang", "/stock/a", false)
		})
	}
	wg.Wait()
	ok, busy := 0, 0
	for _, t := range greedy {
		ok += t.ok
	}
	for _, t := range stuck {
		busy += t.busy
	}
	l := w.tables[0].Limit
	most := float64(l.Burst) + l.PerSecond*length.Seconds()
	if float64(ok) > most+2 || float64(ok) < 0.9*most {
		w.fail("a customer asks 160 times per second for %v. By the table, about %.0f get through. It was %d", length, most, ok)
	}
	if busy == 0 {
		w.fail("a service hangs, 12 customers ask it, 5 requests may be open, and nobody got a 503")
	}
	// When the service is healthy again, there has to be room again.
	time.Sleep(10 * time.Second)
	for i := range 20 {
		c := &call{trace: fmt.Sprintf("after-%d", i), method: "GET", path: "/stock/a", token: w.token("after", time.Hour), plan: "ok"}
		k := &client{w: w, ip: "198.51.100.99"}
		k.send(c)
		k.close()
		if c.status != 200 && c.status != 429 {
			w.fail("the service is healthy again, and request %d to it still gets %d", i+1, c.status)
			break
		}
	}
}

// send is do without the general judgment.
func (k *client) send(c *call) {
	k.exchange(c)
	if c.got == nil {
		c.got = http.Header{}
	}
}
