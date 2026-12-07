package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Cipher is the subset of secrets.Manager the migration needs.
type Cipher interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

// MigrationResult summarizes one run of MigrateRepositories.
type MigrationResult struct {
	Repositories int
	Created      int
	Reused       int
}

type legacyRepository struct {
	id, name, backend string
	variables         map[string]string
	secretFields      []string
}

// MigrateRepositories moves account credentials out of repositories that do
// not reference a storage object yet. Repositories whose plaintext account
// fields match share one storage object; existing storage objects with the
// same credentials are reused. Everything runs in one transaction: either all
// repositories are migrated or none are.
//
// Fields that do not belong to the repository's backend (e.g. stale r2_* keys
// on a B2 repository) are left untouched in the repository: they were never
// used for that backend and dropping them is not this migration's job.
func (s *Store) MigrateRepositories(ctx context.Context, cipher Cipher) (MigrationResult, error) {
	return migrateRepositories(ctx, s.db, cipher)
}

func migrateRepositories(ctx context.Context, db *sql.DB, cipher Cipher) (MigrationResult, error) {
	result := MigrationResult{}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT id, name, backend, variables_json, secret_fields_json FROM backup_repositories WHERE storage_id = '' ORDER BY created_at`)
	if err != nil {
		return result, err
	}
	pending := []legacyRepository{}
	for rows.Next() {
		var item legacyRepository
		var variablesJSON, secretJSON string
		if err := rows.Scan(&item.id, &item.name, &item.backend, &variablesJSON, &secretJSON); err != nil {
			rows.Close()
			return result, err
		}
		if err := json.Unmarshal([]byte(variablesJSON), &item.variables); err != nil {
			rows.Close()
			return result, fmt.Errorf("repository %s: %w", item.name, err)
		}
		json.Unmarshal([]byte(secretJSON), &item.secretFields)
		if item.variables == nil {
			item.variables = map[string]string{}
		}
		if Supported(item.backend) {
			pending = append(pending, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(pending) == 0 {
		return result, nil
	}

	// Fingerprint existing storage objects by plaintext account fields.
	known := map[string]string{}
	usedNames := map[string]bool{}
	existing, err := tx.QueryContext(ctx, `SELECT id, name, backend, variables_json FROM storage_profiles`)
	if err != nil {
		return result, err
	}
	for existing.Next() {
		var id, name, backend, variablesJSON string
		if err := existing.Scan(&id, &name, &backend, &variablesJSON); err != nil {
			existing.Close()
			return result, err
		}
		usedNames[name] = true
		variables := map[string]string{}
		json.Unmarshal([]byte(variablesJSON), &variables)
		plain, err := decryptAccount(backend, variables, cipher)
		if err != nil {
			existing.Close()
			return result, fmt.Errorf("storage %s: %w", name, err)
		}
		known[fingerprint(backend, plain)] = id
	}
	existing.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, item := range pending {
		secretSet := map[string]bool{}
		for _, field := range item.secretFields {
			secretSet[field] = true
		}
		plain := map[string]string{}
		for _, field := range AccountFields(item.backend) {
			value := item.variables[field]
			if value == "" {
				continue
			}
			if secretSet[field] || IsSecretField(item.backend, field) {
				decrypted, err := cipher.Decrypt(value)
				if err != nil {
					return result, fmt.Errorf("repository %s: decrypt %s: %w", item.name, field, err)
				}
				value = decrypted
			}
			plain[field] = value
		}
		if len(plain) == 0 {
			// No account credentials to move (e.g. local test repositories).
			continue
		}
		key := fingerprint(item.backend, plain)
		storageID, ok := known[key]
		if ok {
			result.Reused++
		} else {
			stored := map[string]string{}
			for field, value := range plain {
				if IsSecretField(item.backend, field) {
					encrypted, err := cipher.Encrypt(value)
					if err != nil {
						return result, err
					}
					value = encrypted
				}
				stored[field] = value
			}
			name := uniqueName(defaultName(item.backend, plain), usedNames)
			usedNames[name] = true
			storageID, err = insert(ctx, tx, Params{Name: name, Backend: item.backend, Variables: stored, Description: "自动迁移自已有仓库"})
			if err != nil {
				return result, err
			}
			known[key] = storageID
			result.Created++
		}
		// Keep repository-level fields plus anything foreign to the backend;
		// drop the account fields now owned by the storage object.
		remaining := map[string]string{}
		for field, value := range item.variables {
			if IsAccountField(item.backend, field) {
				continue
			}
			remaining[field] = value
		}
		remainingJSON, _ := json.Marshal(remaining)
		secretJSON, _ := json.Marshal([]string{})
		if _, err := tx.ExecContext(ctx, `UPDATE backup_repositories SET storage_id = ?, variables_json = ?, secret_fields_json = ?, updated_at = ? WHERE id = ? AND storage_id = ''`,
			storageID, string(remainingJSON), string(secretJSON), now, item.id); err != nil {
			return result, err
		}
		result.Repositories++
	}
	return result, tx.Commit()
}

func decryptAccount(backend string, variables map[string]string, cipher Cipher) (map[string]string, error) {
	plain := map[string]string{}
	for _, field := range AccountFields(backend) {
		value := variables[field]
		if value == "" {
			continue
		}
		if IsSecretField(backend, field) {
			decrypted, err := cipher.Decrypt(value)
			if err != nil {
				return nil, err
			}
			value = decrypted
		}
		plain[field] = value
	}
	return plain, nil
}

func fingerprint(backend string, plain map[string]string) string {
	keys := make([]string, 0, len(plain))
	for key := range plain {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := []string{backend}
	for _, key := range keys {
		parts = append(parts, key+"="+strings.TrimSpace(plain[key]))
	}
	return strings.Join(parts, "\x00")
}

// defaultName labels a migrated storage without revealing secrets: backend
// plus the non-secret account identifier when there is one.
func defaultName(backend string, plain map[string]string) string {
	label := map[string]string{"r2": "Cloudflare R2", "s3": "S3", "b2": "Backblaze B2", "rclone": "rclone"}[backend]
	hint := ""
	switch backend {
	case "r2":
		hint = plain["r2_account_id"]
		if hint == "" {
			hint = plain["r2_access_key_id"]
		}
	case "s3":
		hint = plain["s3_endpoint"]
	case "b2":
		hint = plain["b2_account_id"]
	case "rclone":
		hint = plain["rclone_remote"]
	}
	hint = strings.TrimSpace(hint)
	if len(hint) > 8 {
		hint = hint[:8]
	}
	if hint == "" {
		return label
	}
	return label + " " + hint
}

func uniqueName(name string, used map[string]bool) string {
	if !used[name] {
		return name
	}
	for index := 2; ; index++ {
		candidate := fmt.Sprintf("%s (%d)", name, index)
		if !used[candidate] {
			return candidate
		}
	}
}
