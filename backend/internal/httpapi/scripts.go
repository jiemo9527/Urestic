package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/scriptgen"
	"github.com/urestic/urestic/backend/internal/scripts"
)

const (
	maxScriptBodyBytes   = 8 << 20
	maxScriptFileBytes   = 1 << 20
	maxScriptFiles       = 8
	maxMigratedScripts   = 500
	maxLegacyScriptFiles = 200
)

type scriptFileUpdate struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type scriptMigration struct {
	Scripts []struct {
		ID      string          `json:"id"`
		SavedAt string          `json:"savedAt"`
		Input   json.RawMessage `json:"input"`
		Files   []scripts.File  `json:"files"`
	} `json:"scripts"`
	LegacyFiles []scripts.File `json:"legacyFiles"`
}

type scriptList struct {
	Items  []scripts.Script `json:"items"`
	Legacy []scripts.File   `json:"legacyFiles"`
}

func validScriptID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func validScriptFiles(files []scripts.File, limit int) bool {
	if len(files) == 0 || len(files) > limit {
		return false
	}
	seen := map[string]bool{}
	for _, file := range files {
		name := strings.TrimSpace(file.Name)
		if name == "" || name != file.Name || len(name) > 200 || strings.ContainsAny(name, "/\\\x00") || seen[name] || len(file.Content) > maxScriptFileBytes {
			return false
		}
		seen[name] = true
	}
	return true
}

// Only the editable recipe is persisted; never decrypted notification settings
// or the inline restic password carried in scriptgen.Request.
func scriptRecipe(request generateScriptRequest) json.RawMessage {
	recipe := request.Request
	recipe.ResticPassword = ""
	recipe.Notify.Channels = nil
	recipe.Notify.Channel = ""
	raw, _ := json.Marshal(struct {
		RepositoryID string `json:"repositoryId"`
		scriptgen.Request
	}{request.RepositoryID, recipe})
	return raw
}

func (s server) listScripts(c *gin.Context) {
	items, legacy, err := s.scripts.List(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_LIST_FAILED", "脚本记录读取失败。")
		return
	}
	result := scriptList{Items: items, Legacy: []scripts.File{}}
	if legacy != nil {
		result.Legacy = legacy.Files
	}
	c.Header("Cache-Control", "no-store")
	ok(c, result)
}

// saveGeneratedScript regenerates files for a stored record (or a new one) and
// persists them in the same request.
func (s server) saveGeneratedScript(c *gin.Context, request generateScriptRequest, result scriptgen.Result) (scripts.Script, bool) {
	files := make([]scripts.File, 0, len(result.Files))
	for _, file := range result.Files {
		files = append(files, scripts.File(file))
	}
	id := strings.TrimSpace(c.Param("id"))
	if id != "" && !validScriptID(id) {
		fail(c, http.StatusNotFound, "SCRIPT_NOT_FOUND", "脚本记录不存在。")
		return scripts.Script{}, false
	}
	saved, err := s.scripts.Save(c.Request.Context(), id, request.RepositoryID, scriptRecipe(request), files)
	if errors.Is(err, scripts.ErrNotFound) {
		fail(c, http.StatusNotFound, "SCRIPT_NOT_FOUND", "脚本记录不存在，可能已被删除。")
		return scripts.Script{}, false
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本保存失败。")
		return scripts.Script{}, false
	}
	saved.RepositoryName = c.GetString(auditTarget)
	return saved, true
}

func (s server) updateScriptFile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxScriptFileBytes+4096)
	var request scriptFileUpdate
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Content) > maxScriptFileBytes {
		fail(c, http.StatusBadRequest, "INVALID_JSON", "文件内容格式不正确或过大。")
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var item scripts.Script
	var err error
	if id == scripts.LegacyID {
		_, legacy, listErr := s.scripts.List(ctx)
		err = listErr
		if err == nil && legacy == nil {
			err = scripts.ErrNotFound
		}
		if legacy != nil {
			item = *legacy
		}
	} else if validScriptID(id) {
		item, err = s.scripts.Get(ctx, id)
	} else {
		err = scripts.ErrNotFound
	}
	if errors.Is(err, scripts.ErrNotFound) {
		fail(c, http.StatusNotFound, "SCRIPT_NOT_FOUND", "脚本记录不存在。")
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本读取失败。")
		return
	}
	found := false
	for index := range item.Files {
		if item.Files[index].Name == request.Name {
			item.Files[index].Content = request.Content
			found = true
		}
	}
	if !found {
		fail(c, http.StatusNotFound, "SCRIPT_FILE_NOT_FOUND", "文件不存在。")
		return
	}
	if id == scripts.LegacyID {
		err = s.scripts.SaveLegacy(ctx, item.Files)
	} else {
		_, err = s.scripts.Save(ctx, id, item.RepositoryID, item.Input, item.Files)
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本保存失败。")
		return
	}
	ok(c, gin.H{"saved": true, "savedAt": time.Now().UTC()})
}

