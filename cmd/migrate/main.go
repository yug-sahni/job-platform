package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/yug-sahni/job-platform/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	err := migrations.Up(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("migration failed", "error", err)
		os.Exit(1)
	}
	logger.Info("database is up to date")
}
