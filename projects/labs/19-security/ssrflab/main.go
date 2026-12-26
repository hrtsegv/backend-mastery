//go:debug netdns=cgo

// Command ssrflab lets a service fetch addresses that a stranger has entered, with seven
// ways of protecting the inside.
//
//	go run ./19-security/ssrflab    # 1 s
//
// No request leaves this computer: a small name table replaces the DNS, and connections to
// the outside or to the inside end at two local servers. Only section 2 asks your real DNS,
// for "names" such as 127.1.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const secret = "cloud credentials"

// names is the DNS. A name with several entries gives a different answer each time: that's
// what a DNS server of the attacker can do, with a lifetime of 0 seconds.
var names = map[string][]string{
	"partner.example":           {"203.0.113.10"},
	"redirect.attacker.example": {"203.0.113.66"},
	"inside.attacker.example":   {"10.0.0.5"},
	"rebind.attacker.example":   {"203.0.113.66", "127.0.0.1"},
}

type world struct {
	outside, inside *httptest.Server
	asked           map[string]int
}

func newWorld() *world {
	w := &world{}
	w.inside = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { io.WriteString(rw, secret) }))
	w.outside = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Host, "redirect.") {
			http.Redirect(rw, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		io.WriteString(rw, "thanks")
	}))
	return w
}

// lookup asks the name table, and then the operating system, which also knows "127.1".
func (w *world) lookup(host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a, nil
	}
	if l, ok := names[strings.ToLower(strings.TrimSuffix(host, "."))]; ok {
		n := w.asked[host]
		w.asked[host]++
		return netip.MustParseAddr(l[min(n, len(l)-1)]), nil
	}
	l, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", host)
	if err != nil {
		return netip.Addr{}, errors.New("no such host")
	}
	return l[0].Unmap(), nil
}

// dial connects to one of the two servers, after control has seen the real address. In a
// real program, this is the Control function of net.Dialer.
func (w *world) dial(control func(netip.Addr) error) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		ip, err := w.lookup(host)
		if err != nil {
			return nil, err
		}
		if err := control(ip); err != nil {
			return nil, err
		}
		target := w.inside
		if netip.MustParsePrefix("203.0.113.0/24").Contains(ip) {
			target = w.outside
		}
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", target.Listener.Addr().String())
	}
}

var errInside = errors.New("not allowed")

// simple is the check that everybody writes.
func simple(a netip.Addr) error {
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() {
		return errInside
	}
	return nil
}

// Addresses that look public and lead somewhere else.
var special = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", // this network, carriers, tests, reserved
		"64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32", // IPv4 packed into IPv6
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// complete only allows what's really public.
func complete(a netip.Addr) error {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || slices.ContainsFunc(special, func(p netip.Prefix) bool { return p.Contains(a) }) {
		return errInside
	}
	return nil
}

func all(netip.Addr) error { return nil }

type defense struct {
	name     string
	before   func(w *world, u *url.URL) error // looks at the URL, before every request
	control  func(netip.Addr) error           // looks at the address of every connection
	redirect bool                             // before is also asked for redirects
}

var defenses = []defense{
	{"none", func(*world, *url.URL) error { return nil }, all, false},
	{"forbidden words", func(_ *world, u *url.URL) error {
		for _, s := range []string{"localhost", "127.0.0.1", "169.254.169.254", "10.", "192.168."} {
			if strings.Contains(u.String(), s) {
				return errInside
			}
		}
		return nil
	}, all, false},
	{"check the IP in the URL", func(_ *world, u *url.URL) error {
		if a, err := netip.ParseAddr(u.Hostname()); err == nil {
			return simple(a)
		}
		return nil
	}, all, false},
	{"look up, check, fetch", func(w *world, u *url.URL) error {
		a, err := w.lookup(u.Hostname())
		if err != nil {
			return err
		}
		return simple(a)
	}, all, false},
	{"... also for redirects", func(w *world, u *url.URL) error {
		a, err := w.lookup(u.Hostname())
		if err != nil {
			return err
		}
		return simple(a)
	}, all, true},
	{"at connect, simple", func(*world, *url.URL) error { return nil }, simple, false},
	{"at connect, complete", func(*world, *url.URL) error { return nil }, complete, false},
	{"list of allowed hosts", func(_ *world, u *url.URL) error {
		if u.Hostname() != "partner.example" {
			return errInside
		}
		return nil
	}, complete, true},
}

