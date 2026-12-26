// Command holder uses a secret in one of several ways, forgets it, and then waits, so that
// secretlab can look for it in this process's memory.
package main

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
)

var sink [32]byte

func sign(key []byte) {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("a message"))
	copy(sink[:], h.Sum(nil))
}

func read(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return b
}

func use(way, path, url string) {
	switch way {
	case "env":
		sign([]byte(os.Getenv("SECRET")))
		os.Unsetenv("SECRET")
	case "string":
		s := string(read(path))
		sign([]byte(s))
	case "json":
		var c struct{ Password string }
		if err := json.Unmarshal(read(path+".json"), &c); err != nil {
			panic(err)
		}
		sign([]byte(c.Password))
	case "http":
		r, _ := http.NewRequest("GET", url, nil)
		r.Header.Set("Authorization", "Bearer "+string(read(path)))
		if a, err := http.DefaultClient.Do(r); err == nil {
			io.Copy(io.Discard, a.Body)
			a.Body.Close()
		}
	case "clear":
		b := read(path)
		sign(b)
		clear(b)
	case "secret.Do":
		do(func() {
			b := read(path)
			sign(b)
		})
	}
}

func main() {
	in := bufio.NewReader(os.Stdin)
	use(os.Args[1], os.Args[2], os.Args[3])
	fmt.Println("used")
	in.ReadString('\n')
	for range 3 {
		runtime.GC()
	}
	fmt.Println("collected")
	in.ReadString('\n')
}
