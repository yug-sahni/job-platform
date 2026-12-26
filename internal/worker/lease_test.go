package worker

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/yug-sahni/job-platform/internal/jobs"
)

func TestJobOfDeadWorkerIsRecovered(t *testing.T) {
	ctx := context.Background()
	w := newTestWorker(t, "city\nDelhi\n")
	id := addJob(t, w, "csv_summary")

	// A worker takes the job and "dies": it never sends a heartbeat.
	oldJob, err := w.Jobs.Claim(ctx, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := w.Jobs.Recover(ctx); err != nil || count != 0 {
		t.Fatalf("recovered %d jobs (err=%v) before the lease ran out, want 0", count, err)
	}
	time.Sleep(200 * time.Millisecond)
	if count, err := w.Jobs.Recover(ctx); err != nil || count != 1 {
		t.Fatalf("recovered %d jobs (err=%v), want 1", count, err)
	}

	// Another worker finishes it.
	job := runOnce(t, w, id)
	if job.Status != "succeeded" || job.Attempts != 2 {
		t.Fatalf("got %s after %d attempts, want succeeded after 2", job.Status, job.Attempts)
	}

	// If the first worker was only slow, it may not change the job any more.
	err = w.Jobs.Fail(ctx, oldJob, "too late")
	if !errors.Is(err, jobs.ErrLeaseLost) {
		t.Errorf("got error %v, want ErrLeaseLost", err)
	}
}

func TestJobThatKeepsKillingWorkersFails(t *testing.T) {
	ctx := context.Background()
	w := newTestWorker(t, "city\nDelhi\n")
	id := addJob(t, w, "csv_summary")

	for range 5 {
		if _, err := w.Jobs.Claim(ctx, 0); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
		if _, err := w.Jobs.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}

	job, err := w.Jobs.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "failed" {
		t.Errorf("got status %q, want failed", job.Status)
	}
}

func TestHeartbeatKeepsSlowJob(t *testing.T) {
	w := newTestWorker(t, "city\nDelhi\n")
	w.Lease = 300 * time.Millisecond
	w.Handlers["csv_summary"] = func(ctx context.Context, file io.Reader) (any, error) {
		time.Sleep(time.Second) // much longer than the lease
		count, err := w.Jobs.Recover(ctx)
		if count != 0 {
			t.Errorf("the job was taken away from a living worker")
		}
		return "done", err
	}

	job := runOnce(t, w, addJob(t, w, "csv_summary"))
	if job.Status != "succeeded" || job.Attempts != 1 {
		t.Errorf("got %s after %d attempts, want succeeded after 1", job.Status, job.Attempts)
	}
}
