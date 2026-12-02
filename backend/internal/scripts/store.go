package scripts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/urestic/urestic/backend/internal/ids"
)

var ErrNotFound = errors.New("script not found")

// LegacyID marks the single record that keeps pre-recipe generated files.
const LegacyID = "legacy"

type File struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

type Script struct {
	ID             string          `json:"id"`
	RepositoryID   string          `json:"-"`
	RepositoryName string          `json:"repositoryName"`
	Input          json.RawMessage `json:"input,omitempty"`
	Files          []File          `json:"files"`
	SavedAt        time.Time       `json:"savedAt"`
}

type Cipher interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

type Store struct {
	db     *sql.DB
	cipher Cipher
}

func NewStore(db *sql.DB, cipher Cipher) *Store {
	return &Store{db: db, cipher: cipher}
}

// List returns recipes newest first plus the legacy file group, if any.
func (s *Store) List(ctx context.Context) ([]Script, *Script, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.repository_id, COALESCE(r.name, ''), s.input_json, s.files_ciphertext, s.updated_at
		FROM saved_scripts s LEFT JOIN backup_repositories r ON r.id = s.repository_id ORDER BY s.updated_at DESC, s.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := []Script{}
	var legacy *Script
	for rows.Next() {
		var item Script
		var input sql.NullString
		var files, updated string
		if err := rows.Scan(&item.ID, &item.RepositoryID, &item.RepositoryName, &input, &files, &updated); err != nil {
			return nil, nil, err
		}
		if err := s.decode(&item, input, files, updated); err != nil {
			return nil, nil, err
		}
		if item.ID == LegacyID {
			legacy = &item
			continue
		}
		items = append(items, item)
	}
	return items, legacy, rows.Err()
}

func (s *Store) decode(item *Script, input sql.NullString, files, updated string) error {
	plain, err := s.cipher.Decrypt(files)
	if err != nil {
		return errors.New("script files decrypt failed")
	}
	if err := json.Unmarshal([]byte(plain), &item.Files); err != nil {
		return err
	}
	if input.Valid {
		item.Input = json.RawMessage(input.String)
	}
	item.SavedAt, err = time.Parse(time.RFC3339Nano, updated)
	return err
}

func (s *Store) Get(ctx context.Context, id string) (Script, error) {
	var item Script
	var input sql.NullString
	var files, updated string
	err := s.db.QueryRowContext(ctx, `SELECT s.id, s.repository_id, COALESCE(r.name, ''), s.input_json, s.files_ciphertext, s.updated_at
		FROM saved_scripts s LEFT JOIN backup_repositories r ON r.id = s.repository_id WHERE s.id = ?`, id).
		Scan(&item.ID, &item.RepositoryID, &item.RepositoryName, &input, &files, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Script{}, ErrNotFound
	}
	if err != nil {
		return Script{}, err
	}
	return item, s.decode(&item, input, files, updated)
}

// Save creates a record when id is empty, otherwise replaces an existing one.
// Files are encrypted because inline scripts embed repository credentials.
func (s *Store) Save(ctx context.Context, id, repositoryID string, input json.RawMessage, files []File) (Script, error) {
	return s.save(ctx, s.db, id, repositoryID, input, files, time.Now().UTC(), id == "")
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) save(ctx context.Context, db execer, id, repositoryID string, input json.RawMessage, files []File, at time.Time, create bool) (Script, error) {
	encoded, err := json.Marshal(files)
	if err != nil {
		return Script{}, err
	}
	sealed, err := s.cipher.Encrypt(string(encoded))
	if err != nil {
		return Script{}, err
	}
	var inputValue any
	if len(input) > 0 {
		inputValue = string(input)
	}
	now := at.Format(time.RFC3339Nano)
	if create {
		if id == "" {
			if id, err = ids.New(); err != nil {
				return Script{}, err
			}
		}
		_, err = db.ExecContext(ctx, `INSERT INTO saved_scripts (id, repository_id, input_json, files_ciphertext, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET repository_id = excluded.repository_id, input_json = excluded.input_json, files_ciphertext = excluded.files_ciphertext, updated_at = excluded.updated_at`,
			id, repositoryID, inputValue, sealed, now, now)
	} else {
		var result sql.Result
		result, err = db.ExecContext(ctx, `UPDATE saved_scripts SET repository_id = ?, input_json = ?, files_ciphertext = ?, updated_at = ? WHERE id = ?`, repositoryID, inputValue, sealed, now, id)
		if err == nil {
			if affected, _ := result.RowsAffected(); affected == 0 {
				return Script{}, ErrNotFound
			}
		}
	}
	if err != nil {
		return Script{}, err
	}
	return Script{ID: id, RepositoryID: repositoryID, Input: input, Files: files, SavedAt: at}, nil
}

// Insert adds a record only when its ID is unused, so repeated migrations are idempotent.
func (s *Store) Insert(ctx context.Context, item Script) (bool, error) {
	encoded, err := json.Marshal(item.Files)
	if err != nil {
		return false, err
	}
	sealed, err := s.cipher.Encrypt(string(encoded))
	if err != nil {
		return false, err
	}
	at := item.SavedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var inputValue any
	if len(item.Input) > 0 {
		inputValue = string(item.Input)
	}
	now := at.Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `INSERT INTO saved_scripts (id, repository_id, input_json, files_ciphertext, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		item.ID, item.RepositoryID, inputValue, sealed, now, now)
	if err != nil {
		return false, err
	}
	affected, _ := result.RowsAffected()
	return affected == 1, nil
}

// SaveLegacy replaces the legacy file group; an empty list removes it.
func (s *Store) SaveLegacy(ctx context.Context, files []File) error {
	if len(files) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM saved_scripts WHERE id = ?`, LegacyID)
		return err
	}
	_, err := s.save(ctx, s.db, LegacyID, "", nil, files, time.Now().UTC(), true)
	return err
}

func (s *Store) Delete(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM saved_scripts WHERE id = ? AND id <> ?`, id, LegacyID)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) Clear(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM saved_scripts`)
	return err
}

// Replace atomically swaps every saved script, used by recovery-pack import.
func (s *Store) Replace(ctx context.Context, items []Script) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM saved_scripts`); err != nil {
		return err
	}
	for _, item := range items {
		at := item.SavedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		if _, err := s.save(ctx, tx, item.ID, item.RepositoryID, item.Input, item.Files, at, true); err != nil {
			return err
		}
	}
	return tx.Commit()
}
