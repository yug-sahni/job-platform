package worker

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPermanentErrorsFailAtOnce(t *testing.T) {
	tests := map[string]struct{ jobType, csvText, wantError string }{
		"bad file":     {"csv_summary", "city,amount\nDelhi\n", "bad CSV"},
		"unknown type": {"make_tea", "city\nDelhi\n", "unknown type"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			w := newTestWorker(t, test.csvText)
			job := runOnce(t, w, addJob(t, w, test.jobType))

			if job.Status != "failed" || job.Attempts != 1 {
				t.Errorf("got %s after %d attempts, want failed after 1", job.Status, job.Attempts)
			}
			if job.Error == nil || !strings.Contains(*job.Error, test.wantError) {
				t.Errorf("got error %v, want %q", job.Error, test.wantError)
			}
		})
	}
}

func TestTemporaryProblemsAreRetried(t *testing.T) {
	tests := map[string]struct {
		handler   Handler
		wantError string
	}{
		"failure": {
			func(ctx context.Context, file io.Reader) (any, error) {
				return nil, errors.New("disk is busy")
			}, "disk is busy",
		},
		"timeout": {
			func(ctx context.Context, file io.Reader) (any, error) {
				<-ctx.Done() // wait until the time is up
				return io.ReadAll(file)
			}, "deadline exceeded",
		},
		"panic": {
			func(ctx context.Context, file io.Reader) (any, error) {
				var list []int
				return list[5], nil // there is no item 5, so this panics
			}, "panic: ",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			w := newTestWorker(t, "city\nDelhi\n")
			w.JobTimeout = 50 * time.Millisecond
			w.RetryDelay = time.Hour
			goodHandler := w.Handlers["csv_summary"]
			w.Handlers["csv_summary"] = test.handler
			id := addJob(t, w, "csv_summary")

			// The first try goes wrong, so the job goes back to the queue.
			job := runOnce(t, w, id)
			if job.Status != "queued" || job.Attempts != 1 {
				t.Fatalf("got %s after %d attempts, want queued after 1", job.Status, job.Attempts)
			}
			if job.Error == nil || !strings.Contains(*job.Error, test.wantError) {
				t.Errorf("got error %v, want %q", job.Error, test.wantError)
			}

			// It must wait for its delay before it can run again.
			worked, err := w.RunOne(context.Background())
			if err != nil || worked {
				t.Fatalf("got worked=%v err=%v, want the job to wait", worked, err)
			}

			// When the delay is over and the problem is gone, it succeeds.
			if err := w.Jobs.Retry(context.Background(), id, "", 0); err != nil {
				t.Fatal(err)
			}
			w.JobTimeout = time.Minute
			w.Handlers["csv_summary"] = goodHandler
			job = runOnce(t, w, id)
			if job.Status != "succeeded" || job.Attempts != 2 || job.Error != nil {
				t.Errorf("got %s after %d attempts, want succeeded after 2", job.Status, job.Attempts)
			}
		})
	}
}

func TestJobFailsAfterLastAttempt(t *testing.T) {
	w := newTestWorker(t, "city\nDelhi\n")
	w.RetryDelay = 0
	w.Handlers["csv_summary"] = func(ctx context.Context, file io.Reader) (any, error) {
		return nil, errors.New("disk is busy")
	}
	id := addJob(t, w, "csv_summary")

	for attempt := 1; attempt <= 5; attempt++ {
		want := "queued"
		if attempt == 5 {
			want = "failed"
		}
		job := runOnce(t, w, id)
		if job.Status != want || job.Attempts != attempt {
			t.Fatalf("got %s after %d attempts, want %s after %d", job.Status, job.Attempts, want, attempt)
		}
	}
}

func TestRetryDelayGrows(t *testing.T) {
	want := []time.Duration{2, 4, 8, 16, 32, 60, 60} // seconds
	for i, seconds := range want {
		low := seconds * time.Second
		got := retryDelay(2*time.Second, i+1)
		if got < low || got > low*3/2 {
			t.Errorf("attempt %d: got %v, want between %v and %v", i+1, got, low, low*3/2)
		}
	}
}
