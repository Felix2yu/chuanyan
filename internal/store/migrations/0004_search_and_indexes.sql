-- 全文检索与查询索引。
-- trigram 分词支持中文等无空格文本的子串匹配；不足 3 个字符的查询仍走 LIKE。
CREATE VIRTUAL TABLE message_fts USING fts5(
    message_id UNINDEXED,
    title,
    body,
    tokenize = 'trigram'
);

INSERT INTO message_fts(message_id, title, body)
SELECT id, title, body FROM messages;

CREATE TRIGGER message_fts_insert AFTER INSERT ON messages BEGIN
    INSERT INTO message_fts(message_id, title, body) VALUES (new.id, new.title, new.body);
END;

CREATE TRIGGER message_fts_delete AFTER DELETE ON messages BEGIN
    DELETE FROM message_fts WHERE message_id = old.id;
END;

CREATE TRIGGER message_fts_update AFTER UPDATE OF title, body ON messages BEGIN
    DELETE FROM message_fts WHERE message_id = old.id;
    INSERT INTO message_fts(message_id, title, body) VALUES (new.id, new.title, new.body);
END;

-- 列表与清理的常用路径。
CREATE INDEX idx_messages_topic_seq ON messages(topic_id, seq);
CREATE INDEX idx_messages_expires ON messages(expires_at) WHERE expires_at IS NOT NULL;

-- DueDeliveries 按 COALESCE(next_attempt_at, 0) 排序；表达式索引与之完全一致。
CREATE INDEX idx_deliveries_due ON deliveries(status, COALESCE(next_attempt_at, 0));
