import { useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  Database,
  KeyRound,
  Moon,
  RefreshCw,
  Server,
  ShieldCheck,
  Sun,
  Terminal,
} from "lucide-react";
import type { Bootstrap } from "./types";
import { getToken, pruneNow, rotateToken, setToken as persistToken, updateSettings } from "./api";
import { durationLabel, durationLabelFromSeconds } from "./format";
import { Badge, Button, CopyButton, Field, Select } from "./components";

export function SettingsPage({
  data,
  notify,
  onRefresh,
  theme,
  onTheme,
}: {
  data: Bootstrap;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onRefresh: () => void;
  theme: "light" | "dark";
  onTheme: (theme: "light" | "dark") => void;
}) {
  const [name, setName] = useState(data.settings.instance_name);
  const [retention, setRetention] = useState(String(data.settings.default_retention_seconds));
  const [busy, setBusy] = useState(false);
  const [token, setToken] = useState("");
  const [showToken, setShowToken] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const currentToken = token || getToken();
  const appriseHost = data.instance.base_url.replace(/^https?:\/\//, "").replace(/\/$/, "");
  const appriseScheme = data.instance.base_url.startsWith("https://") ? "ntfys" : "ntfy";
  const sampleTopic = data.topics[0]?.id || "app-example";
  const example = currentToken
    ? `${appriseScheme}://${appriseHost}/${sampleTopic}?token=${currentToken}&auth=token`
    : `${appriseScheme}://${appriseHost}/${sampleTopic}`;

  const save = async () => {
    const seconds = Number(retention);
    if (!Number.isFinite(seconds) || seconds < 0) {
      notify("全局保留时间无效", "error");
      return;
    }
    setBusy(true);
    try {
      await updateSettings({ instance_name: name.trim(), default_retention_seconds: seconds });
      notify("设置已保存", "success");
      onRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "保存失败", "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="page settings-page">
      <header className="page-head">
        <div>
          <div className="eyebrow"><ShieldCheck size={14} /> PERSONAL ONLY</div>
          <h1>设置</h1>
          <p>单用户、单实例。没有注册、没有多租户 ACL，只有你的令牌和你的消息。</p>
        </div>
        <Button variant="secondary" onClick={onRefresh}><RefreshCw size={15} /> 刷新状态</Button>
      </header>

      <div className="settings-grid">
        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon"><Server size={18} /></div>
            <div><h2>实例</h2><p>影响全局默认值和界面名称。</p></div>
          </div>
          <div className="stack">
            <Field label="实例名称">
              <input value={name} onChange={(e) => setName(e.target.value)} maxLength={48} />
            </Field>
            <Field label="全局默认保留" hint="主题选择「跟随全局」时使用；永久保留不受清理影响">
              <Select value={retention} onChange={setRetention} ariaLabel="全局默认保留">
                <option value="0">永久保留</option>
                <option value="3600">1 小时</option>
                <option value="86400">1 天</option>
                <option value="604800">7 天</option>
                <option value="2592000">30 天</option>
                <option value="7776000">90 天</option>
                <option value="31536000">365 天</option>
              </Select>
            </Field>
            <div className="row">
              <Button variant="primary" onClick={() => void save()} disabled={busy}>{busy ? "保存中…" : "保存设置"}</Button>
              <span className="muted small">当前：{durationLabel(data.settings.default_retention_seconds)}</span>
            </div>
          </div>
        </section>

        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon"><KeyRound size={18} /></div>
            <div><h2>访问令牌</h2><p>Apprise、curl 和管理 API 共用同一个单用户身份。</p></div>
          </div>
          <div className="stack">
            <div className="token-row">
              <code>{currentToken ? (showToken ? currentToken : `${currentToken.slice(0, 9)}••••••••${currentToken.slice(-4)}`) : "本机匿名访问 · 未保存令牌"}</code>
              {currentToken && (
                <>
                  <Button variant="ghost" size="sm" onClick={() => setShowToken((v) => !v)}>{showToken ? "隐藏" : "显示"}</Button>
                  <CopyButton text={currentToken} label="复制" onCopied={(ok) => notify(ok ? "令牌已复制" : "复制失败", ok ? "success" : "error")} />
                </>
              )}
            </div>
            <div className="inline-note">
              <AlertTriangle size={14} /> 如果通过公网访问，请务必设置 <code>CHUANYAN_TOKEN</code> 或轮换令牌；默认只允许本机匿名访问。
            </div>
            {confirmRotate ? (
              <div className="danger-zone">
                <p>轮换后所有旧 Apprise URL 和管理端都会立即失效。确定继续？</p>
                <div className="row">
                  <Button variant="danger" size="sm" onClick={async () => {
                    try {
                      const res = await rotateToken();
                      persistToken(res.token);
                      setToken(res.token);
                      setShowToken(true);
                      setConfirmRotate(false);
                      notify("令牌已轮换，请更新所有应用", "success");
                    } catch (err) {
                      notify(err instanceof Error ? err.message : "轮换失败", "error");
                    }
                  }}>确认轮换</Button>
                  <Button variant="ghost" size="sm" onClick={() => setConfirmRotate(false)}>取消</Button>
                </div>
              </div>
            ) : (
              <Button variant="secondary" size="sm" onClick={() => setConfirmRotate(true)}><RefreshCw size={14} /> 轮换管理令牌</Button>
            )}
          </div>
        </section>

        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon"><Terminal size={18} /></div>
            <div><h2>接入示例</h2><p>Apprise 无需二次开发，替换 host 即可。</p></div>
          </div>
          <div className="stack">
            <div className="code-box"><code>{example}</code><CopyButton text={example} label="复制" onCopied={(ok) => notify(ok ? "URL 已复制" : "复制失败", ok ? "success" : "error")} /></div>
            {!currentToken && (
              <div className="inline-note">
                <AlertTriangle size={14} /> 本机访问不需要令牌；从其他设备接入时，请读取 <code>data/token</code> 并追加 <code>?token=…&amp;auth=token</code>。
              </div>
            )}
            <div className="kv-list">
              <div><span>外部地址</span><code>{data.instance.base_url}</code></div>
              <div><span>本机访问</span><Badge tone={data.instance.local_anonymous ? "success" : "warning"}>{data.instance.local_anonymous ? "允许匿名" : "需要令牌"}</Badge></div>
              <div><span>应用扫描目录</span><code>{data.instance.apps_root || "未配置"}</code></div>
              <div><span>在线订阅</span><strong>{data.instance.subscribers}</strong></div>
            </div>
          </div>
        </section>

        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon"><Database size={18} /></div>
            <div><h2>存储与清理</h2><p>保留策略按全局 + 主题 + 单条消息三层生效。</p></div>
          </div>
          <div className="stack">
            <div className="retention-diagram">
              <div><span>全局</span><strong>{durationLabelFromSeconds(data.settings.default_retention_seconds)}</strong></div>
              <span className="diagram-arrow">→</span>
              <div><span>主题</span><strong>可覆盖</strong></div>
              <span className="diagram-arrow">→</span>
              <div><span>单条</span><strong>固定 / 永久</strong></div>
            </div>
            <p className="muted small">后台每 30 秒扫描一次过期消息与主题条数上限；过期附件一并删除。固定消息永不参与自动清理。</p>
            <Button variant="secondary" size="sm" onClick={async () => {
              try {
                await pruneNow();
                notify("清理完成", "success");
                onRefresh();
              } catch (err) {
                notify(err instanceof Error ? err.message : "清理失败", "error");
              }
            }}><RefreshCw size={14} /> 立即清理过期消息</Button>
          </div>
        </section>

        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon">{theme === "dark" ? <Moon size={18} /> : <Sun size={18} />}</div>
            <div><h2>外观</h2><p>跟随系统之外，也可以手动切换。</p></div>
          </div>
          <div className="theme-choice">
            <button className={theme === "light" ? "active" : ""} onClick={() => onTheme("light")}><Sun size={16} /> 浅色</button>
            <button className={theme === "dark" ? "active" : ""} onClick={() => onTheme("dark")}><Moon size={16} /> 深色</button>
          </div>
        </section>

        <section className="settings-card">
          <div className="settings-card-head">
            <div className="settings-icon"><CheckCircle2 size={18} /></div>
            <div><h2>兼容性</h2><p>面向个人替代 ntfy，而不是公共推送基础设施。</p></div>
          </div>
          <div className="compat-list">
            <div><CheckCircle2 size={14} /> Apprise / apprise-go 的 ntfy 通道</div>
            <div><CheckCircle2 size={14} /> POST /、POST/PUT /&#123;topic&#125; 与 X-* 头</div>
            <div><CheckCircle2 size={14} /> /json、/sse、/raw、/ws 与 poll/since</div>
            <div><CheckCircle2 size={14} /> 附件、定时、动作按钮、Markdown</div>
            <div><CheckCircle2 size={14} /> /v1/topics、/v1/search、read/clear</div>
            <div className="muted"><AlertTriangle size={14} /> 不含多租户、计费、集群、邮件/电话、Firebase/APNS</div>
          </div>
        </section>
      </div>
      <footer className="settings-footer">
        <span>传言 v{data.instance.version}</span>
        <span>uptime {Math.floor(data.instance.uptime_seconds / 60)} min</span>
      </footer>
    </div>
  );
}
