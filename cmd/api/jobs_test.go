package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/testdb"
)

func newTestServer(t *testing.T) *server {
	t.Helper()
	db := testdb.New(t)
	return &server{
		db:      db,
		jobs:    jobs.NewStore(db),
		dataDir: t.TempDir(),
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// submit sends a CSV file to POST /jobs. It returns the status code and the job ID.
func submit(t *testing.T, s *server, key, csvText string) (int, int64) {
	t.Helper()

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("type", "csv_summary")
	file, err := form.CreateFormFile("file", "input.csv")
	if err != nil {
		t.Error(err)
		return 0, 0
	}
	io.WriteString(file, csvText)
	form.Close()

	req := httptest.NewRequest("POST", "/jobs", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res := httptest.NewRecorder()
	s.routes().ServeHTTP(res, req)

	var job jobs.Job
	if err := json.Unmarshal(res.Body.Bytes(), &job); err != nil {
		t.Error(err)
	}
	return res.Code, job.ID
}

func TestSameKeyAtOnceMakesOneJob(t *testing.T) {
	const submitCount = 20
	s := newTestServer(t)

	codes := make([]int, submitCount)
	ids := make([]int64, submitCount)
	var wg sync.WaitGroup
	for i := range submitCount {
		wg.Go(func() {
			codes[i], ids[i] = submit(t, s, "order-42", "city\nDelhi\n")
		})
	}
	wg.Wait()

	accepted := 0
	for i := range submitCount {
		if ids[i] == 0 || ids[i] != ids[0] {
			t.Errorf("got job %d, want everyone to get job %d", ids[i], ids[0])
		}
		if codes[i] == http.StatusAccepted {
			accepted++
		}
	}
	if accepted != 1 {
		t.Errorf("%d submits created a job, want 1", accepted)
	}

	var jobCount int
	err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM jobs`).Scan(&jobCount)
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 || len(files) != 1 {
		t.Errorf("got %d jobs and %d files, want 1 and 1", jobCount, len(files))
	}
}

func TestSameKeyWithDifferentFileIsRefused(t *testing.T) {
	s := newTestServer(t)
	submit(t, s, "order-42", "city\nDelhi\n")

	code, _ := submit(t, s, "order-42", "city\nMumbai\n")
	if code != http.StatusUnprocessableEntity {
		t.Errorf("got status %d, want 422", code)
	}
}

func TestNoKeyMakesNewJobs(t *testing.T) {
	s := newTestServer(t)
	_, first := submit(t, s, "", "city\nDelhi\n")
	_, second := submit(t, s, "", "city\nDelhi\n")
	if first == second {
		t.Errorf("both submits got job %d, want two different jobs", first)
	}
}
