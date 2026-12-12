import { apiRequest } from "./client";
import type {
  Delivery,
  DeliveryStatus,
  DiscoveredApp,
  MaintenanceInfo,
  Rule,
  RulePayload,
  RuleTestMatch,
  RuleTestTarget,
  RuntimeSettings,
  SettingsUpdateResult,
  TokenCreated,
  TokenMeta,
  TopicSummary,
} from "./types";

// ---------- 主题 ----------

export interface TopicPatch {
  display_name?: string;
  description?: string;
  retention_mode?: "inherit" | "forever" | "duration";
  retention_seconds?: number;
}

export function listTopics(): Promise<{ topics: TopicSummary[] }> {
  return apiRequest<{ topics: TopicSummary[] }>("/topics");
}

export function discoverApps(): Promise<{ root: string; apps: DiscoveredApp[] }> {
  return apiRequest<{ root: string; apps: DiscoveredApp[] }>("/discovery");
}

export function getTopic(name: string): Promise<TopicSummary> {
  return apiRequest<TopicSummary>(`/topics/${encodeURIComponent(name)}`);
}

export function updateTopic(name: string, patch: TopicPatch): Promise<TopicSummary> {
  return apiRequest<TopicSummary>(`/topics/${encodeURIComponent(name)}`, {
    method: "PATCH",
    json: patch,
  });
}

export function createTopic(input: {
  name: string;
  display_name?: string;
  description?: string;
}): Promise<{ name: string }> {
  return apiRequest<{ name: string }>("/topics", { method: "POST", json: input });
}

export function deleteTopic(name: string): Promise<{ deleted: boolean; messages: number }> {
  return apiRequest<{ deleted: boolean; messages: number }>(`/topics/${encodeURIComponent(name)}`, {
    method: "DELETE",
  });
}

export function clearTopic(name: string): Promise<{ cleared: number }> {
  return apiRequest(`/topics/${encodeURIComponent(name)}/clear`, { method: "POST" });
}

// ---------- 令牌 ----------

export interface TokenInput {
  name: string;
  permissions: string[];
  topic_patterns: string[];
}

export function listTokens(): Promise<{ tokens: TokenMeta[] }> {
  return apiRequest<{ tokens: TokenMeta[] }>("/tokens");
}

export function createToken(input: TokenInput): Promise<TokenCreated> {
  return apiRequest<TokenCreated>("/tokens", { method: "POST", json: input });
}

export function revokeToken(id: number): Promise<{ revoked: boolean }> {
  return apiRequest(`/tokens/${id}`, { method: "DELETE" });
}

// ---------- 规则 ----------

export function listRules(): Promise<{ rules: Rule[] }> {
  return apiRequest<{ rules: Rule[] }>("/rules");
}

export function createRule(payload: RulePayload): Promise<Rule> {
  return apiRequest<Rule>("/rules", { method: "POST", json: payload });
}

export function updateRule(id: number, payload: RulePayload): Promise<Rule> {
  return apiRequest<Rule>(`/rules/${id}`, { method: "PUT", json: payload });
}

export function deleteRule(id: number): Promise<{ deleted: boolean }> {
  return apiRequest(`/rules/${id}`, { method: "DELETE" });
}

export function testRuleMatch(
  id: number,
  input: { topic: string; priority: number; tags: string[] },
): Promise<RuleTestMatch> {
  return apiRequest<RuleTestMatch>(`/rules/${id}/test-match`, { method: "POST", json: input });
}

export function testRuleTarget(id: number): Promise<RuleTestTarget> {
  return apiRequest<RuleTestTarget>(`/rules/${id}/test-target`, { method: "POST" });
}

// ---------- 投递 ----------

export interface DeliveryQuery {
  status?: DeliveryStatus | "";
  rule_id?: number;
  limit?: number;
}

export function listDeliveries(query: DeliveryQuery = {}): Promise<{ deliveries: Delivery[] }> {
  const params = new URLSearchParams();
  if (query.status) params.set("status", query.status);
  if (query.rule_id) params.set("rule_id", String(query.rule_id));
  if (query.limit) params.set("limit", String(query.limit));
  const encoded = params.toString();
  return apiRequest<{ deliveries: Delivery[] }>(`/deliveries${encoded ? `?${encoded}` : ""}`);
}

export function retryDelivery(id: number): Promise<{ id: number; status: string }> {
  return apiRequest(`/deliveries/${id}/retry`, { method: "POST" });
}

// ---------- 设置与维护 ----------

export function getSettings(): Promise<RuntimeSettings> {
  return apiRequest<RuntimeSettings>("/settings");
}

export function updateSettings(retentionSeconds: number): Promise<SettingsUpdateResult> {
  return apiRequest<SettingsUpdateResult>("/settings", {
    method: "PUT",
    json: { retention_seconds: retentionSeconds },
  });
}

export function getMaintenance(): Promise<MaintenanceInfo> {
  return apiRequest<MaintenanceInfo>("/maintenance");
}

/** 轮换管理员令牌：旧令牌与全部 Web 会话立即失效，返回值只出现一次。 */
export function rotateAdminToken(): Promise<{ token: string }> {
  return apiRequest<{ token: string }>("/auth/rotate-admin", { method: "POST" });
}
