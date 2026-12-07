package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/repositories"
	"github.com/urestic/urestic/backend/internal/storage"
)

type storageRequest struct {
	Name        string            `json:"name"`
	Backend     string            `json:"backend"`
	Variables   map[string]string `json:"variables"`
	Description string            `json:"description"`
}

func (s server) listStorages(c *gin.Context) {
	items, err := s.storages.List(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "STORAGE_LIST_FAILED", "存储对象读取失败。")
		return
	}
	ok(c, gin.H{"items": items})
}

func (s server) createStorage(c *gin.Context) {
	var request storageRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		fail(c, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request body.")
		return
	}
	params, code, message := s.storageParams(request, nil)
	if code != "" {
		fail(c, http.StatusBadRequest, code, message)
		return
	}
	item, err := s.storages.Create(c.Request.Context(), params)
	if err != nil {
		s.handleStorageError(c, err)
		return
	}
	s.recordRequest(c, "storage", "create_storage", "success", "id", item.ID, "name", item.Name, "backend", item.Backend)
	okStatus(c, http.StatusCreated, item)
}

func (s server) updateStorage(c *gin.Context) {
	var request storageRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		fail(c, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request body.")
		return
	}
	existing, err := s.storages.GetPrivate(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.handleStorageError(c, err)
		return
	}
	setAuditTarget(c, existing.ID, existing.Name)
	params, code, message := s.storageParams(request, &existing)
	if code != "" {
		fail(c, http.StatusBadRequest, code, message)
		return
	}
	item, err := s.storages.Update(c.Request.Context(), existing.ID, params)
	if err != nil {
		s.handleStorageError(c, err)
		return
	}
	// Credentials changed for every repository using this storage.
	s.insight.invalidate()
	s.recordRequest(c, "storage", "update_storage", "success", "id", item.ID, "name", item.Name, "backend", item.Backend)
	ok(c, item)
}

func (s server) deleteStorage(c *gin.Context) {
	item, err := s.storages.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.handleStorageError(c, err)
		return
	}
	setAuditTarget(c, item.ID, item.Name)
	if err := s.storages.Delete(c.Request.Context(), item.ID); err != nil {
		s.handleStorageError(c, err)
		return
	}
	s.recordRequest(c, "storage", "delete_storage", "success", "id", item.ID, "name", item.Name)
	ok(c, gin.H{"deleted": true})
}

// storageParams validates input and encrypts secrets. On update, blank or
// masked secret inputs keep the stored ciphertext.
func (s server) storageParams(request storageRequest, existing *storage.Storage) (storage.Params, string, string) {
	params := storage.Params{
		Name:        strings.TrimSpace(request.Name),
		Backend:     strings.TrimSpace(request.Backend),
		Variables:   map[string]string{},
		Description: strings.TrimSpace(request.Description),
	}
	if params.Name == "" || len(params.Name) > 80 {
		return params, "INVALID_STORAGE_NAME", "存储对象名称不能为空且最多 80 个字符。"
	}
	if !storage.Supported(params.Backend) {
		return params, "INVALID_STORAGE_BACKEND", "存储对象只支持 R2、B2、S3 和 rclone。"
	}
	if len(params.Description) > 500 {
		return params, "INVALID_STORAGE_DESCRIPTION", "描述最多 500 个字符。"
	}
	keepSecrets := existing != nil && existing.Backend == params.Backend
	for _, field := range storage.AccountFields(params.Backend) {
		value := strings.TrimSpace(request.Variables[field])
		if len(value) > 1024 || strings.ContainsAny(value, "\r\n\x00") {
			return params, "INVALID_STORAGE_FIELD", "字段格式不正确：" + field
		}
		if storage.IsSecretField(params.Backend, field) {
			if value == "" || value == "********" {
				if keepSecrets && existing.Variables[field] != "" {
					params.Variables[field] = existing.Variables[field]
				}
				continue
			}
			encrypted, err := s.secrets.Encrypt(value)
			if err != nil {
				return params, "SECRET_ENCRYPT_FAILED", "存储凭证加密失败。"
			}
			params.Variables[field] = encrypted
			continue
		}
		if value != "" {
			params.Variables[field] = value
		}
	}
	for _, field := range requiredStorageFields(params.Backend) {
		if params.Variables[field] == "" {
			return params, "INVALID_STORAGE_FIELD", "缺少必填字段：" + field
		}
	}
	if params.Backend == "rclone" && strings.ContainsAny(params.Variables["rclone_remote"], ":/\\<>	") {
		return params, "INVALID_STORAGE_FIELD", "remote 只填写名称，不包含冒号、路径或占位符。"
	}
	return params, "", ""
}

func requiredStorageFields(backend string) []string {
	switch backend {
	case "r2":
		return []string{"r2_access_key_id", "r2_secret_access_key"}
	case "s3":
		return []string{"s3_endpoint", "s3_access_key_id", "s3_secret_access_key"}
	case "b2":
		return []string{"b2_account_id", "b2_account_key"}
	case "rclone":
		return []string{"rclone_remote"}
	}
	return nil
}

func (s server) handleStorageError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		fail(c, http.StatusNotFound, "STORAGE_NOT_FOUND", "存储对象不存在。")
	case errors.Is(err, storage.ErrDuplicateName):
		fail(c, http.StatusConflict, "STORAGE_NAME_EXISTS", "存储对象名称已存在。")
	case errors.Is(err, storage.ErrInUse):
		fail(c, http.StatusConflict, "STORAGE_IN_USE", "仍有仓库使用该存储对象，不能删除或更改类型。")
	default:
		fail(c, http.StatusInternalServerError, "STORAGE_SAVE_FAILED", "存储对象保存失败。")
	}
}

