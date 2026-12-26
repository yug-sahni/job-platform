// Package worker takes jobs from the queue and runs them.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"github.com/yug-sahni/job-platform/internal/csvjobs"
	"github.com/yug-sahni/job-platform/internal/jobs"
)

const (
	idleWait      = time.Second
	maxRetryDelay = time.Minute
)

// errBadJob means the job itself is wrong, so trying again will not help.
var errBadJob = errors.New("bad job")

// Handler does the work of one job type.
type Handler func(ctx context.Context, file io.Reader) (any, error)

type Worker struct {
	Jobs       *jobs.Store
	DataDir    string
	Logger     *slog.Logger
	Handlers   map[string]Handler
	JobTimeout time.Duration // the longest one try may take
	RetryDelay time.Duration // the wait before the second try
}

// New makes a worker with the normal settings.
func New(store *jobs.Store, dataDir string, logger *slog.Logger) *Worker {
	return &Worker{
		Jobs:    store,
		DataDir: dataDir,
		Logger:  logger,
		Handlers: map[string]Handler{
			"csv_summary": func(ctx context.Context, file io.Reader) (any, error) {
				return csvjobs.Summarize(file)
			},
		},
		JobTimeout: 30 * time.Second,
		RetryDelay: 2 * time.Second,
	}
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

// RunOne takes one job and runs it. It returns false if no job was ready.
func (w *Worker) RunOne(ctx context.Context) (bool, error) {
	job, err := w.Jobs.Claim(ctx)
	if errors.Is(err, jobs.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}

	logger := w.Logger.With("job_id", job.ID, "type", job.Type, "attempt", job.Attempts)
	logger.Info("job started")

	result, jobErr := w.do(ctx, job)

	switch {
	case jobErr == nil:
		err = w.Jobs.Succeed(ctx, job.ID, result)

	case isPermanent(jobErr) || job.Attempts >= job.MaxAttempts:
		logger.Error("job failed", "error", jobErr)
		err = w.Jobs.Fail(ctx, job.ID, jobErr.Error())

	default:
		delay := retryDelay(w.RetryDelay, job.Attempts)
		logger.Warn("job will be retried", "error", jobErr, "delay", delay.String())
		err = w.Jobs.Retry(ctx, job.ID, jobErr.Error(), delay)
	}
	if err != nil {
		return true, fmt.Errorf("save job %d: %w", job.ID, err)
	}
	if jobErr == nil {
		logger.Info("job succeeded")
	}
	return true, nil
}

// do runs the work itself and returns the result as JSON.
func (w *Worker) do(ctx context.Context, job jobs.Job) (result json.RawMessage, err error) {
	// If the handler panics, turn the panic into a normal error.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()

	ctx, cancel := context.WithTimeout(ctx, w.JobTimeout)
	defer cancel()

	handler, ok := w.Handlers[job.Type]
	if !ok {
		return nil, fmt.Errorf("%w: unknown type %q", errBadJob, job.Type)
	}

	var payload jobs.Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return nil, fmt.Errorf("%w: %w", errBadJob, err)
	}

	file, err := os.Open(filepath.Join(w.DataDir, payload.File))
	if err != nil {
		return nil, err
	}
	defer file.Close()

	output, err := handler(ctx, timedReader{ctx, file})
	if err != nil {
		return nil, err
	}
	return json.Marshal(output)
}

func isPermanent(err error) bool {
	return errors.Is(err, csvjobs.ErrBadFile) || errors.Is(err, errBadJob)
}

// retryDelay doubles the wait after each try: 2s, 4s, 8s, and so on.
// It adds a random extra of up to half, so failed jobs don't all come back at once.
func retryDelay(first time.Duration, attempts int) time.Duration {
	delay := first
	for i := 1; i < attempts && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	delay = min(delay, maxRetryDelay)
	return delay + rand.N(delay/2+1)
}

// timedReader stops reading when the job's time is up.
type timedReader struct {
	ctx  context.Context
	file io.Reader
}

func (r timedReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(buffer)
}
