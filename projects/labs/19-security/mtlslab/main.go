// Command mtlslab opens real TLS connections between services with good and bad certificates.
//
//	go run ./19-security/mtlslab    # 1 s
//
// Nothing waits for an expiry: tls.Config has a clock that can be set.
package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

type ca struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

var serial atomic.Int64

func newKey() *ecdsa.PrivateKey { k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader); return k }

func newCA(name string) *ca {
	k := newKey()
	t := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(1000 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		panic(err)
	}
	c, _ := x509.ParseCertificate(der)
	return &ca{c, k}
}

func (c *ca) pool() *x509.CertPool { p := x509.NewCertPool(); p.AddCert(c.cert); return p }

// issue makes a certificate for a service: its identity is a URI, as in SPIFFE.
func (c *ca) issue(service string, from, to time.Time, use ...x509.ExtKeyUsage) *tls.Certificate {
	k := newKey()
	id, _ := url.Parse("spiffe://shop.example/" + service)
	if len(use) == 0 {
		use = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), NotBefore: from, NotAfter: to,
		URIs: []*url.URL{id}, DNSNames: []string{service + ".internal"}, ExtKeyUsage: use, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, t, c.cert, &k.PublicKey, c.key)
	if err != nil {
		panic(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k, Leaf: leaf}
}

// serve answers every line with "hello". It returns the address.
func serve(cfg *tls.Config) (string, func()) {
	l, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					if _, err := r.ReadString('\n'); err != nil {
						return
					}
					io.WriteString(c, "hello\n")
				}
			}()
		}
	}()
	return l.Addr().String(), func() { l.Close() }
}

// ask sends one line. Only the answer proves that the server has accepted the client.
func ask(c net.Conn) error {
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(c, "hi\n"); err != nil {
		return err
	}
	_, err := bufio.NewReader(c).ReadString('\n')
	return err
}

func call(addr string, cfg *tls.Config) error {
	c, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return err
	}
	defer c.Close()
	return ask(c)
}

func in(err error, wanted bool) string {
	switch {
	case err != nil:
		return "·"
	case wanted:
		return "in"
	}
	return "IN"
}

var (
	now   = time.Now()
	soon  = now.Add(time.Hour)
	ours  = newCA("shop CA")
	other = newCA("some other CA")
)

// allowed checks the identity, after the chain has been checked.
func allowed(ids ...string) func(tls.ConnectionState) error {
	return func(s tls.ConnectionState) error {
		if len(s.VerifiedChains) == 0 {
			return errors.New("not verified")
		}
		for _, u := range s.PeerCertificates[0].URIs {
			for _, id := range ids {
				if u.String() == "spiffe://shop.example/"+id {
					return nil
				}
			}
		}
		return errors.New("not on the list")
	}
}

func whoGetsIn() {
	fmt.Println("1. The server asks for a certificate. Which clients get an answer?")
	modes := []struct {
		name string
		mode tls.ClientAuthType
		who  func(tls.ConnectionState) error
	}{
		{"NoClientCert", tls.NoClientCert, nil},
		{"Request", tls.RequestClientCert, nil},
		{"RequireAny", tls.RequireAnyClientCert, nil},
		{"VerifyIfGiven", tls.VerifyClientCertIfGiven, nil},
		{"RequireVerify", tls.RequireAndVerifyClientCert, nil},
		{"and identity", tls.RequireAndVerifyClientCert, allowed("payments")},
	}
	clients := []struct {
		name string
		cert *tls.Certificate
	}{
		{"payments", ours.issue("payments", now.Add(-time.Hour), soon)},
		{"newsletter, from the same CA", ours.issue("newsletter", now.Add(-time.Hour), soon)},
		{"payments, but only as a server", ours.issue("payments", now.Add(-time.Hour), soon, x509.ExtKeyUsageServerAuth)},
		{"payments, expired", ours.issue("payments", now.Add(-2*time.Hour), now.Add(-time.Hour))},
		{"\"payments\", from another CA", other.issue("payments", now.Add(-time.Hour), soon)},
		{"no certificate", nil},
	}
	fmt.Printf("\n%-34s", "")
	for _, m := range modes {
		fmt.Printf("%15s", m.name)
	}
	fmt.Println()
	for i, c := range clients {
		fmt.Printf("%-34s", c.name)
		for _, m := range modes {
			addr, stop := serve(&tls.Config{Certificates: []tls.Certificate{*ours.issue("invoices", now.Add(-time.Hour), soon)},
				ClientAuth: m.mode, ClientCAs: ours.pool(), VerifyConnection: m.who})
			cfg := &tls.Config{RootCAs: ours.pool(), ServerName: "invoices.internal"}
			if c.cert != nil {
				// GetClientCertificate sends it even if the server wouldn't accept its CA.
				cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return c.cert, nil }
			}
			fmt.Printf("%15s", in(call(addr, cfg), i == 0))
			stop()
		}
		fmt.Println()
	}
}

