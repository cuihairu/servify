package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	appbootstrap "servify/apps/server/internal/app/bootstrap"
	"servify/apps/server/internal/models"
	knowledgedomain "servify/apps/server/internal/modules/knowledge/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// getenvDefault returns env var value or fallback if empty
func getenvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Test seam for the versioned migration branch: defaults to appbootstrap's production
// implementation, production behavior unchanged. Entered only when driver=postgres (sqlite
// uses AutoMigrate); subprocess tests inject via the SERVIFY_MIGRATE_FAULT env var (see
// migrate_seams_test.go) to cover the branch and its fatal.
var (
	usesVersionedMigrations = appbootstrap.UsesVersionedMigrations
	runVersionedMigrations  = appbootstrap.RunMigrations
)

func main() {
	cfg, err := appbootstrap.LoadConfig("")
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// CLI flags / env overrides
	var (
		flagConfig  string
		dbDriver    string
		flagDSN     string
		dbHost      string
		dbPortStr   string
		dbUser      string
		dbPass      string
		dbName      string
		dbSSLMode   string
		dbTZ        string
		withSeed    bool
		autoMigrate bool
	)

	defaultDSN := ""
	if strings.EqualFold(getenvDefault("DB_DRIVER", "postgres"), "sqlite") {
		defaultDSN = os.Getenv("DB_DSN")
	}

	flag.StringVar(&flagConfig, "config", "", "path to config file (default: ./config.yml)")
	flag.StringVar(&dbDriver, "db-driver", getenvDefault("DB_DRIVER", "postgres"), "database driver (postgres or sqlite)")
	flag.StringVar(&flagDSN, "dsn", defaultDSN, "database DSN; when db-driver=sqlite this should be a sqlite file path or DSN")
	flag.StringVar(&dbHost, "db-host", getenvDefault("DB_HOST", cfg.Database.Host), "database host")
	flag.StringVar(&dbPortStr, "db-port", getenvDefault("DB_PORT", fmt.Sprintf("%d", cfg.Database.Port)), "database port")
	flag.StringVar(&dbUser, "db-user", getenvDefault("DB_USER", cfg.Database.User), "database user")
	flag.StringVar(&dbPass, "db-pass", getenvDefault("DB_PASSWORD", cfg.Database.Password), "database password")
	flag.StringVar(&dbName, "db-name", getenvDefault("DB_NAME", cfg.Database.Name), "database name")
	flag.StringVar(&dbSSLMode, "db-sslmode", getenvDefault("DB_SSLMODE", "disable"), "sslmode (disable, require, verify-ca, verify-full)")
	flag.StringVar(&dbTZ, "db-timezone", getenvDefault("DB_TIMEZONE", "UTC"), "database timezone")
	flag.BoolVar(&withSeed, "seed", false, "seed default data after migration")
	flag.BoolVar(&autoMigrate, "auto-migrate", false, "use legacy GORM AutoMigrate instead of versioned SQL migrations (also implied for sqlite)")
	flag.Parse()

	// Reload the config file if --config is specified
	if flagConfig != "" {
		cfg, err = appbootstrap.LoadConfig(flagConfig)
		if err != nil {
			log.Fatalf("Failed to load config %s: %v", flagConfig, err)
		}
	}

	// Parse the port
	if p, err := strconv.Atoi(dbPortStr); err == nil {
		// Mirror into cfg for later logging; not strictly required
		cfg.Database.Port = p
	}

	// Build the DSN (precedence: --dsn > individual DB flags/env > config file)
	dsn := flagDSN
	if dsn == "" && dbDriver != "sqlite" {
		host := firstNonEmpty(dbHost, cfg.Database.Host)
		user := firstNonEmpty(dbUser, cfg.Database.User)
		pass := firstNonEmpty(dbPass, cfg.Database.Password)
		name := firstNonEmpty(dbName, cfg.Database.Name)
		port := dbPortStr
		if port == "" && cfg.Database.Port != 0 {
			port = fmt.Sprintf("%d", cfg.Database.Port)
		}
		ssl := dbSSLMode
		tz := dbTZ
		dsn = fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=%s TimeZone=%s", host, user, pass, name, port, ssl, tz)
	}

	// Connect to the database
	db, err := appbootstrap.OpenDatabase(cfg, appbootstrap.DatabaseOptions{
		Driver:   dbDriver,
		DSN:      dsn,
		LogLevel: logger.Info,
	})
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	log.Println("Starting database migration...")

	if usesVersionedMigrations(dbDriver) && !autoMigrate {
		if err := runVersionedMigrations(db); err != nil {
			log.Fatalf("Failed to run versioned migrations: %v", err)
		}
		log.Println("Versioned migrations applied successfully!")
	} else {
		if autoMigrate {
			log.Println("-auto-migrate set; running legacy GORM AutoMigrate")
		}
		if err := appbootstrap.AutoMigrate(db); err != nil {
			log.Fatalf("Failed to migrate database: %v", err)
		}
		log.Println("Database migration completed successfully!")

		// V1.0 convergence B2-4: default scope backfill (postgres uses versioned SQL migration
		// 000017_scope_backfill; the AutoMigrate branch supplies the same semantics here).
		if counts, err := appbootstrap.BackfillDefaultScope(db); err != nil {
			log.Fatalf("Failed to backfill default scope: %v", err)
		} else {
			var touched int64
			for _, n := range counts {
				touched += n
			}
			log.Printf("Scope backfill touched %d rows", touched)
		}

		// Chat platform integration: backfill the legacy Telegram EventID format (postgres uses
		// versioned SQL migration 000031; the AutoMigrate branch supplies the same semantics here).
		if touched, err := appbootstrap.BackfillTelegramEventIDs(db); err != nil {
			log.Fatalf("Failed to backfill telegram event ids: %v", err)
		} else {
			log.Printf("Telegram event id backfill touched %d rows", touched)
		}

		log.Println("Creating additional indexes...")
		if err := appbootstrap.CreateIndexes(db); err != nil {
			log.Fatalf("Failed to create indexes: %v", err)
		}
		log.Println("Additional indexes created successfully!")
	}

	// Insert default data
	if withSeed {
		log.Println("Seeding default data...")
		seedDefaultData(db)
		log.Println("Default data seeded successfully!")
	}

	log.Println("Migration process completed!")
}

