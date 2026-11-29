package bootstrap

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	appserver "servify/apps/server/internal/app/server"
	"servify/apps/server/internal/config"
	"servify/apps/server/internal/platform/eventbus"

	gormlogger "gorm.io/gorm/logger"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Startup orchestration seams: all default to production implementations, so production behavior is unchanged. RunStandalone
// blocks in WaitForShutdownSignal and error branches are hard to reach with real dependencies; subprocess tests
// inject failures via ApplyFault (driven by SERVIFY_SERVER_FAULT / CLI_RUN_VARIANT) to
// cover these defensive branches (see cmd/server/server_seams_test.go and cmd/cli tests).
var (
	resolveSchemaMode      = ResolveSchemaMode
	runVersionedMigrations = RunMigrations
	startAppRuntime        = func(app *App) error { return app.StartRuntime() }
	startAppWorkers        = func(app *App) error { return app.StartWorkers() }
	shutdownAppGracefully  = func(app *App, ctx context.Context) error { return app.Shutdown(ctx) }
	shutdownHTTPServer     = func(srv *http.Server, ctx context.Context) error { return srv.Shutdown(ctx) }
)

// ApplyFault injects seam failures/branches inside the subprocess according to the fault value. For subprocess tests only;
// production processes never call it and seams stay at their defaults (production implementations).
func ApplyFault(fault string) {
	switch fault {
	case "versioned":
		// versioned branch + RunMigrations success + StartRuntime failure: finish quickly,
		// without actually listening on the port.
		resolveSchemaMode = func(string) SchemaManagementMode { return SchemaModeVersioned }
		runVersionedMigrations = func(*gorm.DB) error { return nil }
		startAppRuntime = func(*App) error { return fmt.Errorf("injected runtime failure") }
	case "versioned-fail":
		resolveSchemaMode = func(string) SchemaManagementMode { return SchemaModeVersioned }
		runVersionedMigrations = func(*gorm.DB) error { return fmt.Errorf("injected migration failure") }
	case "workers":
		startAppRuntime = func(*App) error { return nil }
		startAppWorkers = func(*App) error { return fmt.Errorf("injected worker failure") }
	case "shutdown":
		startAppRuntime = func(*App) error { return nil }
		startAppWorkers = func(*App) error { return nil }
		shutdownAppGracefully = func(*App, context.Context) error { return fmt.Errorf("injected shutdown failure") }
	case "start-runtime":
		startAppRuntime = func(*App) error { return fmt.Errorf("injected start failure") }
	case "shutdown-server":
		shutdownHTTPServer = func(*http.Server, context.Context) error { return fmt.Errorf("injected server shutdown failure") }
	}
}

// StandaloneOptions describes the entry-point differences of one standalone process startup orchestration: cmd/server and
// cmd/cli run share the same orchestration root (RunStandalone) and differ only in the fields below.
type StandaloneOptions struct {
	// StartupArgs/StartupOutput are passed to ResolveRuntimeOverrides; cmd/server passes
	// os.Args[1:]/os.Stdout, the CLI passes nil, nil to consume only env vars and config defaults.
	StartupArgs   []string
	StartupOutput io.Writer
	// Migrate=true runs the schema management branch (versioned/automigrate/skip);
	// the CLI leaves false (expects a pre-migrated database).
	Migrate bool
	// RegisterWorkers, when non-nil, registers default background workers after the runtime starts;
	// cmd/server passes an appworker.RegisterDefaultWorkers wrapper (bootstrap must not
	// reverse-import app/worker), the CLI leaves false (lightweight local-run orientation).
	RegisterWorkers func(app *App, cfg *config.Config, db *gorm.DB, rt *appserver.Runtime)
	// EventBusDecorator, when non-empty, wraps the event bus produced by BuildApp with observability
	// (bootstrap must not import async: async→bootstrap for Worker, so the entry point
	// injects async.WireDefaultObservableBus).
	EventBusDecorator func(bus eventbus.Bus, logger *logrus.Logger) eventbus.Bus
}

