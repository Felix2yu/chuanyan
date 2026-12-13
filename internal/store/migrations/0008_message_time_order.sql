-- 管理端消息列表按消息时间全局倒序，同秒内按 seq 倒序，用于稳定游标分页。
CREATE INDEX idx_messages_event_time_seq ON messages(event, time DESC, seq DESC);
