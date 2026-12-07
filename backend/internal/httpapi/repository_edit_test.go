package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/config"
	"github.com/urestic/urestic/backend/internal/db"
	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/secrets"
	"github.com/urestic/urestic/backend/internal/storage"
)

type storageFixture struct {
	s       server
	router  *gin.Engine
	secrets *secrets.Manager
}

func newStorageFixture(t *testing.T) storageFixture {
	t.Helper()
	dir := t.TempDir()
	database, err := db.Open(config.Config{DatabasePath: filepath.Join(dir, "fixture.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	secretManager, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := server{repos: repositories.NewStore(database), storages: storage.NewStore(database), secrets: secretManager, insight: newInsightCache()}
	router := gin.New()
	router.POST("/repositories", s.createRepository)
	router.PUT("/repositories/:id", s.updateRepository)
	router.DELETE("/repositories/:id", s.deleteRepository)
	router.GET("/storages", s.listStorages)
	router.POST("/storages", s.createStorage)
	router.PUT("/storages/:id", s.updateStorage)
	router.DELETE("/storages/:id", s.deleteStorage)
	return storageFixture{s: s, router: router, secrets: secretManager}
}

var fixtureSecrets = []string{"fixture-old-password", "fixture-old-key", "fixture-new-key", "fixture-new-password", "fixture-second-key"}

func (f storageFixture) call(t *testing.T, method, path, body string, status int) json.RawMessage {
	t.Helper()
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s returned %d; wanted %d: %s", method, path, w.Code, status, w.Body.String())
	}
	for _, secret := range fixtureSecrets {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s response leaked a credential", method, path)
		}
	}
	var result struct{ Data json.RawMessage }
	json.Unmarshal(w.Body.Bytes(), &result)
	return result.Data
}

func (f storageFixture) effective(t *testing.T, id string) (string, map[string]string) {
	t.Helper()
	item, err := f.s.repos.GetPrivate(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	password, err := f.secrets.Decrypt(item.PasswordCiphertext)
	if err != nil {
		t.Fatal(err)
	}
	variables, err := f.s.decryptVariables(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	return password, variables
}

func TestRepositoryUsesStorageObjectCredentials(t *testing.T) {
	f := newStorageFixture(t)
	var first, second storage.Storage
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"cf-main","backend":"r2","variables":{"r2_account_id":"acc1","r2_access_key_id":"id-1","r2_secret_access_key":"fixture-old-key"}}`, 201), &first)
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"cf-second","backend":"r2","variables":{"r2_account_id":"acc2","r2_access_key_id":"id-2","r2_secret_access_key":"fixture-second-key"}}`, 201), &second)
	if first.Variables["r2_secret_access_key"] != "********" || first.Variables["r2_access_key_id"] != "id-1" {
		t.Fatalf("storage response must mask the secret only: %+v", first.Variables)
	}
	f.call(t, "POST", "/storages", `{"name":"cf-main","backend":"r2","variables":{"r2_access_key_id":"x","r2_secret_access_key":"y"}}`, 409)
	f.call(t, "POST", "/storages", `{"name":"incomplete","backend":"r2","variables":{"r2_access_key_id":"x"}}`, 400)

	// A repository only needs bucket/prefix and a storage reference; inline
	// account fields in the request are ignored when storageId is set.
	var repo repositories.Repository
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"app","backend":"r2","storageId":"`+first.ID+`","repoUrl":"s3:https://<accountid>.r2.cloudflarestorage.com/<bucket>/<prefix>","password":"fixture-old-password","variables":{"r2_bucket":"bkt","r2_prefix":"app","r2_secret_access_key":"ignored"}}`, 201), &repo)
	if repo.StorageID != first.ID || repo.Variables["r2_secret_access_key"] != "" {
		t.Fatalf("repository must reference the storage and keep no account fields: %+v", repo)
	}
	password, variables := f.effective(t, repo.ID)
	if password != "fixture-old-password" || variables["r2_secret_access_key"] != "fixture-old-key" || variables["r2_bucket"] != "bkt" || variables["r2_account_id"] != "acc1" {
		t.Fatalf("effective credentials wrong: %v", variables)
	}

	// Rotating the storage secret applies to every repository using it.
	f.call(t, "PUT", "/storages/"+first.ID, `{"name":"cf-main","backend":"r2","variables":{"r2_account_id":"acc1","r2_access_key_id":"id-1","r2_secret_access_key":"fixture-new-key"}}`, 200)
	if _, variables = f.effective(t, repo.ID); variables["r2_secret_access_key"] != "fixture-new-key" {
		t.Fatal("storage rotation not applied to repository")
	}
	// Blank or masked secret keeps the stored one.
	f.call(t, "PUT", "/storages/"+first.ID, `{"name":"cf-renamed","backend":"r2","variables":{"r2_account_id":"acc1","r2_access_key_id":"id-1","r2_secret_access_key":"********"}}`, 200)
	if _, variables = f.effective(t, repo.ID); variables["r2_secret_access_key"] != "fixture-new-key" {
		t.Fatal("masked secret must keep stored value")
	}

	// Repository edit: blank password keeps it, a new one rotates it.
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"app","backend":"r2","storageId":"`+first.ID+`","repoUrl":"s3:x/<bucket>","password":"","variables":{"r2_bucket":"bkt"}}`, 200)
	if password, _ = f.effective(t, repo.ID); password != "fixture-old-password" {
		t.Fatal("blank password must keep the stored one")
	}
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"app","backend":"r2","storageId":"`+first.ID+`","repoUrl":"s3:x/<bucket>","password":"fixture-new-password","variables":{"r2_bucket":"bkt"}}`, 200)
	if password, _ = f.effective(t, repo.ID); password != "fixture-new-password" {
		t.Fatal("password not rotated")
	}

	// Switching the repository to another account of the same type.
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"app","backend":"r2","storageId":"`+second.ID+`","repoUrl":"s3:x/<bucket>","password":"","variables":{"r2_bucket":"bkt"}}`, 200)
	if _, variables = f.effective(t, repo.ID); variables["r2_secret_access_key"] != "fixture-second-key" || variables["r2_account_id"] != "acc2" {
		t.Fatal("repository did not switch storage")
	}
	// Editing without storageId keeps the current storage.
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"app2","backend":"r2","repoUrl":"s3:x/<bucket>","password":"","variables":{"r2_bucket":"bkt"}}`, 200)
	if item, _ := f.s.repos.Get(context.Background(), repo.ID); item.StorageID != second.ID || item.Name != "app2" {
		t.Fatalf("edit without storageId dropped the storage: %+v", item)
	}

	// Guards: wrong type, unknown storage, missing storage, in-use delete /
	// type change, and a backend switch requires a new password.
	var b2 storage.Storage
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"b2","backend":"b2","variables":{"b2_account_id":"a","b2_account_key":"k"}}`, 201), &b2)
	f.call(t, "POST", "/repositories", `{"name":"mismatch","backend":"r2","storageId":"`+b2.ID+`","repoUrl":"s3:x","password":"p"}`, 400)
	f.call(t, "POST", "/repositories", `{"name":"missing","backend":"r2","storageId":"nope","repoUrl":"s3:x","password":"p"}`, 400)
	f.call(t, "POST", "/repositories", `{"name":"nostorage","backend":"r2","repoUrl":"s3:x","password":"p","variables":{"r2_bucket":"b"}}`, 400)
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"app2","backend":"b2","storageId":"`+b2.ID+`","repoUrl":"b2:b:p","password":""}`, 400)
	f.call(t, "DELETE", "/storages/"+second.ID, "", 409)
	f.call(t, "PUT", "/storages/"+second.ID, `{"name":"cf-second","backend":"b2","variables":{"b2_account_id":"a","b2_account_key":"k"}}`, 409)
	f.call(t, "DELETE", "/storages/"+first.ID, "", 200)

	// rclone repositories keep working without any storage object.
	f.call(t, "POST", "/repositories", `{"name":"rc","backend":"rclone","repoUrl":"rclone:remote:path","password":"p"}`, 201)
}

// Old API callers and old recovery packs still send inline credentials: they
// are accepted and moved into a shared storage object.
func TestInlineCredentialsAreMovedIntoSharedStorage(t *testing.T) {
	f := newStorageFixture(t)
	var a, b, c repositories.Repository
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"a","backend":"r2","repoUrl":"s3:x/<bucket>","password":"fixture-old-password","variables":{"r2_bucket":"one","r2_access_key_id":"id-1","r2_secret_access_key":"fixture-old-key"}}`, 201), &a)
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"b","backend":"r2","repoUrl":"s3:x/<bucket>","password":"fixture-old-password","variables":{"r2_bucket":"two","r2_access_key_id":"id-1","r2_secret_access_key":"fixture-old-key"}}`, 201), &b)
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"c","backend":"r2","repoUrl":"s3:x/<bucket>","password":"fixture-old-password","variables":{"r2_bucket":"three","r2_access_key_id":"id-2","r2_secret_access_key":"fixture-second-key"}}`, 201), &c)
	if a.StorageID == "" || a.StorageID != b.StorageID || a.StorageID == c.StorageID {
		t.Fatalf("identical credentials must share one storage, different ones must not: %s %s %s", a.StorageID, b.StorageID, c.StorageID)
	}
	for _, repo := range []repositories.Repository{a, b} {
		if _, variables := f.effective(t, repo.ID); variables["r2_secret_access_key"] != "fixture-old-key" {
			t.Fatal("migrated credentials wrong")
		}
	}
	items, _ := f.s.storages.List(context.Background())
	if len(items) != 2 || items[0].RepositoryCount+items[1].RepositoryCount != 3 {
		t.Fatalf("expected 2 storages covering 3 repositories: %+v", items)
	}
}

