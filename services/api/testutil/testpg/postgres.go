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
	var lastErr error
	for ctx.Err() == nil {
		attempt, finish := context.WithTimeout(ctx, 3*time.Second)
		conn, err := pgx.Connect(attempt, instance.URL)
		if err == nil {
			err = conn.Ping(attempt)
			conn.Close(attempt)
		}
		finish()
		if err == nil {
			return instance
		}
		lastErr = err
		select {
		case <-ctx.Done():
		case <-time.After(150 * time.Millisecond):
		}
	}
	logCtx, stopLogs := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopLogs()
	logs, logErr := exec.CommandContext(logCtx, "docker", "logs", "--tail", "100", id).CombinedOutput()
	t.Fatalf("PostgreSQL did not become ready: last connection or ping error: %v\ndocker logs --tail 100 %s (error: %v):\n%s", lastErr, id, logErr, logs)
	return Instance{}
}

func (i Instance) Stop(t testing.TB) { t.Helper(); docker(t, nil, "stop", "-t", "2", i.ID) }
