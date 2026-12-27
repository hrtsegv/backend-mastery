// Rotatelab is about secrets and dates in operation. Needs Docker.
//
//	go run ./21-production-engineering/rotatelab image      where a secret from the build stays
//	go run ./21-production-engineering/rotatelab password   a new database password, under load
//	go run ./21-production-engineering/rotatelab calendar   certificates by hand and by a job
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/internal/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	parts := map[string]func(){"image": image, "password": password, "calendar": calendar}
	if len(os.Args) != 2 || parts[os.Args[1]] == nil {
		fmt.Println("Which part: image, password or calendar?")
		os.Exit(2)
	}
	parts[os.Args[1]]()
}

var cleanup = func() {}

func check(err error) {
	if err != nil {
		fmt.Println(err)
		cleanup()
		os.Exit(1)
	}
}

// image builds five images that need a token while they're built, and searches for it in
// everything that somebody can see who has the image.
func image() {
	const base, token = "busybox:1.37", "token-4711-for-the-private-registry"
	dir, err := os.MkdirTemp("", "rotatelab")
	check(err)
	defer os.RemoveAll(dir)
	check(os.WriteFile(filepath.Join(dir, "token"), []byte(token), 0o600))
	fmt.Printf("%-46s %9s %9s %9s\n", "The token is used for one step of the build", "history", "inspect", "layers")
	for i, w := range []struct {
		name, file string
		args       []string
	}{
		{"ENV TOKEN=...", "FROM " + base + "\nENV TOKEN=" + token + "\nRUN echo $TOKEN | md5sum > /result\n", nil},
		{"ARG TOKEN, docker build --build-arg", "FROM " + base + "\nARG TOKEN\nRUN echo $TOKEN | md5sum > /result\n",
			[]string{"--build-arg", "TOKEN=" + token}},
		{"COPY token, and RUN rm token afterwards", "FROM " + base + "\nCOPY token /token\nRUN md5sum /token > /result\nRUN rm /token\n", nil},
		{"ARG in a first stage, only the result is copied", "FROM " + base + " AS build\nARG TOKEN\nRUN echo $TOKEN | md5sum > /result\n" +
			"FROM " + base + "\nCOPY --from=build /result /result\n", []string{"--build-arg", "TOKEN=" + token}},
		{"RUN --mount=type=secret", "FROM " + base + "\nRUN --mount=type=secret,id=token md5sum /run/secrets/token > /result\n",
			[]string{"--secret", "id=token,src=" + filepath.Join(dir, "token")}},
	} {
		name := fmt.Sprintf("bem21-rotate:%d", i)
		file := filepath.Join(dir, "Dockerfile")
		check(os.WriteFile(file, []byte(w.file), 0o600))
		out, err := exec.Command("docker", append(append([]string{"build", "-q", "-t", name, "-f", file}, w.args...), dir)...).CombinedOutput()
		if err != nil {
			check(fmt.Errorf("%w %s", err, out))
		}
		history, err := exec.Command("docker", "history", "--no-trunc", name).Output()
		check(err)
		inspect, err := exec.Command("docker", "image", "inspect", name).Output()
		check(err)
		saved, err := exec.Command("docker", "save", name).Output()
		check(err)
		found := func(b bool) string {
			if b {
				return "THERE"
			}
			return "–"
		}
		fmt.Printf("%-46s %9s %9s %9s\n", w.name, found(bytes.Contains(history, []byte(token))),
			found(bytes.Contains(inspect, []byte(token))), found(inLayers(saved, []byte(token))))
		exec.Command("docker", "rmi", name).Run()
	}
}

// inLayers looks into every file of an image, layer by layer, also into those that a later layer
// has deleted. The descriptions of the image aren't counted.
func inLayers(b, token []byte) bool {
	if z, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
		if b, err = io.ReadAll(z); err != nil {
			return false
		}
	}
	for t := tar.NewReader(bytes.NewReader(b)); ; {
		h, err := t.Next()
		if err != nil {
			return false
		}
		data, _ := io.ReadAll(t)
		if len(data) > 262 && (string(data[257:262]) == "ustar" || data[0] == 0x1f) {
			if inLayers(data, token) {
				return true
			}
		} else if bytes.Contains(data, token) && !strings.HasPrefix(h.Name, "blobs/") && !strings.HasSuffix(h.Name, ".json") {
			return true
		}
	}
}