// restoreScripts replaces saved scripts from a recovery pack, remapping the
// repository and notification IDs by name to the IDs created by this import.
func (s server) restoreScripts(c *gin.Context, payload scriptsExport) (int, error) {
	ctx := c.Request.Context()
	repos, err := s.repos.List(ctx)
	if err != nil {
		return 0, err
	}
	channels, err := s.notify.List(ctx)
	if err != nil {
		return 0, err
	}
	repoIDs := map[string]string{}
	for _, item := range repos {
		repoIDs[item.Name] = item.ID
	}
	channelIDs := map[notifyRef]string{}
	for _, item := range channels {
		channelIDs[notifyRef{Name: item.Name, Type: item.Type}] = item.ID
	}
	items := []scripts.Script{}
	for _, item := range payload.Items {
		var recipe generateScriptRequest
		if !validScriptID(item.ID) || !validScriptFiles(item.Files, maxScriptFiles) || json.Unmarshal(item.Input, &recipe) != nil {
			continue
		}
		recipe.RepositoryID = repoIDs[item.RepositoryName]
		mapped := []string{}
		for _, id := range recipe.Notify.ChannelIDs {
			if ref, ok := payload.NotificationNames[id]; ok && channelIDs[ref] != "" {
				mapped = append(mapped, channelIDs[ref])
			}
		}
		recipe.Notify.ChannelIDs = mapped
		items = append(items, scripts.Script{ID: item.ID, RepositoryID: recipe.RepositoryID, Input: scriptRecipe(recipe), Files: item.Files, SavedAt: item.SavedAt})
	}
	if len(payload.LegacyFiles) > 0 && validScriptFiles(payload.LegacyFiles, maxLegacyScriptFiles) {
		items = append(items, scripts.Script{ID: scripts.LegacyID, Files: payload.LegacyFiles})
	}
	return len(items), s.scripts.Replace(ctx, items)
}

func (s server) deleteScript(c *gin.Context) {
	id := c.Param("id")
	var err error
	if id == scripts.LegacyID {
		err = s.scripts.SaveLegacy(c.Request.Context(), nil)
	} else if validScriptID(id) {
		err = s.scripts.Delete(c.Request.Context(), id)
	} else {
		err = scripts.ErrNotFound
	}
	if errors.Is(err, scripts.ErrNotFound) {
		fail(c, http.StatusNotFound, "SCRIPT_NOT_FOUND", "脚本记录不存在。")
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_DELETE_FAILED", "脚本删除失败。")
		return
	}
	s.recordRequest(c, "script", "delete_script", "success", "id", id)
	ok(c, gin.H{"deleted": true})
}

func (s server) deleteLegacyScriptFile(c *gin.Context) {
	name := c.Query("name")
	_, legacy, err := s.scripts.List(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_DELETE_FAILED", "脚本删除失败。")
		return
	}
	if legacy == nil {
		fail(c, http.StatusNotFound, "SCRIPT_FILE_NOT_FOUND", "文件不存在。")
		return
	}
	kept := legacy.Files[:0]
	for _, file := range legacy.Files {
		if file.Name != name {
			kept = append(kept, file)
		}
	}
	if len(kept) == len(legacy.Files) {
		fail(c, http.StatusNotFound, "SCRIPT_FILE_NOT_FOUND", "文件不存在。")
		return
	}
	if err := s.scripts.SaveLegacy(c.Request.Context(), kept); err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_DELETE_FAILED", "脚本删除失败。")
		return
	}
	ok(c, gin.H{"deleted": true})
}

func (s server) clearScripts(c *gin.Context) {
	if err := s.scripts.Clear(c.Request.Context()); err != nil {
		fail(c, http.StatusInternalServerError, "SCRIPT_DELETE_FAILED", "脚本清除失败。")
		return
	}
	s.recordRequest(c, "script", "clear_scripts", "success")
	ok(c, gin.H{"cleared": true})
}

// migrateScripts imports a browser's local scripts once. Existing server IDs win,
// and legacy files merge by name, so retrying or importing from a second browser
// never overwrites what is already on the server.
func (s server) migrateScripts(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxScriptBodyBytes)
	var request scriptMigration
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Scripts) > maxMigratedScripts {
		fail(c, http.StatusBadRequest, "INVALID_SCRIPT_MIGRATION", "本地脚本数据格式不正确或过大。")
		return
	}
	ctx := c.Request.Context()
	imported := 0
	for _, item := range request.Scripts {
		if !validScriptID(item.ID) || !validScriptFiles(item.Files, maxScriptFiles) || !json.Valid(item.Input) || len(item.Input) > 64<<10 {
			continue
		}
		var recipe generateScriptRequest
		if err := json.Unmarshal(item.Input, &recipe); err != nil {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, item.SavedAt)
		added, err := s.scripts.Insert(ctx, scripts.Script{ID: item.ID, RepositoryID: recipe.RepositoryID, Input: scriptRecipe(recipe), Files: item.Files, SavedAt: at})
		if err != nil {
			fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本保存失败。")
			return
		}
		if added {
			imported++
		}
	}
	legacyImported := 0
	if len(request.LegacyFiles) > 0 && validScriptFiles(request.LegacyFiles, maxLegacyScriptFiles) {
		_, legacy, err := s.scripts.List(ctx)
		if err != nil {
			fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本保存失败。")
			return
		}
		merged := []scripts.File{}
		names := map[string]bool{}
		if legacy != nil {
			merged = append(merged, legacy.Files...)
			for _, file := range legacy.Files {
				names[file.Name] = true
			}
		}
		for _, file := range request.LegacyFiles {
			if !names[file.Name] && len(merged) < maxLegacyScriptFiles {
				merged = append(merged, file)
				names[file.Name] = true
				legacyImported++
			}
		}
		if legacyImported > 0 {
			if err := s.scripts.SaveLegacy(ctx, merged); err != nil {
				fail(c, http.StatusInternalServerError, "SCRIPT_SAVE_FAILED", "脚本保存失败。")
				return
			}
		}
	}
	if imported+legacyImported > 0 {
		s.recordRequest(c, "script", "migrate_browser_scripts", "success", "scripts", strconv.Itoa(imported), "legacy_files", strconv.Itoa(legacyImported))
	}
	ok(c, gin.H{"imported": imported, "legacyImported": legacyImported})
}
