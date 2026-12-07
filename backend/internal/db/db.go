package db

import (
	"database/sql"
	"os"
	"path/filepath"

	"github.com/urestic/urestic/backend/internal/config"
	_ "modernc.org/sqlite"
)

func Open(cfg config.Config) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.DatabasePath), 0o700); err != nil {
		return nil, err
	}

	database, err := sql.Open("sqlite", cfg.DatabasePath)
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(1)

	if err := migrate(database); err != nil {
		database.Close()
		return nil, err
	}

	return database, nil
}

func migrate(database *sql.DB) error {
	statements := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA busy_timeout = 5000`,
		`CREATE TABLE IF NOT EXISTS backup_repositories (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			backend TEXT NOT NULL,
			repo_url TEXT NOT NULL,
			password_ciphertext TEXT NOT NULL,
			variables_json TEXT NOT NULL DEFAULT '{}',
			secret_fields_json TEXT NOT NULL DEFAULT '[]',
			description TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_backup_repositories_backend ON backup_repositories(backend)`,
		`CREATE TABLE IF NOT EXISTS notification_channels (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			type TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			settings_json TEXT NOT NULL DEFAULT '{}',
			secret_fields_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_channels_type ON notification_channels(type)`,
		`CREATE TABLE IF NOT EXISTS app_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			secret INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS audit_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at INTEGER NOT NULL,
			category TEXT NOT NULL,
			action TEXT NOT NULL,
			status TEXT NOT NULL,
			message TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_created_at ON audit_events(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_login_failures ON audit_events(id) WHERE action = 'login' AND status = 'failed'`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_other ON audit_events(id) WHERE NOT (action = 'login' AND status = 'failed')`,
		`CREATE TABLE IF NOT EXISTS storage_profiles (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			backend TEXT NOT NULL,
			variables_json TEXT NOT NULL DEFAULT '{}',
			secret_fields_json TEXT NOT NULL DEFAULT '[]',
			description TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS saved_scripts (
			id TEXT PRIMARY KEY,
			repository_id TEXT NOT NULL DEFAULT '',
			input_json TEXT,
			files_ciphertext TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
	}

	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			return err
		}
	}

	// CREATE TABLE IF NOT EXISTS never adds columns to an existing table.
	if err := addColumnIfMissing(database, "audit_events", "ip", `ALTER TABLE audit_events ADD COLUMN ip TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return addColumnIfMissing(database, "backup_repositories", "storage_id", `ALTER TABLE backup_repositories ADD COLUMN storage_id TEXT NOT NULL DEFAULT ''`)
}

func addColumnIfMissing(database *sql.DB, table, column, statement string) error {
	rows, err := database.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = database.Exec(statement)
	return err
}
