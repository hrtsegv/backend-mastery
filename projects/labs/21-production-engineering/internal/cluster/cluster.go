// Package cluster starts a small Kubernetes (k3s) in one container, for the length of a lab.
package cluster

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const Image = "rancher/k3s:v1.37.4-k3s1"

type Cluster struct {
	id     string
	before map[string]string
}

// kernel are settings that a Kubernetes node changes when it starts, with the values that it
// wants. They don't belong to a container. They apply to the whole computer.
var kernel = map[string]string{
	"vm/overcommit_memory": "1", "vm/panic_on_oom": "0",
	"kernel/panic": "10", "kernel/panic_on_oops": "1",
	"kernel/keys/root_maxkeys": "1000000", "kernel/keys/root_maxbytes": "25000000",
}

// Start needs a privileged container, because k3s starts containers itself. So that it doesn't
// change your computer, files with the values that it wants lie on top of the real settings.
func Start(ctx context.Context) (*Cluster, error) {
	script := "set -e\nmkdir /own\n"
	for k, v := range kernel {
		f := "/own/" + strings.ReplaceAll(k, "/", ".")
		script += fmt.Sprintf("echo %s > %s; mount --bind %s /proc/sys/%s\n", v, f, f, k)
	}
	script += `exec /bin/k3s server --disable=coredns,traefik,metrics-server,servicelb,local-storage \
		--disable-network-policy --disable-helm-controller --disable-cloud-controller \
		--kube-proxy-arg=conntrack-max-per-core=0 --kube-proxy-arg=conntrack-min=0`
	c := &Cluster{before: settings()}
	out, err := exec.CommandContext(ctx, "docker", "run", "-d", "--rm", "--privileged",
		"--tmpfs", "/run", "--tmpfs", "/var/run", "--entrypoint", "/bin/sh", Image, "-c", script).Output()
	if err != nil {
		return nil, fmt.Errorf("docker run: %w (this lab needs Docker, and about 500 MB of memory)", err)
	}
	c.id = strings.TrimSpace(string(out))
	// Without this, Ctrl-C would leave the container behind, and so would "| head".
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGPIPE)
	go func() { <-stop; c.Stop(); os.Exit(1) }()
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		out, err := c.Kubectl(ctx, "", "get", "nodes", "--no-headers")
		if err == nil && strings.Contains(out, " Ready") {
			// Pods are only accepted after the first service account exists.
			if _, err := c.Kubectl(ctx, "", "get", "serviceaccount", "default"); err == nil {
				return c, nil
			}
		}
		if time.Now().After(deadline) {
			c.Stop()
			return nil, fmt.Errorf("no node after a minute: %v %s", err, out)
		}
	}
}

func (c *Cluster) Kubectl(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := c.Exec(ctx, append([]string{"kubectl"}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Exec runs a program on the node. From there, the addresses of services work.
func (c *Cluster) Exec(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", c.id}, args...)...)
}

// Load gives an image from your Docker to the cluster, which has a store of its own.
func (c *Cluster) Load(ctx context.Context, image string) error {
	out, err := exec.CommandContext(ctx, "sh", "-c",
		"docker save "+image+" | docker exec -i "+c.id+" ctr -n k8s.io images import -").CombinedOutput()
	if err != nil {
		return fmt.Errorf("loading %s: %w %s", image, err, out)
	}
	return nil
}

func (c *Cluster) Copy(ctx context.Context, file, to string) error {
	return exec.CommandContext(ctx, "docker", "cp", file, c.id+":"+to).Run()
}

// Memory and Processor of the whole cluster, as Docker sees them.
func (c *Cluster) Usage(ctx context.Context) string {
	out, _ := exec.CommandContext(ctx, "docker", "stats", "--no-stream", "--format",
		"{{.MemUsage}} {{.CPUPerc}}", c.id).Output()
	return strings.TrimSpace(string(out))
}

// Stop removes the container with everything in it, and checks that your computer is as before.
func (c *Cluster) Stop() {
	exec.Command("docker", "rm", "-f", "-v", c.id).Run()
	for k, v := range settings() {
		if c.before[k] != v {
			fmt.Printf("WARNING: %s was %s and is %s now. A restart of the computer resets it.\n", k, c.before[k], v)
		}
	}
}

func settings() map[string]string {
	m := map[string]string{}
	for k := range kernel {
		b, _ := os.ReadFile("/proc/sys/" + k)
		m[k] = strings.TrimSpace(string(b))
	}
	return m
}
