package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/storage"
)

func TestRcloneStorageLinksRepositoryAndPreservesLegacy(t *testing.T) {
	f := newStorageFixture(t)
	var st storage.Storage
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"rc-main","backend":"rclone","variables":{"rclone_remote":"my-drive"}}`, 201), &st)
	if st.Variables["rclone_remote"] != "my-drive" || len(st.SecretFields) != 0 {
		t.Fatalf("unexpected rclone storage: %+v", st)
	}
	var repo repositories.Repository
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"rc-app","backend":"rclone","storageId":"`+st.ID+`","repoUrl":"rclone:<remote>:<path>","password":"p","variables":{"rclone_path":"backups/app"}}`, 201), &repo)
	if repo.StorageID != st.ID {
		t.Fatal("rclone storage reference was discarded")
	}
	url, _, err := f.s.resticAccess(context.Background(), repoWithPrivate(t, f, repo.ID))
	if err != nil || url != "rclone:my-drive:backups/app" {
		t.Fatalf("wrong effective repository: %q %v", url, err)
	}
	f.call(t, "DELETE", "/storages/"+st.ID, "", 409)
	f.call(t, "PUT", "/storages/"+st.ID, `{"name":"rc-main","backend":"rclone","variables":{"rclone_remote":"new-drive"}}`, 200)
	url, _, err = f.s.resticAccess(context.Background(), repoWithPrivate(t, f, repo.ID))
	if err != nil || url != "rclone:new-drive:backups/app" {
		t.Fatalf("remote update not applied: %q %v", url, err)
	}
	f.call(t, "PUT", "/repositories/"+repo.ID, `{"name":"rc-app","backend":"rclone","repoUrl":"rclone:<remote>:<path>","password":"","variables":{"rclone_path":"backups/new"}}`, 200)
	url, _, err = f.s.resticAccess(context.Background(), repoWithPrivate(t, f, repo.ID))
	if err != nil || url != "rclone:new-drive:backups/new" {
		t.Fatalf("edit lost storage or path: %q %v", url, err)
	}
	f.call(t, "POST", "/repositories", `{"name":"bad","backend":"r2","storageId":"`+st.ID+`","repoUrl":"s3:x","password":"p"}`, 400)
	f.call(t, "DELETE", "/repositories/"+repo.ID, "", 200)
	item, err := f.s.storages.Get(context.Background(), st.ID)
	if err != nil || item.RepositoryCount != 0 {
		t.Fatalf("deleting repository must preserve storage: %+v %v", item, err)
	}
	f.call(t, "DELETE", "/storages/"+st.ID, "", 200)
	f.call(t, "POST", "/repositories", `{"name":"legacy","backend":"rclone","repoUrl":"rclone:existing:backup","password":"p"}`, 201)
}

func TestRcloneStorageCanonicalizesConcreteRemote(t *testing.T) {
	f := newStorageFixture(t)
	var st storage.Storage
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"drive","backend":"rclone","variables":{"rclone_remote":"my-drive"}}`, 201), &st)
	var repo repositories.Repository
	json.Unmarshal(f.call(t, "POST", "/repositories", `{"name":"app","backend":"rclone","storageId":"`+st.ID+`","repoUrl":"rclone:my-drive:backups/app","password":"p"}`, 201), &repo)
	if repo.RepoURL != "rclone:<remote>:backups/app" {
		t.Fatalf("remote must track storage changes: %q", repo.RepoURL)
	}
}

func TestRcloneStorageRejectsInvalidRemote(t *testing.T) {
	f := newStorageFixture(t)
	for _, remote := range []string{"", "drive:path", "drive/path", "<remote>", "drive\\tname"} {
		body, _ := json.Marshal(map[string]any{"name": "invalid", "backend": "rclone", "variables": map[string]string{"rclone_remote": remote}})
		f.call(t, "POST", "/storages", string(body), 400)
	}
}

func TestRcloneStorageRejectsConflictingRepositoryURL(t *testing.T) {
	f := newStorageFixture(t)
	var st storage.Storage
	json.Unmarshal(f.call(t, "POST", "/storages", `{"name":"rc-main","backend":"rclone","variables":{"rclone_remote":"my-drive"}}`, 201), &st)
	for _, url := range []string{"s3:bucket/path", "rclone:other:path", "rclone:<remote>:<path>"} {
		body, _ := json.Marshal(map[string]any{"name": "invalid", "backend": "rclone", "storageId": st.ID, "repoUrl": url, "password": "p"})
		f.call(t, "POST", "/repositories", string(body), 400)
	}
}

func TestRcloneRepositoryRejectsUnresolvedOrUnsafeURL(t *testing.T) {
	f := newStorageFixture(t)
	for i, input := range []struct{ url, path, remote string }{
		{"rclone:<remote>:<path>", "backups", ""},
		{"rclone:drive:<path>", "", ""},
		{"rclone:drive:", "", ""},
		{"rclone::backups", "", ""},
		{"rclone:<remote>:<path>", "", "drive"},
		{"rclone:drive:backup\nother", "", ""},
		{"rclone:drive:backup", "backup\nother", ""},
		{"rclone:drive:backup", "", "drive:path"},
	} {
		body, _ := json.Marshal(map[string]any{"name": fmt.Sprintf("invalid-%d", i), "backend": "rclone", "repoUrl": input.url, "password": "p", "variables": map[string]string{"rclone_path": input.path, "rclone_remote": input.remote}})
		f.call(t, "POST", "/repositories", string(body), 400)
	}
}

func repoWithPrivate(t *testing.T, f storageFixture, id string) repositories.Repository {
	t.Helper()
	repo, err := f.s.repos.GetPrivate(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}