func TestStartupMigrationIsTransactionalAndIdempotent(t *testing.T) {
	f := newStorageFixture(t)
	ctx := context.Background()
	encrypt := func(value string) string { out, _ := f.secrets.Encrypt(value); return out }
	// Seed repositories exactly as the previous version stored them.
	seed := []repositories.Params{
		{Name: "r2-a", Backend: "r2", RepoURL: "s3:x", PasswordCiphertext: encrypt("p"), SecretFields: []string{"r2_secret_access_key"},
			Variables: map[string]string{"r2_access_key_id": "id-1", "r2_secret_access_key": encrypt("fixture-old-key"), "r2_s3_api": ""}},
		{Name: "r2-b", Backend: "r2", RepoURL: "s3:x", PasswordCiphertext: encrypt("p"), SecretFields: []string{"r2_secret_access_key"},
			Variables: map[string]string{"r2_access_key_id": "id-1", "r2_secret_access_key": encrypt("fixture-old-key")}},
		// B2 repo with leftover r2_* keys from an earlier backend switch.
		{Name: "b2-a", Backend: "b2", RepoURL: "b2:bucket:path", PasswordCiphertext: encrypt("p"), SecretFields: []string{"b2_account_key"},
			Variables: map[string]string{"b2_account_id": "acct", "b2_account_key": encrypt("fixture-second-key"), "r2_access_key_id": "stale", "r2_secret_access_key": "stale"}},
		{Name: "rclone", Backend: "rclone", RepoURL: "rclone:r:p", PasswordCiphertext: encrypt("p"), Variables: map[string]string{}},
	}
	ids := map[string]string{}
	for _, params := range seed {
		item, err := f.s.repos.Create(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		ids[params.Name] = item.ID
	}
	result, err := f.s.storages.MigrateRepositories(ctx, f.secrets)
	if err != nil {
		t.Fatal(err)
	}
	if result.Repositories != 3 || result.Created != 2 || result.Reused != 1 {
		t.Fatalf("unexpected migration result: %+v", result)
	}
	for _, name := range []string{"r2-a", "r2-b"} {
		if _, variables := f.effective(t, ids[name]); variables["r2_secret_access_key"] != "fixture-old-key" || variables["r2_access_key_id"] != "id-1" {
			t.Fatalf("%s lost credentials: %v", name, variables)
		}
	}
	if _, variables := f.effective(t, ids["b2-a"]); variables["b2_account_key"] != "fixture-second-key" || variables["b2_account_id"] != "acct" {
		t.Fatalf("b2 lost credentials: %v", variables)
	}
	private, _ := f.s.repos.GetPrivate(ctx, ids["r2-a"])
	if private.Variables["r2_secret_access_key"] != "" || len(private.SecretFields) != 0 {
		t.Fatal("account credentials must be removed from the repository row")
	}
	if rc, _ := f.s.repos.Get(ctx, ids["rclone"]); rc.StorageID != "" {
		t.Fatal("rclone repository must not get a storage")
	}
	again, err := f.s.storages.MigrateRepositories(ctx, f.secrets)
	if err != nil || again.Repositories != 0 {
		t.Fatalf("second run must be a no-op: %+v %v", again, err)
	}

	// A corrupt secret aborts the whole migration without partial changes.
	broken, _ := f.s.repos.Create(ctx, repositories.Params{Name: "broken", Backend: "r2", RepoURL: "s3:x", PasswordCiphertext: encrypt("p"),
		SecretFields: []string{"r2_secret_access_key"}, Variables: map[string]string{"r2_access_key_id": "id-9", "r2_secret_access_key": "v1:not-valid"}})
	fine, _ := f.s.repos.Create(ctx, repositories.Params{Name: "fine", Backend: "r2", RepoURL: "s3:x", PasswordCiphertext: encrypt("p"),
		SecretFields: []string{"r2_secret_access_key"}, Variables: map[string]string{"r2_access_key_id": "id-8", "r2_secret_access_key": encrypt("k")}})
	before, _ := f.s.storages.List(ctx)
	if _, err := f.s.storages.MigrateRepositories(ctx, f.secrets); err == nil {
		t.Fatal("corrupt secret must fail the migration")
	}
	after, _ := f.s.storages.List(ctx)
	for _, id := range []string{broken.ID, fine.ID} {
		if item, _ := f.s.repos.Get(ctx, id); item.StorageID != "" {
			t.Fatal("failed migration must not link any repository")
		}
	}
	if len(after) != len(before) {
		t.Fatal("failed migration must not create storages")
	}
}
