package worker

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/testdb"
)

// runJob puts one CSV file in the queue, runs the worker once, and returns the job.
func runJob(t *testing.T, csvText string) jobs.Job {
	t.Helper()
	ctx := context.Background()

	w := &Worker{
		Jobs:    jobs.NewStore(testdb.New(t)),
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	err := os.WriteFile(filepath.Join(w.DataDir, "input.csv"), []byte(csvText), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	job, err := w.Jobs.Create(ctx, "csv_summary", jobs.Payload{File: "input.csv"})
	if err != nil {
		t.Fatal(err)
	}
	worked, err := w.RunOne(ctx)
	if err != nil || !worked {
		t.Fatalf("got worked=%v err=%v, want true and no error", worked, err)
	}

	job, err = w.Jobs.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestGoodFileSucceeds(t *testing.T) {
	job := runJob(t, "city,amount\nDelhi,10\nPune,20\n")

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

func TestBadFileFails(t *testing.T) {
	job := runJob(t, "city,amount\nDelhi\n")

	if job.Status != "failed" {
		t.Fatalf("got status %q, want failed", job.Status)
	}
	if job.Error == nil || !strings.Contains(*job.Error, "bad CSV") {
		t.Errorf("got error %v, want the reason", job.Error)
	}
}

func TestEmptyQueue(t *testing.T) {
	w := &Worker{Jobs: jobs.NewStore(testdb.New(t))}

	worked, err := w.RunOne(context.Background())
	if err != nil || worked {
		t.Errorf("got worked=%v err=%v, want false and no error", worked, err)
	}
}
