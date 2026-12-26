package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/metrics"
)

type server struct {
	db      *pgxpool.Pool
	jobs    *jobs.Store
	dataDir string
	logger  *slog.Logger
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	db, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("bad database settings", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	prometheus.MustRegister(metrics.Queue{DB: db})

	s := &server{
		db:      db,
		jobs:    jobs.NewStore(db),
		dataDir: os.Getenv("DATA_DIR"),
		logger:  logger,
	}

	logger.Info("api starting", "addr", ":8080")

	err = http.ListenAndServe(":8080", s.routes())
	if err != nil {
		logger.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /jobs", s.handleCreateJob)
	mux.HandleFunc("GET /jobs/{id}", s.handleGetJob)
	mux.HandleFunc("GET /jobs/{id}/file", s.handleGetFile)
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	w.Header().Set("Content-Type", "application/json")

	if err := s.db.Ping(ctx); err != nil {
		s.logger.Error("database not reachable", "error", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"status":"database unavailable"}`))
		return
	}
	w.Write([]byte(`{"status":"ok"}`))
}
