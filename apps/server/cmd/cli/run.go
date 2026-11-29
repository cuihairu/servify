package cli

import (
	appbootstrap "servify/apps/server/internal/app/bootstrap"
	appserver "servify/apps/server/internal/app/server"
	appworker "servify/apps/server/internal/app/worker"
	"servify/apps/server/internal/config"
	"servify/apps/server/internal/observability/async"
	"servify/apps/server/internal/platform/eventbus"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run the servify application",
	Long:  `Run the servify application`,
	Run:   run,
}

func init() {
	rootCmd.AddCommand(runCmd)
}

// run is a thin entry point: config loading + shared startup orchestration
// (bootstrap.RunStandalone, the same orchestration root as cmd/server). Only
// three differences: no startup flags (env/cfg defaults only, with
// DB_DRIVER/DB_DSN/SERVIFY_PORT applied via ResolveRuntimeOverrides), no
// migrations (expects a pre-migrated database), and no background workers
// (lightweight local-run orientation). The router surface is the full
// BuildRouter (same as production). Test seams live in bootstrap.ApplyFault
// (see the subprocess injection in cli_shutdown_test.go).
func run(cmd *cobra.Command, args []string) {
	cfg, err := appbootstrap.LoadConfig("")
	if err != nil {
		logrus.Fatalf("Failed to load config: %v", err)
	}
	if err := appbootstrap.RunStandalone(cfg, appbootstrap.StandaloneOptions{
		RegisterWorkers: func(app *appbootstrap.App, cfg *config.Config, db *gorm.DB, rt *appserver.Runtime) {
			// The CLI stays lightweight for local runs, but still needs to
			// deliver transactional ticket.created outbox rows (otherwise
			// creation events sit forever).
			appworker.RegisterTicketOutboxWorker(app, app.Logger, rt)
		},
		EventBusDecorator: func(bus eventbus.Bus, logger *logrus.Logger) eventbus.Bus {
			return async.WireDefaultObservableBus(bus, logger)
		},
	}); err != nil {
		logrus.Fatalf("%v", err)
	}
}
