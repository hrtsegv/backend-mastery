// K3slab runs a small Kubernetes in a container and changes versions under load. Needs Docker.
//
// Part rollout: a new version dies after ten seconds. Three settings, from the defaults to
// careful. How many requests fail, and what does Kubernetes say about it?
//
// Part stop: all instances are replaced by the same version, one after the other. Six ways to
// stop, for clients with one connection per request and for clients that keep their connections.
//
// Part config: a wrong setting reaches the instances in three ways. How fast, and how fast is the
// way back?
//
//	go run ./21-production-engineering/k3slab rollout    about 60 seconds
//	go run ./21-production-engineering/k3slab stop       about 55 seconds
//	go run ./21-production-engineering/k3slab config     up to 4 minutes, most of it is waiting
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"backend-mastery/labs/21-production-engineering/internal/cluster"
)

const (
	image = "bem21-app:lab"
	dir   = "21-production-engineering/k3slab"
)

type second struct {
	OK     map[string]int
	Failed map[string]int
}

func main() {
	parts := map[string]func(context.Context, *cluster.Cluster){"rollout": rollout, "stop": stop, "config": config}
	if len(os.Args) != 2 || parts[os.Args[1]] == nil {
		fmt.Println("Which part: rollout, stop or config?")
		os.Exit(2)
	}
	ctx := context.Background()
	start := time.Now()
	app := build(ctx)
	defer os.RemoveAll(filepath.Dir(app))
	c, err := cluster.Start(ctx)
	check(err, "")
	cleanup = func() { c.Stop(); exec.Command("docker", "rmi", image).Run() }
	defer cleanup()
	check(c.Load(ctx, image), "")
	check(c.Copy(ctx, app, "/app"), "")
	fmt.Printf("The cluster is ready after %.0f s\n", time.Since(start).Seconds())
	parts[os.Args[1]](ctx, c)
	fmt.Printf("\n%.0f s\n", time.Since(start).Seconds())
}

var cleanup = func() {}

func check(err error, out string) {
	if err != nil {
		fmt.Println(err, out)
		cleanup()
		os.Exit(1)
	}
}

// build makes a program without any library, and an image that contains nothing else.
func build(ctx context.Context) string {
	tmp, err := os.MkdirTemp("", "k3slab")
	check(err, "")
	app := filepath.Join(tmp, "app")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", app, "./"+dir+"/app")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	check(err, string(out)+"\nStart this lab from projects/labs.")
	out, err = exec.CommandContext(ctx, "docker", "build", "-q", "-t", image, "-f", dir+"/Dockerfile", tmp).CombinedOutput()
	check(err, string(out))
	return app
}

// manifest is a deployment and a service in front of it.
func manifest(name string, replicas int, strategy, pod string, env ...string) string {
	var vars string
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		vars += fmt.Sprintf("        - {name: %s, value: %q}\n", k, v)
	}
	return fmt.Sprintf(`
apiVersion: apps/v1
kind: Deployment
metadata: {name: %[1]s}
spec:
  replicas: %[2]d
  selector: {matchLabels: {app: %[1]s}}
%[3]s
  template:
    metadata: {labels: {app: %[1]s}}
    spec:
%[4]s
        image: %[5]s
        imagePullPolicy: Never
        readinessProbe:
          httpGet: {path: /ready, port: 8080}
          periodSeconds: 1
        env:
%[6]s
---
apiVersion: v1
kind: Service
metadata: {name: %[1]s}
spec:
  selector: {app: %[1]s}
  ports: [{port: 80, targetPort: 8080}]
`, name, replicas, strategy, pod, image, vars)
}

func apply(ctx context.Context, c *cluster.Cluster, yaml string) {
	out, err := c.Kubectl(ctx, yaml, "apply", "-f", "-")
	check(err, out)
}

// complete waits for the first version. "Rolled out" only says that all instances are ready. The
// routing on the node follows up to a second later, and until then connections are refused.
func complete(ctx context.Context, c *cluster.Cluster, name string) {
	out, err := c.Kubectl(ctx, "", "rollout", "status", "deployment/"+name, "--timeout=60s")
	check(err, out)
	for {
		if _, failed := sum(client(ctx, c, name, "new", 20, 1).wait()); len(failed) == 0 {
			return
		}
	}
}

