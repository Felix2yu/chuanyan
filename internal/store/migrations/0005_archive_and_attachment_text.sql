-- 归档状态与附件文本索引。
ALTER TABLE message_state ADD COLUMN archived_at INTEGER;
CREATE INDEX idx_message_state_archived ON message_state(archived_at);

ALTER TABLE messages ADD COLUMN attachment_text TEXT;

-- 重建 FTS：加入附件文本列。0004 的触发器依赖旧表结构，先拆除再重建。
DROP TRIGGER IF EXISTS message_fts_insert;
DROP TRIGGER IF EXISTS message_fts_delete;
DROP TRIGGER IF EXISTS message_fts_update;
DROP TABLE IF EXISTS message_fts;

CREATE VIRTUAL TABLE message_fts USING fts5(
    message_id UNINDEXED,
    title,
    body,
    attachment_text,
    tokenize = 'trigram'
);

INSERT INTO message_fts(message_id, title, body, attachment_text)
SELECT id, title, body, COALESCE(attachment_text, '') FROM messages;

CREATE TRIGGER message_fts_insert AFTER INSERT ON messages BEGIN
    INSERT INTO message_fts(message_id, title, body, attachment_text)
    VALUES (new.id, new.title, new.body, COALESCE(new.attachment_text, ''));
END;

CREATE TRIGGER message_fts_delete AFTER DELETE ON messages BEGIN
    DELETE FROM message_fts WHERE message_id = old.id;
END;

CREATE TRIGGER message_fts_update AFTER UPDATE OF title, body, attachment_text ON messages BEGIN
    DELETE FROM message_fts WHERE message_id = old.id;
    INSERT INTO message_fts(message_id, title, body, attachment_text)
    VALUES (new.id, new.title, new.body, COALESCE(new.attachment_text, ''));
END;
