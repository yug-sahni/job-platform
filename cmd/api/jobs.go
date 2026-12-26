package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/metrics"
)

const (
	maxUploadBytes = 50 << 20 // 50 MB
	maxKeyLength   = 255
)

// handleCreateJob saves the uploaded CSV file and adds a job to the queue.
func (s *server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	file, _, err := r.FormFile("file")
	if err != nil {
		s.sendError(w, http.StatusBadRequest, "send a CSV file of up to 50 MB in the form field 'file'")
		return
	}
	defer file.Close()

	jobType := r.FormValue("type")
	payload := jobs.Payload{File: rand.Text() + ".csv"}
	switch jobType {
	case "csv_summary", "csv_clean":
	case "csv_report":
		payload.GroupBy = r.FormValue("group_by")
		payload.SumOf = r.FormValue("sum_of")
		if payload.GroupBy == "" || payload.SumOf == "" {
			s.sendError(w, http.StatusBadRequest, "a csv_report needs the fields 'group_by' and 'sum_of'")
			return
		}
	default:
		s.sendError(w, http.StatusBadRequest, "the type must be csv_summary, csv_report or csv_clean")
		return
	}

	key := r.Header.Get("Idempotency-Key")
	if len(key) > maxKeyLength {
		s.sendError(w, http.StatusBadRequest, "the Idempotency-Key is too long")
		return
	}

	path := filepath.Join(s.dataDir, payload.File)
	fileHash, err := saveFile(path, file)
	if err != nil {
		s.logger.Error("could not save file", "error", err)
		s.sendError(w, http.StatusInternalServerError, "could not save the file")
		return
	}

	created := true
	var job jobs.Job
	if key == "" {
		job, err = s.jobs.Create(r.Context(), jobType, payload)
	} else {
		job, created, err = s.jobs.CreateOnce(r.Context(), jobType, payload, key,
			fmt.Sprintf("%s:%s:%q:%q", jobType, fileHash, payload.GroupBy, payload.SumOf))
	}
	if err != nil || !created {
		os.Remove(path) // no new job needs this file
	}
	if errors.Is(err, jobs.ErrKeyReused) {
		s.sendError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err != nil {
		s.logger.Error("could not create job", "error", err)
		s.sendError(w, http.StatusInternalServerError, "could not create the job")
		return
	}
	if !created {
		s.logger.Info("job was already created", "job_id", job.ID)
		s.sendJSON(w, http.StatusOK, job)
		return
	}

	metrics.JobsCreated.WithLabelValues(job.Type).Inc()
	s.logger.Info("job created", "job_id", job.ID, "type", job.Type)
	s.sendJSON(w, http.StatusAccepted, job)
}

// handleGetJob returns one job, so the client can check its progress.
func (s *server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	if job, ok := s.findJob(w, r); ok {
		s.sendJSON(w, http.StatusOK, job)
	}
}

// handleGetFile sends the cleaned CSV file of a finished csv_clean job.
func (s *server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	job, ok := s.findJob(w, r)
	if !ok {
		return
	}
	if job.Type != "csv_clean" || job.Status != "succeeded" {
		s.sendError(w, http.StatusNotFound, "this job has no file")
		return
	}
	name := jobs.ResultFile(job.ID)
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename="+name)
	http.ServeFile(w, r, filepath.Join(s.dataDir, name))
}

// findJob reads the job in the URL. If it can't, it sends the error itself.
func (s *server) findJob(w http.ResponseWriter, r *http.Request) (jobs.Job, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.sendError(w, http.StatusBadRequest, "the job ID must be a number")
		return jobs.Job{}, false
	}

	job, err := s.jobs.Get(r.Context(), id)
	if errors.Is(err, jobs.ErrNotFound) {
		s.sendError(w, http.StatusNotFound, "job not found")
		return jobs.Job{}, false
	}
	if err != nil {
		s.logger.Error("could not read job", "job_id", id, "error", err)
		s.sendError(w, http.StatusInternalServerError, "could not read the job")
		return jobs.Job{}, false
	}
	return job, true
}

// saveFile writes the file to disk and returns its SHA-256 hash, a fingerprint of its content.
func saveFile(path string, src io.Reader) (string, error) {
	dst, err := os.Create(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, hash), src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (s *server) sendJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.logger.Error("could not send reply", "error", err)
	}
}

func (s *server) sendError(w http.ResponseWriter, status int, message string) {
	s.sendJSON(w, status, map[string]string{"error": message})
}
