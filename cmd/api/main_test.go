package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// checkHealth calls GET /health on an API that uses the given database.
func checkHealth(t *testing.T, databaseURL string) int {
	t.Helper()

	db, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := &server{db: db, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	req := httptest.NewRequest("GET", "/health", nil)
	res := httptest.NewRecorder()
	s.routes().ServeHTTP(res, req)
	return res.Code
}

func TestHealthWhenDatabaseIsUp(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	if got := checkHealth(t, url); got != http.StatusOK {
		t.Errorf("got status %d, want 200", got)
	}
}

func TestHealthWhenDatabaseIsDown(t *testing.T) {
	// Nothing listens on port 1, so the connection always fails.
	got := checkHealth(t, "postgres://jobs:jobs@127.0.0.1:1/jobs")
	if got != http.StatusServiceUnavailable {
		t.Errorf("got status %d, want 503", got)
	}
}
