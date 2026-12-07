package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/applog"
	"github.com/urestic/urestic/backend/internal/auth"
	"github.com/urestic/urestic/backend/internal/config"
	"github.com/urestic/urestic/backend/internal/db"
	"github.com/urestic/urestic/backend/internal/notifications"
	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/scripts"
	"github.com/urestic/urestic/backend/internal/secrets"
	"github.com/urestic/urestic/backend/internal/settings"
	"github.com/urestic/urestic/backend/internal/storage"
)

func TestAuditHistorySurvivesReopenAndDoesNotPersistSecrets(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{DataDir: dir, DatabasePath: filepath.Join(dir, "audit.db"), AuthEnabled: true, AdminUsername: "admin", AdminPassword: "fixture-admin-password"}
	var router *gin.Engine
	open := func() func() {
		database, err := db.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		secretManager, err := secrets.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		authManager, err := auth.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		router = NewRouter(cfg, repositories.NewStore(database), notifications.NewStore(database), settings.NewStore(database), secretManager, authManager, applog.NewStore(database), scripts.NewStore(database, secretManager), storage.NewStore(database))
		return func() { _ = database.Close() }
	}
	request := func(method, path, body string, cookie *http.Cookie, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		// Arrive through the local reverse proxy carrying Cloudflare's visitor header.
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("CF-Connecting-IP", "198.51.100.7")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != wantStatus {
			t.Fatalf("%s %s: got HTTP %d, want %d", method, path, res.Code, wantStatus)
		}
		return res
	}
	closeDB := open()
	defer func() { closeDB() }()
	const endpoint = "/api/v1/settings/logs"
	request("GET", endpoint, "", nil, 401)
	request("POST", "/api/v1/auth/login?key=fixture-query-secret", `{"username":"fixture-untrusted-name","password":"fixture-wrong-password"}`, nil, 401)
	login := request("POST", "/api/v1/auth/login", `{"username":"admin","password":"fixture-admin-password"}`, nil, 200)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing session cookie")
	}
	request("POST", "/api/v1/repositories", `{"name":"测试仓库","backend":"s3","repoUrl":"s3:https://example.invalid/fixture-private-bucket","password":"fixture-repository-password","variables":{"s3_endpoint":"https://example.invalid","s3_access_key_id":"fixture-access-key","s3_secret_access_key":"fixture-storage-secret"}}`, cookies[0], 201)

	// One-request first screen: requires login, carries lists, masks secrets
	// and never waits for restic (no overview has been built yet).
	request("GET", "/api/v1/bootstrap", "", nil, 401)
	started := time.Now()
	boot := request("GET", "/api/v1/bootstrap", "", cookies[0], 200)
	if time.Since(started) > 2*time.Second {
		t.Fatal("bootstrap must not wait for the overview build")
	}
	var bootBody struct {
		Data struct {
			User         struct{ Username string }
			System       struct{ Version string }
			Repositories []struct{ Name string }
			Storages     []struct{ Name string }
			Backends     []struct{ ID string }
			Insights     *insightSummary
		}
	}
	if err := json.Unmarshal(boot.Body.Bytes(), &bootBody); err != nil {
		t.Fatal(err)
	}
	if bootBody.Data.User.Username != "admin" || len(bootBody.Data.Repositories) != 1 || len(bootBody.Data.Storages) != 1 || len(bootBody.Data.Backends) == 0 {
		t.Fatalf("bootstrap payload incomplete: %s", boot.Body.String())
	}
	if strings.Contains(boot.Body.String(), "fixture-storage-secret") || strings.Contains(boot.Body.String(), "fixture-repository-password") {
		t.Fatal("bootstrap exposed a secret")
	}
	if boot.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("bootstrap must not be cached")
	}
	closeDB()
	closeDB = open()

	page := request("GET", endpoint+"?limit=1", "", cookies[0], 200)
	var result struct {
		Data struct {
			Items        []struct{ Action, Status, IP, Message string }
			NextBeforeID int64
		}
	}
	if err := json.Unmarshal(page.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data.Items) != 1 || result.Data.Items[0].Action != "create_repository" || !strings.Contains(result.Data.Items[0].Message, "测试仓库") || result.Data.NextBeforeID <= 0 {
		t.Fatal("repository operation or pagination cursor missing after reopen")
	}
	if result.Data.Items[0].IP != "198.51.100.7" {
		t.Fatalf("successful operation recorded ip %q, want the visitor address", result.Data.Items[0].IP)
	}
	failed := request("GET", endpoint+"?category=security&status=failed", "", cookies[0], 200).Body.String()
	if !strings.Contains(failed, "INVALID_CREDENTIALS") || !strings.Contains(failed, `"ip":"198.51.100.7"`) || strings.Contains(failed, `"status":"success"`) {
		t.Fatal("failed login missing or status filter ignored")
	}
	request("DELETE", endpoint, "", cookies[0], 405)
	all := request("GET", endpoint, "", cookies[0], 200).Body.String()
	for _, secret := range []string{"fixture-query-secret", "fixture-untrusted-name", "fixture-wrong-password", "fixture-admin-password", "fixture-private-bucket", "fixture-repository-password", "fixture-access-key", "fixture-storage-secret", cookies[0].Value} {
		if strings.Contains(all, secret) {
			t.Fatal("audit exposed a credential or untrusted input")
		}
	}
}