func seedDefaultData(db *gorm.DB) {
	// Create the default admin user
	var adminUser models.User
	if err := db.Where("username = ?", "admin").First(&adminUser).Error; err != nil {
		adminUser = models.User{
			Username: "admin",
			Email:    "admin@servify.com",
			Name:     "System Administrator",
			Role:     "admin",
			Status:   "active",
		}
		db.Create(&adminUser)
		log.Println("Created default admin user")
	}

	// Create the test customer
	var testCustomer models.User
	if err := db.Where("username = ?", "test_customer").First(&testCustomer).Error; err != nil {
		testCustomer = models.User{
			Username: "test_customer",
			Email:    "customer@test.com",
			Name:     "Test Customer",
			Role:     "customer",
			Status:   "active",
		}
		db.Create(&testCustomer)

		// Create the customer profile
		customer := models.Customer{
			UserID:   testCustomer.ID,
			Company:  "Test Company",
			Industry: "technology",
			Source:   "web",
			Priority: "normal",
			Tags:     "test,new customer",
			Notes:    "This is a test customer account.",
		}
		db.Create(&customer)
		log.Println("Created test customer")
	}

	// Create the test agent
	var testAgent models.User
	if err := db.Where("username = ?", "test_agent").First(&testAgent).Error; err != nil {
		testAgent = models.User{
			Username: "test_agent",
			Email:    "agent@test.com",
			Name:     "Test Agent",
			Role:     "agent",
			Status:   "active",
		}
		db.Create(&testAgent)

		// Create the agent profile
		agent := models.Agent{
			UserID:          testAgent.ID,
			Department:      "Customer Service",
			Skills:          "technical support,product inquiry,complaint handling",
			Status:          "offline",
			MaxConcurrent:   5,
			CurrentLoad:     0,
			Rating:          5.0,
			AvgResponseTime: 30,
		}
		db.Create(&agent)
		log.Println("Created test agent")
	}

	// Create a sample knowledge-base document
	var existingDoc knowledgedomain.KnowledgeDoc
	if err := db.Where("title = ?", "Welcome to Servify").First(&existingDoc).Error; err != nil {
		doc := knowledgedomain.KnowledgeDoc{
			Title:    "Welcome to Servify",
			Content:  "Servify is an intelligent customer-service system combining AI chat and human agents; it supports auto-replies, ticket management, customer management and more.",
			Category: "getting-started",
			Tags:     "welcome,guide,introduction",
		}
		db.Create(&doc)
		log.Println("Created sample knowledge document")
	}

	// Create sample statistics
	var todayStats models.DailyStats
	today := time.Now().Truncate(24 * time.Hour)
	if err := db.Where("date = ?", today).First(&todayStats).Error; err != nil {
		stats := models.DailyStats{
			Date:                 today,
			TotalSessions:        10,
			TotalMessages:        50,
			TotalTickets:         5,
			ResolvedTickets:      3,
			AvgResponseTime:      45,
			AvgResolutionTime:    3600,
			CustomerSatisfaction: 4.2,
			AIUsageCount:         25,
			WeKnoraUsageCount:    15,
		}
		db.Create(&stats)
		log.Println("Created sample daily statistics")
	}
}
