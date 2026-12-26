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
	ID         int64           `json:"id"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"-"`
	Status     string          `json:"status"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      *string         `json:"error,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	StartedAt  *time.Time      `json:"started_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// Payload is the input of a CSV job.
type Payload struct {
	File string `json:"file"`
}

const columns = `id, type, payload, status, result, error, created_at, started_at, finished_at`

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
