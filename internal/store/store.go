package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/util"
	_ "modernc.org/sqlite"
)

type Store struct {
	db        *sql.DB
	path      string
	dataDir   string
	mu        sync.RWMutex
	retention int64
	maxMsgs   int64
}

func Open(cfg config.Config) (*Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(cfg.DataDir, "chuanyan.db")
	dsn := "file:" + filepath.ToSlash(dbPath) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	s := &Store{db: db, path: dbPath, dataDir: cfg.DataDir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.initSettings(cfg); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Path() string { return s.path }

func (s *Store) DataDir() string { return s.dataDir }

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS topics (
			id TEXT PRIMARY KEY,
			description TEXT NOT NULL DEFAULT '',
			color TEXT NOT NULL DEFAULT '',
			retention_seconds INTEGER NOT NULL DEFAULT -1,
			max_messages INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			last_message_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			topic TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			priority INTEGER NOT NULL DEFAULT 3,
			tags TEXT NOT NULL DEFAULT '[]',
			click TEXT NOT NULL DEFAULT '',
			icon TEXT NOT NULL DEFAULT '',
			content_type TEXT NOT NULL DEFAULT 'text/plain',
			encoding TEXT NOT NULL DEFAULT '',
			actions TEXT NOT NULL DEFAULT '[]',
			attachment_name TEXT NOT NULL DEFAULT '',
			attachment_type TEXT NOT NULL DEFAULT '',
			attachment_size INTEGER NOT NULL DEFAULT 0,
			attachment_path TEXT NOT NULL DEFAULT '',
			attachment_url TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			source_kind TEXT NOT NULL DEFAULT '',
			sender_ip TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			sequence_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			deliver_at INTEGER NOT NULL,
			delivered_at INTEGER NOT NULL DEFAULT 0,
			expires_at INTEGER NOT NULL DEFAULT 0,
			pinned INTEGER NOT NULL DEFAULT 0,
			read_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS sources (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			token TEXT NOT NULL UNIQUE,
			default_topic TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS routes (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			match_topic TEXT NOT NULL DEFAULT '*',
			match_source TEXT NOT NULL DEFAULT '',
			min_priority INTEGER NOT NULL DEFAULT 0,
			target_type TEXT NOT NULL,
			target_url TEXT NOT NULL,
			secret TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS deliveries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			message_id TEXT NOT NULL,
			route_id TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			attempts INTEGER NOT NULL DEFAULT 0,
			next_attempt_at INTEGER NOT NULL,
			last_error TEXT NOT NULL DEFAULT '',
			response_code INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_topic_time ON messages(topic, deliver_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_time ON messages(deliver_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_expiry ON messages(expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_read ON messages(read_at)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_source ON messages(source)`,
		`CREATE INDEX IF NOT EXISTS idx_deliveries_due ON deliveries(status, next_attempt_at)`,
		`CREATE INDEX IF NOT EXISTS idx_deliveries_message ON deliveries(message_id)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
	}
	_, _ = s.db.Exec(`PRAGMA user_version = 1`)
	return nil
}

func (s *Store) initSettings(cfg config.Config) error {
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES(?, ?)`, "instance_name", cfg.InstanceName); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES(?, ?)`, "default_retention_seconds", strconv.FormatInt(int64(cfg.DefaultRetention/time.Second), 10)); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES(?, ?)`, "default_max_messages", "0"); err != nil {
		return err
	}
	token := strings.TrimSpace(cfg.AdminToken)
	var stored string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_token'`).Scan(&stored)
	if token == "" {
		token = stored
	}
	if token == "" {
		token = util.RandomToken("tk_", 32)
	}
	if stored != token {
		if _, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES('admin_token', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, token); err != nil {
			return err
		}
	}
	tokenFile := filepath.Join(s.dataDir, "token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	_ = s.reloadSettingsLocked()
	return nil
}

func (s *Store) reloadSettingsLocked() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ret, maxStr string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='default_retention_seconds'`).Scan(&ret); err != nil {
		return err
	}
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='default_max_messages'`).Scan(&maxStr); err != nil {
		return err
	}
	n, _ := strconv.ParseInt(ret, 10, 64)
	m, _ := strconv.ParseInt(maxStr, 10, 64)
	s.retention = n
	s.maxMsgs = m
	return nil
}

func (s *Store) Settings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var name, token string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key='instance_name'`).Scan(&name)
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_token'`).Scan(&token)
	return model.Settings{
		InstanceName:            name,
		DefaultRetentionSeconds: s.retention,
		DefaultMaxMessages:      s.maxMsgs,
		AdminToken:              token,
	}
}

func (s *Store) AdminToken() string {
	var token string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_token'`).Scan(&token)
	return token
}

func (s *Store) SetAdminToken(token string) error {
	if _, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES('admin_token', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, token); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dataDir, "token"), []byte(token+"\n"), 0o600)
}

