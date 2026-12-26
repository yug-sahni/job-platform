// Package worker takes jobs from the queue and runs them.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/yug-sahni/job-platform/internal/csvjobs"
	"github.com/yug-sahni/job-platform/internal/jobs"
)

const idleWait = time.Second

type Worker struct {
	Jobs    *jobs.Store
	DataDir string
	Logger  *slog.Logger
}

// Run keeps taking jobs until ctx is cancelled. It finishes its current job first.
func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		worked, err := w.RunOne(context.WithoutCancel(ctx))
		if err != nil {
			w.Logger.Error("worker problem", "error", err)
		}
		if worked && err == nil {
			continue // there may be more jobs waiting
		}

		select {
		case <-ctx.Done():
		case <-time.After(idleWait):
		}
	}
}

// RunOne takes one job and runs it. It returns false if the queue was empty.
func (w *Worker) RunOne(ctx context.Context) (bool, error) {
	job, err := w.Jobs.Claim(ctx)
	if errors.Is(err, jobs.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}

	logger := w.Logger.With("job_id", job.ID, "type", job.Type)
	logger.Info("job started")

	result, err := w.do(job)
	if err != nil {
		logger.Warn("job failed", "error", err)
		return true, w.Jobs.Fail(ctx, job.ID, err.Error())
	}

	if err := w.Jobs.Succeed(ctx, job.ID, result); err != nil {
		return true, fmt.Errorf("save result of job %d: %w", job.ID, err)
	}
	logger.Info("job succeeded")
	return true, nil
}

// do runs the work itself and returns the result as JSON.
func (w *Worker) do(job jobs.Job) (json.RawMessage, error) {
	var payload jobs.Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return nil, fmt.Errorf("bad payload: %w", err)
	}

	file, err := os.Open(filepath.Join(w.DataDir, payload.File))
	if err != nil {
		return nil, err
	}
	defer file.Close()

	switch job.Type {
	case "csv_summary":
		summary, err := csvjobs.Summarize(file)
		if err != nil {
			return nil, err
		}
		return json.Marshal(summary)
	default:
		return nil, fmt.Errorf("unknown job type %q", job.Type)
	}
}
