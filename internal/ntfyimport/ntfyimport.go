// Package ntfyimport 把自部署 ntfy 的缓存库与附件目录整体迁入传言。
//
// 迁移只读源库，不修改 ntfy 的任何文件；目标侧通过 store.ImportMessage 幂等写入，
// 因此中断后可重复执行。历史消息一律不带到期时间，由主题的保留策略接管；
// 控制事件（message_clear / message_delete）按约定丢弃。
package ntfyimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// maxIndexedAttachmentText 与投递入口保持一致：仅此范围内的文本附件进入全文索引。
const maxIndexedAttachmentText = 64 * 1024

// Options 描述一次迁移的输入。
type Options struct {
	// CachePath 是 ntfy 的 cache.db 副本路径（只读打开）。
	CachePath string
	// AttachmentsDir 是 ntfy 的 attachment-cache-dir；为空表示源端没有本地附件。
	AttachmentsDir string
	// DataDir 是传言的数据目录。
	DataDir string
	// BaseURL 用于生成附件下载地址；为空则写入相对地址 /file/<key>。
	BaseURL string
	// Topics 非空时只导入这些主题。
	Topics []string
	// MarkRead 为真时把导入的消息标记为已读。
	MarkRead bool
	// DryRun 为真时只统计，不写入目标库、不落盘附件。
	DryRun bool
	// Progress 接收进度输出，可为 nil。
	Progress io.Writer
}

// TopicReport 是单个主题的迁移结果。
type TopicReport struct {
	Name               string
	Messages           int
	Attachments        int
	MissingAttachments int
}

// Report 汇总一次迁移的结果。
type Report struct {
	Topics             []TopicReport
	Messages           int
	Duplicates         int
	ControlEvents      int
	Unpublished        int
	Invalid            int
	Attachments        int
	AttachmentBytes    int64
	MissingAttachments int
	DroppedActions     int
	Oldest             int64
	Newest             int64
	DryRun             bool
}

// Run 执行迁移，返回可用于命令行汇总的结果。
func Run(ctx context.Context, opts Options) (Report, error) {
	report := Report{DryRun: opts.DryRun}
	if strings.TrimSpace(opts.CachePath) == "" {
		return report, errors.New("必须指定 ntfy 的 cache.db 路径")
	}
	if info, err := os.Stat(opts.CachePath); err != nil {
		return report, fmt.Errorf("读取源缓存失败: %w", err)
	} else if info.IsDir() {
		return report, fmt.Errorf("源缓存是目录而非文件: %s", opts.CachePath)
	}
	if opts.AttachmentsDir != "" {
		if info, err := os.Stat(opts.AttachmentsDir); err != nil {
			return report, fmt.Errorf("读取源附件目录失败: %w", err)
		} else if !info.IsDir() {
			return report, fmt.Errorf("源附件路径不是目录: %s", opts.AttachmentsDir)
		}
	}
	if !opts.DryRun && strings.TrimSpace(opts.DataDir) == "" {
		return report, errors.New("必须指定传言的数据目录")
	}

	source, err := openSource(opts.CachePath)
	if err != nil {
		return report, err
	}
	defer source.Close()
	if err := ensureSchema(ctx, source); err != nil {
		return report, err
	}

	var dest *store.Store
	var files *attachment.Store
	if !opts.DryRun {
		dest, err = store.Open(ctx, filepath.Join(opts.DataDir, "chuanyan.db"))
		if err != nil {
			return report, err
		}
		defer dest.Close()
		files = attachment.New(filepath.Join(opts.DataDir, "attachments"))
	}

	query, args := sourceQuery(opts.Topics)
	rows, err := source.QueryContext(ctx, query, args...)
	if err != nil {
		return report, fmt.Errorf("查询源缓存失败: %w", err)
	}
	defer rows.Close()

	stats := make(map[string]*TopicReport)
	processed := 0
	for rows.Next() {
		var row sourceRow
		if err := rows.Scan(&row.ID, &row.SequenceID, &row.Time, &row.Event, &row.Topic,
			&row.Body, &row.Title, &row.Priority, &row.Tags, &row.Click, &row.Icon, &row.Actions,
			&row.AttachmentName, &row.AttachmentType, &row.AttachmentSize, &row.AttachmentDeleted,
			&row.ContentType, &row.Published); err != nil {
			return report, fmt.Errorf("读取源消息失败: %w", err)
		}
		processed++
		if opts.Progress != nil && processed%1000 == 0 {
			fmt.Fprintf(opts.Progress, "已扫描 %d 条，已写入 %d 条\n", processed, report.Messages)
		}
		if row.Published == 0 {
			report.Unpublished++
			continue
		}
		// 控制事件按约定丢弃：导入历史的清空/删除事件会删掉刚导入的数据。
		if row.Event != model.EventMessage {
			report.ControlEvents++
			continue
		}
		if !model.ValidMessageID(row.ID) || !model.ValidTopicName(row.Topic) || row.Time <= 0 {
			report.Invalid++
			continue
		}

		stat := topicStat(stats, row.Topic)
		if report.Oldest == 0 || row.Time < report.Oldest {
			report.Oldest = row.Time
		}
		if row.Time > report.Newest {
			report.Newest = row.Time
		}

		if opts.DryRun {
			report.Messages++
			stat.Messages++
			if _, size, ok := inspectAttachment(opts.AttachmentsDir, &row); ok {
				report.Attachments++
				report.AttachmentBytes += size
				stat.Attachments++
			} else if hasAttachment(&row) {
				report.MissingAttachments++
				stat.MissingAttachments++
			}
			continue
		}

		inserted, err := importRow(ctx, dest, files, opts, &row, &report, stat)
		if err != nil {
			return report, err
		}
		if inserted {
			report.Messages++
			stat.Messages++
		} else {
			report.Duplicates++
		}
	}
	if err := rows.Err(); err != nil {
		return report, fmt.Errorf("遍历源消息失败: %w", err)
	}

	for _, stat := range stats {
		report.Topics = append(report.Topics, *stat)
	}
	sort.Slice(report.Topics, func(i, j int) bool { return report.Topics[i].Name < report.Topics[j].Name })
	return report, nil
}

