package worker

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"time"

	"servify/apps/server/internal/app/bootstrap"
	"servify/apps/server/internal/config"
	analyticsdelivery "servify/apps/server/internal/modules/analytics/delivery"
	automationapp "servify/apps/server/internal/modules/automation/application"
	customerapp "servify/apps/server/internal/modules/customer/application"
	customerinfra "servify/apps/server/internal/modules/customer/infra"
	emaildelivery "servify/apps/server/internal/modules/email/delivery"
	qualityapp "servify/apps/server/internal/modules/quality/application"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	satisfapp "servify/apps/server/internal/modules/satisfaction/application"
	slapp "servify/apps/server/internal/modules/sla/application"
	"servify/apps/server/internal/modules/ticket/outbox"
	webhookapp "servify/apps/server/internal/modules/webhook/application"
	"servify/apps/server/internal/observability/async"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	auditplatform "servify/apps/server/internal/platform/audit"
	"servify/apps/server/internal/platform/channel"
	"servify/apps/server/internal/platform/channel/chatconnector"
	"servify/apps/server/internal/platform/usersecurity"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// jitter returns a random duration in [0, fraction*base).
// Returns 0 if base is negative or fraction <= 0.
func jitter(base time.Duration, fraction float64) time.Duration {
	if fraction <= 0 || base <= 0 {
		return 0
	}
	return time.Duration(float64(base) * fraction * rand.Float64())
}

type statisticsService interface {
	// RunDailyStatsUpdate aggregates the daily stats for a given date (single round; the loop is worker-driven).
	RunDailyStatsUpdate(ctx context.Context, day time.Time) error
}

