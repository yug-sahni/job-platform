// Package testdb gives each test its own empty database.
package testdb

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/yug-sahni/job-platform/migrations"
)

// New creates a database, runs the migrations, and deletes it after the test.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	mainURL := os.Getenv("TEST_DATABASE_URL")
	if mainURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	mainDB := connect(t, mainURL)

	name := "test_" + strings.ToLower(rand.Text())
	if _, err := mainDB.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := mainDB.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})

	testURL := strings.Replace(mainURL, "/jobs?", "/"+name+"?", 1)
	if err := migrations.Up(ctx, testURL); err != nil {
		t.Fatal(err)
	}
	return connect(t, testURL)
}

func connect(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}
