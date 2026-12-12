-- 中枢面：消息类别、状态键与幂等键。
ALTER TABLE messages ADD COLUMN kind TEXT NOT NULL DEFAULT 'event';
ALTER TABLE messages ADD COLUMN correlation_id TEXT;
ALTER TABLE messages ADD COLUMN idempotency_key TEXT;

CREATE INDEX idx_messages_topic_kind_seq ON messages(topic_id, kind, seq);
CREATE UNIQUE INDEX idx_messages_idempotency
    ON messages(topic_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
