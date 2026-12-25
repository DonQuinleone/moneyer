// Command moneyer runs a web app for keeping a coin collection.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"moneyer/internal/config"
	"moneyer/internal/store"
	"moneyer/internal/web"
)

func main() {
	data := flag.String("data", cmp.Or(os.Getenv("MONEYER_DATA"), "data"), "where the collection, photographs and settings are kept")
	check := flag.Bool("healthcheck", false, "ask a running Moneyer whether it is well, and exit")
	flag.Parse()
	run := serve
	if *check {
		run = healthcheck
	}
	if err := run(*data); err != nil {
		fmt.Fprintln(os.Stderr, "moneyer:", err)
		os.Exit(1)
	}
}

func healthcheck(data string) error {
	cfg, err := config.Load(data)
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.Get("server.listen"))
	if err != nil {
		return err
	}
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return errors.New(r.Status)
	}
	return nil
}

func serve(data string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	data, err := filepath.Abs(data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	cfg, err := config.Load(data)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, cmp.Or(cfg.Get("server.database"), "sqlite:"+filepath.Join(data, "moneyer.db")))
	if err != nil {
		return err
	}
	defer db.Close()
	app, err := web.New(ctx, cfg, db, log)
	if err != nil {
		return err
	}
	handler, err := app.Handler()
	if err != nil {
		return err
	}
	go app.Tidy(ctx)
	srv := &http.Server{Addr: cfg.Get("server.listen"), Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("Moneyer is running", "address", cfg.Get("server.url"), "listening", srv.Addr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	wait, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return srv.Shutdown(wait)
}