// decryptVariables returns the effective plaintext variables of a
// repository: its own fields (legacy secret fields decrypted) overlaid with
// the account fields of its storage object.
func (s server) decryptVariables(ctx context.Context, repository repositories.Repository) (map[string]string, error) {
	variables := map[string]string{}
	secretSet := map[string]struct{}{}
	for _, field := range repository.SecretFields {
		secretSet[field] = struct{}{}
	}
	for key, value := range repository.Variables {
		if _, secret := secretSet[key]; secret && value != "" {
			decrypted, err := s.secrets.Decrypt(value)
			if err != nil {
				return nil, errors.New("仓库 secret 解密失败")
			}
			variables[key] = decrypted
			continue
		}
		variables[key] = value
	}
	if repository.StorageID == "" || s.storages == nil {
		return variables, nil
	}
	item, err := s.storages.GetPrivate(ctx, repository.StorageID)
	if err != nil {
		return nil, errors.New("仓库关联的存储对象不存在")
	}
	for key, value := range item.Variables {
		if storage.IsSecretField(item.Backend, key) && value != "" {
			decrypted, err := s.secrets.Decrypt(value)
			if err != nil {
				return nil, errors.New("存储凭证解密失败")
			}
			value = decrypted
		}
		variables[key] = value
	}
	return variables, nil
}

// maskedVariables is the placeholder-mode counterpart: storage account fields
// merged in with secrets left as ciphertext (scriptgen masks them).
func (s server) maskedVariables(ctx context.Context, repository repositories.Repository) (map[string]string, error) {
	variables := map[string]string{}
	for key, value := range repository.Variables {
		variables[key] = value
	}
	if repository.StorageID == "" || s.storages == nil {
		return variables, nil
	}
	item, err := s.storages.GetPrivate(ctx, repository.StorageID)
	if err != nil {
		return nil, errors.New("仓库关联的存储对象不存在")
	}
	for key, value := range item.Variables {
		variables[key] = value
	}
	return variables, nil
}

// migrateRepositoryStorage normalizes repositories saved with inline
// credentials (legacy API callers, old recovery packs) into storage objects.
func (s server) migrateRepositoryStorage(ctx context.Context) error {
	if s.storages == nil {
		return nil
	}
	_, err := s.storages.MigrateRepositories(ctx, s.secrets)
	return err
}

// normalizeRepositoryStorage moves inline credentials just saved on a
// repository into a (possibly shared) storage object and returns the reloaded
// public repository.
func (s server) normalizeRepositoryStorage(ctx context.Context, item repositories.Repository) (repositories.Repository, error) {
	if s.storages == nil || item.StorageID != "" || !storage.Supported(item.Backend) {
		return item, nil
	}
	if err := s.migrateRepositoryStorage(ctx); err != nil {
		return item, err
	}
	return s.repos.Get(ctx, item.ID)
}

// exportStorages returns storage objects with plaintext secrets for the
// encrypted recovery pack, plus an ID→name map for repository references.
func (s server) exportStorages(ctx context.Context) ([]storageExport, map[string]string, error) {
	names := map[string]string{}
	if s.storages == nil {
		return nil, names, nil
	}
	items, err := s.storages.ListPrivate(ctx)
	if err != nil {
		return nil, nil, err
	}
	exported := []storageExport{}
	for _, item := range items {
		variables := map[string]string{}
		for key, value := range item.Variables {
			if storage.IsSecretField(item.Backend, key) && value != "" {
				decrypted, err := s.secrets.Decrypt(value)
				if err != nil {
					return nil, nil, errors.New("存储凭证解密失败")
				}
				value = decrypted
			}
			variables[key] = value
		}
		names[item.ID] = item.Name
		exported = append(exported, storageExport{Name: item.Name, Backend: item.Backend, Variables: variables, Description: item.Description})
	}
	return exported, names, nil
}

// restoreStorages upserts storage objects by name. In restore mode storages
// absent from the pack are deleted once no repository references them.
// Returns name→ID for repository linking.
func (s server) restoreStorages(ctx context.Context, items []storageExport, restoreMode bool) (map[string]string, int, int, error) {
	ids := map[string]string{}
	if s.storages == nil {
		return ids, 0, 0, nil
	}
	existing, err := s.storages.ListPrivate(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	byName := map[string]storage.Storage{}
	for _, item := range existing {
		byName[item.Name] = item
	}
	restored := 0
	for _, item := range items {
		params, code, message := s.storageParams(storageRequest{Name: item.Name, Backend: item.Backend, Variables: item.Variables, Description: item.Description}, nil)
		if code != "" {
			return nil, 0, 0, errors.New(item.Name + ": " + message)
		}
		if current, ok := byName[params.Name]; ok {
			if current.Backend != params.Backend && current.RepositoryCount > 0 {
				return nil, 0, 0, errors.New(item.Name + ": 存储对象类型冲突")
			}
			updated, err := s.storages.Update(ctx, current.ID, params)
			if err != nil {
				return nil, 0, 0, err
			}
			ids[updated.Name] = updated.ID
		} else {
			created, err := s.storages.Create(ctx, params)
			if err != nil {
				return nil, 0, 0, err
			}
			ids[created.Name] = created.ID
		}
		restored++
	}
	return ids, restored, 0, nil
}

// pruneStorages deletes storage objects absent from a restore-mode pack once
// no repository references them anymore.
func (s server) pruneStorages(ctx context.Context, keep map[string]string) (int, error) {
	if s.storages == nil {
		return 0, nil
	}
	items, err := s.storages.List(ctx)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, item := range items {
		if _, ok := keep[item.Name]; ok || item.RepositoryCount > 0 {
			continue
		}
		if err := s.storages.Delete(ctx, item.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}
