// Package jobs saves jobs in PostgreSQL and reads them back.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound means there is no such job.
var ErrNotFound = errors.New("job not found")

// ErrLeaseLost means the worker no longer owns the job, so it must not save anything.
var ErrLeaseLost = errors.New("lease lost")

// ErrKeyReused means the same idempotency key was sent with a different request.
var ErrKeyReused = errors.New("idempotency key was already used for a different request")

// Job is one row of the jobs table.
type Job struct {
	ID          int64           `json:"id"`
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"-"`
	Status      string          `json:"status"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"max_attempts"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       *string         `json:"error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	RunAt       time.Time       `json:"run_at"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
}

// Payload is the input of a CSV job.
type Payload struct {
	File    string `json:"file"`
	GroupBy string `json:"group_by,omitempty"` // only for reports
	SumOf   string `json:"sum_of,omitempty"`   // only for reports
}

// ResultFile is the name of the file that a job makes, if it makes one.
func ResultFile(jobID int64) string {
	return fmt.Sprintf("result-%d.csv", jobID)
}

const columns = `id, type, payload, status, attempts, max_attempts, result, error,
	created_at, run_at, started_at, finished_at`

// Store runs the SQL for jobs.
type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Create saves a new job. Its status starts as "queued".
func (s *Store) Create(ctx context.Context, jobType string, payload Payload) (Job, error) {
	return s.one(ctx, `
		INSERT INTO jobs (type, payload)
		VALUES ($1, $2)
		RETURNING `+columns, jobType, payload)
}

// CreateOnce saves a new job, unless there is already a job with this key.
// In that case it returns the old job, and created is false.
func (s *Store) CreateOnce(ctx context.Context, jobType string, payload Payload, key, requestHash string) (job Job, created bool, err error) {
	job, err = s.one(ctx, `
		INSERT INTO jobs (type, payload, idempotency_key, request_hash)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+columns, jobType, payload, key, requestHash)
	if err == nil {
		return job, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Job{}, false, err
	}

	// Nothing was inserted, so the key exists. It must belong to the same request.
	job, err = s.one(ctx, `
		SELECT `+columns+` FROM jobs
		WHERE idempotency_key = $1 AND request_hash = $2`, key, requestHash)
	if errors.Is(err, ErrNotFound) {
		return Job{}, false, ErrKeyReused
	}
	return job, false, err
}

// Get finds one job by its ID.
func (s *Store) Get(ctx context.Context, id int64) (Job, error) {
	return s.one(ctx, `SELECT `+columns+` FROM jobs WHERE id = $1`, id)
}

// one runs a query that returns a single job.
func (s *Store) one(ctx context.Context, query string, args ...any) (Job, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return Job{}, err
	}
	job, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Job])
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// Claim takes the oldest queued job and marks it "running".
// The job belongs to the caller until the lease runs out.
// It returns ErrNotFound if no job is ready to run.
func (s *Store) Claim(ctx context.Context, lease time.Duration) (Job, error) {
	return s.one(ctx, `
		UPDATE jobs
		SET status = 'running', attempts = attempts + 1, started_at = now(),
		    lease_until = now() + $1::interval
		WHERE id = (
			SELECT id FROM jobs
			WHERE status = 'queued' AND run_at <= now()
			ORDER BY run_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+columns, lease)
}

// Heartbeat makes the lease longer, to show that the worker is still alive.
func (s *Store) Heartbeat(ctx context.Context, job Job, lease time.Duration) error {
	return s.update(ctx, job, `lease_until = now() + $3::interval`, lease)
}

// Succeed saves the result of a finished job.
func (s *Store) Succeed(ctx context.Context, job Job, result json.RawMessage) error {
	return s.update(ctx, job, `
		status = 'succeeded', result = $3, error = NULL,
		finished_at = now(), lease_until = NULL`, result)
}

// Retry puts a job back in the queue, to run again after the delay.
func (s *Store) Retry(ctx context.Context, job Job, reason string, delay time.Duration) error {
	return s.update(ctx, job, `
		status = 'queued', error = $3, run_at = now() + $4::interval,
		lease_until = NULL`, reason, delay)
}

// Fail saves the reason why a job did not work. The job will not run again.
func (s *Store) Fail(ctx context.Context, job Job, reason string) error {
	return s.update(ctx, job, `
		status = 'failed', error = $3,
		finished_at = now(), lease_until = NULL`, reason)
}

// update changes a job, but only if the caller still owns it.
// Every claim raises attempts by one, so an old owner has an old number.
func (s *Store) update(ctx context.Context, job Job, set string, args ...any) error {
	args = append([]any{job.ID, job.Attempts}, args...)
	tag, err := s.db.Exec(ctx, `
		UPDATE jobs SET `+set+`
		WHERE id = $1 AND attempts = $2 AND status = 'running'`, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Recover finds running jobs whose lease ran out, because their worker died.
// They go back to the queue, or fail if they have no attempts left.
func (s *Store) Recover(ctx context.Context) (int64, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE jobs
		SET status      = CASE WHEN attempts < max_attempts THEN 'queued' ELSE 'failed' END,
		    finished_at = CASE WHEN attempts < max_attempts THEN NULL ELSE now() END,
		    error       = 'the worker stopped responding',
		    run_at      = now(),
		    lease_until = NULL
		WHERE id IN (
			SELECT id FROM jobs
			WHERE status = 'running' AND lease_until < now()
			FOR UPDATE SKIP LOCKED
		)`)
	return tag.RowsAffected(), err
}
