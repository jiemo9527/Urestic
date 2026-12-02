package applog

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/urestic/urestic/backend/internal/config"
	"github.com/urestic/urestic/backend/internal/db"
)

func TestRetentionAndLiteralQuery(t *testing.T) {
	database, err := db.Open(config.Config{DatabasePath: filepath.Join(t.TempDir(), "audit.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	now := time.Now().UTC()
	if _, err := database.Exec(`INSERT INTO audit_events (created_at, category, action, status, message) VALUES (?, 'repository', 'create_repository', 'success', 'expired')`, now.Add(-91*24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < ?) INSERT INTO audit_events (created_at, category, action, status, message) SELECT ?, 'repository', 'create_repository', 'success', 'fixture' FROM seq`, maxEvents, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	store.Record("repository", "create_repository", "success", "name", "仓库%_fixture")
	var count, expired int
	if err := database.QueryRow(`SELECT count(*), sum(message = 'expired') FROM audit_events`).Scan(&count, &expired); err != nil {
		t.Fatal(err)
	}
	if count != maxEvents-maxLoginFailures || expired != 0 {
		t.Fatalf("retention kept %d events including %d expired", count, expired)
	}
	page, err := store.List(context.Background(), Filter{Query: "%_FIXTURE", Limit: 10})
	if err != nil || len(page.Items) != 1 || page.NextBeforeID != 0 {
		t.Fatalf("literal query returned %+v: %v", page, err)
	}
}

func TestLoginFailuresCannotEvictOtherAuditEvents(t *testing.T) {
	database, err := db.Open(config.Config{DatabasePath: filepath.Join(t.TempDir(), "audit.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	store.Record("repository", "create_repository", "success")
	if _, err := database.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < ?) INSERT INTO audit_events (created_at, category, action, status, message) SELECT ?, 'security', 'login', 'failed', 'fixture' FROM seq`, maxEvents+1, time.Now().UTC().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	store.Record("security", "login", "failed")
	page, err := store.List(context.Background(), Filter{Category: "repository", Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("login failures evicted repository history: %+v, %v", page, err)
	}
	var failed int
	if err := database.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'login' AND status = 'failed'`).Scan(&failed); err != nil || failed != 1000 {
		t.Fatalf("expected 1000 login failures, got %d: %v", failed, err)
	}
}

func TestOldAuditTableGainsIPColumnAndIPIsSearchable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE audit_events (id INTEGER PRIMARY KEY AUTOINCREMENT, created_at INTEGER NOT NULL, category TEXT NOT NULL, action TEXT NOT NULL, status TEXT NOT NULL, message TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO audit_events (created_at, category, action, status, message) VALUES (?, 'repository', 'create_repository', 'success', 'legacy')`, time.Now().UTC().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	for range 2 { // migration must be idempotent across restarts
		database, err := db.Open(config.Config{DatabasePath: path})
		if err != nil {
			t.Fatal(err)
		}
		database.Close()
	}
	database, err := db.Open(config.Config{DatabasePath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	store.RecordFrom("203.0.113.9", "script", "generate_script", "success", "id", "fixture")
	store.Record("snapshot", "delete_snapshots", "started")
	page, err := store.List(context.Background(), Filter{Limit: 10})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("unexpected page %+v: %v", page, err)
	}
	if page.Items[0].IP != "" || page.Items[1].IP != "203.0.113.9" || page.Items[2].IP != "" || page.Items[2].Message != "legacy" {
		t.Fatalf("unexpected ip values: %+v", page.Items)
	}
	found, err := store.List(context.Background(), Filter{Query: "203.0.113.9", Limit: 10})
	if err != nil || len(found.Items) != 1 || found.Items[0].Action != "generate_script" {
		t.Fatalf("ip keyword search failed: %+v, %v", found, err)
	}
}
