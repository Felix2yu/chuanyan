package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

type DeletedMessage struct {
	ID             string
	Topic          string
	AttachmentPath string
}

type ListFilter struct {
	View      string
	Topic     string
	Query     string
	Tag       string
	Priority  int
	Source    string
	Limit     int
	BeforeSeq int64
	Since     int64
	Until     int64
	Scheduled bool
}

type ListResult struct {
	Messages   []model.AdminMessage `json:"messages"`
	HasMore    bool                 `json:"has_more"`
	NextBefore int64                `json:"next_before"`
}

type Stats struct {
	Messages          int64 `json:"messages"`
	Unread            int64 `json:"unread"`
	Pinned            int64 `json:"pinned"`
	Scheduled         int64 `json:"scheduled"`
	Topics            int64 `json:"topics"`
	Sources           int64 `json:"sources"`
	Routes            int64 `json:"routes"`
	FailedDeliveries  int64 `json:"failed_deliveries"`
	PendingDeliveries int64 `json:"pending_deliveries"`
}

func (s *Store) InsertMessage(m *model.AdminMessage) error {
	tags, _ := json.Marshal(m.Tags)
	actions, _ := json.Marshal(m.Actions)
	deliveredAt := int64(0)
	if m.DeliverAt <= time.Now().Unix() {
		deliveredAt = m.CreatedAt
	}
	var att model.Attachment
	if m.Attachment != nil {
		att = *m.Attachment
	}
	res, err := s.db.Exec(`INSERT INTO messages(
		id, topic, title, body, priority, tags, click, icon, content_type, encoding, actions,
		attachment_name, attachment_type, attachment_size, attachment_path, attachment_url,
		source, source_kind, sender_ip, user_agent, sequence_id,
		created_at, deliver_at, delivered_at, expires_at, pinned, read_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.Topic, m.Title, m.Message.Message, m.Priority, string(tags), m.Click, m.Icon, defaultContentType(m.ContentType), m.Encoding, string(actions),
		att.Name, att.Type, att.Size, m.LocalPath, att.URL,
		m.Source, m.SourceKind, "", m.UserAgent, m.SequenceID,
		m.CreatedAt, m.DeliverAt, deliveredAt, m.Expires, boolInt(m.Pinned), m.ReadAt)
	if err != nil {
		return err
	}
	seq, _ := res.LastInsertId()
	m.Seq = seq
	m.Scheduled = deliveredAt == 0
	m.Read = m.ReadAt > 0
	return nil
}

func defaultContentType(ct string) string {
	if ct == "" {
		return "text/plain"
	}
	return ct
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) GetMessage(id string) (*model.AdminMessage, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE id=?`, id)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

func (s *Store) GetMessageBySequence(seq int64) (*model.AdminMessage, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE seq=?`, seq)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

const messageColumns = `seq, id, topic, title, body, priority, tags, click, icon, content_type, encoding, actions,
	attachment_name, attachment_type, attachment_size, attachment_path, attachment_url,
	source, source_kind, sender_ip, user_agent, sequence_id,
	created_at, deliver_at, delivered_at, expires_at, pinned, read_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMessage(row rowScanner) (*model.AdminMessage, error) {
	m := &model.AdminMessage{}
	var tags, actions, attName, attType, attURL, attPath, senderIP string
	var attSize, deliveredAt, readAt int64
	var pinned int
	err := row.Scan(&m.Seq, &m.ID, &m.Topic, &m.Title, &m.Message.Message, &m.Priority, &tags, &m.Click, &m.Icon,
		&m.ContentType, &m.Encoding, &actions, &attName, &attType, &attSize, &attPath, &attURL,
		&m.Source, &m.SourceKind, &senderIP, &m.UserAgent, &m.SequenceID,
		&m.CreatedAt, &m.DeliverAt, &deliveredAt, &m.Expires, &pinned, &readAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(tags), &m.Tags)
	_ = json.Unmarshal([]byte(actions), &m.Actions)
	m.Tags = model.NormalizeTags(m.Tags)
	if attName != "" || attURL != "" || attPath != "" {
		m.Attachment = &model.Attachment{Name: attName, Type: attType, Size: attSize, URL: attURL}
		if m.Expires > 0 {
			m.Attachment.Expires = m.Expires
		}
	}
	m.Event = model.EventMessage
	m.Time = m.DeliverAt
	m.Pinned = pinned == 1
	m.ReadAt = readAt
	m.Read = readAt > 0
	m.Scheduled = deliveredAt == 0
	m.LocalPath = attPath
	m.SenderIP = senderIP
	return m, nil
}

func (s *Store) ListMessages(f ListFilter) (*ListResult, error) {
	now := time.Now().Unix()
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	where := []string{}
	args := []any{}
	switch f.View {
	case "scheduled":
		where = append(where, "delivered_at=0")
	case "unread":
		where = append(where, "delivered_at>0", "read_at=0")
	case "pinned":
		where = append(where, "pinned=1")
	case "bridge":
		where = append(where, "source<>''")
	default:
		if !f.Scheduled {
			where = append(where, "delivered_at>0")
		}
	}
	if f.Scheduled {
		where = append(where, "delivered_at=0")
	}
	if f.Topic != "" {
		where = append(where, "topic=?")
		args = append(args, f.Topic)
	}
	if f.Source != "" {
		where = append(where, "source=?")
		args = append(args, f.Source)
	}
	if f.Query != "" {
		like := "%" + f.Query + "%"
		where = append(where, "(title LIKE ? OR body LIKE ? OR topic LIKE ? OR source LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if f.Tag != "" {
		where = append(where, "tags LIKE ?")
		args = append(args, "%\""+strings.ReplaceAll(f.Tag, "\"", "")+"\"%")
	}
	if f.Priority > 0 {
		where = append(where, "priority=?")
		args = append(args, f.Priority)
	}
	if f.BeforeSeq > 0 {
		where = append(where, "seq<?")
		args = append(args, f.BeforeSeq)
	}
	if f.Since > 0 {
		where = append(where, "deliver_at>=?")
		args = append(args, f.Since)
	}
	if f.Until > 0 {
		where = append(where, "deliver_at<=?")
		args = append(args, f.Until)
	}
	// Expired rows are invisible even before the sweeper removes them.
	where = append(where, "(expires_at=0 OR expires_at>?)")
	args = append(args, now)
	order := "seq DESC"
	if f.View == "scheduled" {
		order = "deliver_at ASC, seq ASC"
	}
	args = append(args, f.Limit+1)
	q := `SELECT ` + messageColumns + ` FROM messages`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY " + order + " LIMIT ?"
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.AdminMessage, 0, f.Limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	res := &ListResult{Messages: out}
	if len(out) > f.Limit {
		res.Messages = out[:f.Limit]
		res.HasMore = true
	}
	if res.HasMore && len(res.Messages) > 0 {
		res.NextBefore = res.Messages[len(res.Messages)-1].Seq
	}
	return res, nil
}

func (s *Store) Search(q string, limit int) (*ListResult, error) {
	return s.ListMessages(ListFilter{View: "all", Query: q, Limit: limit})
}

func (s *Store) SetRead(id string, read bool) (*model.AdminMessage, error) {
	readAt := int64(0)
	if read {
		readAt = time.Now().Unix()
	}
	res, err := s.db.Exec(`UPDATE messages SET read_at=? WHERE id=?`, readAt, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetMessage(id)
}

func (s *Store) MarkAllRead(topic string) (int64, error) {
	var res sql.Result
	var err error
	if topic == "" {
		res, err = s.db.Exec(`UPDATE messages SET read_at=? WHERE read_at=0 AND delivered_at>0`, time.Now().Unix())
	} else {
		res, err = s.db.Exec(`UPDATE messages SET read_at=? WHERE read_at=0 AND delivered_at>0 AND topic=?`, time.Now().Unix(), topic)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) SetPinned(id string, pinned bool) (*model.AdminMessage, error) {
	m, err := s.GetMessage(id)
	if err != nil {
		return nil, err
	}
	expires := int64(0)
	if !pinned {
		ret := s.retentionForTopic(m.Topic)
		if ret > 0 {
			expires = m.DeliverAt + ret
		}
	}
	if _, err := s.db.Exec(`UPDATE messages SET pinned=?, expires_at=? WHERE id=?`, boolInt(pinned), expires, id); err != nil {
		return nil, err
	}
	return s.GetMessage(id)
}

func (s *Store) retentionForTopic(topic string) int64 {
	t, err := s.GetTopic(topic)
	if err != nil || t.RetentionSeconds < 0 {
		return s.DefaultRetentionSeconds()
	}
	return t.RetentionSeconds
}

func (s *Store) DeleteMessage(id string) (*model.AdminMessage, error) {
	m, err := s.GetMessage(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE id=?`, id); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) DeleteMessages(ids []string) ([]DeletedMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 500 {
		ids = ids[:500]
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT id, topic, attachment_path FROM messages WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	var out []DeletedMessage
	for rows.Next() {
		var d DeletedMessage
		if err := rows.Scan(&d.ID, &d.Topic, &d.AttachmentPath); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	if _, err := s.db.Exec(`DELETE FROM messages WHERE id IN (`+strings.Join(ph, ",")+`)`, args...); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) DueScheduled(now int64, limit int) ([]model.AdminMessage, error) {
	rows, err := s.db.Query(`SELECT `+messageColumns+` FROM messages
		WHERE delivered_at=0 AND deliver_at<=? AND (expires_at=0 OR expires_at>?)
		ORDER BY deliver_at ASC LIMIT ?`, now, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.AdminMessage, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) MarkDelivered(id string, at int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE messages SET delivered_at=? WHERE id=? AND delivered_at=0`, at, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) PruneTopicLimits() ([]DeletedMessage, error) {
	rows, err := s.db.Query(`SELECT id, max_messages FROM topics WHERE max_messages>0`)
	if err != nil {
		return nil, err
	}
	type lim struct {
		id  string
		max int64
	}
	var limits []lim
	for rows.Next() {
		var l lim
		if err := rows.Scan(&l.id, &l.max); err != nil {
			rows.Close()
			return nil, err
		}
		limits = append(limits, l)
	}
	rows.Close()
	var deleted []DeletedMessage
	for _, l := range limits {
		var count int64
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE topic=? AND delivered_at>0 AND (expires_at=0 OR expires_at>?)`, l.id, time.Now().Unix()).Scan(&count); err != nil {
			return deleted, err
		}
		excess := count - l.max
		if excess <= 0 {
			continue
		}
		rows, err := s.db.Query(`SELECT id, topic, attachment_path FROM messages
			WHERE topic=? AND delivered_at>0 AND pinned=0 AND (expires_at=0 OR expires_at>?)
			ORDER BY seq ASC LIMIT ?`, l.id, time.Now().Unix(), excess)
		if err != nil {
			return deleted, err
		}
		var ids []string
		for rows.Next() {
			var d DeletedMessage
			if err := rows.Scan(&d.ID, &d.Topic, &d.AttachmentPath); err != nil {
				rows.Close()
				return deleted, err
			}
			deleted = append(deleted, d)
			ids = append(ids, d.ID)
		}
		rows.Close()
		for _, id := range ids {
			if _, err := s.db.Exec(`DELETE FROM messages WHERE id=? AND pinned=0`, id); err != nil {
				return deleted, err
			}
		}
	}
	return deleted, nil
}

func (s *Store) Stats() (Stats, error) {
	now := time.Now().Unix()
	st := Stats{}
	err := s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN delivered_at>0 AND (expires_at=0 OR expires_at>?) THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN delivered_at>0 AND read_at=0 AND (expires_at=0 OR expires_at>?) THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN delivered_at>0 AND pinned=1 AND (expires_at=0 OR expires_at>?) THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN delivered_at=0 THEN 1 ELSE 0 END),0)
		FROM messages`, now, now, now).Scan(&st.Messages, &st.Unread, &st.Pinned, &st.Scheduled)
	if err != nil {
		return st, err
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM topics`).Scan(&st.Topics)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sources`).Scan(&st.Sources)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM routes`).Scan(&st.Routes)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE status='failed'`).Scan(&st.FailedDeliveries)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE status='pending'`).Scan(&st.PendingDeliveries)
	return st, nil
}

func (s *Store) CountTopicMessages(topic string) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE topic=?`, topic).Scan(&n)
	return n, err
}

func (s *Store) MessageIDExists(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE id=?`, id).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) ResolveSinceID(id string) (int64, error) {
	var seq int64
	err := s.db.QueryRow(`SELECT seq FROM messages WHERE id=?`, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return seq, err
}

func (s *Store) LatestSeq(topic string) (int64, error) {
	var seq sql.NullInt64
	var err error
	if topic == "" {
		err = s.db.QueryRow(`SELECT MAX(seq) FROM messages`).Scan(&seq)
	} else {
		err = s.db.QueryRow(`SELECT MAX(seq) FROM messages WHERE topic=?`, topic).Scan(&seq)
	}
	if err != nil {
		return 0, err
	}
	if !seq.Valid {
		return 0, nil
	}
	return seq.Int64, nil
}

func (s *Store) MessagesForTopicSince(topic string, afterSeq int64, limit int) ([]model.AdminMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT `+messageColumns+` FROM messages
		WHERE topic=? AND seq>? AND delivered_at>0 AND (expires_at=0 OR expires_at>?)
		ORDER BY seq ASC LIMIT ?`, topic, afterSeq, time.Now().Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.AdminMessage, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) String() string {
	return fmt.Sprintf("store(%s)", s.path)
}
