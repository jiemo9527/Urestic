package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/applog"
	"github.com/urestic/urestic/backend/internal/config"
	"github.com/urestic/urestic/backend/internal/db"
	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/secrets"
	"github.com/urestic/urestic/backend/internal/settings"
)

func TestStaleThresholdsPreferRepositoryOverride(t *testing.T) {
	policy := staleSettings{DefaultHours: 48, Repositories: map[string]float64{"weekly": 192}}
	if policy.hoursFor("weekly") != 192 || policy.hoursFor("other") != 48 {
		t.Fatal("override not applied")
	}
	items := map[string]insightItem{}
	now := time.Now()
	remember(items, "host-a", now.Add(-100*time.Hour), 48)
	remember(items, "host-a", now.Add(-100*time.Hour), 192)
	result := finalizeItems(items, now)
	if len(result) != 1 || result[0].Stale || result[0].StaleHours != 192 {
		t.Fatalf("host shared by a weekly repo must use the lenient threshold: %+v", result)
	}
}

// Real restic: overview reports per-repository size, freshness with
// overrides, serves from cache, and refreshes after a deletion.
func TestInsightsWithRealRestic(t *testing.T) {
	binary := os.Getenv("URESTIC_TEST_RESTIC")
	if binary == "" {
		t.Skip("set URESTIC_TEST_RESTIC to run real repository integration test")
	}
	t.Setenv("PATH", filepath.Dir(binary)+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	cfg := config.Config{DataDir: filepath.Join(root, "data"), DatabasePath: filepath.Join(root, "data", "test.db"), AdminUsername: "fixture"}
	database, err := db.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	secretManager, err := secrets.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	store := repositories.NewStore(database)
	const password = "disposable-insights"
	encrypted, _ := secretManager.Encrypt(password)
	makeRepo := func(name string, backups int) repositories.Repository {
		repoPath := filepath.Join(root, name)
		source := filepath.Join(root, name+"-src")
		os.MkdirAll(source, 0o700)
		run := func(args ...string) {
			cmd := exec.Command(binary, append([]string{"-r", repoPath}, args...)...)
			cmd.Env = append(os.Environ(), "RESTIC_PASSWORD="+password)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("restic %v: %v %s", args, err, out)
			}
		}
		run("init")
		for i := 0; i < backups; i++ {
			os.WriteFile(filepath.Join(source, "f.bin"), bytes.Repeat([]byte{byte(i + 1)}, 64<<10), 0o600)
			run("backup", source, "--host", name+"-host", "--tag", name)
		}
		repository, err := store.Create(context.Background(), repositories.Params{Name: name, Backend: "b2", RepoURL: repoPath, PasswordCiphertext: encrypted})
		if err != nil {
			t.Fatal(err)
		}
		return repository
	}
	first := makeRepo("alpha", 2)
	second := makeRepo("beta", 1)
	empty := makeRepo("gamma", 0)
	broken, _ := store.Create(context.Background(), repositories.Params{Name: "broken", Backend: "b2", RepoURL: filepath.Join(root, "missing"), PasswordCiphertext: encrypted})

	s := server{cfg: cfg, repos: store, secrets: secretManager, settings: settings.NewStore(database), audit: applog.NewStore(database),
		deletions: newSnapshotDeletions(), insight: newInsightCache()}
	s.deletions.onChange = s.insight.forget
	router := gin.New()
	router.GET("/insights", s.insights)
	router.PUT("/stale", s.setStaleSettings)
	get := func(query string) insightSummary {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/insights"+query, nil))
		if res.Code != 200 {
			t.Fatalf("insights: %d %s", res.Code, res.Body.String())
		}
		var body struct{ Data insightSummary }
		json.Unmarshal(res.Body.Bytes(), &body)
		return body.Data
	}
	summary := get("")
	if summary.Cached || summary.RepositoryCount != 4 || summary.SnapshotCount != 3 || len(summary.Failures) != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	byID := map[string]repositoryInsight{}
	for _, item := range summary.Repositories {
		byID[item.ID] = item
	}
	if byID[first.ID].Stats == nil || byID[first.ID].Stats.TotalSize <= 0 || byID[first.ID].SnapshotCount != 2 || byID[first.ID].Stale {
		t.Fatalf("alpha: %+v", byID[first.ID])
	}
	if byID[second.ID].Stats == nil || summary.TotalSize != byID[first.ID].Stats.TotalSize+byID[second.ID].Stats.TotalSize+byID[empty.ID].Stats.TotalSize {
		t.Fatalf("total size mismatch: %+v", summary)
	}
	if !byID[empty.ID].Stale || byID[empty.ID].LastBackup != nil {
		t.Fatalf("a repository without snapshots must be flagged: %+v", byID[empty.ID])
	}
	if byID[broken.ID].Error == "" {
		t.Fatalf("broken repository must report its error: %+v", byID[broken.ID])
	}
	if !get("").Cached {
		t.Fatal("second request must be served from cache")
	}

	// A per-repository override invalidates the cache and is applied.
	body, _ := json.Marshal(staleSettings{DefaultHours: 24, Repositories: map[string]float64{second.ID: 200, "unknown-id": 5}})
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/stale", bytes.NewReader(body)))
	if res.Code != 200 || strings.Contains(res.Body.String(), "unknown-id") {
		t.Fatalf("stale settings: %d %s", res.Code, res.Body.String())
	}
	summary = get("")
	for _, item := range summary.Repositories {
		if item.ID == second.ID && item.StaleHours != 200 || item.ID == first.ID && item.StaleHours != 24 {
			t.Fatalf("thresholds not applied: %+v", item)
		}
	}
	for _, bad := range []string{`{"defaultHours":0}`, `{"defaultHours":24,"repositories":{"` + first.ID + `":99999}}`} {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/stale", strings.NewReader(bad)))
		if res.Code != 400 {
			t.Fatalf("invalid threshold %s accepted", bad)
		}
	}

	// Deleting a snapshot drops the cached overview and that repository's size.
	if !get("").Cached {
		t.Fatal("expected cached summary before deletion")
	}
	s.deletions.onChange(first.ID)
	if _, cached := s.insight.cachedStats(first.ID); cached {
		t.Fatal("deletion must drop the cached size")
	}
	if get("").Cached {
		t.Fatal("deletion must invalidate the overview")
	}
}
