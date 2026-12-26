package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/testdb"
)

// newTestWorker makes a worker with its own database and one CSV file, input.csv.
func newTestWorker(t *testing.T, csvText string) *Worker {
	t.Helper()

	dataDir := t.TempDir()
	err := os.WriteFile(filepath.Join(dataDir, "input.csv"), []byte(csvText), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(jobs.NewStore(testdb.New(t)), dataDir, logger)
}

// addJob puts one job for input.csv in the queue and returns its ID.
func addJob(t *testing.T, w *Worker, jobType string) int64 {
	t.Helper()
	job, err := w.Jobs.Create(context.Background(), jobType, jobs.Payload{File: "input.csv"})
	if err != nil {
		t.Fatal(err)
	}
	return job.ID
}

// runOnce lets the worker take one job, and returns that job afterwards.
func runOnce(t *testing.T, w *Worker, id int64) jobs.Job {
	t.Helper()
	ctx := context.Background()

	worked, err := w.RunOne(ctx)
	if err != nil || !worked {
		t.Fatalf("got worked=%v err=%v, want true and no error", worked, err)
	}
	job, err := w.Jobs.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestGoodFileSucceeds(t *testing.T) {
	w := newTestWorker(t, "city,amount\nDelhi,10\nPune,20\n")
	job := runOnce(t, w, addJob(t, w, "csv_summary"))

	if job.Status != "succeeded" {
		t.Fatalf("got status %q, want succeeded", job.Status)
	}
	if !strings.Contains(string(job.Result), `"average": 15`) {
		t.Errorf("average is missing from the result: %s", job.Result)
	}
	if job.StartedAt == nil || job.FinishedAt == nil {
		t.Error("start and finish times should be set")
	}
}

func TestEmptyQueue(t *testing.T) {
	w := newTestWorker(t, "")

	worked, err := w.RunOne(context.Background())
	if err != nil || worked {
		t.Errorf("got worked=%v err=%v, want false and no error", worked, err)
	}
}

func TestFileIsDeletedOnlyWhenJobIsFinished(t *testing.T) {
	w := newTestWorker(t, "city\nDelhi\n")
	w.DeleteFiles = true
	w.RetryDelay = 0
	path := filepath.Join(w.DataDir, "input.csv")
	goodHandler := w.Handlers["csv_summary"]
	w.Handlers["csv_summary"] = func(ctx context.Context, in Input) (any, error) {
		return nil, errors.New("disk is busy")
	}
	id := addJob(t, w, "csv_summary")

	// The job will be retried, so it still needs its file.
	runOnce(t, w, id)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the file is gone before the retry: %v", err)
	}

	w.Handlers["csv_summary"] = goodHandler
	if job := runOnce(t, w, id); job.Status != "succeeded" {
		t.Fatalf("got status %q, want succeeded", job.Status)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file should be deleted, got %v", err)
	}
}
