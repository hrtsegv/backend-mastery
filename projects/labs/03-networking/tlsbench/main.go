// tlsbench measures what TLS costs: full handshake vs. resumed handshake
// (time and round trips), and bulk throughput over TLS vs. plaintext on
// loopback. Uses an in-process server with a self-signed certificate.
//
//	go run ./03-networking/tlsbench
//	tc qdisc add dev lo root netem delay 25ms; go run ./03-networking/tlsbench; tc qdisc del dev lo root
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"time"
)

func main() {
	cert := selfSigned()
	srvCfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	ln, _ := tls.Listen("tcp", "127.0.0.1:9003", srvCfg)
	go serve(ln)
	plain, _ := net.Listen("tcp", "127.0.0.1:9004")
	go serve(plain)

	// A dedicated handshake server that writes one byte after the handshake.
	// The client must read that byte so that Go's TLS layer processes the
	// TLS 1.3 NewSessionTicket the server sends post-handshake — without a
	// read, nothing is cached and resumption never happens (an instructive
	// subtlety in its own right).
	hln, _ := tls.Listen("tcp", "127.0.0.1:9005", srvCfg)
	go func() {
		for {
			c, err := hln.Accept()
			if err != nil {
				return
			}
			go func() {
				c.(*tls.Conn).Handshake() // send the ticket promptly
				c.Write([]byte("x"))
				time.Sleep(50 * time.Millisecond)
				c.Close()
			}()
		}
	}()

	fmt.Println("== handshakes (client sees) ==")
	cache := tls.NewLRUClientSessionCache(8)
	for i, label := range []string{"full handshake (no session)", "resumed (session ticket)", "resumed again"} {
		cfg := &tls.Config{InsecureSkipVerify: true, ClientSessionCache: cache, MinVersion: tls.VersionTLS12}
		start := time.Now()
		c, err := tls.Dial("tcp", "127.0.0.1:9005", cfg)
		if err != nil {
			panic(err)
		}
		el := time.Since(start)
		st := c.ConnectionState()
		fmt.Printf("%d) %-28s %8v  version=%s suite=%s resumed=%v\n", i+1, label, el.Round(10*time.Microsecond),
			tls.VersionName(st.Version), tls.CipherSuiteName(st.CipherSuite), st.DidResume)
		c.Read(make([]byte, 1)) // process the NewSessionTicket → cache it for next time
		c.Close()
	}

	fmt.Println("\n== TCP connect alone, for comparison ==")
	start := time.Now()
	c, _ := net.Dial("tcp", "127.0.0.1:9004")
	fmt.Printf("   plaintext connect             %8v\n", time.Since(start).Round(10*time.Microsecond))
	c.Close()

	fmt.Println("\n== bulk throughput, 256 MiB over loopback ==")
	throughput("plaintext", func() net.Conn { c, _ := net.Dial("tcp", "127.0.0.1:9004"); return c })
	throughput("TLS 1.3  ", func() net.Conn {
		c, _ := tls.Dial("tcp", "127.0.0.1:9003", &tls.Config{InsecureSkipVerify: true, ClientSessionCache: cache})
		return c
	})
}

func serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() { io.Copy(io.Discard, c); c.Close() }()
	}
}

func throughput(label string, dial func() net.Conn) {
	c := dial()
	buf := make([]byte, 256<<10)
	const total = 256 << 20
	start := time.Now()
	for sent := 0; sent < total; {
		n, err := c.Write(buf)
		if err != nil {
			panic(err)
		}
		sent += n
	}
	c.Close()
	el := time.Since(start)
	fmt.Printf("   %s  %6.0f MB/s  (%v)\n", label, float64(total)/el.Seconds()/1e6, el.Round(time.Millisecond))
}

func selfSigned() tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "lab"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
