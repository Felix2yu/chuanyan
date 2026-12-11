-- 0003_rule_signing_secret: 规则出站 Webhook 的 HMAC 签名密钥（AES-256-GCM 密文）。
ALTER TABLE rules ADD COLUMN signing_secret_enc TEXT;
