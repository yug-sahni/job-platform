package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	if jobType != "csv_summary" {
		s.sendError(w, http.StatusBadRequest, "unknown job type")
		return
	}

	key := r.Header.Get("Idempotency-Key")
	if len(key) > maxKeyLength {
		s.sendError(w, http.StatusBadRequest, "the Idempotency-Key is too long")
		return
	}

	name := rand.Text() + ".csv"
	path := filepath.Join(s.dataDir, name)
	fileHash, err := saveFile(path, file)
	if err != nil {
		s.logger.Error("could not save file", "error", err)
		s.sendError(w, http.StatusInternalServerError, "could not save the file")
		return
	}

	payload := jobs.Payload{File: name}
	created := true
	var job jobs.Job
	if key == "" {
		job, err = s.jobs.Create(r.Context(), jobType, payload)
	} else {
		job, created, err = s.jobs.CreateOnce(r.Context(), jobType, payload, key, jobType+":"+fileHash)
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
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.sendError(w, http.StatusBadRequest, "the job ID must be a number")
		return
	}

	job, err := s.jobs.Get(r.Context(), id)
	if errors.Is(err, jobs.ErrNotFound) {
		s.sendError(w, http.StatusNotFound, "job not found")
		return
	}
	if err != nil {
		s.logger.Error("could not read job", "job_id", id, "error", err)
		s.sendError(w, http.StatusInternalServerError, "could not read the job")
		return
	}
	s.sendJSON(w, http.StatusOK, job)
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
