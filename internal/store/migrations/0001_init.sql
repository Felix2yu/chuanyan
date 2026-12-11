-- 0001_init: 传言 v1 全部表结构与索引。
-- 时间字段统一使用 Unix 秒；内部 seq 仅用于稳定排序与断线恢复。

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE topics (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT NOT NULL UNIQUE,
    display_name      TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    retention_mode    TEXT NOT NULL DEFAULT 'inherit'
                      CHECK (retention_mode IN ('inherit', 'forever', 'duration')),
    retention_seconds INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    last_message_at   INTEGER
);

CREATE TABLE messages (
    seq              INTEGER PRIMARY KEY AUTOINCREMENT,
    id               TEXT NOT NULL UNIQUE,
    topic_id         INTEGER NOT NULL REFERENCES topics(id),
    sequence_id      TEXT NOT NULL,
    event            TEXT NOT NULL
                     CHECK (event IN ('message', 'message_clear', 'message_delete')),
    time             INTEGER NOT NULL,
    expires_at       INTEGER,
    title            TEXT NOT NULL DEFAULT '',
    body             TEXT NOT NULL DEFAULT '',
    priority         INTEGER NOT NULL DEFAULT 3,
    tags_json        TEXT NOT NULL DEFAULT '[]',
    click            TEXT,
    icon             TEXT,
    actions_json     TEXT NOT NULL DEFAULT '[]',
    content_type     TEXT,
    attachment_json  TEXT,
    cacheable        INTEGER NOT NULL DEFAULT 1,
    origin_token_id  INTEGER,
    bridge_depth     INTEGER NOT NULL DEFAULT 0,
    root_message_id  TEXT,
    created_at       INTEGER NOT NULL
);

CREATE INDEX idx_messages_topic_sequence ON messages(topic_id, sequence_id);
CREATE INDEX idx_messages_topic_time ON messages(topic_id, time);
CREATE INDEX idx_messages_expires_at ON messages(expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX idx_messages_event_seq ON messages(event, seq);

CREATE TABLE message_state (
    topic_id            INTEGER NOT NULL,
    sequence_id         TEXT NOT NULL,
    current_message_id  TEXT NOT NULL,
    read_at             INTEGER,
    pinned              INTEGER NOT NULL DEFAULT 0,
    deleted_at          INTEGER,
    updated_at          INTEGER NOT NULL,
    PRIMARY KEY (topic_id, sequence_id)
);

CREATE UNIQUE INDEX idx_message_state_current ON message_state(current_message_id);
CREATE INDEX idx_message_state_read_at ON message_state(read_at);
CREATE INDEX idx_message_state_deleted_at ON message_state(deleted_at);

CREATE TABLE attachments (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id  TEXT NOT NULL,
    storage_key TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    mime_type   TEXT NOT NULL,
    size        INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    deleted_at  INTEGER
);

CREATE INDEX idx_attachments_message ON attachments(message_id);
CREATE INDEX idx_attachments_deleted_at ON attachments(deleted_at);

CREATE TABLE tokens (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    name                TEXT NOT NULL,
    prefix              TEXT NOT NULL,
    token_hash          TEXT NOT NULL UNIQUE,
    permissions_json    TEXT NOT NULL,
    topic_patterns_json TEXT NOT NULL,
    is_admin            INTEGER NOT NULL DEFAULT 0,
    created_at          INTEGER NOT NULL,
    last_used_at        INTEGER,
    revoked_at          INTEGER
);

CREATE INDEX idx_tokens_revoked_at ON tokens(revoked_at);

CREATE TABLE sessions (
    id            TEXT PRIMARY KEY,
    session_hash  TEXT NOT NULL UNIQUE,
    expires_at    INTEGER NOT NULL,
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL
);

CREATE INDEX idx_sessions_expires_at ON sessions(expires_at);

CREATE TABLE rules (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    name               TEXT NOT NULL,
    enabled            INTEGER NOT NULL DEFAULT 1,
    source_pattern     TEXT NOT NULL,
    min_priority       INTEGER NOT NULL DEFAULT 1,
    required_tags_json TEXT NOT NULL DEFAULT '[]',
    action_type        TEXT NOT NULL CHECK (action_type IN ('webhook', 'topic')),
    target_topic       TEXT,
    webhook_url        TEXT,
    method             TEXT,
    headers_enc        TEXT,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

CREATE INDEX idx_rules_enabled ON rules(enabled);

CREATE TABLE deliveries (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    rule_id           INTEGER NOT NULL,
    message_id        TEXT NOT NULL,
    status            TEXT NOT NULL
                      CHECK (status IN ('pending', 'retry', 'success', 'dead')),
    attempts          INTEGER NOT NULL DEFAULT 0,
    max_attempts      INTEGER NOT NULL DEFAULT 5,
    next_attempt_at   INTEGER,
    last_http_status  INTEGER,
    last_error        TEXT,
    idempotency_key   TEXT,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    completed_at      INTEGER,
    UNIQUE (rule_id, message_id)
);

CREATE INDEX idx_deliveries_status_next ON deliveries(status, next_attempt_at);
CREATE INDEX idx_deliveries_message_id ON deliveries(message_id);
