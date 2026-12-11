package store

import (
	"database/sql"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/util"
)

func (s *Store) CreateSource(in model.Source) (*model.Source, error) {
	now := time.Now().Unix()
	in.ID = util.Slug(in.ID)
	if in.ID == "" || in.ID == "app" {
		in.ID = util.Slug(in.Name)
	}
	if in.Name == "" {
		in.Name = in.ID
	}
	if in.DefaultTopic == "" {
		in.DefaultTopic = "app-" + in.ID
	}
	if len(in.DefaultTopic) > 64 {
		in.DefaultTopic = in.DefaultTopic[:64]
	}
	if !util.IsTopic(in.DefaultTopic) {
		return nil, errors.New("default topic must be 1-64 ASCII letters, digits, '-' or '_'")
	}
	if in.Token == "" {
		in.Token = util.RandomToken("src_", 24)
	}
	for i := 0; i < 5; i++ {
		_, err := s.db.Exec(`INSERT INTO sources(id, name, description, token, default_topic, enabled, created_at, last_seen_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, 0)`, in.ID, in.Name, in.Description, in.Token, in.DefaultTopic, 1, now)
		if err == nil {
			_ = s.EnsureTopic(in.DefaultTopic)
			return s.GetSource(in.ID)
		}
		if strings.Contains(err.Error(), "UNIQUE") {
			// Collision on id or token: make both unique and retry.
			in.ID = in.ID + "-" + util.RandomID(3)
			if len(in.ID) > 40 {
				in.ID = in.ID[:40]
			}
			if in.Token == "" || strings.Contains(err.Error(), "sources.token") {
				in.Token = util.RandomToken("src_", 24)
			}
			continue
		}
		return nil, err
	}
	return nil, errors.New("could not allocate a unique source id")
}

