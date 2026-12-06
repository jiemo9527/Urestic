package httpapi

import (
	"bytes"
	"context"
	"database/sql"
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
)

func TestClientIPTrustsCloudflareHeaderOnlyFromLocalProxy(t *testing.T) {
	cases := []struct{ remote, header, want string }{
		{"172.21.0.1:5000", "203.0.113.9", "203.0.113.9"},
		{"127.0.0.1:5000", "2001:db8::7", "2001:db8::7"},
		{"198.51.100.4:5000", "203.0.113.9", "198.51.100.4"},
		{"172.21.0.1:5000", "not-an-ip", "172.21.0.1"},
		{"172.21.0.1:5000", "", "172.21.0.1"},
	}
	for _, tc := range cases {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Request.RemoteAddr = tc.remote
		c.Request.Header.Set("X-Forwarded-For", "192.0.2.66")
		if tc.header != "" {
			c.Request.Header.Set("CF-Connecting-IP", tc.header)
		}
		if got := clientIP(c); got != tc.want {
			t.Fatalf("remote %s header %q: got %s want %s", tc.remote, tc.header, got, tc.want)
		}
	}
}

type scriptFixture struct {
	router  http.Handler
	server  server
	store   *scripts.Store
	db      *sql.DB
	repoID  string
	channel string
}