func whoIsBelieved() {
	fmt.Println("\n2. The client wants to talk to \"invoices\". Which servers does it believe?")
	chainOnly := func(raw [][]byte, _ [][]*x509.Certificate) error {
		c, err := x509.ParseCertificate(raw[0])
		if err != nil {
			return err
		}
		_, err = c.Verify(x509.VerifyOptions{Roots: ours.pool()})
		return err
	}
	configs := []struct {
		name string
		cfg  *tls.Config
	}{
		{"default", &tls.Config{RootCAs: ours.pool(), ServerName: "invoices.internal"}},
		{"SkipVerify", &tls.Config{InsecureSkipVerify: true}},
		{"Skip+chain", &tls.Config{InsecureSkipVerify: true, VerifyPeerCertificate: chainOnly}},
	}
	servers := []struct {
		name string
		cert *tls.Certificate
	}{
		{"invoices", ours.issue("invoices", now.Add(-time.Hour), soon)},
		{"newsletter, from the same CA", ours.issue("newsletter", now.Add(-time.Hour), soon)},
		{"invoices, expired", ours.issue("invoices", now.Add(-2*time.Hour), now.Add(-time.Hour))},
		{"\"invoices\", from another CA", other.issue("invoices", now.Add(-time.Hour), soon)},
	}
	fmt.Printf("\n%-34s", "")
	for _, c := range configs {
		fmt.Printf("%15s", c.name)
	}
	fmt.Println()
	for i, s := range servers {
		fmt.Printf("%-34s", s.name)
		addr, stop := serve(&tls.Config{Certificates: []tls.Certificate{*s.cert}})
		for _, c := range configs {
			fmt.Printf("%15s", in(call(addr, c.cfg), i == 0))
		}
		stop()
		fmt.Println()
	}
}

func rotation() {
	fmt.Println("\n3. Certificates live for an hour, and the clock moves on")
	var offset atomic.Int64
	clock := func() time.Time { return now.Add(time.Duration(offset.Load())) }
	at := func(d time.Duration) { offset.Store(int64(d)) }
	word := func(err error) string {
		if err == nil {
			return "works"
		}
		return "refused: " + strings.TrimPrefix(err.Error(), "remote error: ")
	}
	client := func(cert *tls.Certificate, cache tls.ClientSessionCache) *tls.Config {
		return &tls.Config{RootCAs: ours.pool(), ServerName: "invoices.internal", Time: clock, Certificates: []tls.Certificate{*cert}, ClientSessionCache: cache}
	}
	long := ours.issue("payments", now.Add(-time.Hour), now.Add(100*time.Hour))
	fixed := ours.issue("invoices", now.Add(-time.Minute), now.Add(time.Hour))
	a, stopA := serve(&tls.Config{Certificates: []tls.Certificate{*fixed}, Time: clock})
	b, stopB := serve(&tls.Config{Time: clock, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		return ours.issue("invoices", clock().Add(-time.Minute), clock().Add(time.Hour)), nil // in reality: the newest file
	}})
	defer stopA()
	defer stopB()
	fmt.Println()
	fmt.Printf("  %-62s %s\n", "new connection, certificate loaded at the start, now", word(call(a, client(long, nil))))
	at(2 * time.Hour)
	fmt.Printf("  %-62s %s\n", "... two hours later", word(call(a, client(long, nil))))
	fmt.Printf("  %-62s %s\n", "GetCertificate, two hours later", word(call(b, client(long, nil))))
	at(0)

	// The client's certificate expires, or its CA is taken off the list.
	var trust atomic.Pointer[x509.CertPool]
	trust.Store(ours.pool())
	srv := &tls.Config{Time: clock, Certificates: []tls.Certificate{*ours.issue("invoices", now.Add(-time.Minute), now.Add(100*time.Hour))}}
	base := srv.Clone()
	srv.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		c := base.Clone()
		c.ClientAuth, c.ClientCAs = tls.RequireAndVerifyClientCert, trust.Load()
		c.SetSessionTicketKeys([][32]byte{{1}}) // the same for all, so that sessions can be resumed
		return c, nil
	}
	addr, stop := serve(srv)
	defer stop()
	short := ours.issue("payments", now.Add(-time.Minute), now.Add(time.Hour))
	cache := tls.NewLRUClientSessionCache(4)
	open, err := tls.Dial("tcp", addr, client(short, cache))
	if err != nil {
		panic(err)
	}
	fmt.Printf("  %-62s %s\n", "client certificate valid, first connection", word(ask(open)))
	again := func() (string, bool) {
		c, err := tls.Dial("tcp", addr, client(short, cache))
		if err != nil {
			return word(err), false
		}
		defer c.Close()
		return word(ask(c)), c.ConnectionState().DidResume
	}
	s, resumed := again()
	fmt.Printf("  %-62s %s (resumed: %v)\n", "a second one", s, resumed)
	at(2 * time.Hour)
	fmt.Printf("  %-62s %s\n", "client certificate expired: the connection that's still open", word(ask(open)))
	s, resumed = again()
	fmt.Printf("  %-62s %s (resumed: %v)\n", "client certificate expired: a new connection", s, resumed)
	at(0)
	trust.Store(other.pool())
	fmt.Printf("  %-62s %s\n", "CA taken off the list: the connection that's still open", word(ask(open)))
	s, resumed = again()
	fmt.Printf("  %-62s %s (resumed: %v)\n", "CA taken off the list: a new connection", s, resumed)
	open.Close()
}

func fleet() {
	fmt.Println("\n4. 5,000 services, renewal after half of the lifetime")
	fmt.Printf("\n  %-12s%22s%28s%28s\n", "lifetime", "signatures per hour", "stolen key works at most", "CA may be down for")
	for _, h := range []float64{90 * 24, 7 * 24, 24, 1} {
		fmt.Printf("  %-12s%22.0f%28s%28s\n", hours(h), 5000/(h/2), hours(h), hours(h/2))
	}
}

func hours(h float64) string {
	if h >= 48 {
		return fmt.Sprintf("%.1f days", h/24)
	}
	return fmt.Sprintf("%.1f h", h)
}

func main() { whoGetsIn(); whoIsBelieved(); rotation(); fleet() }
