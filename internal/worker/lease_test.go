package worker

import (
	"context"
	"errors"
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
	w.Handlers["csv_summary"] = func(ctx context.Context, in Input) (any, error) {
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

func TestSlowWorkerLeavesTheFileForTheNextOne(t *testing.T) {
	w := newTestWorker(t, "city\nDelhi\n")
	w.DeleteFiles = true
	w.Lease = time.Microsecond // the lease runs out at once
	goodHandler := w.Handlers["csv_summary"]
	w.Handlers["csv_summary"] = func(ctx context.Context, in Input) (any, error) {
		// While this worker is still busy, the job goes back to the queue.
		for {
			count, err := w.Jobs.Recover(context.Background())
			if count > 0 || err != nil {
				return "done", err
			}
		}
	}
	id := addJob(t, w, "csv_summary")
	if job := runOnce(t, w, id); job.Status != "queued" {
		t.Fatalf("got status %q, want queued", job.Status)
	}

	// The next worker still needs the file.
	w.Lease = time.Minute
	w.Handlers["csv_summary"] = goodHandler
	for worked := false; !worked; time.Sleep(10 * time.Millisecond) {
		// Right after a job is lost, its row can still be locked for a moment, so try again.
		var err error
		if worked, err = w.RunOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	job, err := w.Jobs.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "succeeded" {
		t.Errorf("got status %q, want succeeded", job.Status)
	}
}
