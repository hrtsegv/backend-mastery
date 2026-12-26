package main

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// FLAWED: do not copy. This is the program from the checkpoint. fixed.go has the repaired one.

type claims struct {
	Issuer  string `json:"iss"`
	Subject string `json:"sub"` // the customer
	Expires int64  `json:"exp"`
}

type transfer struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Cents   int64  `json:"cents"`
	Webhook string `json:"webhook"` // is called when the transfer is done
}

type Bank struct {
	mu      sync.Mutex
	balance map[string]int64
	owner   map[string]string // account → customer
	reports map[string]string // number → text
	today   map[string]int64  // account → sent today
	limit   int64
	partner []byte // shared with the partner bank
	log     *slog.Logger
	client  *http.Client
	audit   func(who string, t transfer) // writes to the database, which takes a while
}

// user checks the token. The key comes from the service that has issued it.
func (b *Bank) user(r *http.Request) (string, error) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	part := strings.Split(token, ".")
	if len(part) != 3 {
		return "", fmt.Errorf("not a token: %q", token)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(part[1])
	sig, _ := base64.RawURLEncoding.DecodeString(part[2])
	var c claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", err
	}
	res, err := b.client.Get(c.Issuer + "/key")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	key, _ := io.ReadAll(io.LimitReader(res.Body, 100))
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, []byte(part[0]+"."+part[1]), sig) {
		return "", fmt.Errorf("wrong signature in %q", token)
	}
	if time.Now().Unix() > c.Expires {
		return "", fmt.Errorf("expired")
	}
	return c.Subject, nil
}

func (b *Bank) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /balance", b.getBalance)
	mux.HandleFunc("GET /reports/{number}", b.getReport)
	mux.HandleFunc("POST /transfers", b.postTransfer)
	mux.HandleFunc("POST /partner/credits", b.postCredit)
	return mux
}

func (b *Bank) getBalance(w http.ResponseWriter, r *http.Request) {
	who, err := b.user(r)
	if err != nil {
		b.log.Warn("login failed", "err", err)
		http.Error(w, "log in first", http.StatusUnauthorized)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.owner[r.URL.Query().Get("account")] != who {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	for _, a := range r.URL.Query()["account"] {
		fmt.Fprintf(w, "%s %d\n", a, b.balance[a])
	}
}

func (b *Bank) getReport(w http.ResponseWriter, r *http.Request) {
	if _, err := b.user(r); err != nil {
		http.Error(w, "log in first", http.StatusUnauthorized)
		return
	}
	text, ok := b.reports[r.PathValue("number")]
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	io.WriteString(w, text)
}

func (b *Bank) postTransfer(w http.ResponseWriter, r *http.Request) {
	who, err := b.user(r)
	if err != nil {
		http.Error(w, "log in first", http.StatusUnauthorized)
		return
	}
	var t transfer
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&t); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	ok := b.owner[t.From] == who && b.balance[t.From] >= t.Cents && b.today[t.From]+t.Cents <= b.limit
	b.mu.Unlock()
	if !ok {
		http.Error(w, "refused", http.StatusConflict)
		return
	}
	b.audit(who, t)
	b.mu.Lock()
	b.balance[t.From] -= t.Cents
	b.balance[t.To] += t.Cents
	b.today[t.From] += t.Cents
	b.mu.Unlock()
	if t.Webhook != "" {
		res, err := b.client.Post(t.Webhook, "application/json", strings.NewReader(`{"done":true}`))
		if err != nil {
			fmt.Fprintf(w, "transferred, but: %v\n", err)
			return
		}
		defer res.Body.Close()
		answer, _ := io.ReadAll(io.LimitReader(res.Body, 1000))
		fmt.Fprintf(w, "transferred, webhook says: %s\n", answer)
	}
}

// postCredit is called by the partner bank, which signs the body.
func (b *Bank) postCredit(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	h := hmac.New(sha256.New, b.partner)
	h.Write(body)
	if !hmac.Equal([]byte(hex.EncodeToString(h.Sum(nil))), []byte(r.Header.Get("Signature"))) {
		http.Error(w, "wrong signature", http.StatusUnauthorized)
		return
	}
	var t transfer
	if err := json.Unmarshal(body, &t); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.balance[t.To] += t.Cents
}