// login is what an instance reads from its file.
type login struct{ user, password string }

// password changes the password of a running service. Ten instances with a pool each. A connection
// lives for 8 to 10 seconds here. In pgx, the default is one hour.
func password() {
	const (
		instances = 10
		rate      = 500
		life      = 8 * time.Second
		change    = 2 * time.Second
		total     = 16 * time.Second
	)
	ctx := context.Background()
	server, err := pg.Start(ctx, true, "-c", "max_connections=300")
	check(err)
	cleanup = server.Stop
	defer cleanup()
	admin, err := pgx.Connect(ctx, server.URL("postgres"))
	check(err)
	defer admin.Close(ctx)
	var mu sync.Mutex
	sql := func(q string) {
		mu.Lock()
		defer mu.Unlock()
		_, err := admin.Exec(ctx, q)
		check(err)
	}
	fmt.Printf("%d instances, %d requests/s for %v. The change is after %v. A connection lives for %v,\n", instances, rate, total, change, life)
	fmt.Printf("and a new file arrives at the instances within 2 s\n\n")
	fmt.Printf("%-58s %7s %18s %14s\n", "", "failed", "first one after", "at the end")
	ways := []struct {
		name  string
		reads bool // the program reads its file for every new connection
		// steps gets a function that writes the file. It returns when all instances have it.
		// a and b are the users of this service.
		steps func(a, b string, file func(login))
	}{
		{"new password; the program has read the old one at its start", false, func(a, b string, file func(login)) {
			sql("ALTER ROLE " + a + " PASSWORD 'new'")
			file(login{a, "new"})
		}},
		{"new password, then a new file, read for each connection", true, func(a, b string, file func(login)) {
			sql("ALTER ROLE " + a + " PASSWORD 'new'")
			file(login{a, "new"})
		}},
		{"new file, then the new password", true, func(a, b string, file func(login)) {
			file(login{a, "new"})
			sql("ALTER ROLE " + a + " PASSWORD 'new'")
		}},
		{"a second user; the first one is locked at once", true, func(a, b string, file func(login)) {
			sql("ALTER ROLE " + b + " LOGIN PASSWORD 'new'")
			go file(login{b, "new"})
			sql("ALTER ROLE " + a + " NOLOGIN")
		}},
		{"a second user; the first one is locked when all have the file", true, func(a, b string, file func(login)) {
			sql("ALTER ROLE " + b + " LOGIN PASSWORD 'new'")
			file(login{b, "new"})
			sql("ALTER ROLE " + a + " NOLOGIN")
		}},
	}
	rows := make([]string, len(ways))
	run := func(n int) {
		w, a, b := ways[n], fmt.Sprint("a", n), fmt.Sprint("b", n)
		sql("CREATE ROLE " + a + " LOGIN PASSWORD 'old'")
		sql("CREATE ROLE " + b + " NOLOGIN")
		files := make([]atomic.Pointer[login], instances)
		pools := make([]*pgxpool.Pool, instances)
		for i := range pools {
			files[i].Store(&login{a, "old"})
			conf, err := pgxpool.ParseConfig(server.URL("postgres"))
			check(err)
			conf.MaxConns, conf.MinConns = 4, 2
			conf.MaxConnLifetime, conf.MaxConnLifetimeJitter = life, 2*time.Second
			start := *files[i].Load()
			conf.BeforeConnect = func(_ context.Context, c *pgx.ConnConfig) error {
				l := start
				if w.reads {
					l = *files[i].Load()
				}
				c.User, c.Password = l.user, l.password
				return nil
			}
			pools[i], err = pgxpool.NewWithConfig(ctx, conf)
			check(err)
			// The instances don't start at the same moment, so their connections aren't equally old.
			time.Sleep(life / instances)
		}
		file := func(l login) {
			var wg sync.WaitGroup
			for i := range files {
				wg.Go(func() { time.Sleep(time.Duration(rand.IntN(2000)) * time.Millisecond); files[i].Store(&l) })
			}
			wg.Wait()
		}
		var failed atomic.Int32
		var first, last atomic.Int64
		perSecond := make([]atomic.Int32, int(total.Seconds()))
		var wg sync.WaitGroup
		began := time.Now()
		time.AfterFunc(change, func() { w.steps(a, b, file) })
		for i := range int(total.Seconds() * rate) {
			at := began.Add(time.Duration(i) * time.Second / rate)
			time.Sleep(time.Until(at))
			wg.Go(func() {
				c, cancel := context.WithTimeout(ctx, time.Second)
				defer cancel()
				if _, err := pools[rand.IntN(instances)].Exec(c, "SELECT pg_sleep(0.005)"); err != nil {
					failed.Add(1)
					perSecond[int(at.Sub(began).Seconds())].Add(1)
					first.CompareAndSwap(0, int64(at.Sub(began)-change))
					last.Store(int64(at.Sub(began)))
				}
			})
		}
		wg.Wait()
		when, end := "–", "works"
		if failed.Load() > 0 {
			when = fmt.Sprintf("%.1f s", time.Duration(first.Load()).Seconds())
			if time.Duration(last.Load()) > total-200*time.Millisecond {
				end = "NOTHING WORKS"
			}
		}
		rows[n] = fmt.Sprintf("%-58s %7d %18s %14s", w.name, failed.Load(), when, end)
		if n == 0 {
			rows[n] += "\n    failed per second after the change:"
			for i := int(change.Seconds()); i < len(perSecond); i++ {
				rows[n] += fmt.Sprintf(" %d", perSecond[i].Load())
			}
		}
		for _, p := range pools {
			p.Close()
		}
	}
	var all sync.WaitGroup
	for n := range ways {
		all.Go(func() { run(n) })
	}
	all.Wait()
	fmt.Println(strings.Join(rows, "\n"))
	// What about somebody who's already logged in?
	sql("CREATE ROLE a LOGIN PASSWORD 'stolen'")
	thief, err := pgx.Connect(ctx, strings.Replace(server.URL("postgres"), "postgres:lab@", "a:stolen@", 1))
	check(err)
	sql("ALTER ROLE a PASSWORD 'changed'")
	var who string
	err = thief.QueryRow(ctx, "SELECT current_user").Scan(&who)
	fmt.Printf("\nA connection that was open before the password was changed: still works = %v\n", err == nil)
	sql("ALTER ROLE a NOLOGIN")
	err = thief.QueryRow(ctx, "SELECT current_user").Scan(&who)
	fmt.Printf("... after NOLOGIN: %v\n", err == nil)
	sql("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'a'")
	err = thief.QueryRow(ctx, "SELECT current_user").Scan(&who)
	fmt.Printf("... after pg_terminate_backend: %v\n", err == nil)
}