// importRow 写入一条消息及其附件，返回是否真正新增。
func importRow(ctx context.Context, dest *store.Store, files *attachment.Store, opts Options, row *sourceRow, report *Report, stat *TopicReport) (bool, error) {
	exists, err := messageExists(ctx, dest, row.ID)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}

	record := store.MessageRecord{
		ID:          row.ID,
		Topic:       row.Topic,
		SequenceID:  sequenceID(row),
		Event:       model.EventMessage,
		Time:        row.Time,
		Title:       row.Title,
		Body:        row.Body,
		Priority:    normalizePriority(row.Priority),
		Tags:        splitTags(row.Tags),
		Click:       row.Click,
		Icon:        row.Icon,
		Actions:     decodeActions(row.Actions, report),
		ContentType: row.ContentType,
	}
	if opts.MarkRead {
		readAt := row.Time
		record.ReadAt = &readAt
	}

	if hasAttachment(row) {
		if err := attachFile(files, opts, row, &record, report, stat); err != nil {
			return false, err
		}
	}

	inserted, err := dest.ImportMessage(ctx, record)
	if err != nil {
		return false, fmt.Errorf("写入消息 %s 失败: %w", row.ID, err)
	}
	if !inserted && record.File != nil {
		// 并发下已被他人写入时回收刚复制的文件，避免孤儿附件。
		_ = files.Delete(record.File.StorageKey)
		report.Attachments--
		report.AttachmentBytes -= record.File.Size
		stat.Attachments--
	}
	return inserted, nil
}

// attachFile 复制源附件到传言附件目录并补齐消息上的附件字段。
func attachFile(files *attachment.Store, opts Options, row *sourceRow, record *store.MessageRecord, report *Report, stat *TopicReport) error {
	path := filepath.Join(opts.AttachmentsDir, row.ID)
	file, err := os.Open(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("打开源附件失败: %w", err)
		}
		report.MissingAttachments++
		stat.MissingAttachments++
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("读取源附件信息失败: %w", err)
	}
	stored, err := files.Save(row.ID, row.AttachmentName, file, info.Size()+1)
	if err != nil {
		return fmt.Errorf("导入附件失败（%s）: %w", row.AttachmentName, err)
	}
	record.Attachment = &model.Attachment{
		Name: stored.Name,
		Type: stored.MIMEType,
		Size: stored.Size,
		URL:  attachmentURL(opts.BaseURL, stored.Key),
	}
	record.File = &store.AttachmentRecord{
		MessageID:  row.ID,
		StorageKey: stored.Key,
		Name:       stored.Name,
		MIMEType:   stored.MIMEType,
		Size:       stored.Size,
		SHA256:     stored.SHA256,
		CreatedAt:  stored.CreatedAt,
	}
	if isTextualMIME(stored.MIMEType) {
		if text, ok, err := files.ReadText(stored.Key, maxIndexedAttachmentText); err != nil {
			return fmt.Errorf("读取附件正文失败: %w", err)
		} else if ok {
			record.AttachmentText = text
		}
	}
	report.Attachments++
	report.AttachmentBytes += stored.Size
	stat.Attachments++
	return nil
}

