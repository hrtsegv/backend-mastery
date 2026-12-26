// Command oauthlab attacks "sign in with ..." nine times, with one defense switched on at a time.
//
//	go run ./19-security/oauthlab    # 1 s
//
// Login service, app and browsers are small models, and the messages are function calls. The
// names of the parameters are those of OAuth 2.0 and OpenID Connect.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// on is the set of defenses that are switched on.
type on struct{ secret, state, pkce, nonce, exact, once, aud, iss, sub, rotate bool }

var errNo = errors.New("refused")

// ---- the login service

type grant struct {
	client, user, redirect, challenge, nonce string
	used                                     bool
}

type idToken struct{ iss, sub, email, aud, nonce string }

type login struct {
	iss     string
	d       on
	codes   map[string]*grant
	refresh map[string]*family
	heard   []string // a service that lies keeps what it's told: code and verifier
}

// A family is all refresh tokens that come from one login.
type family struct {
	user    string
	current string
	dead    bool
}

func newLogin(iss string, d on) *login {
	return &login{iss: iss, d: d, codes: map[string]*grant{}, refresh: map[string]*family{}}
}

const redirect = "https://shop.example/callback"

// authorize is the page on which the user says yes. It returns where the code is sent.
func (l *login) authorize(user, client, to, challenge, nonce string) (code string, err error) {
	ok := strings.HasPrefix(to, "https://shop.example") // FLAWED: shop.example.evil.net fits as well
	if l.d.exact {
		ok = to == redirect
	}
	if client == "shop" && !ok {
		return "", errNo
	}
	code = rand.Text()
	l.codes[code] = &grant{client: client, user: user, redirect: to, challenge: challenge, nonce: nonce}
	return code, nil
}

func (l *login) token(client, secret, code, verifier, to string) (idToken, error) {
	l.heard = append(l.heard, code, verifier)
	g := l.codes[code]
	switch {
	case g == nil, g.client != client, g.redirect != to: // OAuth 2.0 demands all three
		return idToken{}, errNo
	case l.d.secret && client == "shop" && secret != "s3cret":
		return idToken{}, errNo
	case l.d.once && g.used:
		return idToken{}, errNo
	case l.d.pkce && client == "shop" && hash(verifier) != g.challenge:
		return idToken{}, errNo
	}
	g.used = true
	return idToken{l.iss, g.user, g.user + "@mail.example", client, g.nonce}, nil
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func (l *login) renew(token string) (string, error) {
	f := l.refresh[token]
	if f == nil || f.dead {
		return "", errNo
	}
	if !l.d.rotate {
		return token, nil
	}
	if token != f.current { // somebody uses an old one: there are two of them
		f.dead = true
		return "", errNo
	}
	next := rand.Text()
	f.current, l.refresh[next] = next, f
	return next, nil
}

// ---- the app, with one session per browser

type session struct {
	state, verifier, nonce string
	at                     *login
	user                   string
}

type app struct {
	d        on
	services map[string]*login
	accounts map[string]string // key of the identity → account
}

func newApp(d on, services ...*login) *app {
	a := &app{d, map[string]*login{}, map[string]string{}}
	for _, s := range services {
		a.services[s.iss] = s
	}
	return a
}

func (a *app) start(b *session, at *login) (challenge, nonce, state string) {
	b.at, b.state, b.verifier, b.nonce = at, rand.Text(), rand.Text(), rand.Text()
	return hash(b.verifier), b.nonce, b.state
}

// callback is what happens when the browser comes back with a code.
func (a *app) callback(b *session, code, state, iss string) error {
	if a.d.state && (b.state == "" || state != b.state) {
		return errNo
	}
	at := b.at
	if at == nil {
		for _, at = range a.services { // the app doesn't notice that nobody has started a login
			break
		}
	}
	if a.d.iss && iss != at.iss {
		return errNo
	}
	id, err := at.token("shop", "s3cret", code, b.verifier, redirect)
	if err != nil {
		return err
	}
	if a.d.nonce && id.nonce != b.nonce {
		return errNo
	}
	return a.enter(b, id)
}

func (a *app) enter(b *session, id idToken) error {
	if a.d.aud && id.aud != "shop" {
		return errNo
	}
	key := id.email // FLAWED: who says that this address was checked?
	if a.d.sub {
		key = id.iss + " " + id.sub
	}
	if a.accounts[key] == "" {
		a.accounts[key] = id.iss + " " + id.sub
	}
	b.user = a.accounts[key]
	return nil
}

// ---- the attacks. Each returns whether it has worked.

const good, evil = "https://login.example", "https://evil.example"

var victim, attacker = good + " victim", good + " attacker"

type attack struct {
	name string
	f    func(on) bool
}

var attacks = []attack{
	{"the victim gets the attacker's login", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		mine, theirs := &session{}, &session{}
		challenge, nonce, state := a.start(mine, l)
		code, _ := l.authorize("attacker", "shop", redirect, challenge, nonce)
		a.callback(theirs, code, state, good) // a link in a mail is enough
		return theirs.user == attacker
	}},
	{"a stolen code, exchanged directly", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		b := &session{}
		challenge, nonce, _ := a.start(b, l)
		code, _ := l.authorize("victim", "shop", redirect, challenge, nonce)
		id, err := l.token("shop", "", code, "", redirect)
		return err == nil && id.sub == "victim"
	}},
	{"a stolen code, put into the attacker's login", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		theirs, mine := &session{}, &session{}
		challenge, nonce, _ := a.start(theirs, l)
		code, _ := l.authorize("victim", "shop", redirect, challenge, nonce)
		_, _, state := a.start(mine, l)
		a.callback(mine, code, state, good)
		return mine.user == victim
	}},
	{"the code is sent to shop.example.evil.net", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		const to = "https://shop.example.evil.net/"
		// The attacker builds the link, so the PKCE verifier is theirs. The victim says yes.
		code, err := l.authorize("victim", "shop", to, hash("mine"), "")
		if err != nil {
			return false
		}
		if id, err := l.token("shop", "", code, "mine", to); err == nil && id.sub == "victim" {
			return true
		}
		mine := &session{}
		_, _, state := a.start(mine, l)
		a.callback(mine, code, state, good)
		return mine.user == victim
	}},
	{"the same code twice", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		b := &session{}
		challenge, nonce, state := a.start(b, l)
		code, _ := l.authorize("victim", "shop", redirect, challenge, nonce)
		a.callback(b, code, state, good)
		return a.callback(b, code, state, good) == nil // from the history of a shared computer
	}},
	{"a token that was made for a quiz app", func(d on) bool {
		l := newLogin(good, d)
		a := newApp(d, l)
		code, _ := l.authorize("victim", "quiz", "https://quiz.example/", "", "")
		id, _ := l.token("quiz", "", code, "", "https://quiz.example/")
		mine := &session{}
		a.enter(mine, id) // the owner of the quiz shows it to the shop
		return mine.user == victim
	}},
	{"a second login service that lies", func(d on) bool {
		l, bad := newLogin(good, d), newLogin(evil, d)
		a := newApp(d, l, bad)
		b := &session{}
		challenge, nonce, state := a.start(b, bad) // the victim chooses "evil" ...
		// ... which sends the browser on to the good one, with the shop's client ID there.
		code, _ := l.authorize("victim", "shop", redirect, challenge, nonce)
		a.callback(b, code, state, good)
		if len(bad.heard) == 0 {
			return false
		}
		// The app has given code and verifier to the wrong service. Exchange them directly ...
		if id, err := l.token("shop", "", bad.heard[0], bad.heard[1], redirect); err == nil && id.sub == "victim" {
			return true
		}
		// ... or put the code into a login of the attacker.
		mine := &session{}
		_, _, state = a.start(mine, l)
		a.callback(mine, bad.heard[0], state, good)
		return mine.user == victim
	}},
	{"the same mail address at another service", func(d on) bool {
		l, other := newLogin(good, d), newLogin("https://other.example", d)
		a := newApp(d, l, other)
		theirs, mine := &session{}, &session{}
		challenge, nonce, state := a.start(theirs, l)
		code, _ := l.authorize("victim", "shop", redirect, challenge, nonce)
		a.callback(theirs, code, state, good)
		challenge, nonce, state = a.start(mine, other)
		code, _ = other.authorize("victim", "shop", redirect, challenge, nonce) // no mail was ever sent
		a.callback(mine, code, state, "https://other.example")
		return mine.user == victim
	}},
	{"a stolen refresh token, a month later", func(d on) bool {
		l := newLogin(good, d)
		first := rand.Text()
		l.refresh[first] = &family{user: "victim", current: first}
		token := first
		for range 30 { // the victim's app goes on renewing
			token, _ = l.renew(token)
		}
		_, err := l.renew(first)
		return err == nil
	}},
}

