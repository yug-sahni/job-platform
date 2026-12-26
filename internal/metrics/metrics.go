// Package metrics counts what the platform does, so that Prometheus can collect it.
package metrics

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	JobsCreated = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "jobs_created_total",
		Help: "Jobs added to the queue.",
	}, []string{"type"})

	// The outcome is succeeded, failed, retried or lease_lost.
	JobTries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "job_tries_total",
		Help: "Finished tries of jobs, by outcome.",
	}, []string{"type", "outcome"})

	JobSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "job_duration_seconds",
		Help:    "How long one try of a job took.",
		Buckets: prometheus.ExponentialBuckets(0.001, 2, 16), // 1 ms to 33 s
	}, []string{"type"})

	JobsRecovered = promauto.NewCounter(prometheus.CounterOpts{
		Name: "jobs_recovered_total",
		Help: "Jobs taken back from dead workers.",
	})
)

var (
	queuedJobs  = prometheus.NewDesc("jobs_queued", "Jobs waiting in the queue.", nil, nil)
	runningJobs = prometheus.NewDesc("jobs_running", "Jobs being worked on.", nil, nil)
	oldestJob   = prometheus.NewDesc("jobs_oldest_wait_seconds", "How long the oldest ready job has waited.", nil, nil)
)

// Queue asks the database about the queue each time Prometheus collects metrics.
type Queue struct {
	DB *pgxpool.Pool
}

func (q Queue) Describe(out chan<- *prometheus.Desc) {
	out <- queuedJobs
	out <- runningJobs
	out <- oldestJob
}

func (q Queue) Collect(out chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var queued, running, oldest float64
	err := q.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'queued'),
		       count(*) FILTER (WHERE status = 'running'),
		       coalesce(extract(epoch FROM now() - min(run_at)
		           FILTER (WHERE status = 'queued' AND run_at <= now())), 0)::float8
		FROM jobs
		WHERE status IN ('queued', 'running')`).Scan(&queued, &running, &oldest)
	if err != nil {
		out <- prometheus.NewInvalidMetric(queuedJobs, err)
		return
	}
	out <- prometheus.MustNewConstMetric(queuedJobs, prometheus.GaugeValue, queued)
	out <- prometheus.MustNewConstMetric(runningJobs, prometheus.GaugeValue, running)
	out <- prometheus.MustNewConstMetric(oldestJob, prometheus.GaugeValue, oldest)
}
