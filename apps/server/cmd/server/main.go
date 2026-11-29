package main

import (
	"os"

	appbootstrap "servify/apps/server/internal/app/bootstrap"
	appserver "servify/apps/server/internal/app/server"
	appworker "servify/apps/server/internal/app/worker"
	"servify/apps/server/internal/config"
	"servify/apps/server/internal/observability/async"
	"servify/apps/server/internal/platform/eventbus"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// main is a thin entry point: config loading + shared startup orchestration (RunStandalone).
// Wiring details (observability, database retries, schema management, runtime/workers/
// HTTP server lifecycle and unified shutdown) all live in the bootstrap layer, sharing the
// same orchestration root as cmd/cli run; test seams are hosted in bootstrap.ApplyFault (see server_seams_test.go).
func main() {
	cfg, err := appbootstrap.LoadConfig("")
	if err != nil {
		logrus.Fatalf("Failed to load config: %v", err)
	}
	if err := appbootstrap.RunStandalone(cfg, appbootstrap.StandaloneOptions{
		StartupArgs:   os.Args[1:],
		StartupOutput: os.Stdout,
		Migrate:       true,
		RegisterWorkers: func(app *appbootstrap.App, cfg *config.Config, db *gorm.DB, rt *appserver.Runtime) {
			appworker.RegisterDefaultWorkers(app, cfg, db, rt)
		},
		EventBusDecorator: func(bus eventbus.Bus, logger *logrus.Logger) eventbus.Bus {
			return async.WireDefaultObservableBus(bus, logger)
		},
	}); err != nil {
		logrus.Fatalf("%v", err)
	}
}
