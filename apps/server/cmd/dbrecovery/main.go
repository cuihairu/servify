// dbrecovery is the ops entry point for P2-3 "data recovery, backup and migration drills",
// covering the two sqlite single-node asset kinds:
//
//	db-backup      full logical database backup (JSONL + manifest with autoincrement positions)
//	db-restore     restore a database from backup (verify sha256 per file, then write back)
//	files-backup   archive the uploaded-assets directory as tar.gz (per-file sha256 manifest)
//	files-restore  restore uploaded assets from an archive (byte-level verification)
//
// PostgreSQL production deployments do not use this tool: consistent backups follow the pg_dump/pg_restore
// SOP (docs/backup-and-recovery.md); migration rollback likewise only means restoring a backup.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"servify/apps/server/internal/platform/recovery"

	appbootstrap "servify/apps/server/internal/app/bootstrap"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// getenvDefault returns the env var value, falling back to the default when empty.
func getenvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

const usage = `commands:
  db-backup     -out DIR
  db-restore    -backup DIR
  files-backup  -dir UPLOADS -archive FILE [-manifest FILE]
  files-restore -archive FILE -manifest FILE -dest DIR
common flags:   -config FILE -db-driver (sqlite|postgres) -dsn DSN`

// options holds all parameters of one invocation; each command uses its relevant subset.
type options struct {
	command    string
	configFile string
	dbDriver   string
	dsn        string
	outDir     string
	backupDir  string
	dir        string
	archive    string
	manifest   string
	dest       string
}

// parseArgs parses "command + flags" arguments; usage problems return an error,
// which main fatals uniformly, keeping a single error exit.
func parseArgs(args []string) (*options, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("missing command\n%s", usage)
	}
	opts := &options{command: args[0]}
	fs := flag.NewFlagSet("dbrecovery "+opts.command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.configFile, "config", "", "path to config file (default: ./config.yml)")
	fs.StringVar(&opts.dbDriver, "db-driver", getenvDefault("DB_DRIVER", "sqlite"), "database driver (dbrecovery supports sqlite only)")
	fs.StringVar(&opts.dsn, "dsn", os.Getenv("DB_DSN"), "sqlite file path or DSN")
	fs.StringVar(&opts.outDir, "out", "", "backup output directory (db-backup)")
	fs.StringVar(&opts.backupDir, "backup", "", "backup directory to restore from (db-restore)")
	fs.StringVar(&opts.dir, "dir", "", "uploads directory to archive (files-backup)")
	fs.StringVar(&opts.archive, "archive", "", "tar.gz archive path (files-backup / files-restore)")
	fs.StringVar(&opts.manifest, "manifest", "", "files manifest path (default: <archive>.manifest.json)")
	fs.StringVar(&opts.dest, "dest", "", "restore destination directory (files-restore)")
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}
	return opts, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		log.Fatalf("dbrecovery: %v", err)
	}
	if err := opts.run(); err != nil {
		log.Fatalf("dbrecovery %s failed: %v", opts.command, err)
	}
	log.Printf("dbrecovery %s completed", opts.command)
}

// run dispatches subcommands; database subcommands reject the pg dialect before
// connecting, so sqlite logical backups cannot be misapplied to production.
func (o *options) run() error {
	switch o.command {
	case "db-backup":
		return o.runDB(func(db *gorm.DB) error {
			manifest, err := recovery.BackupDatabase(db, o.outDir)
			if err != nil {
				return err
			}
			log.Printf("db-backup: tables=%d total_rows=%d manifest=%s",
				len(manifest.Tables), manifest.TotalRows, filepath.Join(o.outDir, "manifest.json"))
			return nil
		})
	case "db-restore":
		return o.runDB(func(db *gorm.DB) error {
			manifest, err := recovery.RestoreDatabase(db, o.backupDir)
			if err != nil {
				return err
			}
			log.Printf("db-restore: tables=%d total_rows=%d", len(manifest.Tables), manifest.TotalRows)
			return nil
		})
	case "files-backup":
		return o.runFilesBackup()
	case "files-restore":
		return o.runFilesRestore()
	default:
		return fmt.Errorf("unknown command %q\n%s", o.command, usage)
	}
}

func (o *options) runDB(action func(*gorm.DB) error) error {
	if o.dbDriver != "sqlite" {
		return fmt.Errorf("dbrecovery supports the sqlite deployment form only; for postgres use the pg_dump runbook in docs/backup-and-recovery.md")
	}
	cfg, err := appbootstrap.LoadConfig(o.configFile)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	db, err := appbootstrap.OpenDatabase(cfg, appbootstrap.DatabaseOptions{
		Driver:   o.dbDriver,
		DSN:      o.dsn,
		LogLevel: logger.Silent,
	})
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	// Connection return is best effort: failure of the action itself defines the command's failure.
	defer func() {
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	}()
	return action(db)
}

func (o *options) runFilesBackup() error {
	if o.dir == "" || o.archive == "" {
		return fmt.Errorf("files-backup requires -dir and -archive")
	}
	manifest, err := recovery.BackupFiles(o.dir, o.archive)
	if err != nil {
		return err
	}
	manifestPath := o.manifest
	if manifestPath == "" {
		manifestPath = o.archive + ".manifest.json"
	}
	if err := writeFilesManifest(manifestPath, manifest); err != nil {
		return err
	}
	log.Printf("files-backup: files=%d archive=%s manifest=%s", len(manifest.Files), o.archive, manifestPath)
	return nil
}

func (o *options) runFilesRestore() error {
	if o.archive == "" || o.manifest == "" || o.dest == "" {
		return fmt.Errorf("files-restore requires -archive, -manifest and -dest")
	}
	manifest, err := readFilesManifest(o.manifest)
	if err != nil {
		return err
	}
	if _, err := recovery.RestoreFiles(o.archive, manifest, o.dest); err != nil {
		return err
	}
	log.Printf("files-restore: files=%d dest=%s", len(manifest.Files), o.dest)
	return nil
}

// jsonMarshalIndent is the test seam for manifest serialization: FilesManifest consists
// entirely of JSON-safe types, so encoding errors are unreachable on real data (test injection only).
var jsonMarshalIndent = json.MarshalIndent

func writeFilesManifest(path string, manifest recovery.FilesManifest) error {
	raw, err := jsonMarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	return nil
}

func readFilesManifest(path string) (recovery.FilesManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return recovery.FilesManifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var manifest recovery.FilesManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return recovery.FilesManifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	return manifest, nil
}
