package store

import (
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// StreamMessages replays messages for ntfy JSON/SSE clients. Results are
// ascending by delivery time so consumers can persist the last seen ID.
func (s *Store) StreamMessages(topics []string, sinceSeq, sinceTime int64, scheduled bool, limit int) ([]model.AdminMessage, bool, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	if len(topics) == 0 {
		return nil, false, nil
	}
	ph := make([]string, len(topics))
	args := make([]any, len(topics))
	for i, t := range topics {
		ph[i] = "?"
		args[i] = t
	}
	where := []string{"topic IN (" + strings.Join(ph, ",") + ")"}
	if scheduled {
		where = append(where, "delivered_at=0")
	} else {
		where = append(where, "delivered_at>0")
	}
	if sinceSeq > 0 {
		where = append(where, "seq>?")
		args = append(args, sinceSeq)
	}
	if sinceTime > 0 {
		where = append(where, "deliver_at>=?")
		args = append(args, sinceTime)
	}
	where = append(where, "(expires_at=0 OR expires_at>?)")
	args = append(args, time.Now().Unix())
	args = append(args, limit+1)
	rows, err := s.db.Query(`SELECT `+messageColumns+` FROM messages WHERE `+strings.Join(where, " AND ")+`
		ORDER BY deliver_at ASC, seq ASC LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]model.AdminMessage, 0, limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := false
	if len(out) > limit {
		out = out[:limit]
		truncated = true
	}
	return out, truncated, nil
}

func (s *Store) LatestMessages(topics []string, scheduled bool, limit int) ([]model.AdminMessage, error) {
	msgs, _, err := s.StreamMessages(topics, 0, time.Now().Unix()-86400, scheduled, limit)
	if err != nil {
		return nil, err
	}
	// Return the last message for each topic, preserving time order.
	last := make(map[string]model.AdminMessage)
	for _, m := range msgs {
		last[m.Topic] = m
	}
	out := make([]model.AdminMessage, 0, len(last))
	for _, m := range last {
		out = append(out, m)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Time < out[i].Time {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}
