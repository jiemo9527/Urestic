package applog

import (
	"context"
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