// calendar plays five years with 60 certificates, many times.
func calendar() {
	const certificates, years, runs = 60, 5, 400
	fmt.Printf("%d certificates. Per year:\n\n%-62s %10s %9s %8s\n", certificates, "", "renewals", "outages", "work")
	for _, w := range []struct {
		name     string
		days     int
		interval int     // renewed after so many days
		forgets  float64 // by hand: this share isn't renewed in time
		breaks   float64 // a job stops working for good: chance per certificate and year
		alarm    int     // days left at which an alarm goes off, 0: none
	}{
		{"398 days, by hand", 398, 368, 0.03, 0, 0},
		{"47 days, by hand", 47, 37, 0.03, 0, 0},
		{"47 days, a job after two thirds, nobody watches the job", 47, 31, 0, 0.05, 0},
		{"47 days, a job after two thirds, an alarm at 10 days left", 47, 31, 0, 0.05, 10},
		{"45 days, a job that was written for 90: every 60 days", 45, 60, 0, 0, 0},
	} {
		renewals, outages, work := 0, 0, 0.0
		for range certificates * runs {
			broken := false
			for day := 0; day < 365*years; {
				if w.interval > w.days {
					outages++
					day += w.days
					work += 2
					renewals++
					continue
				}
				if !broken && rand.Float64() < w.breaks*float64(w.interval)/365 {
					broken = true
				}
				renewals++
				if w.forgets > 0 {
					work += 0.33
				}
				switch {
				case w.forgets > 0 && rand.Float64() < w.forgets,
					broken && (w.alarm == 0 || rand.Float64() < 0.03): // somebody overlooks the alarm
					outages++
					work += 2
					broken = false // now somebody has repaired it
				case broken:
					work++
					broken = false
				}
				day += w.interval
			}
		}
		per := func(n float64) float64 { return n / years / runs }
		fmt.Printf("%-62s %10.0f %9.1f %6.0f h\n", w.name, per(float64(renewals)), per(float64(outages)), per(work))
	}
}
