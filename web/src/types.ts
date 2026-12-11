export interface Attachment {
  name: string;
  type?: string;
  size?: number;
  expires?: number;
  url: string;
}

export interface Action {
  id?: string;
  action: string;
  label: string;
  clear?: boolean;
  url?: string;
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  intent?: string;
  extras?: Record<string, string>;
  value?: string;
}

export interface Message {
  id: string;
  sequence_id?: string;
  time: number;
  expires?: number;
  event: string;
  topic: string;
  title?: string;
  message?: string;
  priority?: number;
  tags?: string[];
  click?: string;
  icon?: string;
  actions?: Action[];
  attachment?: Attachment;
  content_type?: string;
  encoding?: string;
}

export interface AdminMessage extends Message {
  seq: number;
  source?: string;
  source_kind?: string;
  pinned: boolean;
  read: boolean;
  read_at?: number;
  created_at: number;
  deliver_at: number;
  scheduled: boolean;
  ephemeral?: boolean;
  user_agent?: string;
}

export interface Topic {
  id: string;
  description: string;
  color: string;
  retention_seconds: number;
  max_messages: number;
  created_at: number;
  updated_at: number;
  last_message_at: number;
  message_count: number;
  unread_count: number;
}

export interface Source {
  id: string;
  name: string;
  description: string;
  token?: string;
  default_topic: string;
  enabled: boolean;
  created_at: number;
  last_seen_at: number;
  message_count: number;
}

export interface Route {
  id: string;
  name: string;
  enabled: boolean;
  match_topic: string;
  match_source: string;
  min_priority: number;
  target_type: "webhook" | "ntfy";
  target_url: string;
  secret?: string;
  created_at: number;
  updated_at: number;
}

export interface Delivery {
  id: number;
  message_id: string;
  route_id: string;
  route_name?: string;
  topic: string;
  status: "pending" | "sent" | "failed";
  attempts: number;
  next_attempt_at: number;
  last_error?: string;
  response_code?: number;
  created_at: number;
  updated_at: number;
}

export interface Stats {
  messages: number;
  unread: number;
  pinned: number;
  scheduled: number;
  topics: number;
  sources: number;
  routes: number;
  failed_deliveries: number;
  pending_deliveries: number;
}

export interface Bootstrap {
  instance: {
    name: string;
    version: string;
    base_url: string;
    local_anonymous: boolean;
    apps_root: string;
    started_at: number;
    uptime_seconds: number;
    subscribers: number;
  };
  stats: Stats;
  topics: Topic[];
  settings: {
    instance_name: string;
    default_retention_seconds: number;
    default_max_messages: number;
  };
  bridge: { sources: number; routes: number };
}

export interface AuthStatus {
  name: string;
  version: string;
  local_anonymous: boolean;
  requires_token: boolean;
  base_url: string;
  apps_root_configured: boolean;
  started_at: number;
}

export interface ListResult {
  messages: AdminMessage[];
  has_more: boolean;
  next_before: number;
}

export interface BridgeOverview {
  sources: Source[];
  routes: Route[];
  deliveries: Delivery[];
  stats: Stats;
  apps_root: string;
}

export interface DiscoveredApp {
  id: string;
  name: string;
  path: string;
  signals: string[];
  suggested_topic: string;
  registered: boolean;
}

export interface StreamEvent {
  event: string;
  message?: AdminMessage;
  topic?: string;
  id?: string;
  topic_data?: Topic;
  delivery?: Delivery;
  time: number;
}

export type View = "all" | "unread" | "pinned" | "scheduled" | "bridge" | "topic" | "search";
