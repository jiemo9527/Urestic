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
)

func TestRepositoryVisualEditPreservesAndRotatesCredentials(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(config.Config{DatabasePath: filepath.Join(dir, "fixture.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	secretManager, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := server{repos: repositories.NewStore(database), secrets: secretManager}
	router := gin.New()
	router.POST("/repositories", s.createRepository)
	router.PUT("/repositories/:id", s.updateRepository)
	call := func(method, path, body string, status int) repositories.Repository {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s returned %d; wanted %d", method, w.Code, status)
		}
		for _, secret := range []string{"fixture-old-password", "fixture-old-key", "fixture-new-key", "fixture-new-password"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("repository response leaked a credential")
			}
		}
		var result struct{ Data repositories.Repository }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Data
	}
	created := call("POST", "/repositories", `{"name":"before","backend":"r2","repoUrl":"s3:https://example.invalid/bucket","password":"fixture-old-password","variables":{"r2_secret_access_key":"fixture-old-key","r2_access_key_id":"fixture-id"}}`, 201)
	path := "/repositories/" + created.ID
	updated := call("PUT", path, `{"name":"after","backend":"r2","repoUrl":"s3:https://example.invalid/bucket","password":"","variables":{"r2_secret_access_key":"","r2_access_key_id":"fixture-id"}}`, 200)
	if updated.ID != created.ID || updated.Name != "after" || updated.Variables["r2_secret_access_key"] != "********" {
		t.Fatal("update did not keep the same repository and masked secret")
	}
	check := func(wantPassword, key, wantKey string) {
		t.Helper()
		item, err := s.repos.GetPrivate(context.Background(), created.ID)
		if err != nil {
			t.Fatal(err)
		}
		password, err := secretManager.Decrypt(item.PasswordCiphertext)
		if err != nil || password != wantPassword {
			t.Fatal("unexpected saved password")
		}
		variables, err := s.decryptVariables(item)
		if err != nil || variables[key] != wantKey {
			t.Fatal("unexpected saved key")
		}
		if key != "r2_secret_access_key" && variables["r2_secret_access_key"] != "" {
			t.Fatal("old backend credential survived a backend switch")
		}
	}
	check("fixture-old-password", "r2_secret_access_key", "fixture-old-key")
	call("PUT", path, `{"name":"after","backend":"r2","repoUrl":"s3:https://example.invalid/bucket","password":"fixture-new-password","variables":{"r2_secret_access_key":"fixture-new-key"}}`, 200)
	check("fixture-new-password", "r2_secret_access_key", "fixture-new-key")
	call("PUT", path, `{"name":"after","backend":"s3","repoUrl":"s3:https://example.invalid/other","password":"","variables":{"r2_secret_access_key":"********"}}`, 400)
	call("PUT", path, `{"name":"after","backend":"s3","repoUrl":"s3:https://example.invalid/other","password":"fixture-new-password","variables":{"s3_secret_access_key":"fixture-new-key","r2_secret_access_key":"********"}}`, 200)
	check("fixture-new-password", "s3_secret_access_key", "fixture-new-key")
}
