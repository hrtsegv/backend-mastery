// Package pg starts a PostgreSQL in a container for the length of a test run. The library
// testcontainers-go does the same, with more options and a second container that cleans up.
package pg

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

const Image = "postgres:18.7"

// Server is a running PostgreSQL that nobody else uses.
type Server struct {
	id, addr string
}

// Fast are settings for tests: nothing has to survive a power failure.
var Fast = []string{"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"}

// Start waits until the server answers. memory puts the data into the main memory.
func Start(ctx context.Context, memory bool, settings ...string) (*Server, error) {
	args := []string{"run", "--rm", "-d", "-e", "POSTGRES_PASSWORD=lab", "-p", "127.0.0.1::5432"}
	if memory {
		args = append(args, "--tmpfs", "/var/lib/postgresql")
	}
	args = append(append(args, Image), settings...)
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("docker run: %w (this lab needs Docker)", err)
	}
	s := &Server{id: strings.TrimSpace(string(out))}
	// Without this, Ctrl-C would leave the container behind, and so would "| head".
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGPIPE)
	go func() {
		<-stop
		s.Stop()
		os.Exit(1)
	}()
	out, err = exec.CommandContext(ctx, "docker", "port", s.id, "5432/tcp").Output()
	if err != nil {
		s.Stop()
		return nil, err
	}
	s.addr = strings.TrimSpace(strings.Split(string(out), "\n")[0])
	// The image starts the server twice: once to prepare it, only on a local socket, and
	// then for real. So a connection over TCP is the right question.
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c, err := pgx.Connect(ctx, s.URL("postgres"))
		if err == nil {
			return s, c.Close(ctx)
		}
		if time.Now().After(deadline) {
			s.Stop()
			return nil, err
		}
	}
}

func (s *Server) URL(db string) string {
	return "postgres://postgres:lab@" + s.addr + "/" + db + "?sslmode=disable"
}

// Stop removes the container. Its data has no volume of its own, so nothing is left.
func (s *Server) Stop() { exec.Command("docker", "rm", "-f", "-v", s.id).Run() }
