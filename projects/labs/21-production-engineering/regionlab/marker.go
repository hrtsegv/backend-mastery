package main

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/quotedprintable"
	"net/url"
	"regexp"
	"strings"
)

// A customer who doesn't exist. The word in the address occurs nowhere else in the world.
const (
	rare     = "marker7f3aq"
	email    = "Zoe." + rare + "@example.com"
	name     = "Zoë Marker"
	customer = "48213907"
)

// signUp is what an ordinary service leaves behind in other places when somebody creates an account.
// All of these end up in a region in which this customer's data has no business.
func signUp() map[string][]byte {
	body, err := json.Marshal(map[string]string{"email": email, "name": name, "city": "Lyon"})
	check(err)
	out := map[string][]byte{}

	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("account created", "email", email)
	out["central logs"] = logs.Bytes()

	out["access log of the proxy"] = []byte("GET /check?email=" + url.QueryEscape(email) + " 200 12ms\n")

	out["label of a metric"] = []byte(`http_requests_total{path="/users/` + strings.ToLower(email) + `/orders"} 1` + "\n")

	report, err := json.Marshal(struct { // a []byte becomes base64 in JSON
		Error string
		Body  []byte
	}{"timeout after 2 s", body})
	check(err)
	out["error report with the request"] = report

	out["traces, compressed"] = packed(fmt.Sprintf(`{"span":"INSERT","params":[%q,%q]}`, email, name))
	out["backup, compressed"] = packed(fmt.Sprintf("INSERT INTO customers VALUES (%s, '%s', '%s');", customer, email, name))

	var mail bytes.Buffer // lines in e-mails are at most 76 characters long, longer ones are cut
	w := quotedprintable.NewWriter(&mail)
	_, err = fmt.Fprintf(w, "Hello %s, welcome! You can log in at any time with your address %s and your password.", name, email)
	check(err)
	check(w.Close())
	out["copy of the e-mail"] = mail.Bytes()

	out["search index"] = []byte(strings.Join(regexp.MustCompile(`[^\pL\d]+`).Split(strings.ToLower(name+" "+email), -1), "\n"))

	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	out["event for the statistics"] = []byte("signup," + hex.EncodeToString(sum[:]) + ",Lyon\n")
	picture := md5.Sum([]byte(strings.ToLower(email)))
	out["address of the profile picture"] = []byte("https://pictures.example/avatar/" + hex.EncodeToString(picture[:]))
	out["queue"] = []byte(`{"type":"created","customer":` + customer + `,"plan":"basic"}`)
	return out
}

func packed(s string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, err := z.Write([]byte(s))
	check(err)
	check(z.Close())
	return b.Bytes()
}

var base64Text = regexp.MustCompile(`[A-Za-z0-9+/]{24,}={0,2}`)

// readings returns the content as it is, and everything that can be unpacked from it.
func readings(content []byte) [][]byte {
	all := [][]byte{content}
	if z, err := gzip.NewReader(bytes.NewReader(content)); err == nil {
		if b, err := io.ReadAll(z); err == nil {
			all = append(all, readings(b)...)
		}
	}
	for _, run := range base64Text.FindAll(content, -1) {
		if b, err := base64.StdEncoding.DecodeString(string(run)); err == nil {
			all = append(all, b)
		}
	}
	if b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(content))); err == nil {
		all = append(all, b)
	}
	return all
}

func marker() {
	contains := func(content []byte, words ...string) bool {
		low := bytes.ToLower(content)
		for _, w := range words {
			if bytes.Contains(low, []byte(strings.ToLower(w))) {
				return true
			}
		}
		return false
	}
	sum, picture := sha256.Sum256([]byte(strings.ToLower(email))), md5.Sum([]byte(strings.ToLower(email)))
	searches := []struct {
		name string
		find func([]byte) bool
	}{
		{"the address", func(b []byte) bool { return bytes.Contains(b, []byte(email)) }},
		{"the rare word", func(b []byte) bool { return contains(b, rare) }},
		{"+ unpacked", func(b []byte) bool {
			for _, r := range readings(b) {
				if contains(r, rare) {
					return true
				}
			}
			return false
		}},
		{"+ derived", func(b []byte) bool {
			for _, r := range readings(b) {
				if contains(r, rare, hex.EncodeToString(sum[:]), hex.EncodeToString(picture[:]), customer) {
					return true
				}
			}
			return false
		}},
	}
	left := signUp()
	order := []string{"central logs", "access log of the proxy", "label of a metric", "search index", "error report with the request",
		"traces, compressed", "backup, compressed", "copy of the e-mail", "event for the statistics", "address of the profile picture", "queue"}
	fmt.Printf("%-34s", "Left in the wrong region")
	for _, s := range searches {
		fmt.Printf(" %14s", s.name)
	}
	fmt.Println()
	found := make([]int, len(searches))
	for _, place := range order {
		fmt.Printf("%-34s", place)
		for i, s := range searches {
			mark := "–"
			if s.find(left[place]) {
				mark = "found"
				found[i]++
			}
			fmt.Printf(" %14s", mark)
		}
		fmt.Println()
	}
	fmt.Printf("%-34s", "together")
	for _, f := range found {
		fmt.Printf(" %14s", fmt.Sprintf("%d of %d", f, len(order)))
	}
	fmt.Println()
}
