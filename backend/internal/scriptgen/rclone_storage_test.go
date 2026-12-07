package scriptgen

import (
	"strings"
	"testing"

	"github.com/urestic/urestic/backend/internal/repositories"
)

func TestRcloneStorageURLAcrossScriptTypes(t *testing.T) {
	repo := repositories.Repository{Name: "drive", Backend: "rclone", RepoURL: "rclone:<remote>:<path>", Variables: map[string]string{"rclone_remote": "my-drive", "rclone_path": "backups/app"}}
	for _, kind := range []string{"python", "js", "sh", "ps1", "cron"} {
		t.Run(kind, func(t *testing.T) {
			result := Generate(repo, Request{ScriptType: kind, SecretMode: "inline", ResticPassword: "fixture", SourceDirs: []string{"/data"}, Cron: "0 2 * * *"})
			found := false
			for _, file := range result.Files {
				if strings.Contains(file.Content, "rclone:<remote>") || strings.Contains(file.Content, "<path>") {
					t.Fatal("unresolved rclone placeholder")
				}
				if strings.Contains(file.Content, "rclone:my-drive:backups/app") {
					found = true
				}
			}
			if !found {
				t.Fatal("resolved rclone URL missing from generated files")
			}
		})
	}
}