func (s *Store) ListSources() ([]model.Source, error) {
	rows, err := s.db.Query(`SELECT id, name, description, token, default_topic, enabled, created_at, last_seen_at,
		(SELECT COUNT(*) FROM messages m WHERE m.source=s.id) FROM sources s ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Source, 0)
	for rows.Next() {
		var src model.Source
		var enabled int
		if err := rows.Scan(&src.ID, &src.Name, &src.Description, &src.Token, &src.DefaultTopic, &enabled, &src.CreatedAt, &src.LastSeenAt, &src.MessageCount); err != nil {
			return nil, err
		}
		src.Enabled = enabled == 1
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) GetSource(id string) (*model.Source, error) {
	row := s.db.QueryRow(`SELECT id, name, description, token, default_topic, enabled, created_at, last_seen_at,
		(SELECT COUNT(*) FROM messages m WHERE m.source=s.id) FROM sources s WHERE s.id=?`, id)
	return scanSource(row)
}

func (s *Store) GetSourceByToken(token string) (*model.Source, error) {
	row := s.db.QueryRow(`SELECT id, name, description, token, default_topic, enabled, created_at, last_seen_at,
		(SELECT COUNT(*) FROM messages m WHERE m.source=s.id) FROM sources s WHERE s.token=? AND s.enabled=1`, token)
	return scanSource(row)
}

func (s *Store) SourceForTopic(topic string) (*model.Source, error) {
	row := s.db.QueryRow(`SELECT id, name, description, token, default_topic, enabled, created_at, last_seen_at,
		(SELECT COUNT(*) FROM messages m WHERE m.source=s.id) FROM sources s WHERE s.default_topic=? AND s.enabled=1 LIMIT 1`, topic)
	return scanSource(row)
}

type sourceScanner interface{ Scan(dest ...any) error }

func scanSource(row sourceScanner) (*model.Source, error) {
	var src model.Source
	var enabled int
	err := row.Scan(&src.ID, &src.Name, &src.Description, &src.Token, &src.DefaultTopic, &enabled, &src.CreatedAt, &src.LastSeenAt, &src.MessageCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	src.Enabled = enabled == 1
	return &src, nil
}

func (s *Store) UpdateSource(id, name, description, defaultTopic string, enabled *bool, rotateToken bool) (*model.Source, error) {
	current, err := s.GetSource(id)
	if err != nil {
		return nil, err
	}
	if name != "" {
		current.Name = name
	}
	if description != "" {
		current.Description = description
	}
	if defaultTopic != "" {
		if !util.IsTopic(defaultTopic) {
			return nil, errors.New("default topic must be 1-64 ASCII letters, digits, '-' or '_'")
		}
		current.DefaultTopic = defaultTopic
		_ = s.EnsureTopic(defaultTopic)
	}
	if enabled != nil {
		current.Enabled = *enabled
	}
	if rotateToken {
		current.Token = util.RandomToken("src_", 24)
	}
	_, err = s.db.Exec(`UPDATE sources SET name=?, description=?, token=?, default_topic=?, enabled=? WHERE id=?`,
		current.Name, current.Description, current.Token, current.DefaultTopic, boolInt(current.Enabled), id)
	if err != nil {
		return nil, err
	}
	return s.GetSource(id)
}

func (s *Store) DeleteSource(id string) error {
	_, err := s.db.Exec(`DELETE FROM sources WHERE id=?`, id)
	return err
}

func (s *Store) TouchSource(id string, at int64) {
	_, _ = s.db.Exec(`UPDATE sources SET last_seen_at=? WHERE id=?`, at, id)
}

func (s *Store) CreateRoute(in model.Route) (*model.Route, error) {
	now := time.Now().Unix()
	if in.ID == "" {
		in.ID = util.RandomToken("rt_", 10)
	}
	if in.Name == "" {
		in.Name = "route-" + in.ID
	}
	if in.MatchTopic == "" {
		in.MatchTopic = "*"
	}
	if in.TargetType != "webhook" && in.TargetType != "ntfy" {
		return nil, errors.New("target_type must be webhook or ntfy")
	}
	if !strings.HasPrefix(in.TargetURL, "http://") && !strings.HasPrefix(in.TargetURL, "https://") {
		return nil, errors.New("target_url must start with http:// or https://")
	}
	_, err := s.db.Exec(`INSERT INTO routes(id, name, enabled, match_topic, match_source, min_priority, target_type, target_url, secret, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.Name, boolInt(in.Enabled), in.MatchTopic, in.MatchSource, in.MinPriority, in.TargetType, in.TargetURL, in.Secret, now, now)
	if err != nil {
		return nil, err
	}
	return s.GetRoute(in.ID)
}

func (s *Store) ListRoutes() ([]model.Route, error) {
	rows, err := s.db.Query(`SELECT id, name, enabled, match_topic, match_source, min_priority, target_type, target_url, secret, created_at, updated_at FROM routes ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Route, 0)
	for rows.Next() {
		var r model.Route
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &enabled, &r.MatchTopic, &r.MatchSource, &r.MinPriority, &r.TargetType, &r.TargetURL, &r.Secret, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRoute(id string) (*model.Route, error) {
	row := s.db.QueryRow(`SELECT id, name, enabled, match_topic, match_source, min_priority, target_type, target_url, secret, created_at, updated_at FROM routes WHERE id=?`, id)
	var r model.Route
	var enabled int
	err := row.Scan(&r.ID, &r.Name, &enabled, &r.MatchTopic, &r.MatchSource, &r.MinPriority, &r.TargetType, &r.TargetURL, &r.Secret, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Enabled = enabled == 1
	return &r, nil
}

func (s *Store) UpdateRoute(in model.Route) (*model.Route, error) {
	current, err := s.GetRoute(in.ID)
	if err != nil {
		return nil, err
	}
	if in.Name != "" {
		current.Name = in.Name
	}
	if in.MatchTopic != "" {
		current.MatchTopic = in.MatchTopic
	}
	if in.TargetType != "" {
		if in.TargetType != "webhook" && in.TargetType != "ntfy" {
			return nil, errors.New("target_type must be webhook or ntfy")
		}
		current.TargetType = in.TargetType
	}
	if in.TargetURL != "" {
		if !strings.HasPrefix(in.TargetURL, "http://") && !strings.HasPrefix(in.TargetURL, "https://") {
			return nil, errors.New("target_url must start with http:// or https://")
		}
		current.TargetURL = in.TargetURL
	}
	if in.Secret != "" {
		current.Secret = in.Secret
	}
	current.MatchSource = in.MatchSource
	current.MinPriority = in.MinPriority
	current.Enabled = in.Enabled
	_, err = s.db.Exec(`UPDATE routes SET name=?, enabled=?, match_topic=?, match_source=?, min_priority=?, target_type=?, target_url=?, secret=?, updated_at=? WHERE id=?`,
		current.Name, boolInt(current.Enabled), current.MatchTopic, current.MatchSource, current.MinPriority, current.TargetType, current.TargetURL, current.Secret, time.Now().Unix(), current.ID)
	if err != nil {
		return nil, err
	}
	return s.GetRoute(current.ID)
}

func (s *Store) DeleteRoute(id string) error {
	_, err := s.db.Exec(`DELETE FROM routes WHERE id=?`, id)
	return err
}

func (s *Store) MatchingRoutes(m *model.AdminMessage) ([]model.Route, error) {
	routes, err := s.ListRoutes()
	if err != nil {
		return nil, err
	}
	out := make([]model.Route, 0)
	for _, r := range routes {
		if !r.Enabled || m.Priority < r.MinPriority {
			continue
		}
		if r.MatchSource != "" && r.MatchSource != m.Source {
			continue
		}
		if r.MatchTopic != "" && r.MatchTopic != "*" {
			if ok, _ := path.Match(r.MatchTopic, m.Topic); !ok {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) AddDeliveries(m *model.AdminMessage, routes []model.Route) error {
	now := time.Now().Unix()
	for _, r := range routes {
		if _, err := s.db.Exec(`INSERT INTO deliveries(message_id, route_id, status, attempts, next_attempt_at, created_at, updated_at)
			VALUES(?, ?, 'pending', 0, ?, ?, ?)`, m.ID, r.ID, now, now, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DueDeliveries(limit int) ([]model.Delivery, error) {
	if limit <= 0 {
		limit = 20
	}
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT d.id, d.message_id, d.route_id, COALESCE(r.name,''), m.topic, d.status,
		d.attempts, d.next_attempt_at, d.last_error, d.response_code, d.created_at, d.updated_at
		FROM deliveries d LEFT JOIN routes r ON r.id=d.route_id LEFT JOIN messages m ON m.id=d.message_id
		WHERE d.status='pending' AND d.next_attempt_at<=? ORDER BY d.next_attempt_at ASC LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Delivery, 0)
	for rows.Next() {
		var d model.Delivery
		if err := rows.Scan(&d.ID, &d.MessageID, &d.RouteID, &d.RouteName, &d.Topic, &d.Status, &d.Attempts, &d.NextAttempt, &d.LastError, &d.ResponseCode, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) MarkDelivery(id int64, status string, attempts int, nextAttempt int64, lastError string, code int) error {
	_, err := s.db.Exec(`UPDATE deliveries SET status=?, attempts=?, next_attempt_at=?, last_error=?, response_code=?, updated_at=? WHERE id=?`,
		status, attempts, nextAttempt, lastError, code, time.Now().Unix(), id)
	return err
}

func (s *Store) ListDeliveries(limit int) ([]model.Delivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT d.id, d.message_id, d.route_id, COALESCE(r.name,''), COALESCE(m.topic,''), d.status,
		d.attempts, d.next_attempt_at, d.last_error, d.response_code, d.created_at, d.updated_at
		FROM deliveries d LEFT JOIN routes r ON r.id=d.route_id LEFT JOIN messages m ON m.id=d.message_id
		ORDER BY d.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Delivery, 0)
	for rows.Next() {
		var d model.Delivery
		if err := rows.Scan(&d.ID, &d.MessageID, &d.RouteID, &d.RouteName, &d.Topic, &d.Status, &d.Attempts, &d.NextAttempt, &d.LastError, &d.ResponseCode, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) RetryDelivery(id int64) error {
	_, err := s.db.Exec(`UPDATE deliveries SET status='pending', attempts=0, next_attempt_at=?, last_error='', updated_at=? WHERE id=?`,
		time.Now().Unix(), time.Now().Unix(), id)
	return err
}
