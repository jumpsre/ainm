// Package testpg starts a disposable PostgreSQL instance for integration tests.
package testpg

import (
	"context"
	"crypto/rand"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const Image = "postgres@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73"

type Instance struct{ ID, URL string }

func docker(t testing.TB, env []string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(), env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker %s: %v: %s", args[0], err, stderr.String())
	}
	return strings.TrimSpace(string(data))
}

func Start(t testing.TB) Instance {
	t.Helper()
	password := rand.Text()
	id := docker(t, []string{"POSTGRES_PASSWORD=" + password}, "run", "--detach", "--env", "POSTGRES_PASSWORD", "--publish", "127.0.0.1::5432", Image)
	t.Cleanup(func() { docker(t, nil, "rm", "-f", "-v", id) })
	addr := docker(t, nil, "port", id, "5432/tcp")
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("unexpected published address %q", addr)
	}
	endpoint := url.URL{Scheme: "postgres", User: url.UserPassword("postgres", password), Host: addr, Path: "/postgres", RawQuery: "sslmode=disable"}
	instance := Instance{ID: id, URL: endpoint.String()}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for ctx.Err() == nil {
		conn, err := pgx.Connect(ctx, instance.URL)
		if err == nil {
			err = conn.Ping(ctx)
			conn.Close(ctx)
			if err == nil {
				return instance
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("PostgreSQL did not become ready")
	return Instance{}
}

func (i Instance) Stop(t testing.TB) { t.Helper(); docker(t, nil, "stop", "-t", "2", i.ID) }
