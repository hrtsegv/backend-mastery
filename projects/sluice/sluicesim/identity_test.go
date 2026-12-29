package sluicesim

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SPOILER. Who's speaking? With certificates, the name of a broker and of its cluster comes from the
// certificate, and not from what the other side says about itself.

// identity is what's in a certificate: "broker-2.<cluster>" or "client.<cluster>".
type identity struct{ dir, cluster string }

// WriteCertificates makes a CA for one cluster and a certificate for everybody in it.
func WriteCertificates(dir, cluster string, brokers int) error {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "CA of the test"}, NotBefore: time.Now().Add(-time.Minute),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := writePEM(filepath.Join(dir, "ca.pem"), "CERTIFICATE", der); err != nil {
		return err
	}
	names := []string{"client"}
	for i := range brokers {
		names = append(names, fmt.Sprint("broker-", i+1))
	}
	for i, name := range names {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		c := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 2)), DNSNames: []string{name + "." + cluster}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, c, ca, &key.PublicKey, caKey)
		if err != nil {
			return err
		}
		private, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return err
		}
		if err := errors.Join(writePEM(filepath.Join(dir, name+".pem"), "CERTIFICATE", der), writePEM(filepath.Join(dir, name+".key"), "PRIVATE KEY", private)); err != nil {
			return err
		}
	}
	return nil
}

func writePEM(path, kind string, der []byte) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600)
}

func (i identity) config(name string) (*tls.Config, error) {
	if i.dir == "" {
		return nil, nil
	}
	c, err := tls.LoadX509KeyPair(filepath.Join(i.dir, name+".pem"), filepath.Join(i.dir, name+".key"))
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(filepath.Join(i.dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	return &tls.Config{Certificates: []tls.Certificate{c}, RootCAs: pool, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13}, nil
}

// dial connects to a broker, and makes sure that it's this one. Without certificates, it has to believe.
func (i identity) dial(me, addr string, broker int) (net.Conn, error) {
	c, err := i.config(me)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return net.DialTimeout("tcp", addr, time.Second)
	}
	c.ServerName = fmt.Sprintf("broker-%d.%s", broker, i.cluster)
	return tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", addr, c)
}

// caller says which broker has connected: 0 is a client. said is what it says about itself.
func (i identity) caller(c net.Conn, said int) (int, error) {
	t, ok := c.(*tls.Conn)
	if !ok {
		return said, nil
	}
	name, cluster, _ := strings.Cut(t.ConnectionState().PeerCertificates[0].DNSNames[0], ".")
	if cluster != i.cluster {
		return 0, fmt.Errorf("%s belongs to %s, and this is %s", name, cluster, i.cluster)
	}
	is := 0
	fmt.Sscanf(name, "broker-%d", &is)
	if is != said {
		return 0, fmt.Errorf("%s says that it's broker %d", name, said)
	}
	return is, nil
}
