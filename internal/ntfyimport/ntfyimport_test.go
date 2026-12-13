package ntfyimport

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sourceSchema 是 ntfy cache.db 中迁移涉及的最小 schema 副本。
const sourceSchema = `
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mid TEXT NOT NULL,
    sequence_id TEXT NOT NULL DEFAULT '',
    time INT NOT NULL,
    event TEXT NOT NULL DEFAULT 'message',
    expires INT NOT NULL DEFAULT 0,
    topic TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    priority INT NOT NULL DEFAULT 3,
    tags TEXT NOT NULL DEFAULT '',
    click TEXT NOT NULL DEFAULT '',
    icon TEXT NOT NULL DEFAULT '',
    actions TEXT NOT NULL DEFAULT '',
    attachment_name TEXT NOT NULL DEFAULT '',
    attachment_type TEXT NOT NULL DEFAULT '',
    attachment_size INT NOT NULL DEFAULT 0,
    attachment_expires INT NOT NULL DEFAULT 0,
    attachment_url TEXT NOT NULL DEFAULT '',
    attachment_deleted INT NOT NULL DEFAULT 0,
    sender TEXT NOT NULL DEFAULT '',
    user TEXT NOT NULL DEFAULT '',
    content_type TEXT NOT NULL DEFAULT '',
    encoding TEXT NOT NULL DEFAULT '',
    published INT NOT NULL DEFAULT 1
);`

type sourceMessage struct {
	mid         string
	sequenceID  string
	time        int64
	event       string
	topic       string
	body        string
	title       string
	priority    int
	tags        string
	actions     string
	attName     string
	attType     string
	attSize     int64
	attDeleted  int64
	unpublished bool
}