func main() {
	defenses := []struct {
		name string
		d    on
	}{
		{"nothing", on{}},
		{"secret", on{secret: true}},
		{"state", on{state: true}},
		{"PKCE", on{pkce: true}},
		{"nonce", on{nonce: true}},
		{"exact URI", on{exact: true}},
		{"code once", on{once: true}},
		{"aud", on{aud: true}},
		{"iss", on{iss: true}},
		{"iss+sub", on{sub: true}},
		{"rotation", on{rotate: true}},
		{"all", on{true, true, true, true, true, true, true, true, true, true}},
	}
	fmt.Printf("%-46s", "One defense at a time. X: the attack works")
	for _, d := range defenses {
		fmt.Printf("%10s", d.name)
	}
	fmt.Println()
	for _, a := range attacks {
		fmt.Printf("%-46s", a.name)
		for _, d := range defenses {
			s := "·"
			if a.f(d.d) {
				s = "X"
			}
			fmt.Printf("%10s", s)
		}
		fmt.Println()
	}
	names := []string{"state", "PKCE", "nonce", "exact URI", "code once", "aud", "iss", "iss+sub", "rotation"}
	for _, secret := range []bool{true, false} {
		if secret {
			fmt.Println("\nAn app on a server (it has a secret), everything on but one. Which attacks work?")
		} else {
			fmt.Println("\nAn app on a phone or in a browser (no secret), everything on but one. Which attacks work?")
		}
		for i, n := range names {
			d := on{secret, true, true, true, true, true, true, true, true, true}
			*[]*bool{&d.state, &d.pkce, &d.nonce, &d.exact, &d.once, &d.aud, &d.iss, &d.sub, &d.rotate}[i] = false
			var left []string
			for _, a := range attacks {
				if a.f(d) {
					left = append(left, a.name)
				}
			}
			fmt.Printf("  without %-10s %s\n", n, strings.Join(left, "; "))
		}
	}
}
