package main

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Fixed is the repaired program.
type Fixed struct {
	mu      sync.Mutex
	balance map[string]int64
	owner   map[string]string
	reports map[string]string
	of      map[string]string // report → customer
	today   map[string]int64
	done    map[string]bool // ids of transfers and credits; in reality with a UNIQUE constraint
	limit   int64
	partner []byte
	issuer  string                                           // from the configuration, not from the token
	key     func(context.Context) (ed25519.PublicKey, error) // asks the issuer, and keeps the answer
	log     *slog.Logger
	client  *http.Client // only for foreign addresses, see outside
	audit   func(who string, t transfer)
}

type strictClaims struct {
	claims
	Audience string `json:"aud"`
}

var errLogin = errors.New("log in first")

func (b *Fixed) user(r *http.Request) (string, error) {
	part := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
	if len(part) != 3 {
		return "", errLogin
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(part[1])
	sig, err2 := base64.RawURLEncoding.DecodeString(part[2])
	key, err3 := b.key(r.Context())
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", err // none of them contains the token
	}
	if !ed25519.Verify(key, []byte(part[0]+"."+part[1]), sig) {
		return "", errors.New("wrong signature")
	}
	var c strictClaims
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", errors.New("claims can't be read")
	}
	if c.Issuer != b.issuer || c.Audience != "bank" || time.Now().Unix() > c.Expires || c.Subject == "" {
		return "", errors.New("not for us, or expired")
	}
	return c.Subject, nil
}

// handle asks who it is, once for all.
func (b *Fixed) handle(f func(who string, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, err := b.user(r)
		if err != nil {
			b.log.Warn("login failed", "err", err)
			http.Error(w, errLogin.Error(), http.StatusUnauthorized)
			return
		}
		f(who, w, r)
	}
}

func (b *Fixed) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /balance", b.handle(func(who string, w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		accounts := r.URL.Query()["account"]
		for _, a := range accounts {
			if b.owner[a] != who {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
		for _, a := range accounts {
			fmt.Fprintf(w, "%s %d\n", a, b.balance[a])
		}
	}))
	mux.HandleFunc("GET /reports/{number}", b.handle(func(who string, w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("number")
		if b.of[n] != who {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		io.WriteString(w, b.reports[n])
	}))
	mux.HandleFunc("POST /transfers", b.handle(b.postTransfer))
	mux.HandleFunc("POST /partner/credits", b.postCredit)
	return mux
}

func (b *Fixed) postTransfer(who string, w http.ResponseWriter, r *http.Request) {
	var t transfer
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&t); err != nil || t.Cents <= 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Check and change belong together. In reality, that's one transaction.
	b.mu.Lock()
	_, known := b.owner[t.To]
	ok := known && b.owner[t.From] == who && b.balance[t.From] >= t.Cents && b.today[t.From]+t.Cents <= b.limit
	if ok {
		b.balance[t.From] -= t.Cents
		b.balance[t.To] += t.Cents
		b.today[t.From] += t.Cents
	}
	b.mu.Unlock()
	if !ok {
		http.Error(w, "refused", http.StatusConflict)
		return
	}
	b.audit(who, t)
	if t.Webhook != "" {
		if res, err := b.client.Post(t.Webhook, "application/json", strings.NewReader(`{"done":true}`)); err == nil {
			res.Body.Close()
		}
	}
	fmt.Fprintln(w, "transferred") // whatever the webhook has said
}

func (b *Fixed) postCredit(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	h := hmac.New(sha256.New, b.partner)
	h.Write(body)
	if !hmac.Equal([]byte(hex.EncodeToString(h.Sum(nil))), []byte(r.Header.Get("Signature"))) {
		http.Error(w, "wrong signature", http.StatusUnauthorized)
		return
	}
	var t transfer
	if err := json.Unmarshal(body, &t); err != nil || t.ID == "" || t.Cents <= 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done[t.ID] { // the id is within the signed body; a repetition gets the same answer
		return
	}
	b.done[t.ID] = true
	b.balance[t.To] += t.Cents
}

// outside is a client that only connects to public addresses, whatever name led there.
func outside() *http.Client {
	d := &net.Dialer{Timeout: 2 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(addr)
		if err != nil {
			return err
		}
		if ip := a.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() { // the complete list: ssrflab
			return errors.New("not a public address")
		}
		return nil
	}}
	return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: d.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func sign(key []byte, body string) string {
	h := hmac.New(sha256.New, key)
	io.WriteString(h, body)
	return hex.EncodeToString(h.Sum(nil))
}
