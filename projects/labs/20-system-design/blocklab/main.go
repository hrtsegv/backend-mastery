// Command blocklab sends the same data through the building blocks of a design: a map, another
// Go process, Redis, PostgreSQL and NATS JetStream. First with one client, then with 64.
//
//	go run ./20-system-design/blocklab    # 55 s, Docker, Linux
//
// The clients and all servers share one computer. So look at the last column first: how much
// CPU time the server needs for one operation. It doesn't depend on how busy the clients are.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
)

const span = 2 * time.Second

var (
	items   = flag.Int("items", 100_000, "how many items there are")
	size    = flag.Int("size", 1024, "bytes per item")
	clients = flag.Int("clients", 64, "how many clients in the second round")
	server  = flag.Bool("serve", false, "be the other Go process (the lab starts it itself)")
)

// ---- measuring

type result struct {
	perSecond float64
	p50, p99  time.Duration
}

// measure lets n clients work for a while. One call of op may do several operations; it
// returns how many.
func measure(n int, op func(worker int, r *rand.Rand) (int, error)) result {
	took := make([][]time.Duration, n)
	done := make([]int, n)
	var wg sync.WaitGroup
	start := time.Now()
	for w := range n {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(1, uint64(w)))
			for time.Since(start) < span {
				t := time.Now()
				k, err := op(w, r)
				if err != nil {
					log.Fatal(err)
				}
				took[w] = append(took[w], time.Since(t))
				done[w] += k
			}
		})
	}
	wg.Wait()
	all := time.Since(start)
	sum := 0
	for _, d := range done {
		sum += d
	}
	d := slices.Concat(took...)
	slices.Sort(d)
	return result{float64(sum) / all.Seconds(), d[len(d)/2], d[len(d)*99/100]}
}

// ---- containers

type container struct {
	id, ip string
}

var running []container

