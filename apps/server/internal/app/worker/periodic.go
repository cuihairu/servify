package worker

import (
	"context"
	"time"

	"servify/apps/server/internal/observability/async"

	"github.com/sirupsen/logrus"
)

// periodicJob unifies the background workers' "jitter initial delay → first run → ticker loop"
// execution template, and records for each round via async.TrackJob
// worker_jobs_total{worker_name, outcome} and worker_job_duration_seconds
// (job-level instrumentation, the last known-gaps item wired).
type periodicJob struct {
	name     string
	interval time.Duration
	logger   *logrus.Logger
	metrics  *async.WorkerMetrics
	run      func(ctx context.Context) error
}

func newPeriodicJob(name string, interval time.Duration, logger *logrus.Logger, metrics *async.WorkerMetrics, run func(ctx context.Context) error) *periodicJob {
	return &periodicJob{
		name:     name,
		interval: interval,
		logger:   logger,
		metrics:  metrics,
		run:      run,
	}
}

// loop blocks until ctx is cancelled (the worker side drives it with go).
func (p *periodicJob) loop(ctx context.Context) {
	// Add initial jitter to stagger workers on restart.
	initialDelay := jitter(p.interval, 0.1)
	if initialDelay > 0 {
		if p.logger != nil {
			p.logger.Debugf("%s worker: initial jitter delay %v", p.name, initialDelay)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(initialDelay):
		}
	}
	p.runOnce(ctx)
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.runOnce(ctx)
		}
	}
}

// runOnce runs a single job round: TrackJob records count/duration/active gauge; a single-round failure only warns
// and does not terminate the loop (DB jitter etc. retried next round).
func (p *periodicJob) runOnce(ctx context.Context) {
	err := async.TrackJob(p.name, p.metrics, func() error { return p.run(ctx) })
	if err != nil && p.logger != nil {
		p.logger.WithError(err).Warnf("%s worker: job failed", p.name)
	}
}

// jobMetricsAware is implemented by workers that need job-level instrumentation; after RegisterDefaultWorkers
// finishes registering, the shared WorkerMetrics is injected uniformly (same ObservableWorker wrapping, one place);
// directly constructed workers (tests) get TrackJob passthrough when not injected.
type jobMetricsAware interface {
	setJobMetrics(*async.WorkerMetrics)
}
