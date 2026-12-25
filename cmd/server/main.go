package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/voduybaokhanh/go-ledger-worker/internal/config"
	"github.com/voduybaokhanh/go-ledger-worker/internal/httpapi"
	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
	"github.com/voduybaokhanh/go-ledger-worker/internal/worker"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		return err
	}

	w, err := worker.New(store.NewOutboxRepo(db.Pool()), worker.SimulatedHandler{}, worker.Config{
		Concurrency:  cfg.WorkerConcurrency,
		MaxAttempts:  cfg.WorkerMaxAttempts,
		PollInterval: cfg.WorkerPollInterval,
		Lease:        cfg.WorkerLease,
	}, slog.Default())
	if err != nil {
		return err
	}
	// The worker has its own ctx so it stops AFTER http (the signal ctx only triggers the HTTP shutdown first).
	// The defer runs before db.Close, so a running job still has the DB to record its final state.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- w.Run(workerCtx) }()
	defer func() {
		stopWorker()
		if err := <-workerDone; err != nil {
			slog.Error("worker stopped with error", "err", err)
		}
	}()

	router := httpapi.NewRouter(store.NewOrderRepo(db.Pool()), slog.Default())
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second, // body is capped at 1MB; 15s is enough for slow clients yet blocks slowloris
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
