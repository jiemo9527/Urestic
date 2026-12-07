// Package storage holds reusable cloud storage credentials ("storage
// objects"). A repository references one storage object for its account-level
// settings (endpoint, account, access keys) and keeps only bucket/prefix
// itself, so several repositories — or several Cloudflare accounts of the same
// backend — no longer repeat credentials.
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/urestic/urestic/backend/internal/ids"
)

var (
	ErrDuplicateName = errors.New("storage name already exists")
	ErrNotFound      = errors.New("storage not found")
	ErrInUse         = errors.New("storage is referenced by repositories")
)

// Backend field layout. Account fields live on the storage object; repository
// fields stay on each repository.
var (
	accountFields = map[string][]string{
		"r2":     {"r2_account_id", "r2_s3_api", "r2_access_key_id", "r2_secret_access_key"},
		"s3":     {"s3_endpoint", "s3_region", "s3_access_key_id", "s3_secret_access_key"},
		"b2":     {"b2_account_id", "b2_account_key"},
		"rclone": {"rclone_remote"},
	}
	repositoryFields = map[string][]string{
		"r2":     {"r2_bucket", "r2_prefix"},
		"s3":     {"s3_bucket", "s3_prefix"},
		"b2":     {"b2_bucket", "b2_prefix"},
		"rclone": {"rclone_path"},
	}
	secretFields = map[string][]string{
		"r2": {"r2_secret_access_key"},
		"s3": {"s3_secret_access_key"},
		"b2": {"b2_account_key"},
	}
)

// Supported reports whether a backend supports storage objects. rclone stores
// only its remote name here; credentials remain in rclone.conf.
func Supported(backend string) bool { _, ok := accountFields[backend]; return ok }

func AccountFields(backend string) []string { return append([]string{}, accountFields[backend]...) }
func RepositoryFields(backend string) []string {
	return append([]string{}, repositoryFields[backend]...)
}
func SecretFields(backend string) []string { return append([]string{}, secretFields[backend]...) }

func IsAccountField(backend, key string) bool    { return contains(accountFields[backend], key) }
func IsRepositoryField(backend, key string) bool { return contains(repositoryFields[backend], key) }
func IsSecretField(backend, key string) bool     { return contains(secretFields[backend], key) }

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

type Storage struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Backend         string            `json:"backend"`
	Variables       map[string]string `json:"variables"`
	SecretFields    []string          `json:"secretFields"`
	Description     string            `json:"description"`
	RepositoryCount int               `json:"repositoryCount"`
	CreatedAt       time.Time         `json:"createdAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// Params carries already-encrypted secret values.
type Params struct {
	Name        string
	Backend     string
	Variables   map[string]string
	Description string
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const columns = `s.id, s.name, s.backend, s.variables_json, s.secret_fields_json, s.description, s.created_at, s.updated_at,
	(SELECT COUNT(1) FROM backup_repositories r WHERE r.storage_id = s.id)`

func (s *Store) List(ctx context.Context) ([]Storage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM storage_profiles s ORDER BY s.backend, s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Storage{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item.Public())
	}
	return items, rows.Err()
}

// ListPrivate returns storages with ciphertext secrets (for export/migration).
func (s *Store) ListPrivate(ctx context.Context) ([]Storage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM storage_profiles s ORDER BY s.backend, s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Storage{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) GetPrivate(ctx context.Context, id string) (Storage, error) {
	item, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM storage_profiles s WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Storage{}, ErrNotFound
	}
	return item, err
}

func (s *Store) Get(ctx context.Context, id string) (Storage, error) {
	item, err := s.GetPrivate(ctx, id)
	if err != nil {
		return Storage{}, err
	}
	return item.Public(), nil
}

func (s *Store) Create(ctx context.Context, params Params) (Storage, error) {
	id, err := insert(ctx, s.db, params)
	if err != nil {
		return Storage{}, err
	}
	return s.Get(ctx, id)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func insert(ctx context.Context, db execer, params Params) (string, error) {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM storage_profiles WHERE name = ?`, params.Name).Scan(&count); err != nil {
		return "", err
	}
	if count > 0 {
		return "", ErrDuplicateName
	}
	id, err := ids.New()
	if err != nil {
		return "", err
	}
	variablesJSON, secretJSON, err := encode(params)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, `INSERT INTO storage_profiles (id, name, backend, variables_json, secret_fields_json, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, params.Name, params.Backend, variablesJSON, secretJSON, params.Description, now, now)
	return id, err
}

func (s *Store) Update(ctx context.Context, id string, params Params) (Storage, error) {
	existing, err := s.GetPrivate(ctx, id)
	if err != nil {
		return Storage{}, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM storage_profiles WHERE name = ? AND id <> ?`, params.Name, id).Scan(&count); err != nil {
		return Storage{}, err
	}
	if count > 0 {
		return Storage{}, ErrDuplicateName
	}
	// Repositories only hold fields valid for their backend; switching the
	// backend of a referenced storage would silently break them.
	if existing.Backend != params.Backend && existing.RepositoryCount > 0 {
		return Storage{}, ErrInUse
	}
	variablesJSON, secretJSON, err := encode(params)
	if err != nil {
		return Storage{}, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE storage_profiles SET name = ?, backend = ?, variables_json = ?, secret_fields_json = ?, description = ?, updated_at = ? WHERE id = ?`,
		params.Name, params.Backend, variablesJSON, secretJSON, params.Description, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return Storage{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Delete(ctx context.Context, id string) error {
	item, err := s.GetPrivate(ctx, id)
	if err != nil {
		return err
	}
	if item.RepositoryCount > 0 {
		return ErrInUse
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM storage_profiles WHERE id = ?`, id)
	return err
}

// Public masks secret values; the API never returns them.
func (item Storage) Public() Storage {
	public := item
	public.Variables = map[string]string{}
	for key, value := range item.Variables {
		if IsSecretField(item.Backend, key) && value != "" {
			value = "********"
		}
		public.Variables[key] = value
	}
	return public
}

func encode(params Params) (string, string, error) {
	variables := map[string]string{}
	for key, value := range params.Variables {
		if IsAccountField(params.Backend, key) && value != "" {
			variables[key] = value
		}
	}
	variablesJSON, err := json.Marshal(variables)
	if err != nil {
		return "", "", err
	}
	secretJSON, err := json.Marshal(SecretFields(params.Backend))
	if err != nil {
		return "", "", err
	}
	return string(variablesJSON), string(secretJSON), nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scan(row scanner) (Storage, error) {
	var item Storage
	var variablesJSON, secretJSON, createdAt, updatedAt string
	if err := row.Scan(&item.ID, &item.Name, &item.Backend, &variablesJSON, &secretJSON, &item.Description, &createdAt, &updatedAt, &item.RepositoryCount); err != nil {
		return Storage{}, err
	}
	if err := json.Unmarshal([]byte(variablesJSON), &item.Variables); err != nil {
		return Storage{}, err
	}
	if err := json.Unmarshal([]byte(secretJSON), &item.SecretFields); err != nil {
		return Storage{}, err
	}
	if item.Variables == nil {
		item.Variables = map[string]string{}
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return item, nil
}
