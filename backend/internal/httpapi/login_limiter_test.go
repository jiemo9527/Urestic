package httpapi

import (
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

func TestLoginLimiterLocksOutAfterFreeTriesAndResetsOnSuccess(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limiter := newLoginLimiter()
	limiter.now = func() time.Time { return now }
	for i := 0; i < limiter.freeTries; i++ {
		if wait := limiter.allow("198.51.100.1"); wait != 0 {
			t.Fatalf("attempt %d blocked early", i)
		}
		limiter.failure("198.51.100.1")
	}
	if wait := limiter.allow("198.51.100.1"); wait != 0 {
		t.Fatal("free tries must not lock out")
	}
	limiter.failure("198.51.100.1")
	if wait := limiter.allow("198.51.100.1"); wait != 30*time.Second {
		t.Fatalf("first lockout = %s, want 30s", wait)
	}
	if wait := limiter.allow("198.51.100.2"); wait != 0 {
		t.Fatal("another IP must not be locked out")
	}
	now = now.Add(31 * time.Second)
	limiter.failure("198.51.100.1")
	if wait := limiter.allow("198.51.100.1"); wait != time.Minute {
		t.Fatalf("second lockout = %s, want doubled 1m", wait)
	}
	limiter.success("198.51.100.1")
	if wait := limiter.allow("198.51.100.1"); wait != 0 {
		t.Fatal("success must clear the lockout")
	}
}

func TestLoginLimiterGlobalBudgetStopsIPRotation(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limiter := newLoginLimiter()
	limiter.now = func() time.Time { return now }
	for i := 0; i < limiter.globalMax; i++ {
		limiter.failure("203.0.113." + string(rune('a'+i%26)))
	}
	if wait := limiter.allow("192.0.2.200"); wait <= 0 {
		t.Fatal("global budget must block a fresh IP")
	}
	now = now.Add(limiter.window + time.Second)
	if wait := limiter.allow("192.0.2.200"); wait != 0 {
		t.Fatal("budget must recover after the window")
	}
}

func TestLoginEndpointReturns429WithRetryAfter(t *testing.T) {
	f := newAuthFixture(t)
	for i := 0; i < 6; i++ {
		f.login(t, "wrong", http.StatusUnauthorized)
	}
	res := f.login(t, "wrong", http.StatusTooManyRequests)
	if res.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	// Even the correct password is refused while locked out.
	f.login(t, f.password, http.StatusTooManyRequests)
}

func TestSessionCookieSecureFollowsTrustedProxyScheme(t *testing.T) {
	cases := []struct {
		remote, proto, visitor, env string
		want                        bool
	}{
		{"127.0.0.1:1", "https", "", "", true},
		{"172.20.0.1:1", "", `{"scheme":"https"}`, "", true},
		{"127.0.0.1:1", "http", "", "", false},
		{"198.51.100.4:1", "https", "", "", false}, // untrusted peer cannot claim https
		{"198.51.100.4:1", "", "", "always", true},
		{"127.0.0.1:1", "https", "", "never", false},
	}
	for _, tc := range cases {
		t.Setenv("URESTIC_COOKIE_SECURE", tc.env)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		c.Request.RemoteAddr = tc.remote
		if tc.proto != "" {
			c.Request.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if tc.visitor != "" {
			c.Request.Header.Set("CF-Visitor", tc.visitor)
		}
		if got := requestIsHTTPS(c); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}

type authFixture struct {
	router   *gin.Engine
	password string
}

func newAuthFixture(t *testing.T) authFixture {
	dir := t.TempDir()
	cfg := config.Config{DataDir: dir, DatabasePath: filepath.Join(dir, "auth.db"), AuthEnabled: true, AdminUsername: "admin", AdminPassword: "fixture-admin-password"}
	database, err := db.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	secretManager, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	authManager, err := auth.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(cfg, repositories.NewStore(database), notifications.NewStore(database), settings.NewStore(database), secretManager, authManager, applog.NewStore(database), scripts.NewStore(database, secretManager), storage.NewStore(database))
	return authFixture{router: router, password: cfg.AdminPassword}
}

func (f authFixture) login(t *testing.T, password string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"`+password+`"}`))
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("CF-Connecting-IP", "198.51.100.9")
	res := httptest.NewRecorder()
	f.router.ServeHTTP(res, req)
	if res.Code != want {
		t.Fatalf("login(%q) = %d, want %d: %s", password, res.Code, want, res.Body.String())
	}
	return res
}
