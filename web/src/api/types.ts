export interface SessionUser {
  name: string;
  isAdmin: boolean;
  permissions: string[];
  topicPatterns: string[];
}

export interface LoginResponse {
  authenticated: boolean;
  name: string;
  is_admin: boolean;
}

export interface MeResponse {
  authenticated: boolean;
  name: string;
  is_admin: boolean;
  permissions: string[];
  topic_patterns: string[];
}

export interface Overview {
  topics: number;
  messages: number;
  unread: number;
  pinned: number;
  attachments: number;
  attachment_bytes: number;
  tokens: number;
  rules: number;
  pending_deliveries: number;
  last_message_at?: number;
}

export interface TopicSummary {
  name: string;
  display_name: string;
  description: string;
  retention_mode: string;
  retention_seconds: number;
  effective_retention_seconds: number;
  created_at: number;
  updated_at: number;
  last_message_at?: number;
  message_count: number;
  unread_count: number;
  pinned_count: number;
}

export interface DiscoveredApp {
  id: string;
  name: string;
  path: string;
  signals: string[];
  suggested_topic: string;
  registered: boolean;
}

export interface MessageAction {
  id: string;
  action: string;
  label: string;
  clear?: boolean;
  url?: string;
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  intent?: string;
  value?: string;
}

export interface MessageAttachment {
  name: string;
  type?: string;
  size?: number;
  expires?: number;
  url: string;
}

export interface MessageOrigin {
  token_id: number;
  name: string;
}

export interface MessageItem {
  id: string;
  sequence_id?: string;
  topic: string;
  title: string;
  message: string;
  priority: number;
  tags: string[];
  click?: string;
  icon?: string;
  actions?: MessageAction[];
  attachment?: MessageAttachment;
  content_type?: string;
  kind?: string;
  correlation_id?: string;
  time: number;
  expires_at?: number;
  read: boolean;
  read_at?: number;
  pinned: boolean;
  archived: boolean;
  origin?: MessageOrigin;
  cursor: number;
}

export interface MessageRetention {
  mode: string;
  seconds: number;
  effective_seconds: number;
}

export interface MessageDetail extends MessageItem {
  retention: MessageRetention;
}

export interface MessagePage {
  items: MessageItem[];
  next_cursor: number;
}

export interface ActionExecution {
  message_id: string;
  action_index: number;
  success: boolean;
  status_code?: number;
  duration_ms: number;
  content_type?: string;
  response_preview?: string;
  error?: string;
}

export interface TokenMeta {
  id: number;
  name: string;
  prefix: string;
  permissions: string[];
  topic_patterns: string[];
  is_admin: boolean;
  created_at: number;
  last_used_at: number | null;
  revoked_at: number | null;
}

/** 创建令牌的响应只在这一次返回完整秘密。 */
export interface TokenCreated extends TokenMeta {
  token: string;
}

export interface Rule {
  id: number;
  name: string;
  enabled: boolean;
  source_pattern: string;
  min_priority: number;
  required_tags: string[];
  action_type: "webhook" | "apprise" | "topic";
  target_topic?: string;
  webhook_url?: string;
  method?: string;
  headers_configured: boolean;
  headers?: Record<string, string>;
  signing_configured: boolean;
  created_at: number;
  updated_at: number;
}

export interface RulePayload {
  name: string;
  enabled: boolean;
  source_pattern: string;
  min_priority: number;
  required_tags: string[];
  action_type: "webhook" | "apprise" | "topic";
  target_topic?: string;
  webhook_url?: string;
  method?: string;
  /** null 表示保持现有请求头；空对象表示清空。 */
  headers?: Record<string, string> | null;
  /** null 表示保持现有签名密钥；空串表示清除；非空串表示设置新密钥。 */
  signing_secret?: string | null;
}

export type RuleTestMatch = {
  rule_id: number;
  matched: boolean;
  reason: string;
};

export type RuleTestTarget = {
  rule_id: number;
  action_type: string;
  success: boolean;
  status_code?: number;
  error?: string;
};

export type DeliveryStatus = "pending" | "retry" | "success" | "dead";

export interface Delivery {
  id: number;
  rule_id: number;
  rule_name: string;
  message_id: string;
  status: DeliveryStatus;
  attempts: number;
  max_attempts: number;
  next_attempt_at?: number;
  last_http_status?: number;
  last_error?: string;
  created_at: number;
  updated_at: number;
  completed_at?: number;
}

export interface RuntimeSettings {
  retention_seconds: number;
  max_message_bytes: number;
  max_attachment_bytes: number;
  max_total_attachment_bytes: number;
  cleanup_interval_seconds: number;
  retention_editable: boolean;
  environment_controlled: string[];
}

export interface SettingsUpdateResult {
  settings: RuntimeSettings;
  updated_messages: number;
}

export interface CleanupStats {
  at: number;
  projections: number;
  events: number;
  attachments: number;
}

export interface MaintenanceInfo {
  last_cleanup?: CleanupStats;
  attachment_count: number;
  attachment_bytes: number;
  max_total_attachment_bytes: number;
}

