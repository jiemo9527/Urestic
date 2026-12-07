package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/applog"
	"github.com/urestic/urestic/backend/internal/config"
	"github.com/urestic/urestic/backend/internal/db"
	"github.com/urestic/urestic/backend/internal/notifications"
	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/scripts"
	"github.com/urestic/urestic/backend/internal/secrets"
	"github.com/urestic/urestic/backend/internal/settings"
	"github.com/urestic/urestic/backend/internal/storage"
)

func newRecoveryServer(t *testing.T) (server, *gin.Engine) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{DataDir: dir, DatabasePath: filepath.Join(dir, "r.db"), RcloneConfig: filepath.Join(dir, "rclone", "rclone.conf")}
	database, err := db.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	secretManager, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := server{cfg: cfg, repos: repositories.NewStore(database), storages: storage.NewStore(database), notify: notifications.NewStore(database),
		settings: settings.NewStore(database), secrets: secretManager, audit: applog.NewStore(database), scripts: scripts.NewStore(database, secretManager),
		insight: newInsightCache()}
	router := gin.New()
	router.POST("/storages", s.createStorage)
	router.POST("/repositories", s.createRepository)
	router.POST("/export", s.exportConfig)
	router.POST("/import", s.importConfig)
	return s, router
}

func serve(t *testing.T, router *gin.Engine, path, body string, want int) []byte {
	t.Helper()
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	if res.Code != want {
		t.Fatalf("%s: %d %s", path, res.Code, res.Body.String())
	}
	return res.Body.Bytes()
}

func TestRecoveryPackCarriesStorageObjects(t *testing.T) {
	source, sourceRouter := newRecoveryServer(t)
	var st storage.Storage
	var body struct{ Data json.RawMessage }
	json.Unmarshal(serve(t, sourceRouter, "/storages", `{"name":"cf-a","backend":"r2","variables":{"r2_account_id":"acc","r2_access_key_id":"id","r2_secret_access_key":"fixture-old-key"}}`, 201), &body)
	json.Unmarshal(body.Data, &st)
	serve(t, sourceRouter, "/repositories", `{"name":"app","backend":"r2","storageId":"`+st.ID+`","repoUrl":"s3:x/<bucket>","password":"fixture-old-password","variables":{"r2_bucket":"bkt"}}`, 201)

	json.Unmarshal(serve(t, sourceRouter, "/export", `{"password":"recovery-pack-pass"}`, 200), &body)
	pack := string(body.Data)
	if strings.Contains(pack, "fixture-old-key") {
		t.Fatal("recovery pack must be encrypted")
	}
	plain, err := decryptRecoveryPack(body.Data, "recovery-pack-pass")
	if err != nil || len(plain.Storages) != 1 || plain.Repositories[0].StorageName != "cf-a" || plain.Repositories[0].Variables["r2_secret_access_key"] != "fixture-old-key" {
		t.Fatalf("pack must carry storages and effective repo credentials (for old versions): %+v %v", plain.Storages, err)
	}

	target, targetRouter := newRecoveryServer(t)
	// Pre-existing storage not in the pack: removed in restore mode once unused.
	serve(t, targetRouter, "/storages", `{"name":"stale","backend":"b2","variables":{"b2_account_id":"a","b2_account_key":"k"}}`, 201)
	serve(t, targetRouter, "/import", `{"password":"recovery-pack-pass","pack":`+pack+`}`, 200)
	items, _ := target.storages.List(context.Background())
	if len(items) != 1 || items[0].Name != "cf-a" || items[0].RepositoryCount != 1 {
		t.Fatalf("storages not restored to exported state: %+v", items)
	}
	repos, _ := target.repos.List(context.Background())
	if len(repos) != 1 || repos[0].StorageID != items[0].ID {
		t.Fatalf("repository not linked to restored storage: %+v", repos)
	}
	private, _ := target.repos.GetPrivate(context.Background(), repos[0].ID)
	variables, err := target.decryptVariables(context.Background(), private)
	if err != nil || variables["r2_secret_access_key"] != "fixture-old-key" || variables["r2_bucket"] != "bkt" {
		t.Fatalf("restored credentials wrong: %v %v", variables, err)
	}
	_ = source
}

func TestRecoveryPackCarriesRcloneStorage(t *testing.T) {
	_, router := newRecoveryServer(t)
	var envelope struct{ Data json.RawMessage }
	var st storage.Storage
	json.Unmarshal(serve(t, router, "/storages", `{"name":"drive","backend":"rclone","variables":{"rclone_remote":"my-drive"}}`, 201), &envelope)
	json.Unmarshal(envelope.Data, &st)
	serve(t, router, "/repositories", `{"name":"app","backend":"rclone","storageId":"`+st.ID+`","repoUrl":"rclone:<remote>:<path>","password":"p","variables":{"rclone_path":"backups/app"}}`, 201)
	json.Unmarshal(serve(t, router, "/export", `{"password":"recovery-pack-pass"}`, 200), &envelope)
	target, targetRouter := newRecoveryServer(t)
	serve(t, targetRouter, "/import", `{"password":"recovery-pack-pass","pack":`+string(envelope.Data)+`}`, 200)
	items, err := target.repos.List(context.Background())
	if err != nil || len(items) != 1 || items[0].StorageID == "" {
		t.Fatalf("missing restored reference: %+v %v", items, err)
	}
	private, err := target.repos.GetPrivate(context.Background(), items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	url, _, err := target.resticAccess(context.Background(), private)
	if err != nil || url != "rclone:my-drive:backups/app" {
		t.Fatalf("restored URL wrong: %q %v", url, err)
	}
}

// A pack from the previous version has no storages: repositories carry inline
// credentials and must be migrated into shared storage objects on import.
func TestOldRecoveryPackIsMigratedIntoStorages(t *testing.T) {
	target, router := newRecoveryServer(t)
	old := configExport{FormatVersion: 2, Repositories: []repositoryExport{
		{Name: "a", Backend: "r2", RepoURL: "s3:x", Password: "p", Variables: map[string]string{"r2_bucket": "one", "r2_access_key_id": "id", "r2_secret_access_key": "fixture-old-key"}},
		{Name: "b", Backend: "r2", RepoURL: "s3:x", Password: "p", Variables: map[string]string{"r2_bucket": "two", "r2_access_key_id": "id", "r2_secret_access_key": "fixture-old-key"}},
	}}
	sealed, err := encryptRecoveryPack(old, "recovery-pack-pass")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(sealed)
	serve(t, router, "/import", `{"password":"recovery-pack-pass","pack":`+string(raw)+`}`, 200)
	items, _ := target.storages.List(context.Background())
	if len(items) != 1 || items[0].RepositoryCount != 2 {
		t.Fatalf("old pack credentials must collapse into one storage: %+v", items)
	}
}