func buildSource(t *testing.T, dir string, messages []sourceMessage) string {
	t.Helper()
	path := filepath.Join(dir, "cache.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("打开测试源库失败: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(sourceSchema); err != nil {
		t.Fatalf("创建测试源库失败: %v", err)
	}
	for _, m := range messages {
		if _, err := db.Exec(`
			INSERT INTO messages (mid, sequence_id, time, event, topic, message, title, priority,
				tags, actions, attachment_name, attachment_type, attachment_size, attachment_deleted,
				published)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.mid, m.sequenceID, m.time, m.event, m.topic, m.body, m.title, m.priority,
			m.tags, m.actions, m.attName, m.attType, m.attSize, m.attDeleted, publishedValue(m)); err != nil {
			t.Fatalf("写入测试消息失败: %v", err)
		}
	}
	return path
}

// publishedValue 把测试用例里的"未发布"标记换算成 ntfy 的 published 列。
func publishedValue(m sourceMessage) int64 {
	if m.unpublished {
		return 0
	}
	return 1
}

func fixtureMessages() []sourceMessage {
	return []sourceMessage{
		{mid: "aaa111", sequenceID: "seq1", time: 1700000000, event: "message", topic: "apprise",
			body: "第一版", title: "标题", priority: 4, tags: "warning,backup",
			actions: `[{"id":"a1","action":"view","label":"打开","url":"https://example.com/x","clear":true}]`},
		{mid: "bbb222", sequenceID: "seq1", time: 1700000100, event: "message", topic: "apprise",
			body: "第二版", title: "标题", priority: 4},
		{mid: "ccc333", sequenceID: "seq-clear", time: 1700000200, event: "message_clear", topic: "apprise"},
		{mid: "ddd444", sequenceID: "seq2", time: 1700000400, event: "message", topic: "apprise",
			body: "带附件", priority: 3, attName: "note.txt", attType: "text/plain",
			attSize: 15, attDeleted: 0},
		{mid: "eee555", sequenceID: "seq3", time: 1700000500, event: "message", topic: "apprise",
			body: "附件缺失", priority: 3, attName: "gone.bin", attType: "application/octet-stream",
			attSize: 9, attDeleted: 0},
		{mid: "fff666", sequenceID: "seq4", time: 1700000600, event: "message", topic: "ledger",
			body: "另一个主题", priority: 2},
		{mid: "ggg777", sequenceID: "seq5", time: 1700000700, event: "message", topic: "bad topic!",
			body: "非法主题"},
		{mid: "hhh888", sequenceID: "seq6", time: 1700000800, event: "message", topic: "apprise",
			body: "未发布", unpublished: true},
	}
}

func prepare(t *testing.T) (cachePath, attDir, dataDir string) {
	t.Helper()
	root := t.TempDir()
	attDir = filepath.Join(root, "attachments")
	dataDir = filepath.Join(root, "chuanyan")
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		t.Fatalf("创建测试附件目录失败: %v", err)
	}
	cachePath = buildSource(t, root, fixtureMessages())
	if err := os.WriteFile(filepath.Join(attDir, "ddd444"), []byte("attachment body"), 0o600); err != nil {
		t.Fatalf("写入测试附件失败: %v", err)
	}
	return cachePath, attDir, dataDir
}

func openDest(t *testing.T, dataDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "chuanyan.db")+"?mode=ro")
	if err != nil {
		t.Fatalf("打开目标库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestImportFull(t *testing.T) {
	cachePath, attDir, dataDir := prepare(t)
	report, err := Run(context.Background(), Options{
		CachePath:      cachePath,
		AttachmentsDir: attDir,
		DataDir:        dataDir,
	})
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if report.Messages != 5 || report.Duplicates != 0 {
		t.Fatalf("消息统计异常: %+v", report)
	}
	if report.ControlEvents != 1 || report.Unpublished != 1 || report.Invalid != 1 {
		t.Fatalf("跳过统计异常: %+v", report)
	}
	if report.Attachments != 1 || report.MissingAttachments != 1 {
		t.Fatalf("附件统计异常: %+v", report)
	}

	db := openDest(t, dataDir)
	var count, nullExpires int
	if err := db.QueryRow(`SELECT COUNT(*), SUM(expires_at IS NULL) FROM messages`).Scan(&count, &nullExpires); err != nil {
		t.Fatalf("统计目标消息失败: %v", err)
	}
	if count != 5 || nullExpires != 5 {
		t.Fatalf("目标消息 = %d，到期为空 = %d，期望 5/5", count, nullExpires)
	}
	var control int
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages WHERE event <> 'message'`).Scan(&control); err != nil {
		t.Fatalf("统计控制事件失败: %v", err)
	}
	if control != 0 {
		t.Fatalf("控制事件未被丢弃: %d", control)
	}

	// 状态投影指向同 sequence 的最新一版。
	var current string
	if err := db.QueryRow(`
		SELECT current_message_id FROM message_state
		WHERE sequence_id = 'seq1'`).Scan(&current); err != nil {
		t.Fatalf("读取状态投影失败: %v", err)
	}
	if current != "bbb222" {
		t.Fatalf("当前投影 = %q，期望 bbb222", current)
	}

	// 标签、动作与正文按 ntfy 缓存格式还原。
	var tags, actions, body string
	if err := db.QueryRow(`SELECT tags_json, actions_json, body FROM messages WHERE id = 'aaa111'`).
		Scan(&tags, &actions, &body); err != nil {
		t.Fatalf("读取消息失败: %v", err)
	}
	if tags != `["warning","backup"]` {
		t.Fatalf("标签 = %s", tags)
	}
	if actions != `[{"id":"a1","action":"view","label":"打开","clear":true,"url":"https://example.com/x"}]` {
		t.Fatalf("动作 = %s", actions)
	}
	if body != "第一版" {
		t.Fatalf("正文 = %q", body)
	}

	// 附件：文件落盘、元数据齐全、文本进入索引列。
	var storageKey, sha string
	var size int64
	if err := db.QueryRow(`SELECT storage_key, sha256, size FROM attachments WHERE message_id = 'ddd444'`).
		Scan(&storageKey, &sha, &size); err != nil {
		t.Fatalf("读取附件元数据失败: %v", err)
	}
	if storageKey != "ddd444.txt" || size != 15 || sha == "" {
		t.Fatalf("附件元数据异常: key=%s size=%d sha=%s", storageKey, size, sha)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "attachments", storageKey)); err != nil {
		t.Fatalf("附件文件未落盘: %v", err)
	}
	var attText, attJSON string
	if err := db.QueryRow(`SELECT attachment_text, attachment_json FROM messages WHERE id = 'ddd444'`).
		Scan(&attText, &attJSON); err != nil {
		t.Fatalf("读取附件投影失败: %v", err)
	}
	if attText != "attachment body" {
		t.Fatalf("附件正文 = %q", attText)
	}
	if attJSON == "" || !strings.Contains(attJSON, `"/file/ddd444.txt"`) {
		t.Fatalf("附件地址异常: %s", attJSON)
	}

	// 主题时间取最新一条导入消息。
	var lastMessage int64
	if err := db.QueryRow(`SELECT last_message_at FROM topics WHERE name = 'apprise'`).Scan(&lastMessage); err != nil {
		t.Fatalf("读取主题失败: %v", err)
	}
	if lastMessage != 1700000500 {
		t.Fatalf("主题最后消息时间 = %d", lastMessage)
	}
}

func TestImportIsIdempotent(t *testing.T) {
	cachePath, attDir, dataDir := prepare(t)
	options := Options{CachePath: cachePath, AttachmentsDir: attDir, DataDir: dataDir}
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatalf("首次导入失败: %v", err)
	}
	report, err := Run(context.Background(), options)
	if err != nil {
		t.Fatalf("重复导入失败: %v", err)
	}
	if report.Messages != 0 || report.Duplicates != 5 {
		t.Fatalf("重复导入统计异常: %+v", report)
	}
	db := openDest(t, dataDir)
	var messages, attachments int
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatalf("统计消息失败: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM attachments`).Scan(&attachments); err != nil {
		t.Fatalf("统计附件失败: %v", err)
	}
	if messages != 5 || attachments != 1 {
		t.Fatalf("重复导入后消息 = %d，附件 = %d", messages, attachments)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	cachePath, attDir, dataDir := prepare(t)
	report, err := Run(context.Background(), Options{
		CachePath:      cachePath,
		AttachmentsDir: attDir,
		DataDir:        dataDir,
		DryRun:         true,
	})
	if err != nil {
		t.Fatalf("试运行失败: %v", err)
	}
	if !report.DryRun || report.Messages != 5 || report.Attachments != 1 {
		t.Fatalf("试运行统计异常: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "chuanyan.db")); !os.IsNotExist(err) {
		t.Fatalf("试运行不应创建目标库: %v", err)
	}
}

func TestTopicFilterAndMarkRead(t *testing.T) {
	cachePath, attDir, dataDir := prepare(t)
	report, err := Run(context.Background(), Options{
		CachePath:      cachePath,
		AttachmentsDir: attDir,
		DataDir:        dataDir,
		Topics:         []string{"ledger"},
		MarkRead:       true,
	})
	if err != nil {
		t.Fatalf("按主题导入失败: %v", err)
	}
	if report.Messages != 1 {
		t.Fatalf("按主题导入统计异常: %+v", report)
	}
	db := openDest(t, dataDir)
	var readAt sql.NullInt64
	if err := db.QueryRow(`
		SELECT s.read_at FROM message_state s
		JOIN messages m ON m.id = s.current_message_id
		WHERE m.id = 'fff666'`).Scan(&readAt); err != nil {
		t.Fatalf("读取已读状态失败: %v", err)
	}
	if !readAt.Valid || readAt.Int64 != 1700000600 {
		t.Fatalf("已读状态 = %+v", readAt)
	}
}

func TestOldSchemaRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE messages (mid TEXT, time INT, topic TEXT, message TEXT)`); err != nil {
		t.Fatalf("创建旧版结构失败: %v", err)
	}
	db.Close()

	_, err = Run(context.Background(), Options{CachePath: path, DataDir: filepath.Join(dir, "data")})
	if err == nil || !strings.Contains(err.Error(), "缺少列") {
		t.Fatalf("旧版结构应给出缺列提示，实际: %v", err)
	}
}