// StatisticsWorker runs periodic daily-stats aggregation.
type StatisticsWorker struct {
	service  statisticsService
	interval time.Duration
	logger   *logrus.Logger
	metrics  *async.WorkerMetrics

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

type RuntimeWorkerDependencies interface {
	StatisticsServiceForWorker() *analyticsdelivery.DailyStatsRunner
	SLAServiceForWorker() slapp.SLAMonitor
	WebhookDeliveryForWorker() webhookapp.Processor
	EmailPollAdapterForWorker() emaildelivery.PollProcessor
	QualityScanForWorker() *qualityapp.QualityService
	WaitingQueueForWorker() *routingdelivery.HandlerServiceAdapter
	SurveysForWorker() satisfapp.SurveyEmailProcessor
	AutomationTimersForWorker() automationapp.TimerProcessor
	ChatConnectorsForWorker() *chatconnector.Supervisor
	ChatPayloadStoreForWorker() *channel.LocalPayloadStore
	TicketOutboxForWorker() outbox.WorkerContract
}

// RegisterDefaultWorkers registers the default background workers for the server runtime.
func RegisterDefaultWorkers(app *bootstrap.App, cfg *config.Config, db *gorm.DB, deps RuntimeWorkerDependencies) {
	if app == nil || cfg == nil || deps == nil {
		return
	}

	app.RegisterWorker(NewStatisticsWorker(deps.StatisticsServiceForWorker(), time.Hour, app.Logger))
	app.RegisterWorker(NewSLAMonitorWorker(deps.SLAServiceForWorker(), 5*time.Minute, app.Logger))

	if processor := deps.WebhookDeliveryForWorker(); processor != nil {
		app.RegisterWorker(NewWebhookDeliveryWorker(processor, 30*time.Second, app.Logger))
	}

	if processor := deps.TicketOutboxForWorker(); processor != nil {
		app.RegisterWorker(NewTicketOutboxWorker(processor, 5*time.Second, app.Logger))
	}

	if processor := deps.EmailPollAdapterForWorker(); processor != nil {
		interval := time.Duration(cfg.Email.PollIntervalSeconds) * time.Second
		app.RegisterWorker(NewEmailPollWorker(processor, interval, app.Logger))
	}

	// chat channel installation polling: one supervisor process manages the
	// memex polling loops of all enabled installations (assembled from enabled rows at startup, cancelled together at shutdown).
	if supervisor := deps.ChatConnectorsForWorker(); supervisor != nil {
		app.RegisterWorker(&chatConnectorWorker{supervisor: supervisor})
	}

	// Chat raw message retention (contract 30-day cap): the store exists only when the environment provides SERVIFY_CHAT_PAYLOAD_KEY;
	// nil keeps retention off and the worker unregistered.
	if payloads := deps.ChatPayloadStoreForWorker(); payloads != nil {
		app.RegisterWorker(NewChatPayloadRetentionWorker(payloads, 6*time.Hour, app.Logger))
	}

	if scanner := deps.QualityScanForWorker(); scanner != nil {
		interval := time.Duration(cfg.Quality.ScanIntervalSeconds) * time.Second
		app.RegisterWorker(NewQualityReviewWorker(scanner, interval, app.Logger))
	}

	if dispatcher := deps.WaitingQueueForWorker(); dispatcher != nil {
		interval := time.Duration(cfg.Routing.DispatchIntervalSeconds) * time.Second
		app.RegisterWorker(NewWaitingQueueWorker(dispatcher, interval, app.Logger))
	}

	if surveyService := deps.SurveysForWorker(); surveyService != nil {
		app.RegisterWorker(NewSurveyEmailWorker(surveyService, app.Logger))
	}

	if processor := deps.AutomationTimersForWorker(); processor != nil {
		interval := time.Duration(cfg.Automation.TimerScanIntervalSeconds) * time.Second
		app.RegisterWorker(NewAutomationTimerWorker(processor, interval, app.Logger))
	}

	if cfg.Security.Audit.Enabled && db != nil {
		retention := auditplatform.NewGormRetentionService(db, cfg.Security.Audit.Retention, cfg.Security.Audit.CleanupBatchSize)
		// Hot/cold tiering (T3): when an archive directory is configured, first drop a gzip JSON snapshot into the cold tier before deletion;
		// an archive failure aborts this cleanup round (no unarchived deletions).
		if dir := strings.TrimSpace(cfg.Security.Audit.ArchiveDir); dir != "" {
			if writer, err := auditplatform.NewFileArchiveWriter(dir); err != nil {
				app.Logger.Warnf("audit archive disabled: %v", err)
			} else {
				retention = retention.WithArchive(writer)
			}
		}
		app.RegisterWorker(NewAuditCleanupWorker(
			retention,
			cfg.Security.Audit.CleanupInterval,
			app.Logger,
		))
	}
	if cfg.Security.TokenRevocation.Enabled && db != nil {
		app.RegisterWorker(NewRevokedTokenCleanupWorker(
			usersecurity.NewGormRevokedTokenRetentionService(db, cfg.Security.TokenRevocation.CleanupBatchSize),
			cfg.Security.TokenRevocation.CleanupInterval,
			app.Logger,
		))
	}
	// Customer data retention cleanup (B2-2b): when privacy.retention_days > 0, periodically erase
	// message content of ended sessions and content of closed tickets (off by default, existing behavior kept).
	if cfg.Privacy.RetentionDays > 0 && db != nil {
		retention := customerapp.NewRetentionService(
			customerinfra.NewGormDataBoundaryRepository(db),
			cfg.Privacy.RetentionDays,
		)
		app.RegisterWorker(NewRetentionCleanupWorker(retention, cfg.Privacy.CleanupInterval, app.Logger))
	}
	// Background worker observability wiring: after all registrations, job-level metrics are injected and wrapped uniformly:
	// worker_active_jobs{worker_name} (wrapper layer) and worker_jobs_total /
	// worker_job_duration_seconds (periodicJob TrackJob each round).
	// The collector mounts on the process-level registry, registered once per process (tests assemble repeatedly).
	for i := range app.Workers {
		if setter, ok := app.Workers[i].(jobMetricsAware); ok {
			setter.setJobMetrics(sharedWorkerMetrics())
		}
		app.Workers[i] = async.NewObservableWorker(app.Workers[i], sharedWorkerMetrics())
	}
}

var (
	workerMetricsOnce sync.Once
	workerMetrics     *async.WorkerMetrics
)

func sharedWorkerMetrics() *async.WorkerMetrics {
	workerMetricsOnce.Do(func() {
		workerMetrics = async.NewWorkerMetrics(svcmetrics.DefaultRegistry)
	})
	return workerMetrics
}

func NewStatisticsWorker(service statisticsService, interval time.Duration, logger *logrus.Logger) bootstrap.Worker {
	if interval <= 0 {
		interval = time.Hour
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &StatisticsWorker{
		service:  service,
		interval: interval,
		logger:   logger,
	}
}

func (w *StatisticsWorker) Name() string { return "statistics-daily-stats" }

func (w *StatisticsWorker) setJobMetrics(m *async.WorkerMetrics) { w.metrics = m }

func (w *StatisticsWorker) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil || w.service == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.cancel = cancel
	w.done = done
	// The first round backfills only today; later rounds backfill today+yesterday (cross-day boundary undercount fallback).
	firstRun := true
	go func() {
		defer close(done)
		newPeriodicJob(w.Name(), w.interval, w.logger, w.metrics, func(ctx context.Context) error {
			day := time.Now()
			if firstRun {
				firstRun = false
				return w.service.RunDailyStatsUpdate(ctx, day)
			}
			// The two steps run independently (any failure marks the whole round failed, without blocking each other).
			return errors.Join(
				w.service.RunDailyStatsUpdate(ctx, day),
				w.service.RunDailyStatsUpdate(ctx, day.AddDate(0, 0, -1)),
			)
		}).loop(ctx)
	}()
	return nil
}

func (w *StatisticsWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.cancel = nil
	w.done = nil
	w.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type slaMonitorService interface {
	// RunMonitorOnce runs one SLA breach scan (single round; the loop is worker-driven).
	RunMonitorOnce(ctx context.Context) error
}

// SLAMonitorWorker runs periodic SLA violation scanning.
type SLAMonitorWorker struct {
	service  slaMonitorService
	interval time.Duration
	logger   *logrus.Logger
	metrics  *async.WorkerMetrics

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewSLAMonitorWorker(service slaMonitorService, interval time.Duration, logger *logrus.Logger) bootstrap.Worker {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &SLAMonitorWorker{
		service:  service,
		interval: interval,
		logger:   logger,
	}
}

func (w *SLAMonitorWorker) Name() string { return "sla-monitor" }

func (w *SLAMonitorWorker) setJobMetrics(m *async.WorkerMetrics) { w.metrics = m }

func (w *SLAMonitorWorker) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil || w.service == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.cancel = cancel
	w.done = done
	go func() {
		defer close(done)
		newPeriodicJob(w.Name(), w.interval, w.logger, w.metrics, w.service.RunMonitorOnce).loop(ctx)
	}()
	return nil
}

func (w *SLAMonitorWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.cancel = nil
	w.done = nil
	w.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type auditRetentionService interface {
	Cleanup(context.Context, time.Time) (int64, error)
}

// AuditCleanupWorker periodically deletes expired audit logs.
type AuditCleanupWorker struct {
	service  auditRetentionService
	interval time.Duration
	logger   *logrus.Logger
	now      func() time.Time
	metrics  *async.WorkerMetrics

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewAuditCleanupWorker(service auditRetentionService, interval time.Duration, logger *logrus.Logger) bootstrap.Worker {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &AuditCleanupWorker{
		service:  service,
		interval: interval,
		logger:   logger,
		now:      time.Now,
	}
}

func (w *AuditCleanupWorker) Name() string { return "audit-retention-cleanup" }

func (w *AuditCleanupWorker) setJobMetrics(m *async.WorkerMetrics) { w.metrics = m }

func (w *AuditCleanupWorker) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil || w.service == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.cancel = cancel
	w.done = done
	go func() {
		defer close(done)
		newPeriodicJob(w.Name(), w.interval, w.logger, w.metrics, func(ctx context.Context) error {
			deleted, err := w.service.Cleanup(ctx, w.now().UTC())
			if err != nil {
				return err
			}
			if deleted > 0 && w.logger != nil {
				w.logger.Infof("audit cleanup worker: deleted %d expired audit logs", deleted)
			}
			return nil
		}).loop(ctx)
	}()
	return nil
}

func (w *AuditCleanupWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.cancel = nil
	w.done = nil
	w.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type revokedTokenRetentionService interface {
	Cleanup(context.Context, time.Time) (int64, error)
}

// RevokedTokenCleanupWorker periodically deletes expired revoked-token entries.
type RevokedTokenCleanupWorker struct {
	service  revokedTokenRetentionService
	interval time.Duration
	logger   *logrus.Logger
	now      func() time.Time
	metrics  *async.WorkerMetrics

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewRevokedTokenCleanupWorker(service revokedTokenRetentionService, interval time.Duration, logger *logrus.Logger) bootstrap.Worker {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &RevokedTokenCleanupWorker{
		service:  service,
		interval: interval,
		logger:   logger,
		now:      time.Now,
	}
}

func (w *RevokedTokenCleanupWorker) Name() string { return "revoked-token-cleanup" }

func (w *RevokedTokenCleanupWorker) setJobMetrics(m *async.WorkerMetrics) { w.metrics = m }

func (w *RevokedTokenCleanupWorker) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil || w.service == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.cancel = cancel
	w.done = done
	go func() {
		defer close(done)
		newPeriodicJob(w.Name(), w.interval, w.logger, w.metrics, func(ctx context.Context) error {
			deleted, err := w.service.Cleanup(ctx, w.now().UTC())
			if err != nil {
				return err
			}
			if deleted > 0 && w.logger != nil {
				w.logger.Infof("revoked-token cleanup worker: deleted %d expired revoked tokens", deleted)
			}
			return nil
		}).loop(ctx)
	}()
	return nil
}

func (w *RevokedTokenCleanupWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.cancel = nil
	w.done = nil
	w.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type customerRetentionService interface {
	// ScrubExpiredContent runs one expired customer content cleanup (single round; the loop is worker-driven).
	ScrubExpiredContent(ctx context.Context) (*customerapp.RetentionResult, error)
}

// RetentionCleanupWorker periodically erases expired customer content
// （privacy.retention_days，V1.0 B2-2b）。
type RetentionCleanupWorker struct {
	service  customerRetentionService
	interval time.Duration
	logger   *logrus.Logger
	metrics  *async.WorkerMetrics

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewRetentionCleanupWorker(service customerRetentionService, interval time.Duration, logger *logrus.Logger) bootstrap.Worker {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &RetentionCleanupWorker{
		service:  service,
		interval: interval,
		logger:   logger,
	}
}

func (w *RetentionCleanupWorker) Name() string { return "customer-retention-cleanup" }

func (w *RetentionCleanupWorker) setJobMetrics(m *async.WorkerMetrics) { w.metrics = m }

func (w *RetentionCleanupWorker) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil || w.service == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.cancel = cancel
	w.done = done
	go func() {
		defer close(done)
		newPeriodicJob(w.Name(), w.interval, w.logger, w.metrics, func(ctx context.Context) error {
			result, err := w.service.ScrubExpiredContent(ctx)
			if err != nil {
				return err
			}
			if result != nil && w.logger != nil &&
				(result.MessagesScrubbed > 0 || result.TicketsScrubbed > 0 || result.CommentsScrubbed > 0 || result.FilesDeleted > 0) {
				w.logger.Infof("customer retention worker: scrubbed %d messages / %d tickets / %d comments, deleted %d files (retention=%dd)",
					result.MessagesScrubbed, result.TicketsScrubbed, result.CommentsScrubbed, result.FilesDeleted, result.RetentionDays)
			}
			return nil
		}).loop(ctx)
	}()
	return nil
}

func (w *RetentionCleanupWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.cancel = nil
	w.done = nil
	w.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WorkerRegistry is the minimal registration seam for RegisterTicketOutboxWorker
// so callers (the real bootstrap.App and test stubs) can be injected.
type WorkerRegistry interface {
	RegisterWorker(worker bootstrap.Worker)
}

// RegisterTicketOutboxWorker registers only the reliable ticket.created outbox
// dispatcher. CLI run keeps its lightweight local profile but must not leave
// transactional outbox rows pending forever.
func RegisterTicketOutboxWorker(registry WorkerRegistry, logger *logrus.Logger, deps TicketOutboxDependencies) {
	if registry == nil || deps == nil {
		return
	}
	if processor := deps.TicketOutboxForWorker(); processor != nil {
		registry.RegisterWorker(NewTicketOutboxWorker(processor, 5*time.Second, logger))
	}
}

type TicketOutboxDependencies interface {
	TicketOutboxForWorker() outbox.WorkerContract
}