func start(ctx context.Context, args ...string) container {
	out, err := exec.CommandContext(ctx, "docker", append([]string{"run", "--rm", "-d"}, args...)...).Output()
	if err != nil {
		log.Fatal("docker run: ", err, " (this lab needs Docker)")
	}
	c := container{id: strings.TrimSpace(string(out))}
	running = append(running, c)
	// The published port would go through Docker's proxy, which costs more than Redis itself.
	out, err = exec.CommandContext(ctx, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", c.id).Output()
	if err != nil {
		fail(err)
	}
	c.ip = strings.TrimSpace(string(out))
	return c
}

func stopAll() {
	for _, c := range running {
		exec.Command("docker", "rm", "-f", "-v", c.id).Run()
	}
}

func fail(v ...any) {
	stopAll()
	log.Fatal(v...)
}

// cpu returns the CPU time that the container has used so far.
func (c container) cpu() time.Duration {
	for _, p := range []string{"/sys/fs/cgroup/system.slice/docker-" + c.id + ".scope/cpu.stat", "/sys/fs/cgroup/docker/" + c.id + "/cpu.stat"} {
		if b, err := os.ReadFile(p); err == nil {
			var us int64
			fmt.Sscanf(string(b), "usage_usec %d", &us)
			return time.Duration(us) * time.Microsecond
		}
	}
	return 0
}

func processCPU(pid int) time.Duration {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	user, _ := strconv.Atoi(f[11])
	system, _ := strconv.Atoi(f[12])
	return time.Duration(user+system) * 10 * time.Millisecond // clock ticks
}

func wait(what string, try func() error) {
	var err error
	for range 600 {
		if err = try(); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	fail(what, ": ", err)
}

// ---- the other Go process

func serve() {
	data := make([][]byte, *items)
	for i := range data {
		data[i] = value(i)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(l.Addr())
	http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i, err := strconv.Atoi(r.URL.Path[1:])
		if err != nil || i < 0 || i >= *items {
			http.Error(w, "no such item", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(data[i])
	}))
}

func value(i int) []byte {
	b := make([]byte, *size)
	r := rand.New(rand.NewPCG(7, uint64(i)))
	for k := range b {
		b[k] = 'a' + byte(r.IntN(26))
	}
	return b
}

func main() {
	flag.Parse()
	if *server {
		serve()
		return
	}
	log.SetFlags(0)
	ctx := context.Background()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		stopAll()
		os.Exit(1)
	}()
	defer stopAll()

	// ---- start everything
	child := exec.Command(os.Args[0], append([]string{"-serve"}, os.Args[1:]...)...)
	child.Stderr = os.Stderr
	out, _ := child.StdoutPipe()
	if err := child.Start(); err != nil {
		fail(err)
	}
	defer child.Process.Kill()
	line := make([]byte, 64)
	n, _ := out.Read(line)
	addr := "http://" + strings.TrimSpace(string(line[:n])) + "/"

	rc := start(ctx, "redis:8.12.2", "redis-server", "--save", "", "--appendonly", "no")
	pc := start(ctx, "-e", "POSTGRES_PASSWORD=lab", "--shm-size", "256m", "postgres:18.7",
		"-c", "max_connections="+strconv.Itoa(*clients+20), "-c", "shared_buffers=512MB", "-c", "max_wal_size=8GB", "-c", "checkpoint_timeout=30min")
	conf := func(sync string) []string {
		return []string{"nats:2.15.4-alpine", "sh", "-c",
			"printf 'jetstream { store_dir: /data, max_file: 8GB, sync_interval: " + sync + " }' > /tmp/n.conf && exec nats-server -c /tmp/n.conf"}
	}
	nc1 := start(ctx, conf("2m")...)
	nc2 := start(ctx, conf("always")...)

	rdb := redis.NewClient(&redis.Options{Addr: rc.ip + ":6379", PoolSize: *clients})
	wait("redis", func() error { return rdb.Ping(ctx).Err() })
	var pool *pgxpool.Pool
	wait("postgres", func() error {
		cfg, err := pgxpool.ParseConfig("postgres://postgres:lab@" + pc.ip + "/postgres?sslmode=disable")
		if err != nil {
			return err
		}
		cfg.MaxConns = int32(*clients)
		if pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
			return err
		}
		return pool.Ping(ctx)
	})
	stream := func(c container) jetstream.JetStream {
		var js jetstream.JetStream
		wait("nats", func() error {
			con, err := nats.Connect(c.ip)
			if err != nil {
				return err
			}
			js, _ = jetstream.New(con)
			_, err = js.CreateStream(ctx, jetstream.StreamConfig{Name: "S", Subjects: []string{"s"}})
			return err
		})
		return js
	}
	js1, js2 := stream(nc1), stream(nc2)

	// ---- fill them
	local := make(map[int][]byte, *items)
	pipe := rdb.Pipeline()
	for i := range *items {
		local[i] = value(i)
		pipe.Set(ctx, "k"+strconv.Itoa(i), local[i], 0)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		fail(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE item (id bigint PRIMARY KEY, data text NOT NULL);
		CREATE TABLE event (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, data text NOT NULL)`); err != nil {
		fail(err)
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"item"}, []string{"id", "data"}, pgx.CopyFromSlice(*items, func(i int) ([]any, error) {
		return []any{int64(i), string(local[i])}, nil
	})); err != nil {
		fail(err)
	}
	if _, err := pool.Exec(ctx, `VACUUM ANALYZE item`); err != nil {
		fail(err)
	}

	// ---- the operations
	var mu sync.RWMutex
	web := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *clients}}
	one, text := local[0], string(local[0])
	hundred := make([]string, 100)
	for i := range hundred {
		hundred[i] = text
	}
	sink := make([]byte, *clients*64)
	// A map lookup is faster than a look at the clock, so it's done 100 times at once.
	const lookups = 100
	ops := []struct {
		name string
		cpu  func() time.Duration
		per  int
		op   func(w int, r *rand.Rand) (int, error)
	}{
		{"map in the process, with a lock", nil, lookups, func(w int, r *rand.Rand) (int, error) {
			for range lookups {
				mu.RLock()
				sink[w*64] += local[r.IntN(*items)][5]
				mu.RUnlock()
			}
			return lookups, nil
		}},
		{"HTTP to another Go process", func() time.Duration { return processCPU(child.Process.Pid) }, 1, func(_ int, r *rand.Rand) (int, error) {
			res, err := web.Get(addr + strconv.Itoa(r.IntN(*items)))
			if err != nil {
				return 0, err
			}
			_, err = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			return 1, err
		}},
		{"Redis GET", rc.cpu, 1, func(_ int, r *rand.Rand) (int, error) {
			return 1, rdb.Get(ctx, "k"+strconv.Itoa(r.IntN(*items))).Err()
		}},
		{"Redis SET", rc.cpu, 1, func(_ int, r *rand.Rand) (int, error) {
			return 1, rdb.Set(ctx, "k"+strconv.Itoa(r.IntN(*items)), one, 0).Err()
		}},
		{"PostgreSQL, one row by key", pc.cpu, 1, func(_ int, r *rand.Rand) (int, error) {
			var s string
			return 1, pool.QueryRow(ctx, `SELECT data FROM item WHERE id = $1`, int64(r.IntN(*items))).Scan(&s)
		}},
		{"PostgreSQL, one row, commit", pc.cpu, 1, func(int, *rand.Rand) (int, error) {
			_, err := pool.Exec(ctx, `INSERT INTO event (data) VALUES ($1)`, text)
			return 1, err
		}},
		{"PostgreSQL, 100 rows, commit", pc.cpu, 1, func(int, *rand.Rand) (int, error) {
			_, err := pool.Exec(ctx, `INSERT INTO event (data) SELECT unnest($1::text[])`, hundred)
			return 100, err
		}},
		{"JetStream, fsync every 2 min", nc1.cpu, 1, func(int, *rand.Rand) (int, error) {
			_, err := js1.Publish(ctx, "s", one)
			return 1, err
		}},
		{"JetStream, fsync always", nc2.cpu, 1, func(int, *rand.Rand) (int, error) {
			_, err := js2.Publish(ctx, "s", one)
			return 1, err
		}},
	}

	// On battery, some laptops run at half their clock for the first seconds.
	warm := time.Now()
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for x := 1.0; time.Since(warm) < 9*time.Second; {
				for range 100_000 {
					x = x*1.0000001 + 0.1
				}
			}
		})
	}
	wg.Wait()

	fmt.Printf("%d items of %d bytes, %d hardware threads for everything together\n\n", *items, *size, runtime.NumCPU())
	fmt.Printf("%-32s %10s | %11s %7s %8s | %9s\n", "", "1 client", fmt.Sprint(*clients, " clients"), "", "", "server")
	fmt.Printf("%-32s %10s | %10s %8s %8s | %9s\n", "", "p50", "per second", "p50", "p99", "CPU per")
	for _, o := range ops {
		single := measure(1, o.op)
		before := time.Duration(0)
		if o.cpu != nil {
			before = o.cpu()
		}
		many := measure(*clients, o.op)
		cpu := "-"
		if o.cpu != nil {
			cpu = short(time.Duration(float64(o.cpu()-before) / (many.perSecond * span.Seconds())))
		}
		per := time.Duration(o.per)
		fmt.Printf("%-32s %10s | %10s %8s %8s | %9s\n", o.name, short(single.p50/per),
			thousands(many.perSecond), short(many.p50/per), short(many.p99/per), cpu)
	}
}

func short(d time.Duration) string {
	switch {
	case d < time.Microsecond:
		return fmt.Sprintf("%d ns", d.Nanoseconds())
	case d < time.Millisecond:
		return fmt.Sprintf("%.0f us", float64(d.Nanoseconds())/1e3)
	}
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1e3)
}

func thousands(x float64) string {
	s := strconv.Itoa(int(x))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