func newScriptFixture(t *testing.T) scriptFixture {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{DataDir: dir, DatabasePath: filepath.Join(dir, "scripts.db")}
	database, err := db.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	secretManager, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	repoStore := repositories.NewStore(database)
	notify := notifications.NewStore(database)
	store := scripts.NewStore(database, secretManager)
	password, _ := secretManager.Encrypt("fixture-restic-password")
	repo, err := repoStore.Create(context.Background(), repositories.Params{Name: "fixture-repo", Backend: "b2", RepoURL: "b2:bucket:path", PasswordCiphertext: password, Variables: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	token, _ := secretManager.Encrypt("fixture-bot-token")
	channel, err := notify.Create(context.Background(), notifications.Params{Name: "fixture-channel", Type: "telegram", Settings: map[string]string{"bot_token": token, "chat_id": "1"}, SecretFields: []string{"bot_token"}})
	if err != nil {
		t.Fatal(err)
	}
	s := server{cfg: cfg, repos: repoStore, notify: notify, settings: settings.NewStore(database), secrets: secretManager, audit: applog.NewStore(database), scripts: store}
	router := gin.New()
	router.POST("/api/v1/scripts", s.generateScript)
	router.PUT("/api/v1/scripts/:id", s.generateScript)
	router.PUT("/api/v1/scripts/:id/file", s.updateScriptFile)
	router.GET("/api/v1/scripts", s.listScripts)
	router.DELETE("/api/v1/scripts/:id", s.deleteScript)
	router.POST("/api/v1/scripts/migrate", s.migrateScripts)
	return scriptFixture{router: router, server: s, store: store, db: database, repoID: repo.ID, channel: channel.ID}
}

func (f scriptFixture) call(t *testing.T, method, path string, body any, want int) []byte {
	t.Helper()
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	f.router.ServeHTTP(res, req)
	if res.Code != want {
		t.Fatalf("%s %s = %d want %d: %s", method, path, res.Code, want, res.Body.String())
	}
	return res.Body.Bytes()
}

func TestServerScriptsEncryptFilesAndStoreRecipeWithoutSecrets(t *testing.T) {
	f := newScriptFixture(t)
	request := map[string]any{"repositoryId": f.repoID, "scriptType": "python", "secretMode": "inline", "sourceDirs": []string{"/data"},
		"notify": map[string]any{"enabled": true, "channelIds": []string{f.channel}, "events": []string{"backup_failed"}}}
	var created struct{ Data scripts.Script }
	json.Unmarshal(f.call(t, http.MethodPost, "/api/v1/scripts", request, 200), &created)
	if created.Data.ID == "" || created.Data.RepositoryName != "fixture-repo" || !strings.Contains(created.Data.Files[1].Content, "fixture-restic-password") {
		t.Fatalf("unexpected saved script: %+v", created.Data)
	}
	for _, secret := range []string{"fixture-restic-password", "fixture-bot-token"} {
		if strings.Contains(string(created.Data.Input), secret) {
			t.Fatal("recipe persisted a credential")
		}
	}
	// Files containing inline credentials must be encrypted at rest.
	var input, files string
	if err := f.db.QueryRow(`SELECT input_json, files_ciphertext FROM saved_scripts`).Scan(&input, &files); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(files, "v1:") || strings.Contains(input+files, "fixture-restic-password") || strings.Contains(input+files, "fixture-bot-token") {
		t.Fatal("script credentials stored in plaintext")
	}
	path := "/api/v1/scripts/" + created.Data.ID
	f.call(t, http.MethodPut, path+"/file", map[string]string{"name": created.Data.Files[0].Name, "content": "edited"}, 200)
	request["sourceDirs"] = []string{"/after"}
	var updated struct{ Data scripts.Script }
	json.Unmarshal(f.call(t, http.MethodPut, path, request, 200), &updated)
	if updated.Data.ID != created.Data.ID || updated.Data.Files[0].Content == "edited" || !strings.Contains(string(updated.Data.Input), "/after") {
		t.Fatal("regeneration did not replace the same record")
	}
	f.call(t, http.MethodPut, "/api/v1/scripts/"+strings.Repeat("0", 32), request, 404)
	request["sourceDirs"] = []string{"relative/dir"}
	f.call(t, http.MethodPut, path, request, 400)
	request["sourceDirs"] = []string{}
	f.call(t, http.MethodPost, "/api/v1/scripts", request, 400)
	if items, _, err := f.store.List(context.Background()); err != nil || len(items) != 1 || !strings.Contains(string(items[0].Input), "/after") {
		t.Fatal("rejected source directories must not create or overwrite records")
	}
	f.call(t, http.MethodDelete, path, nil, 200)
	f.call(t, http.MethodDelete, path, nil, 404)
}

func TestBrowserScriptMigrationIsIdempotentAndNeverOverwrites(t *testing.T) {
	f := newScriptFixture(t)
	id := strings.Repeat("a", 32)
	migration := map[string]any{
		"scripts":     []any{map[string]any{"id": id, "savedAt": "2026-12-01T00:00:00Z", "input": map[string]any{"repositoryId": f.repoID, "scriptType": "sh", "sourceDirs": []string{"/one"}}, "files": []map[string]string{{"name": "a.sh", "content": "one"}}}},
		"legacyFiles": []map[string]string{{"name": "old.py", "content": "legacy"}},
	}
	var first struct {
		Data struct{ Imported, LegacyImported int }
	}
	json.Unmarshal(f.call(t, http.MethodPost, "/api/v1/scripts/migrate", migration, 200), &first)
	if first.Data.Imported != 1 || first.Data.LegacyImported != 1 {
		t.Fatalf("first migration: %+v", first.Data)
	}
	migration["scripts"].([]any)[0].(map[string]any)["files"] = []map[string]string{{"name": "a.sh", "content": "overwrite"}}
	var second struct {
		Data struct{ Imported, LegacyImported int }
	}
	json.Unmarshal(f.call(t, http.MethodPost, "/api/v1/scripts/migrate", migration, 200), &second)
	if second.Data.Imported != 0 || second.Data.LegacyImported != 0 {
		t.Fatalf("retry imported again: %+v", second.Data)
	}
	var list struct{ Data scriptList }
	json.Unmarshal(f.call(t, http.MethodGet, "/api/v1/scripts", nil, 200), &list)
	if len(list.Data.Items) != 1 || list.Data.Items[0].Files[0].Content != "one" || len(list.Data.Legacy) != 1 || list.Data.Items[0].RepositoryName != "fixture-repo" {
		t.Fatalf("unexpected list: %+v", list.Data)
	}
	bad := map[string]any{"scripts": []any{map[string]any{"id": "../x", "input": map[string]any{}, "files": []map[string]string{{"name": "../evil", "content": ""}}}}}
	var rejected struct{ Data struct{ Imported int } }
	json.Unmarshal(f.call(t, http.MethodPost, "/api/v1/scripts/migrate", bad, 200), &rejected)
	if rejected.Data.Imported != 0 {
		t.Fatal("invalid script was imported")
	}
}

func TestRecoveryRestoreRemapsScriptsByName(t *testing.T) {
	f := newScriptFixture(t)
	input, _ := json.Marshal(map[string]any{"repositoryId": "old-repo", "scriptType": "python", "notify": map[string]any{"enabled": true, "channelIds": []string{"old-channel"}}})
	payload := scriptsExport{
		Items:             []scriptExport{{ID: strings.Repeat("b", 32), RepositoryName: "fixture-repo", Input: input, Files: []scripts.File{{Name: "r.py", Content: "x"}}}},
		NotificationNames: map[string]notifyRef{"old-channel": {Name: "fixture-channel", Type: "telegram"}},
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	count, err := f.server.restoreScripts(c, payload)
	if err != nil || count != 1 {
		t.Fatalf("restore: %d %v", count, err)
	}
	items, _, _ := f.store.List(context.Background())
	if len(items) != 1 || items[0].RepositoryID != f.repoID || !strings.Contains(string(items[0].Input), f.channel) || strings.Contains(string(items[0].Input), "old-channel") {
		t.Fatalf("ids were not remapped: %+v %s", items, items[0].Input)
	}
}
