package applog

import (
	"context"
	"database/sql"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	retention        = 90 * 24 * time.Hour
	maxEvents        = 10000
	maxLoginFailures = 1000
)

type Entry struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Category string    `json:"category"`
	Action   string    `json:"action"`
	Status   string    `json:"status"`
	IP       string    `json:"ip"`
	Message  string    `json:"message"`
}

type Page struct {
	Items        []Entry `json:"items"`
	NextBeforeID int64   `json:"nextBeforeId,omitempty"`
}

type Filter struct {
	Query, Category, Status string
	BeforeID                int64
	Limit                   int
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// Record stores an event that did not originate from a web request.
func (s *Store) Record(category, action, status string, fields ...string) {
	s.RecordFrom("", category, action, status, fields...)
}

// RecordFrom takes caller-selected metadata only: never pass bodies, URLs, headers,
// credentials, or raw errors. ip is the request's resolved client address.
// An audit write failure must not turn a completed mutation into a failed API
// response that could invite a destructive retry.
func (s *Store) RecordFrom(ip, category, action, status string, fields ...string) {
	ip = safeField(ip)
	var parts []string
	for i := 0; i+1 < len(fields); i += 2 {
		parts = append(parts, fields[i]+"="+strconv.Quote(safeField(fields[i+1])))
	}
	message := strings.Join(parts, " ")
	log.Printf("audit category=%s action=%s status=%s ip=%q %s", category, action, status, ip, message)
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		log.Print("audit persistence failed: begin transaction")
		return
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_events (created_at, category, action, status, ip, message) VALUES (?, ?, ?, ?, ?, ?)`, now.UnixMilli(), category, action, status, ip, message); err != nil {
		log.Print("audit persistence failed: insert")
		return
	}
	if err := trim(ctx, tx, now); err != nil {
		log.Print("audit persistence failed: retention cleanup")
		return
	}
	if err := tx.Commit(); err != nil {
		log.Print("audit persistence failed: commit")
	}
}

func (s *Store) Maintain(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		cleanupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := trim(cleanupCtx, s.db, time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Print("audit persistence failed: scheduled retention cleanup")
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type auditExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func trim(ctx context.Context, db auditExecutor, now time.Time) error {
	// Public login attempts have a separate cap and cannot displace admin history.
	_, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE created_at < ?
		OR (action = 'login' AND status = 'failed' AND id <= COALESCE((
			SELECT id FROM audit_events WHERE action = 'login' AND status = 'failed' ORDER BY id DESC LIMIT 1 OFFSET ?), 0))
		OR (NOT (action = 'login' AND status = 'failed') AND id <= COALESCE((
			SELECT id FROM audit_events WHERE NOT (action = 'login' AND status = 'failed') ORDER BY id DESC LIMIT 1 OFFSET ?), 0))`,
		now.Add(-retention).UnixMilli(), maxLoginFailures, maxEvents-maxLoginFailures)
	return err
}

func (s *Store) List(ctx context.Context, filter Filter) (Page, error) {
	page := Page{Items: []Entry{}}
	query := `SELECT id, created_at, category, action, status, ip, message FROM audit_events WHERE created_at >= ?`
	args := []any{time.Now().UTC().Add(-retention).UnixMilli()}
	if filter.Category != "" {
		query += ` AND category = ?`
		args = append(args, filter.Category)
	}
	if filter.Status != "" {
		query += ` AND status = ?`
		args = append(args, filter.Status)
	}
	if filter.BeforeID > 0 {
		query += ` AND id < ?`
		args = append(args, filter.BeforeID)
	}
	if keyword := strings.TrimSpace(filter.Query); keyword != "" {
		query += ` AND instr(lower(category || ' ' || action || ' ' || status || ' ' || ip || ' ' || message), lower(?)) > 0`
		args = append(args, keyword)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY id DESC LIMIT ?`, append(args, filter.Limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Entry
		var createdAt int64
		if err := rows.Scan(&item.ID, &createdAt, &item.Category, &item.Action, &item.Status, &item.IP, &item.Message); err != nil {
			return page, err
		}
		if len(page.Items) == filter.Limit {
			page.NextBeforeID = page.Items[len(page.Items)-1].ID
			break
		}
		item.Time = time.UnixMilli(createdAt).UTC()
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func safeField(value string) string {
	value = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, value))
	chars := []rune(value)
	if len(chars) > 200 {
		return string(chars[:200]) + "…"
	}
	return value
}