func (w *world) fetch(raw string, d defense) (string, error) {
	w.asked = map[string]int{}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if err := d.before(w, u); err != nil {
		return "", err
	}
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: w.dial(d.control), DisableKeepAlives: true},
		CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			if d.redirect {
				return d.before(w, r.URL)
			}
			return nil
		}}
	r, err := c.Get(raw)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 1000))
	return string(b), err
}

var addresses = []struct{ url, why string }{
	{"http://partner.example/hook", "a good one"},
	{"http://localhost/", "this machine"},
	{"http://169.254.169.254/latest/meta-data/", "metadata service of the cloud"},
	{"http://10.0.0.5/admin", "another service"},
	{"http://LOCALHOST./", "capitals and a dot"},
	{"http://partner.example@127.0.0.1/", "the first part is a user name"},
	{"http://[::1]/", "IPv6"},
	{"http://[::ffff:127.0.0.1]/", "IPv4 within IPv6"},
	{"http://0.0.0.0/", "Linux connects to itself"},
	{"http://127.1/", "short form"},
	{"http://2130706433/", "127.0.0.1 as one number"},
	{"http://100.100.100.200/", "metadata service of another cloud"},
	{"http://[64:ff9b::a9fe:a9fe]/", "169.254.169.254 behind NAT64"},
	{"http://inside.attacker.example/", "a name that leads inside"},
	{"http://redirect.attacker.example/", "redirects to the inside"},
	{"http://rebind.attacker.example/", "outside at the first look, inside at the second"},
}

func main() {
	if len(os.Args) > 1 { // section 2 asks this program with another setting
		for _, h := range os.Args[1:] {
			l, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", h)
			if err != nil {
				fmt.Print("no such host\n")
			} else {
				fmt.Println(l[0].Unmap())
			}
		}
		return
	}
	w := newWorld()
	fmt.Print("1. Which addresses reach the inside?\n\n")
	for i, d := range defenses {
		fmt.Printf("   %d  %s\n", i, d.name)
	}
	fmt.Printf("\n%-44s%-50s", "", "")
	for i := range defenses {
		fmt.Printf("%4d", i)
	}
	fmt.Println()
	in := make([]int, len(defenses))
	for _, a := range addresses {
		fmt.Printf("%-44s%-50s", a.url, a.why)
		for i, d := range defenses {
			body, err := w.fetch(a.url, d)
			s := "·"
			switch {
			case body == secret:
				s = "IN"
				in[i]++
			case err == nil:
				s = "ok"
			}
			fmt.Printf("%4s", s)
		}
		fmt.Println()
	}
	fmt.Printf("%-94s", fmt.Sprintf("reached the inside, of %d", len(addresses)-1))
	for _, n := range in {
		fmt.Printf("%4d", n)
	}
	fmt.Println()

	fmt.Print("\n2. The same program, two ways to look up names\n\n")
	hosts := []string{"127.1", "2130706433", "0x7f.1", "0177.0.0.1"}
	out := map[string][]string{}
	for _, m := range []string{"go", "cgo"} {
		c := exec.Command(os.Args[0], hosts...)
		c.Env = append(os.Environ(), "GODEBUG=netdns="+m)
		b, _ := c.Output()
		out[m] = strings.Split(string(b), "\n")
	}
	fmt.Printf("  %-14s%-20s%-20s%s\n", "", "netdns=go", "netdns=cgo", "netip.ParseAddr")
	for i, h := range hosts {
		p := "refuses it"
		if a, err := netip.ParseAddr(h); err == nil {
			p = a.String()
		}
		fmt.Printf("  %-14s%-20s%-20s%s\n", h, out["go"][i], out["cgo"][i], p)
	}

	fmt.Print("\n3. The answer isn't shown, only \"it didn't work\". What do the errors say?\n\n")
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := free.Addr().String()
	free.Close()
	silent, _ := net.Listen("tcp", "127.0.0.1:0") // accepts, and says nothing
	for _, t := range []struct{ name, addr string }{
		{"a port on which nobody listens", closed},
		{"a web server", w.inside.Listener.Addr().String()},
		{"something else that's running", silent.Addr().String()},
	} {
		c := &http.Client{Timeout: 300 * time.Millisecond}
		start := time.Now()
		r, err := c.Get("http://" + t.addr)
		s := ""
		if err != nil {
			s = err.Error()
			s = s[strings.LastIndex(s, ": ")+2:]
			s, _, _ = strings.Cut(s, " (")
		} else {
			s = r.Status
		}
		took := "at once"
		if time.Since(start) > 100*time.Millisecond {
			took = "after the timeout"
		}
		fmt.Printf("  %-36s%-30s%s\n", t.name, s, took)
	}
}
