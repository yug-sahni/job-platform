package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/worker"
)

func main() {
	name, _ := os.Hostname()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("worker", name)

	// ctx is cancelled when Docker (or Ctrl+C) asks the program to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("bad database settings", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	w := worker.New(jobs.NewStore(db), os.Getenv("DATA_DIR"), logger)
	if lease, err := time.ParseDuration(os.Getenv("LEASE")); err == nil {
		w.Lease = lease
	}

	logger.Info("worker starting")
	w.Run(ctx)
	logger.Info("worker stopped")
}
