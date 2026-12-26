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
	"github.com/yug-sahni/job-platform/internal/metrics"
)

const (
	idleWait      = time.Second
	maxRetryDelay = time.Minute
)

// errBadJob means the job itself is wrong, so trying again will not help.
var errBadJob = errors.New("bad job")

// Input is what a handler gets to work with.
type Input struct {
	File       io.Reader
	Payload    jobs.Payload
	ResultPath string // where to save a file, if the job makes one
}

// Handler does the work of one job type. It must be safe to run twice.
type Handler func(ctx context.Context, in Input) (any, error)

type Worker struct {
	Jobs        *jobs.Store
	DataDir     string
	Logger      *slog.Logger
	Handlers    map[string]Handler
	JobTimeout  time.Duration // the longest one try may take
	RetryDelay  time.Duration // the wait before the second try
	Lease       time.Duration // how long a job stays ours without a heartbeat
	DeleteFiles bool          // delete the uploaded file once its job is finished
}

// New makes a worker with the normal settings.
func New(store *jobs.Store, dataDir string, logger *slog.Logger) *Worker {
	return &Worker{
		Jobs:    store,
		DataDir: dataDir,
		Logger:  logger,
		Handlers: map[string]Handler{
			"csv_summary": func(ctx context.Context, in Input) (any, error) {
				return csvjobs.Summarize(in.File)
			},
			"csv_report": func(ctx context.Context, in Input) (any, error) {
				return csvjobs.Report(in.File, in.Payload.GroupBy, in.Payload.SumOf)
			},
			"csv_clean": cleanFile,
		},
		JobTimeout: 30 * time.Second,
		RetryDelay: 2 * time.Second,
		Lease:      15 * time.Second,
	}
}

// Run keeps taking jobs until ctx is cancelled. It finishes its current job first.
func (w *Worker) Run(ctx context.Context) {
	go w.recoverJobs(ctx)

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
	job, err := w.Jobs.Claim(ctx, w.Lease)
	if errors.Is(err, jobs.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}

	logger := w.Logger.With("job_id", job.ID, "type", job.Type, "attempt", job.Attempts)
	logger.Info("job started")

	jobCtx, stopJob := context.WithTimeout(ctx, w.JobTimeout)
	defer stopJob()
	go w.heartbeat(jobCtx, stopJob, job, logger)

	started := time.Now()
	result, jobErr := w.do(jobCtx, job)
	metrics.JobSeconds.WithLabelValues(job.Type).Observe(time.Since(started).Seconds())

	var outcome string
	switch {
	case jobErr == nil:
		outcome = "succeeded"
		err = w.Jobs.Succeed(ctx, job, result)

	case isPermanent(jobErr) || job.Attempts >= job.MaxAttempts:
		outcome = "failed"
		logger.Error("job failed", "error", jobErr)
		err = w.Jobs.Fail(ctx, job, jobErr.Error())

	default:
		outcome = "retried"
		delay := retryDelay(w.RetryDelay, job.Attempts)
		logger.Warn("job will be retried", "error", jobErr, "delay", delay.String())
		err = w.Jobs.Retry(ctx, job, jobErr.Error(), delay)
	}
	if errors.Is(err, jobs.ErrLeaseLost) {
		metrics.JobTries.WithLabelValues(job.Type, "lease_lost").Inc()
		if w.DeleteFiles && outcome != "retried" {
			w.deleteFile(job, logger)
		}
		logger.Warn("another worker has this job now, so this result is dropped")
		return true, nil
	}
	if err != nil {
		return true, fmt.Errorf("save job %d: %w", job.ID, err)
	}
	metrics.JobTries.WithLabelValues(job.Type, outcome).Inc()
	if w.DeleteFiles && outcome != "retried" {
		w.deleteFile(job, logger)
	}
	if jobErr == nil {
		logger.Info("job succeeded")
	}
	return true, nil
}

// heartbeat keeps the lease alive until the job ends. If the lease is lost, it stops the job.
func (w *Worker) heartbeat(ctx context.Context, stopJob func(), job jobs.Job, logger *slog.Logger) {
	ticker := time.NewTicker(w.Lease / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := w.Jobs.Heartbeat(ctx, job, w.Lease)
			if errors.Is(err, jobs.ErrLeaseLost) {
				stopJob()
				return
			}
			if err != nil && ctx.Err() == nil {
				logger.Warn("heartbeat failed", "error", err)
			}
		}
	}
}

// recoverJobs looks for jobs of dead workers, again and again.
func (w *Worker) recoverJobs(ctx context.Context) {
	ticker := time.NewTicker(w.Lease / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			count, err := w.Jobs.Recover(ctx)
			if err != nil && ctx.Err() == nil {
				w.Logger.Error("could not recover jobs", "error", err)
			}
			if count > 0 {
				metrics.JobsRecovered.Add(float64(count))
				w.Logger.Warn("recovered jobs of a dead worker", "count", count)
			}
		}
	}
}

// do runs the work itself and returns the result as JSON.
func (w *Worker) do(ctx context.Context, job jobs.Job) (result json.RawMessage, err error) {
	// If the handler panics, turn the panic into a normal error.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()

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

	output, err := handler(ctx, Input{
		File:       timedReader{ctx, file},
		Payload:    payload,
		ResultPath: filepath.Join(w.DataDir, jobs.ResultFile(job.ID)),
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(output)
}

// deleteFile removes the uploaded file of a finished job, because nobody needs it any more.
func (w *Worker) deleteFile(job jobs.Job, logger *slog.Logger) {
	var payload jobs.Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.File == "" {
		return
	}
	if err := os.Remove(filepath.Join(w.DataDir, payload.File)); err != nil {
		logger.Warn("could not delete the uploaded file", "error", err)
	}
}

// cleanFile writes to a temporary file first and renames it at the end.
// So nobody ever sees a half-written result, even if this worker dies.
func cleanFile(ctx context.Context, in Input) (any, error) {
	temp, err := os.CreateTemp(filepath.Dir(in.ResultPath), "temp-*.csv")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name()) // does nothing after the rename

	result, err := csvjobs.Clean(in.File, temp)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	return result, os.Rename(temp.Name(), in.ResultPath)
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