func (s *Store) UpdateSettings(name string, retention, maxMessages int64) error {
	if name != "" {
		if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key='instance_name'`, name); err != nil {
			return err
		}
	}
	if retention >= 0 {
		if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key='default_retention_seconds'`, strconv.FormatInt(retention, 10)); err != nil {
			return err
		}
	}
	if maxMessages >= 0 {
		if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key='default_max_messages'`, strconv.FormatInt(maxMessages, 10)); err != nil {
			return err
		}
	}
	if err := s.reloadSettingsLocked(); err != nil {
		return err
	}
	return nil
}

func (s *Store) DefaultRetentionSeconds() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.retention
}

func (s *Store) DefaultMaxMessages() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.maxMsgs
}

func (s *Store) GetSetting(key, fallback string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v); err != nil {
		return fallback
	}
	return v
}

var ErrNotFound = errors.New("not found")

func (s *Store) EnsureTopic(id string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO topics(id, created_at, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(id) DO NOTHING`, id, now, now)
	return err
}

func (s *Store) GetTopic(id string) (*model.Topic, error) {
	row := s.db.QueryRow(`SELECT id, description, color, retention_seconds, max_messages, created_at, updated_at, last_message_at FROM topics WHERE id=?`, id)
	t := &model.Topic{}
	err := row.Scan(&t.ID, &t.Description, &t.Color, &t.RetentionSeconds, &t.MaxMessages, &t.CreatedAt, &t.UpdatedAt, &t.LastMessageAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) ListTopics() ([]model.Topic, error) {
	now := time.Now().Unix()
	rows, err := s.db.Query(`
		SELECT t.id, t.description, t.color, t.retention_seconds, t.max_messages, t.created_at, t.updated_at, t.last_message_at,
			COALESCE(SUM(CASE WHEN m.delivered_at>0 AND (m.expires_at=0 OR m.expires_at>?) THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN m.delivered_at>0 AND (m.expires_at=0 OR m.expires_at>?) AND m.read_at=0 THEN 1 ELSE 0 END),0)
		FROM topics t LEFT JOIN messages m ON m.topic=t.id
		GROUP BY t.id
		ORDER BY CASE WHEN t.last_message_at=0 THEN 1 ELSE 0 END, t.last_message_at DESC, t.id ASC`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Topic, 0)
	for rows.Next() {
		var t model.Topic
		if err := rows.Scan(&t.ID, &t.Description, &t.Color, &t.RetentionSeconds, &t.MaxMessages, &t.CreatedAt, &t.UpdatedAt, &t.LastMessageAt, &t.MessageCount, &t.UnreadCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) TopicNames() ([]string, error) {
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT DISTINCT topic FROM messages WHERE delivered_at>0 AND (expires_at=0 OR expires_at>?) ORDER BY topic`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTopic(id, description, color string, retention, maxMessages int64) (*model.Topic, error) {
	now := time.Now().Unix()
	if _, err := s.db.Exec(`INSERT INTO topics(id, description, color, retention_seconds, max_messages, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET description=excluded.description, color=excluded.color,
			retention_seconds=excluded.retention_seconds, max_messages=excluded.max_messages, updated_at=excluded.updated_at`,
		id, description, color, retention, maxMessages, now, now); err != nil {
		return nil, err
	}
	if err := s.ApplyTopicRetention(id, retention); err != nil {
		return nil, err
	}
	return s.GetTopic(id)
}

func (s *Store) ApplyTopicRetention(id string, retention int64) error {
	if retention < 0 {
		retention = s.DefaultRetentionSeconds()
	}
	var expiresExpr string
	if retention == 0 {
		expiresExpr = "0"
	} else {
		expiresExpr = fmt.Sprintf("deliver_at + %d", retention)
	}
	_, err := s.db.Exec(`UPDATE messages SET expires_at=`+expiresExpr+` WHERE topic=? AND pinned=0`, id)
	return err
}

func (s *Store) TouchTopic(id string, at int64) error {
	_, err := s.db.Exec(`UPDATE topics SET last_message_at=? WHERE id=? AND last_message_at<?`, at, id, at)
	return err
}

func (s *Store) DeleteTopic(id string) ([]DeletedMessage, error) {
	msgs, err := s.topicMessagesForDelete(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE topic=?`, id); err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM topics WHERE id=?`, id); err != nil {
		return nil, err
	}
	return msgs, nil
}

func (s *Store) topicMessagesForDelete(topic string) ([]DeletedMessage, error) {
	rows, err := s.db.Query(`SELECT id, topic, attachment_path FROM messages WHERE topic=?`, topic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DeletedMessage, 0)
	for rows.Next() {
		var d DeletedMessage
		if err := rows.Scan(&d.ID, &d.Topic, &d.AttachmentPath); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ClearTopic(topic string) ([]DeletedMessage, error) {
	msgs, err := s.topicMessagesForDelete(topic)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE topic=?`, topic); err != nil {
		return nil, err
	}
	_, _ = s.db.Exec(`UPDATE topics SET last_message_at=0 WHERE id=?`, topic)
	return msgs, nil
}

func (s *Store) PurgeExpired() ([]DeletedMessage, error) {
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT id, topic, attachment_path FROM messages WHERE pinned=0 AND expires_at>0 AND expires_at<=?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DeletedMessage, 0)
	for rows.Next() {
		var d DeletedMessage
		if err := rows.Scan(&d.ID, &d.Topic, &d.AttachmentPath); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE pinned=0 AND expires_at>0 AND expires_at<=?`, now); err != nil {
		return nil, err
	}
	return out, nil
}