// client starts the load from the node, where the addresses of services work as they do in a pod.
func client(ctx context.Context, c *cluster.Cluster, name, kind string, rate, seconds int) *load {
	ip, err := c.Kubectl(ctx, "", "get", "service", name, "-o", "jsonpath={.spec.clusterIP}")
	check(err, ip)
	l := &load{cmd: c.Exec(ctx, "/app", "load", "http://"+ip, kind, strconv.Itoa(rate), strconv.Itoa(seconds))}
	l.cmd.Stdout = &l.out
	check(l.cmd.Start(), "")
	return l
}

type load struct {
	cmd *exec.Cmd
	out bytes.Buffer
}

func (l *load) wait() []second {
	check(l.cmd.Wait(), l.out.String())
	return l.seconds()
}

// stop ends the load now. The seconds that aren't complete yet are missing.
func (l *load) stop() []second {
	l.cmd.Process.Kill()
	l.cmd.Wait()
	return l.seconds()
}

func (l *load) seconds() (all []second) {
	for s := bufio.NewScanner(&l.out); s.Scan(); {
		var x second
		if json.Unmarshal(s.Bytes(), &x) == nil {
			all = append(all, x)
		}
	}
	return all
}

func sum(all []second) (ok int, failed map[string]int) {
	failed = map[string]int{}
	for _, s := range all {
		for _, n := range s.OK {
			ok += n
		}
		for k, n := range s.Failed {
			failed[k] += n
		}
	}
	return ok, failed
}

func list(m map[string]int) string {
	var keys []string
	total := 0
	for k, n := range m {
		keys = append(keys, fmt.Sprintf("%d %s", n, k))
		total += n
	}
	slices.Sort(keys)
	if total == 0 {
		return "0"
	}
	return fmt.Sprintf("%d (%s)", total, strings.Join(keys, ", "))
}

func rollout(ctx context.Context, c *cluster.Cluster) {
	const rate, seconds = 200, 32
	fmt.Printf("\nA new version dies ten seconds after its start. 4 instances, %d requests/s\n", rate)
	var wg sync.WaitGroup
	reports := make([]string, 3)
	for i, v := range []struct{ name, title, strategy string }{
		{"defaults", "defaults", "  strategy: {rollingUpdate: {maxSurge: 25%, maxUnavailable: 25%}}"},
		{"probation", "minReadySeconds: 15", "  minReadySeconds: 15"},
		{"careful", "minReadySeconds: 15, maxUnavailable: 0",
			"  minReadySeconds: 15\n  strategy: {rollingUpdate: {maxSurge: 1, maxUnavailable: 0}}"},
	} {
		wg.Go(func() {
			pod := "      containers:\n      - name: app"
			// The first version has no time of probation, so that the lab starts sooner.
			first := "  strategy: {rollingUpdate: {maxSurge: 4}}"
			apply(ctx, c, manifest(v.name, 4, first, pod, "VERSION=old", "WORK=20", "ON_TERM=wait", "WAIT=3"))
			complete(ctx, c, v.name)
			traffic := client(ctx, c, v.name, "new", rate, seconds)
			time.Sleep(3 * time.Second)
			apply(ctx, c, manifest(v.name, 4, v.strategy, pod, "VERSION=new", "WORK=20", "ON_TERM=wait", "WAIT=3", "DIE_AFTER=10"))
			began := time.Now()
			out, _ := c.Kubectl(ctx, "", "rollout", "status", "deployment/"+v.name, "--timeout=25s")
			lines := strings.Split(out, "\n")
			said := fmt.Sprintf("after %.0f s: %s", time.Since(began).Seconds(), lines[len(lines)-1])
			all := traffic.wait()
			_, failed := sum(all)
			var b strings.Builder
			fmt.Fprintf(&b, "\n  %s\n", v.title)
			fmt.Fprintf(&b, "    share of requests answered by the new version, every 4 s: ")
			for i := 3; i < len(all); i += 4 {
				o, n, f := 0, 0, 0
				for _, s := range all[i:min(i+4, len(all))] {
					o += s.OK["old"]
					n += s.OK["new"]
					for _, x := range s.Failed {
						f += x
					}
				}
				fmt.Fprintf(&b, "%3.0f%%", 100*float64(n)/float64(max(1, o+n+f)))
			}
			fmt.Fprintf(&b, "\n    failed: %s of %d\n    Kubernetes %s\n", list(failed), rate*seconds, said)
			reports[i] = b.String()
		})
	}
	wg.Wait()
	for _, r := range reports {
		fmt.Print(r)
	}
	for _, name := range []string{"defaults", "probation", "careful"} {
		c.Kubectl(ctx, "", "delete", "deployment,service", name, "--wait=false")
	}
}

