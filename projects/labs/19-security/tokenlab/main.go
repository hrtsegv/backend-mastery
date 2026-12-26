// Command tokenlab shows forged, old and foreign tokens to four ways of checking them.
//
//	go run ./19-security/tokenlab    # 5 s
package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	issuer = "https://login.shop.example"
	me     = "https://invoices.shop.example"
)

var (
	key, _     = rsa.GenerateKey(rand.Reader, 2048) // the login service's key
	foreign, _ = rsa.GenerateKey(rand.Reader, 2048) // the attacker's key
	retired, _ = rsa.GenerateKey(rand.Reader, 2048) // taken out of use a month ago
	publicPEM  = func() []byte {
		b, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
		return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: b})
	}()
	keys = map[string]*rsa.PublicKey{"k2": &key.PublicKey} // what the login service publishes
)

var enc = base64.RawURLEncoding

type m = map[string]any

func claims(change m) m {
	c := m{"iss": issuer, "aud": me, "sub": "customer-7", "iat": time.Now().Unix(),
		"exp": time.Now().Add(10 * time.Minute).Unix(), "sid": "s1"}
	for k, v := range change {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

// raw builds a token by hand, because a good library refuses to build the bad ones.
func raw(header, body m, sign func([]byte) []byte) string {
	h, _ := json.Marshal(header)
	b, _ := json.Marshal(body)
	text := enc.EncodeToString(h) + "." + enc.EncodeToString(b)
	return text + "." + enc.EncodeToString(sign([]byte(text)))
}

func rs(k *rsa.PrivateKey) func([]byte) []byte {
	return func(b []byte) []byte {
		h := sha256.Sum256(b)
		s, _ := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, h[:])
		return s
	}
}

func hs(k []byte) func([]byte) []byte {
	return func(b []byte) []byte { h := hmac.New(sha256.New, k); h.Write(b); return h.Sum(nil) }
}

func header(change m) m {
	h := m{"alg": "RS256", "typ": "at+jwt", "kid": "k2"}
	for k, v := range change {
		h[k] = v
	}
	return h
}

func jwk(k *rsa.PublicKey) m {
	return m{"kty": "RSA", "n": enc.EncodeToString(k.N.Bytes()), "e": enc.EncodeToString(big.NewInt(int64(k.E)).Bytes())}
}

type attack struct{ name, token string }

func attacks() []attack {
	good := raw(header(nil), claims(nil), rs(key))
	part := strings.Split(good, ".")
	other, _ := json.Marshal(claims(m{"sub": "customer-8"}))
	return []attack{
		{"a good token", good},
		{"another customer number, old signature", part[0] + "." + enc.EncodeToString(other) + "." + part[2]},
		{"alg: none, no signature", raw(header(m{"alg": "none"}), claims(nil), func([]byte) []byte { return nil })},
		{"alg: HS256, signed with the public key", raw(header(m{"alg": "HS256"}), claims(nil), hs(publicPEM))},
		{"brings its own key in the header", raw(header(m{"jwk": jwk(&foreign.PublicKey)}), claims(nil), rs(foreign))},
		{"signed with a retired key", raw(header(m{"kid": "k1"}), claims(nil), rs(retired))},
		{"expired yesterday", raw(header(nil), claims(m{"exp": time.Now().Add(-24 * time.Hour).Unix()}), rs(key))},
		{"never expires", raw(header(nil), claims(m{"exp": nil}), rs(key))},
		{"made for the newsletter service", raw(header(nil), claims(m{"aud": "https://news.shop.example"}), rs(key))},
		{"from the test system, same key", raw(header(nil), claims(m{"iss": "https://login.test.example"}), rs(key))},
		{"from the link in a confirmation mail", raw(header(m{"typ": "confirm+jwt"}), claims(nil), rs(key))},
		{"the customer has logged out", raw(header(nil), claims(m{"sid": "s0"}), rs(key))},
	}
}

// byHand does what the header says. FLAWED: do not copy.
func byHand(token string) error {
	p := strings.Split(token, ".")
	if len(p) != 3 {
		return errors.New("three parts")
	}
	var h struct {
		Alg string
		Jwk *struct{ N, E string }
	}
	b, _ := enc.DecodeString(p[0])
	json.Unmarshal(b, &h)
	sig, _ := enc.DecodeString(p[2])
	text := []byte(p[0] + "." + p[1])
	switch h.Alg {
	case "none":
		return nil
	case "HS256":
		if !hmac.Equal(sig, hs(publicPEM)(text)) {
			return errors.New("signature")
		}
	case "RS256":
		k := &key.PublicKey
		if h.Jwk != nil {
			n, _ := enc.DecodeString(h.Jwk.N)
			e, _ := enc.DecodeString(h.Jwk.E)
			k = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		}
		s := sha256.Sum256(text)
		if err := rsa.VerifyPKCS1v15(k, crypto.SHA256, s[:], sig); err != nil {
			return err
		}
	}
	var c struct{ Exp int64 }
	b, _ = enc.DecodeString(p[1])
	json.Unmarshal(b, &c)
	if c.Exp != 0 && time.Now().Unix() > c.Exp {
		return errors.New("expired")
	}
	return nil
}

func lookup(t *jwt.Token) (any, error) {
	if k, ok := keys[fmt.Sprint(t.Header["kid"])]; ok {
		return k, nil
	}
	return nil, errors.New("unknown key")
}

// library is the shortest call that works.
func library(token string) error { _, err := jwt.Parse(token, lookup); return err }

// strict says what it expects. Everything else is refused.
func strict(token string) error {
	t, err := jwt.Parse(token, lookup,
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(me),
		jwt.WithExpirationRequired())
	if err != nil {
		return err
	}
	if typ, _ := t.Header["typ"].(string); !strings.EqualFold(typ, "at+jwt") {
		return fmt.Errorf("typ is %q", typ)
	}
	return nil
}

var sessions = map[string]bool{"s1": true} // s0 has logged out

func withSession(token string) error {
	if err := strict(token); err != nil {
		return err
	}
	c := jwt.MapClaims{}
	jwt.NewParser().ParseUnverified(token, c) // verified by strict, one line above
	if !sessions[fmt.Sprint(c["sid"])] {
		return errors.New("session has ended")
	}
	return nil
}

func forged() {
	checks := []struct {
		name string
		f    func(string) error
	}{{"by hand", byHand}, {"library", library}, {"strict", strict}, {"and session", withSession}}
	fmt.Println("1. Who gets in?")
	fmt.Printf("\n%-42s", "")
	for _, c := range checks {
		fmt.Printf("%13s", c.name)
	}
	fmt.Println()
	wrong := make([]int, len(checks))
	for i, a := range attacks() {
		fmt.Printf("%-42s", a.name)
		for j, c := range checks {
			s := "·"
			if c.f(a.token) == nil {
				s = "IN"
				if i == 0 {
					s = "in"
				} else {
					wrong[j]++
				}
			}
			fmt.Printf("%13s", s)
		}
		fmt.Println()
	}
	fmt.Printf("%-42s", "wrongly let in, of 11")
	for _, w := range wrong {
		fmt.Printf("%13d", w)
	}
	fmt.Println()
}

func costs() {
	fmt.Println("\n2. What does checking cost? One processor, median of 9 rounds")
	fmt.Printf("\n%-12s%14s%14s%14s\n", "", "sign", "check", "token, bytes")
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	edPub, ed, _ := ed25519.GenerateKey(rand.Reader)
	secret := make([]byte, 32)
	rand.Read(secret)
	for _, k := range []struct {
		m         jwt.SigningMethod
		priv, pub any
	}{
		{jwt.SigningMethodHS256, secret, secret},
		{jwt.SigningMethodEdDSA, ed, edPub},
		{jwt.SigningMethodES256, ec, &ec.PublicKey},
		{jwt.SigningMethodRS256, key, &key.PublicKey},
	} {
		tok := jwt.NewWithClaims(k.m, jwt.MapClaims(claims(nil)))
		text, err := tok.SignedString(k.priv)
		if err != nil {
			panic(err)
		}
		sign := each(func() { tok.SignedString(k.priv) })
		check := each(func() {
			if _, err := jwt.Parse(text, func(*jwt.Token) (any, error) { return k.pub, nil }, jwt.WithValidMethods([]string{k.m.Alg()})); err != nil {
				panic(err)
			}
		})
		fmt.Printf("%-12s%14v%14v%14d\n", k.m.Alg(), sign, check, len(text))
	}
	id := rand.Text()
	table := map[[32]byte]bool{sha256.Sum256([]byte(id)): true}
	fmt.Printf("%-12s%14s%14v%14d   (hash of a random ID, then a map)\n", "session ID", "", each(func() {
		if !table[sha256.Sum256([]byte(id))] {
			panic("not found")
		}
	}), len(id))
}

func each(f func()) time.Duration {
	var rounds []time.Duration
	for range 9 {
		n, start := 0, time.Now()
		for time.Since(start) < 30*time.Millisecond {
			f()
			n++
		}
		rounds = append(rounds, time.Since(start)/time.Duration(n))
	}
	for i := range rounds { // insertion sort
		for j := i; j > 0 && rounds[j] < rounds[j-1]; j-- {
			rounds[j], rounds[j-1] = rounds[j-1], rounds[j]
		}
	}
	return rounds[4].Round(10 * time.Nanosecond)
}

func lifetime() {
	const users = 1_000_000 // active at the same time
	fmt.Println("\n3. How long does a stolen token work, and what does a short life cost? 1,000,000 active users")
	fmt.Printf("\n%-14s%22s%26s\n", "token lives", "stolen token works", "renewals per second")
	for _, d := range []time.Duration{30 * 24 * time.Hour, 24 * time.Hour, time.Hour, 15 * time.Minute, 5 * time.Minute, time.Minute} {
		fmt.Printf("%-14s%22s%26.1f\n", span(d), "up to "+span(d), users/d.Seconds())
	}
	const perDay = 50_000 // logouts, new passwords, blocked accounts
	for _, d := range []time.Duration{24 * time.Hour, 15 * time.Minute} {
		n := perDay * d.Hours() / 24
		fmt.Printf("a list of revoked sessions, tokens of %s: %6.0f entries, %.0f KB\n", span(d), n, n*24/1000)
	}
}

func span(d time.Duration) string {
	switch {
	case d > 24*time.Hour:
		return fmt.Sprintf("%.0f days", d.Hours()/24)
	case d >= time.Hour:
		return fmt.Sprintf("%.0f h", d.Hours())
	}
	return fmt.Sprintf("%.0f min", d.Minutes())
}

func main() { forged(); costs(); lifetime() }
