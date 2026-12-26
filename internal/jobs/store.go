// Package jobs saves jobs in PostgreSQL and reads them back.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound means there is no such job.
var ErrNotFound = errors.New("job not found")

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
	File string `json:"file"`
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
// It returns ErrNotFound if no job is ready to run.
func (s *Store) Claim(ctx context.Context) (Job, error) {
	return s.one(ctx, `
		UPDATE jobs
		SET status = 'running', attempts = attempts + 1, started_at = now()
		WHERE id = (
			SELECT id FROM jobs
			WHERE status = 'queued' AND run_at <= now()
			ORDER BY run_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+columns)
}

// Succeed saves the result of a finished job.
func (s *Store) Succeed(ctx context.Context, id int64, result json.RawMessage) error {
	_, err := s.db.Exec(ctx, `
		UPDATE jobs
		SET status = 'succeeded', result = $2, error = NULL, finished_at = now()
		WHERE id = $1`, id, result)
	return err
}

// Retry puts a job back in the queue, to run again after the delay.
func (s *Store) Retry(ctx context.Context, id int64, reason string, delay time.Duration) error {
	_, err := s.db.Exec(ctx, `
		UPDATE jobs
		SET status = 'queued', error = $2, run_at = now() + $3::interval
		WHERE id = $1`, id, reason, delay)
	return err
}

// Fail saves the reason why a job did not work. The job will not run again.
func (s *Store) Fail(ctx context.Context, id int64, reason string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE jobs
		SET status = 'failed', error = $2, finished_at = now()
		WHERE id = $1`, id, reason)
	return err
}