var lastRequest = regexp.MustCompile(`LAST (\w+) (-?\d+)`)

func stop(ctx context.Context, c *cluster.Cluster) {
	const rate, seconds, replicas = 200, 22, 3
	fmt.Printf("\n%d instances are replaced one by one, %d requests/s, each takes 200 ms. Failed:\n\n", replicas, rate)
	fmt.Printf("%-46s %32s %32s\n", "", "a connection for each request", "connections are kept")
	type way struct {
		name, title string
		pod         string
		env         []string
	}
	sleep := func(n int) string { return fmt.Sprintf("        lifecycle: {preStop: {sleep: {seconds: %d}}}\n", n) }
	grace := func(n int) string { return fmt.Sprintf("      terminationGracePeriodSeconds: %d\n", n) }
	ways := []way{
		{"nothing", "no code for SIGTERM", grace(30) + "%s", []string{"WORK=200"}},
		{"shutdown", "Shutdown at once", grace(30) + "%s", []string{"WORK=200", "ON_TERM=shutdown"}},
		{"wait", "serve on for 5 s, then Shutdown", grace(30) + "%s", []string{"WORK=200", "ON_TERM=wait", "WAIT=5"}},
		{"prestop", "preStop 5 s, then Shutdown", grace(30) + "%s" + sleep(5), []string{"WORK=200", "ON_TERM=shutdown"}},
		{"prestop-only", "preStop 5 s, no code for SIGTERM", grace(30) + "%s" + sleep(5), []string{"WORK=200"}},
		{"short", "... requests of 3 s, and 5 s of grace", grace(5) + "%s" + sleep(5), []string{"WORK=3000", "ON_TERM=shutdown"}},
	}
	var wg sync.WaitGroup
	rows := make([]string, len(ways))
	var mu sync.Mutex
	after := map[string][]int{}
	for i, w := range ways {
		wg.Go(func() {
			container := "      containers:\n      - name: app\n"
			pod := strings.TrimRight(fmt.Sprintf(w.pod, container), "\n")
			strategy := "  strategy: {rollingUpdate: {maxSurge: 1, maxUnavailable: 0}}"
			apply(ctx, c, manifest(w.name, replicas, strategy, pod, append(w.env, "VERSION=1")...))
			complete(ctx, c, w.name)
			// Reads the output of all instances, also of those that will be gone.
			logs := c.Exec(ctx, "kubectl", "logs", "-f", "-l", "app="+w.name, "--max-log-requests=20")
			var text bytes.Buffer
			logs.Stdout = &text
			check(logs.Start(), "")
			fresh := client(ctx, c, w.name, "new", rate, seconds)
			kept := client(ctx, c, w.name, "keepalive", rate, seconds)
			time.Sleep(2 * time.Second)
			out, err := c.Kubectl(ctx, "", "rollout", "restart", "deployment/"+w.name)
			check(err, out)
			_, a := sum(fresh.wait())
			_, b := sum(kept.wait())
			rows[i] = fmt.Sprintf("%-46s %32s %32s", w.title, list(a), list(b))
			logs.Process.Kill()
			logs.Wait()
			if w.name == "wait" {
				mu.Lock()
				for _, m := range lastRequest.FindAllStringSubmatch(text.String(), -1) {
					n, _ := strconv.Atoi(m[2])
					after[m[1]] = append(after[m[1]], n)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for _, r := range rows {
		fmt.Println(r)
	}
	fmt.Printf("\nThird line: after SIGTERM, the last request on a new connection arrived after %v ms,\n", after["new"])
	fmt.Printf("and the last one on a kept connection after %v ms\n", after["keepalive"])
	fmt.Printf("The whole cluster at this moment: %s\n", c.Usage(ctx))
}

// lines collects the output of a program that's still running.
type lines struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *lines) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(b)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func config(ctx context.Context, c *cluster.Cluster) {
	const rate, replicas = 50, 4
	fmt.Printf("\nA setting changes from 100 to 0, which is wrong. %d instances, %d requests/s\n", replicas, rate)
	setting := func(name, value string) string {
		return fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: %s}\ndata: {LIMIT: %q}\n---\n", name, value)
	}
	file := func(from string) string {
		return "      volumes: [{name: c, configMap: {name: " + from + "}}]\n      containers:\n      - name: app\n" +
			"        volumeMounts: [{name: c, mountPath: /etc/app}]"
	}
	careful := "  strategy: {rollingUpdate: {maxSurge: 1, maxUnavailable: 0}}"
	deploy := func(name, pod string) string {
		return manifest(name, replicas, careful, pod, "VERSION=1", "WORK=5", "ON_TERM=wait", "WAIT=3")
	}
	failures := func(l *load) string { _, failed := sum(l.stop()); return list(failed) }
	var wg sync.WaitGroup
	reports := make([]string, 3)

	wg.Go(func() {
		apply(ctx, c, setting("inplace", "100")+deploy("inplace", file("inplace")))
		complete(ctx, c, "inplace")
		logs, out := c.Exec(ctx, "kubectl", "logs", "-f", "-l", "app=inplace"), &lines{}
		logs.Stdout = out
		check(logs.Start(), "")
		traffic := client(ctx, c, "inplace", "new", rate, 300)
		time.Sleep(2 * time.Second)
		arrives := func(value string) (after []int) {
			start := time.Now()
			apply(ctx, c, setting("inplace", value))
			seen := regexp.MustCompile("LIMIT " + value + ` (\d+)`)
			for len(after) < replicas && time.Since(start) < 3*time.Minute {
				time.Sleep(200 * time.Millisecond)
				after = nil
				for _, m := range seen.FindAllStringSubmatch(out.String(), -1) {
					n, _ := strconv.Atoi(m[1])
					after = append(after, int(time.UnixMilli(int64(n)).Sub(start).Seconds()+0.5))
				}
			}
			slices.Sort(after)
			return after
		}
		there, back := arrives("0"), arrives("100")
		reports[0] = fmt.Sprintf("\n  a file from a ConfigMap, changed in place\n    the wrong value arrives after %v s\n"+
			"    then it's corrected, and the right one arrives after %v s\n    failed: %s\n", there, back, failures(traffic))
		logs.Process.Kill()
		logs.Wait()
	})
	wg.Go(func() {
		apply(ctx, c, setting("variables", "100")+
			deploy("variables", "      containers:\n      - name: app\n        envFrom: [{configMapRef: {name: variables}}]"))
		complete(ctx, c, "variables")
		traffic := client(ctx, c, "variables", "new", rate, 300)
		apply(ctx, c, setting("variables", "0"))
		time.Sleep(60 * time.Second)
		out, err := c.Kubectl(ctx, "", "get", "pods", "-l", "app=variables", "-o", "jsonpath={.items[0].metadata.name}")
		check(err, out)
		before := failures(traffic)
		c.Kubectl(ctx, "", "delete", "pod", out, "--wait=false")
		time.Sleep(15 * time.Second)
		pods, _ := c.Kubectl(ctx, "", "get", "deployment", "variables", "--no-headers")
		text, _ := c.Kubectl(ctx, "", "logs", "-l", "app=variables", "--tail=1")
		reports[1] = fmt.Sprintf("\n  environment variables from a ConfigMap, changed in place\n    failed in the next 60 s: %s\n"+
			"    then one instance is replaced, and 15 s later: %s\n    it says: %s\n", before,
			strings.Join(strings.Fields(pods)[:2], " ready "), strings.TrimSpace(text))
	})
	wg.Go(func() {
		apply(ctx, c, setting("named-1", "100")+deploy("named", file("named-1")))
		complete(ctx, c, "named")
		traffic := client(ctx, c, "named", "new", rate, 300)
		apply(ctx, c, setting("named-2", "0")+deploy("named", file("named-2")))
		out, _ := c.Kubectl(ctx, "", "rollout", "status", "deployment/named", "--timeout=30s")
		said := strings.Split(out, "\n")
		start := time.Now()
		out, err := c.Kubectl(ctx, "", "rollout", "undo", "deployment/named")
		check(err, out)
		out, err = c.Kubectl(ctx, "", "rollout", "status", "deployment/named", "--timeout=60s")
		check(err, out)
		took := time.Since(start)
		reports[2] = fmt.Sprintf("\n  a new ConfigMap for each version, and a deployment that names it\n"+
			"    after 30 s: %s\n    \"rollout undo\" takes %.1f s\n    failed: %s\n", said[len(said)-2], took.Seconds(), failures(traffic))
	})
	wg.Wait()
	for _, r := range reports {
		fmt.Print(r)
	}
}
