package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/allocation"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/inventory"
	"github.com/jumpsre/ainm/services/api/internal/jobs"
	"github.com/jumpsre/ainm/services/api/internal/panels"
	"github.com/jumpsre/ainm/services/api/internal/policy"
	"github.com/jumpsre/ainm/services/api/internal/reporting"
	"github.com/jumpsre/ainm/services/api/internal/settings"
	"github.com/jumpsre/ainm/services/api/internal/users"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "serve" {
		return serve(ctx)
	}
	if len(args) == 1 && args[0] == "probe" {
		return probe(ctx)
	}
	usage := errors.New("usage: anm-api serve | probe | migrate up|down | admin create-superadmin [--username NAME]")
	if len(args) < 2 {
		return usage
	}
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	if args[0] == "migrate" && len(args) == 2 {
		pool, err := db.Open(ctx, url)
		if err != nil {
			return err
		}
		defer pool.Close()
		if args[1] != "up" && args[1] != "down" {
			return usage
		}
		if err = db.Migrate(ctx, pool, args[1]); err != nil {
			return dbError(err)
		}
		return nil
	}
	if args[0] != "admin" || args[1] != "create-superadmin" {
		return usage
	}
	flags := flag.NewFlagSet("create-superadmin", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	username := flags.String("username", "admin", "administrator username")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 {
		return usage
	}
	pool, err := db.OpenApp(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	password, err := auth.CreateSuperadmin(ctx, pool, *username)
	if errors.Is(err, auth.ErrSuperadminExists) {
		return err
	}
	if err != nil {
		return dbError(err)
	}
	_, err = fmt.Fprintln(out, password)
	return err
}

// Database connection errors may contain DSNs. Report only SQLSTATE, never
// server details or bound values, at the CLI boundary.
func dbError(err error) error {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return fmt.Errorf("database operation failed (SQLSTATE %s)", state.SQLState())
	}
	return errors.New("database operation failed")
}

func serve(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := db.OpenApp(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	cfg.StreamContext = ctx
	handler, err := apiRouter(pool, cfg)
	if err != nil {
		return err
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); jobs.Run(workerCtx, pool) }()
	panelDone := make(chan struct{})
	go func() { defer close(panelDone); panels.Run(workerCtx, pool, cfg.Secrets) }()
	defer func() { stopWorker(); <-workerDone; <-panelDone }()
	server := http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	return runServer(ctx, &server)
}
func runServer(ctx context.Context, server *http.Server) error {
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func apiRouter(pool *pgxpool.Pool, cfg config.Service) (*gin.Engine, error) {
	handler, err := httpx.Router(pool, cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	sessions := auth.Register(handler, pool, cfg)
	users.Register(handler, sessions)
	inventory.Register(handler, sessions, cfg.Secrets)
	panels.Register(handler, sessions, cfg.Secrets)
	allocation.Register(handler, sessions)
	policy.Register(handler, sessions)
	reporting.Register(handler, sessions)
	settings.Register(handler, sessions)
	_, err = auth.RegisterClient(handler, pool, cfg, time.Now)
	return handler, err
}
