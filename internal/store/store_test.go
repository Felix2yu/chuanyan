package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigratesIdempotently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nested", "chuanyan.db")

	first, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("首次打开失败: %v", err)
	}
	assertSchema(t, first)
	version, err := first.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	if version != 3 {
		t.Fatalf("SchemaVersion = %d，期望 3", version)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	second, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("二次打开失败: %v", err)
	}
	defer second.Close()
	again, err := second.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("二次读取版本失败: %v", err)
	}
	if again != version {
		t.Fatalf("二次 SchemaVersion = %d，期望 %d", again, version)
	}
}

func TestOpenHandlesPathWithSpaces(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "data dir", "chuanyan.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("含空格路径打开失败: %v", err)
	}
	defer st.Close()
	assertSchema(t, st)
}

func assertSchema(t *testing.T, st *Store) {
	t.Helper()
	db := st.DB()

	var journal string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatalf("读取 journal_mode 失败: %v", err)
	}
	if journal != "wal" {
		t.Fatalf("journal_mode = %q，期望 wal", journal)
	}

	var foreignKeys int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("读取 foreign_keys 失败: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d，期望 1", foreignKeys)
	}

	tables := []string{
		"settings", "topics", "messages", "message_state", "attachments",
		"tokens", "sessions", "rules", "deliveries", "schema_migrations",
	}
	for _, table := range tables {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatalf("查询表 %s 失败: %v", table, err)
		}
		if count != 1 {
			t.Fatalf("缺少表 %s", table)
		}
	}

	indexes := []string{
		"idx_messages_topic_sequence", "idx_messages_topic_time",
		"idx_messages_expires_at", "idx_messages_event_seq",
		"idx_message_state_current", "idx_deliveries_status_next",
	}
	for _, index := range indexes {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&count); err != nil {
			t.Fatalf("查询索引 %s 失败: %v", index, err)
		}
		if count != 1 {
			t.Fatalf("缺少索引 %s", index)
		}
	}
}
