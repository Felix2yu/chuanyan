-- 规则动作新增 apprise。SQLite 不能修改 CHECK 约束，只能重建表。
CREATE TABLE rules_rebuild (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    name                TEXT NOT NULL,
    enabled             INTEGER NOT NULL DEFAULT 1,
    source_pattern      TEXT NOT NULL,
    min_priority        INTEGER NOT NULL DEFAULT 1,
    required_tags_json  TEXT NOT NULL DEFAULT '[]',
    action_type         TEXT NOT NULL CHECK (action_type IN ('webhook', 'topic', 'apprise')),
    target_topic        TEXT,
    webhook_url         TEXT,
    method              TEXT,
    headers_enc         TEXT,
    signing_secret_enc  TEXT,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);

INSERT INTO rules_rebuild (
    id, name, enabled, source_pattern, min_priority, required_tags_json, action_type,
    target_topic, webhook_url, method, headers_enc, signing_secret_enc, created_at, updated_at)
SELECT
    id, name, enabled, source_pattern, min_priority, required_tags_json, action_type,
    target_topic, webhook_url, method, headers_enc, signing_secret_enc, created_at, updated_at
FROM rules;

DROP TABLE rules;
ALTER TABLE rules_rebuild RENAME TO rules;
CREATE INDEX idx_rules_enabled ON rules(enabled);