func messageExists(ctx context.Context, dest *store.Store, id string) (bool, error) {
	var one int
	err := dest.DB().QueryRowContext(ctx, `SELECT 1 FROM messages WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("查询已有消息失败: %w", err)
	}
	return true, nil
}

// sourceRow 是 ntfy messages 表中迁移所需的列。
type sourceRow struct {
	ID                string
	SequenceID        string
	Time              int64
	Event             string
	Topic             string
	Body              string
	Title             string
	Priority          int
	Tags              string
	Click             string
	Icon              string
	Actions           string
	AttachmentName    string
	AttachmentType    string
	AttachmentSize    int64
	AttachmentDeleted int64
	ContentType       string
	Published         int64
}

func sourceQuery(topics []string) (string, []any) {
	query := `
		SELECT mid, sequence_id, time, event, topic, message, title, priority, tags,
		       click, icon, actions, attachment_name, attachment_type, attachment_size,
		       attachment_deleted, content_type, published
		FROM messages`
	args := make([]any, 0, len(topics))
	if len(topics) > 0 {
		placeholders := make([]string, 0, len(topics))
		for _, topic := range topics {
			placeholders = append(placeholders, "?")
			args = append(args, topic)
		}
		query += ` WHERE topic IN (` + strings.Join(placeholders, ", ") + `)`
	}
	return query + ` ORDER BY topic, time, id`, args
}

func openSource(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	query := u.Query()
	query.Set("mode", "ro")
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "query_only(1)")
	u.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("打开源缓存失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("连接源缓存失败: %w", err)
	}
	return db, nil
}

// ensureSchema 提前暴露过期 schema：先给出缺列清单，而不是让查询报 no such column。
func ensureSchema(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(messages)`)
	if err != nil {
		return fmt.Errorf("读取源缓存结构失败: %w", err)
	}
	defer rows.Close()
	have := make(map[string]struct{})
	for rows.Next() {
		var (
			cid       int
			name      string
			columnTyp string
			notNull   int
			defaultV  any
			primary   int
		)
		if err := rows.Scan(&cid, &name, &columnTyp, &notNull, &defaultV, &primary); err != nil {
			return fmt.Errorf("读取源缓存结构失败: %w", err)
		}
		have[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取源缓存结构失败: %w", err)
	}
	if len(have) == 0 {
		return errors.New("源缓存中没有 messages 表，请确认 --cache 指向 ntfy 的 cache.db")
	}
	missing := make([]string, 0, 4)
	for _, name := range []string{"mid", "sequence_id", "event", "published", "content_type"} {
		if _, ok := have[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("源缓存结构过旧，缺少列 %s；请先用新版本 ntfy 启动一次该 cache.db 完成迁移后再导入",
			strings.Join(missing, ", "))
	}
	return nil
}

func hasAttachment(row *sourceRow) bool {
	return row.AttachmentName != "" && row.AttachmentDeleted == 0
}

func inspectAttachment(dir string, row *sourceRow) (string, int64, bool) {
	if dir == "" || !hasAttachment(row) {
		return "", 0, false
	}
	info, err := os.Stat(filepath.Join(dir, row.ID))
	if err != nil || info.IsDir() {
		return "", 0, false
	}
	return info.Name(), info.Size(), true
}

func sequenceID(row *sourceRow) string {
	if model.ValidSequenceID(row.SequenceID) {
		return row.SequenceID
	}
	return row.ID
}

func normalizePriority(priority int) int {
	if priority < 1 || priority > 5 {
		return 3
	}
	return priority
}

// splitTags 还原 ntfy 缓存的标签列：它是逗号拼接的普通字符串，不是 JSON。
func splitTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	tags := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			tags = append(tags, value)
		}
	}
	return tags
}

// decodeActions 把 ntfy 的动作 JSON 转成传言可执行的动作。
// 传言不支持 broadcast，历史中出现过的一律丢弃并计数。
func decodeActions(raw string, report *Report) []*model.Action {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var decoded []*model.Action
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		report.DroppedActions++
		return nil
	}
	kept := make([]*model.Action, 0, len(decoded))
	for _, action := range decoded {
		if action == nil {
			continue
		}
		if err := model.ValidateActions([]*model.Action{action}); err != nil {
			report.DroppedActions++
			continue
		}
		kept = append(kept, action)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func attachmentURL(baseURL, key string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return base + "/file/" + key
}

func topicStat(stats map[string]*TopicReport, name string) *TopicReport {
	if stat, ok := stats[name]; ok {
		return stat
	}
	stat := &TopicReport{Name: name}
	stats[name] = stat
	return stat
}

func isTextualMIME(mimeType string) bool {
	media := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	switch media {
	case "application/json", "application/xml", "application/x-yaml", "application/yaml":
		return true
	}
	return strings.HasPrefix(media, "text/")
}