// RunStandalone is the startup orchestration root of a standalone process: overrides resolution → BuildApp → event bus
// observability wiring → observability init → database (with retry) → schema management → runtime assembly and start →
// optional workers → HTTP server → wait for signal → graceful shutdown. Each stage returns its error with the original
// Fatalf wording as prefix; the entry point does a unified Fatal exit (exit code and wording unchanged).
func RunStandalone(cfg *config.Config, opts StandaloneOptions) error {
	overrides, err := ResolveRuntimeOverrides(cfg, opts.StartupArgs, opts.StartupOutput)
	if err != nil {
		return fmt.Errorf("failed to parse startup options: %w", err)
	}
	app, err := BuildApp(cfg)
	if err != nil {
		return fmt.Errorf("failed to build app: %w", err)
	}
	logger := app.Logger

	if opts.EventBusDecorator != nil {
		app.EventBus = opts.EventBusDecorator(app.EventBus, logger)
	}

	if err := SetupObservability(context.Background(), cfg, app); err != nil {
		logger.Warnf("init tracing: %v", err)
	}

	dbOpts := overrides.Database
	dbOpts.LogLevel = gormlogger.Info
	dbOpts.EnableTracing = cfg.Monitoring.Tracing.Enabled
	db, err := OpenDatabaseWithRetry(cfg, dbOpts, DatabaseRetryOptions{
		MaxRetries: 10,
		RetryDelay: 2 * time.Second,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}
	app.DB = db

	if opts.Migrate {
		switch resolveSchemaMode(dbOpts.Driver) {
		case SchemaModeSkip:
			logger.Info("Automatic schema management disabled (MIGRATIONS_ENABLED is falsy); expecting a pre-migrated database")
		case SchemaModeVersioned:
			logger.Info("Applying versioned database migrations...")
			if err := runVersionedMigrations(db); err != nil {
				return fmt.Errorf("failed to run database migrations: %w", err)
			}
		case SchemaModeAutoMigrate:
			if AutoMigrateRequested() {
				logger.Info("SERVIFY_AUTO_MIGRATE is set; running legacy GORM AutoMigrate instead of versioned migrations")
			}
			if err := AutoMigrate(db); err != nil {
				return fmt.Errorf("failed to migrate database: %w", err)
			}
			// V1.0 convergence B2-4: default scope backfill on the sqlite/AutoMigrate path
			// (postgres goes through the versioned SQL migration 000017_scope_backfill).
			if counts, err := BackfillDefaultScope(db); err != nil {
				return fmt.Errorf("failed to backfill default scope: %w", err)
			} else if touched := sumScopeBackfillCounts(counts); touched > 0 {
				logger.Infof("Scope backfill touched %d rows across core business tables", touched)
			}
			// Chat platform onboarding: Telegram EventID legacy-format backfill on the
			// sqlite/AutoMigrate path (postgres goes through the versioned SQL migration 000031_...).
			if touched, err := BackfillTelegramEventIDs(db); err != nil {
				return fmt.Errorf("failed to backfill telegram event ids: %w", err)
			} else if touched > 0 {
				logger.Infof("Telegram event id backfill touched %d inbox rows", touched)
			}
		}

		// Conversation timeline reconcile backfill (todo 197): a crash after business writes but before event publish
		// permanently misses the conversation.created projection row; after migrations reconcile against the sessions table,
		// idempotent and repeatable. Both schema paths (versioned/automigrate) must run it.
		if touched, err := ReconcileConversationTimeline(db); err != nil {
			return fmt.Errorf("failed to reconcile conversation timeline: %w", err)
		} else if touched > 0 {
			logger.Infof("Conversation timeline reconcile backfilled %d rows", touched)
		}
	}

	runtime, err := app.BuildServerRuntime()
	if err != nil {
		return fmt.Errorf("failed to build runtime: %w", err)
	}
	if err := startAppRuntime(app); err != nil {
		return fmt.Errorf("failed to start runtime: %w", err)
	}

	if opts.RegisterWorkers != nil {
		opts.RegisterWorkers(app, cfg, db, runtime)
		if err := startAppWorkers(app); err != nil {
			return fmt.Errorf("failed to start workers: %w", err)
		}
	}

	srv := BuildHTTPServer(app, overrides.HTTP)
	StartHTTPServer(srv, logger, fmt.Sprintf("Starting server on %s", srv.Addr))

	WaitForShutdownSignal()
	logger.Info("Shutting down server...")
	return shutdownStandalone(logger, app, srv)
}

// shutdownStandalone runs the closing segment: app-level shutdown (workers/runtime/shutdown
// hooks aggregated) and HTTP server close. Split into a directly callable function for in-package tests; an HTTP
// server close failure is a fatal closing error handed to the entry point for Fatal exit (same semantics
// as the original cmd/server).
func shutdownStandalone(logger *logrus.Logger, app *App, srv *http.Server) error {
	ctx, cancel := ShutdownContext(30 * time.Second)
	defer cancel()

	if err := shutdownAppGracefully(app, ctx); err != nil {
		logger.Errorf("Failed to shutdown cleanly: %v", err)
	}
	if err := shutdownHTTPServer(srv, ctx); err != nil {
		return fmt.Errorf("server forced to shutdown: %w", err)
	}
	logger.Info("Server exited")
	return nil
}
