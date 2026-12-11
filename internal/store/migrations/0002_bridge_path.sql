-- 0002_bridge_path: 记录消息已执行的规则路径，用于桥接环路保护。
ALTER TABLE messages ADD COLUMN bridge_path_json TEXT;
