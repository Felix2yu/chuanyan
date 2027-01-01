<script lang="ts">
  import { untrack } from 'svelte';
  import {
    createRule,
    deleteRule,
    listRules,
    listTopics,
    testRuleMatch,
    testRuleTarget,
    updateRule
  } from '../../api/admin';
  import type { Rule, RulePayload, RuleTestMatch, TopicSummary } from '../../api/types';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import InlineError from '../../lib/components/InlineError.svelte';
  import PageHeader from '../../lib/components/PageHeader.svelte';
  import Skeleton from '../../lib/components/Skeleton.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import { notifyWorkspace } from '../../lib/event-stream.svelte';
  import { formatRelative } from '../../lib/format';
  import { t } from '../../lib/i18n.svelte';
  import { createToast } from '../../lib/toast.svelte';

  const toasts = createToast();
  const push = toasts.push;

  const methodOptions = ['POST', 'PUT', 'PATCH', 'GET', 'DELETE'];

  const mask = '******';

  interface HeaderRow {
    key: string;
    name: string;
    value: string;
    masked: boolean;
  }

  interface RuleForm {
    id?: number;
    name: string;
    enabled: boolean;
    sourcePattern: string;
    minPriority: number;
    tags: string;
    actionType: 'webhook' | 'apprise' | 'topic';
    targetTopic: string;
    webhookUrl: string;
    method: string;
    headerRows: HeaderRow[];
    headersBaseline: string;
    clearHeaders: boolean;
    signingSecret: string;
    clearSigningSecret: boolean;
    signingConfigured: boolean;
  }

  function formFromRule(rule: Rule): RuleForm {
    const rows = Object.entries(rule.headers ?? {}).map(([name, value], index) => ({
      key: `masked-${index}-${name}`,
      name,
      value: value || mask,
      masked: true
    }));
    return {
      id: rule.id,
      name: rule.name,
      enabled: rule.enabled,
      sourcePattern: rule.source_pattern,
      minPriority: rule.min_priority,
      tags: rule.required_tags.join(', '),
      actionType: rule.action_type,
      targetTopic: rule.target_topic ?? '',
      webhookUrl: rule.webhook_url ?? '',
      method: rule.method || 'POST',
      headerRows: rows,
      headersBaseline: JSON.stringify(rows.map((row) => [row.name, row.value])),
      clearHeaders: false,
      signingSecret: '',
      clearSigningSecret: false,
      signingConfigured: rule.signing_configured
    };
  }

  function emptyForm(sourcePattern = '*'): RuleForm {
    return {
      name: '',
      enabled: true,
      sourcePattern,
      minPriority: 1,
      tags: '',
      actionType: 'webhook',
      targetTopic: '',
      webhookUrl: '',
      method: 'POST',
      headerRows: [],
      headersBaseline: '[]',
      clearHeaders: false,
      signingSecret: '',
      clearSigningSecret: false,
      signingConfigured: false
    };
  }

  function parseTags(value: string): string[] {
    return value
      .split(/[\s,，]+/)
      .map((item) => item.trim())
      .filter(Boolean);
  }

  function ruleSummary(rule: Rule): string {
    if (rule.action_type === 'topic') {
      return t('rules.summary.topic', { topic: rule.target_topic ?? '' });
    }
    if (rule.action_type === 'apprise') {
      return t('rules.summary.apprise', { url: rule.webhook_url ?? '' });
    }
    return `${rule.method || 'POST'} ${rule.webhook_url}`;
  }

  let rules = $state<Rule[]>([]);
  let topics = $state<TopicSummary[]>([]);
  let status = $state<'loading' | 'ready' | 'error'>('loading');
  let error = $state('');
  let editorOpen = $state(false);
  let form = $state<RuleForm>(emptyForm());
  let saving = $state(false);
  let formError = $state('');
  let deleteTarget = $state<Rule | null>(null);
  let deleting = $state(false);
  let busyTarget = $state<number | null>(null);
  let testTargetRule = $state<Rule | null>(null);
  let importOpen = $state(false);
  let importText = $state('');
  let importing = $state(false);
  let importError = $state('');
  let testForm = $state({ topic: '', priority: 3, tags: '' });
  let testing = $state(false);
  let testResult = $state<RuleTestMatch | null>(null);
  let testError = $state('');

  const enabledCount = $derived(rules.filter((rule) => rule.enabled).length);
  const outboundCount = $derived(rules.filter((rule) => rule.action_type !== 'topic').length);
  const headersDirty = $derived.by(() => {
    if (form.clearHeaders) return form.headerRows.length > 0;
    return (
      JSON.stringify(form.headerRows.map((row) => [row.name, row.value])) !== form.headersBaseline
    );
  });

  async function load(silent = false): Promise<void> {
    // status 是展示态而非重取依赖（原 React 函数式 setState），untrack 读。
    if (!silent && untrack(() => status) !== 'ready') status = 'loading';
    try {
      const [ruleData, topicData] = await Promise.all([listRules(), listTopics()]);
      rules = ruleData.rules;
      topics = topicData.topics;
      status = 'ready';
      error = '';
    } catch (err) {
      error = err instanceof Error ? err.message : t('rules.loadFailed');
      status = 'error';
    }
  }

  $effect(() => {
    void load();
  });

  function openCreate(): void {
    form = emptyForm();
    formError = '';
    editorOpen = true;
  }

  function openEdit(rule: Rule): void {
    form = formFromRule(rule);
    formError = '';
    editorOpen = true;
  }

  function patchForm(patch: Partial<RuleForm>): void {
    form = { ...form, ...patch };
  }

  function addHeader(): void {
    form = {
      ...form,
      headerRows: [
        ...form.headerRows,
        {
          key: `new-${Date.now()}-${form.headerRows.length}`,
          name: '',
          value: '',
          masked: false
        }
      ]
    };
  }

  function updateHeader(key: string, patch: Partial<HeaderRow>): void {
    form = {
      ...form,
      headerRows: form.headerRows.map((row) => (row.key === key ? { ...row, ...patch } : row))
    };
  }

  function removeHeader(key: string): void {
    form = { ...form, headerRows: form.headerRows.filter((row) => row.key !== key) };
  }

  function buildPayload(source: RuleForm, enabled: boolean): RulePayload | string {
    const name = source.name.trim();
    if (!name) return t('rules.err.nameRequired');
    const sourcePattern = source.sourcePattern.trim();
    if (!sourcePattern) return t('rules.err.sourceRequired');
    const payload: RulePayload = {
      name,
      enabled,
      source_pattern: sourcePattern,
      min_priority: source.minPriority,
      required_tags: parseTags(source.tags),
      action_type: source.actionType
    };
    if (source.actionType === 'topic') {
      const target = source.targetTopic.trim();
      if (!target) return t('rules.err.targetRequired');
      payload.target_topic = target;
    } else {
      const url = source.webhookUrl.trim();
      if (!url) {
        return source.actionType === 'apprise'
          ? t('rules.err.appriseRequired')
          : t('rules.err.webhookRequired');
      }
      payload.webhook_url = url;
      payload.method = source.actionType === 'apprise' ? 'POST' : source.method;
    }

    if (source.actionType !== 'topic') {
      if (source.actionType === 'webhook') {
        const secret = source.signingSecret.trim();
        if (source.clearSigningSecret) {
          payload.signing_secret = '';
        } else if (secret) {
          payload.signing_secret = secret;
        } else {
          payload.signing_secret = null;
        }
      } else {
        payload.signing_secret = null;
      }
      const dirty =
        source.clearHeaders ||
        JSON.stringify(source.headerRows.map((row) => [row.name, row.value])) !==
          source.headersBaseline;
      if (!dirty) {
        payload.headers = null;
      } else if (source.clearHeaders || source.headerRows.length === 0) {
        payload.headers = {};
      } else {
        const headers: Record<string, string> = {};
        for (const row of source.headerRows) {
          const headerName = row.name.trim();
          if (!headerName) return t('rules.err.headerNameRequired');
          if (!row.value || row.value === mask) {
            return t('rules.err.headerValueRequired', { name: headerName });
          }
          headers[headerName] = row.value;
        }
        payload.headers = headers;
      }
    }
    return payload;
  }

  async function handleSave(): Promise<void> {
    const currentId = form.id;
    const result = buildPayload(form, form.enabled);
    if (typeof result === 'string') {
      formError = result;
      return;
    }
    saving = true;
    formError = '';
    try {
      if (currentId === undefined) await createRule(result);
      else await updateRule(currentId, result);
      editorOpen = false;
      push(currentId === undefined ? t('rules.toast.created') : t('rules.toast.saved'), 'success');
      await load(true);
      notifyWorkspace();
    } catch (err) {
      formError = err instanceof Error ? err.message : t('rules.toast.saveFailed');
    } finally {
      saving = false;
    }
  }

  async function handleToggle(rule: Rule): Promise<void> {
    const result = buildPayload(formFromRule(rule), !rule.enabled);
    if (typeof result === 'string') {
      push(result, 'danger');
      return;
    }
    busyTarget = rule.id;
    try {
      const updated = await updateRule(rule.id, result);
      rules = rules.map((item) => (item.id === updated.id ? updated : item));
      push(updated.enabled ? t('rules.toast.enabled') : t('rules.toast.disabled'), 'success');
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.toggleFailed'), 'danger');
    } finally {
      busyTarget = null;
    }
  }

  async function handleTargetTest(rule: Rule): Promise<void> {
    busyTarget = rule.id;
    try {
      const result = await testRuleTarget(rule.id);
      if (result.success) {
        push(
          result.status_code
            ? t('rules.toast.targetOkStatus', { status: result.status_code })
            : t('rules.toast.targetOk'),
          'success'
        );
      } else if (result.status_code && result.error) {
        push(
          t('rules.toast.targetFailDetail', { status: result.status_code, error: result.error }),
          'danger'
        );
      } else if (result.status_code) {
        push(t('rules.toast.targetFailStatus', { status: result.status_code }), 'danger');
      } else if (result.error) {
        push(t('rules.toast.targetError', { error: result.error }), 'danger');
      } else {
        push(t('rules.toast.targetFail'), 'danger');
      }
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.targetFail'), 'danger');
    } finally {
      busyTarget = null;
    }
  }

  function openTestMatch(rule: Rule): void {
    testTargetRule = rule;
    testForm = { topic: topics[0]?.name ?? '', priority: 3, tags: '' };
    testResult = null;
    testError = '';
  }

  async function handleTestMatch(): Promise<void> {
    const target = testTargetRule;
    if (!target) return;
    if (!testForm.topic.trim()) {
      testError = t('rules.test.topicRequired');
      return;
    }
    testing = true;
    testError = '';
    try {
      const result = await testRuleMatch(target.id, {
        topic: testForm.topic.trim(),
        priority: testForm.priority,
        tags: parseTags(testForm.tags)
      });
      testResult = result;
    } catch (err) {
      testError = err instanceof Error ? err.message : t('rules.test.failed');
    } finally {
      testing = false;
    }
  }

  function openCopy(rule: Rule): void {
    const base = formFromRule(rule);
    form = {
      ...base,
      id: undefined,
      name: t('rules.copySuffix', { name: rule.name }).slice(0, 64),
      // 掩码无法还原，复制时清空请求头与签名密钥。
      headerRows: [],
      headersBaseline: '[]',
      clearHeaders: true,
      signingSecret: '',
      clearSigningSecret: false,
      signingConfigured: false
    };
    formError = '';
    editorOpen = true;
  }

  function handleExport(): void {
    const payload = rules.map((rule) => ({
      name: rule.name,
      enabled: rule.enabled,
      source_pattern: rule.source_pattern,
      min_priority: rule.min_priority,
      required_tags: rule.required_tags,
      action_type: rule.action_type,
      target_topic: rule.target_topic ?? '',
      webhook_url: rule.webhook_url ?? '',
      method: rule.method ?? 'POST'
    }));
    const blob = new Blob([JSON.stringify({ rules: payload }, null, 2)], {
      type: 'application/json'
    });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = 'chuanyan-rules.json';
    anchor.click();
    URL.revokeObjectURL(url);
    push(t('rules.toast.exported'), 'success');
  }

  async function handleImport(): Promise<void> {
    importError = '';
    let parsed: unknown;
    try {
      parsed = JSON.parse(importText);
    } catch {
      importError = t('rules.import.invalidJson');
      return;
    }
    const list = Array.isArray(parsed)
      ? parsed
      : parsed && typeof parsed === 'object' && Array.isArray((parsed as { rules?: unknown }).rules)
        ? (parsed as { rules: unknown[] }).rules
        : null;
    if (!list) {
      importError = t('rules.import.invalidShape');
      return;
    }
    importing = true;
    let created = 0;
    const failures: string[] = [];
    for (const entry of list) {
      if (!entry || typeof entry !== 'object') {
        failures.push(t('rules.import.notObject'));
        continue;
      }
      const item = entry as Record<string, unknown>;
      try {
        await createRule({
          name: String(item.name ?? ''),
          enabled: item.enabled === undefined ? true : Boolean(item.enabled),
          source_pattern: String(item.source_pattern ?? ''),
          min_priority: Number(item.min_priority ?? 1),
          required_tags: Array.isArray(item.required_tags) ? (item.required_tags as string[]) : [],
          action_type: (item.action_type as 'webhook' | 'apprise' | 'topic') ?? 'webhook',
          target_topic: item.target_topic ? String(item.target_topic) : undefined,
          webhook_url: item.webhook_url ? String(item.webhook_url) : undefined,
          method: item.method ? String(item.method) : undefined
        });
        created++;
      } catch (err) {
        failures.push(
          `${String(item.name ?? t('rules.import.unnamed'))}: ${
            err instanceof Error ? err.message : t('rules.import.failed')
          }`
        );
      }
    }
    importing = false;
    if (failures.length > 0) {
      importError = t('rules.import.summary', {
        created,
        failed: failures.length,
        details: failures.slice(0, 3).join('; ')
      });
    } else {
      importOpen = false;
      importText = '';
      push(t('rules.toast.imported', { count: created }), 'success');
    }
    await load(true);
    notifyWorkspace();
  }

  async function handleDelete(): Promise<void> {
    const target = deleteTarget;
    if (!target) return;
    deleting = true;
    try {
      await deleteRule(target.id);
      push(t('rules.toast.deleted', { name: target.name }), 'success');
      deleteTarget = null;
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.deleteFailed'), 'danger');
    } finally {
      deleting = false;
    }
  }
</script>

{#snippet headerActions()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={handleExport}
    disabled={rules.length === 0}
  >
    {t('rules.export')}
  </button>
  <button type="button" class="btn btn-secondary" onclick={() => (importOpen = true)}>
    {t('rules.import')}
  </button>
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => void load()}
    disabled={status === 'loading'}
  >
    <Icon name="Refresh" size={16} />
    {t('common.refresh')}
  </button>
  <button type="button" class="btn btn-primary" onclick={openCreate}>
    <Icon name="Plus" size={16} />
    {t('rules.new')}
  </button>
{/snippet}

{#snippet editorFooter()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => (editorOpen = false)}
    disabled={saving}
  >
    {t('common.cancel')}
  </button>
  <button type="button" class="btn btn-primary" onclick={() => void handleSave()} disabled={saving}>
    {saving
      ? t('common.saving')
      : form.id === undefined
        ? t('rules.editor.create')
        : t('rules.editor.save')}
  </button>
{/snippet}

{#snippet testFooter()}
  <button type="button" class="btn btn-secondary" onclick={() => (testTargetRule = null)}>
    {t('rules.test.close')}
  </button>
  <button
    type="button"
    class="btn btn-primary"
    onclick={() => void handleTestMatch()}
    disabled={testing}
  >
    {testing ? t('rules.test.running') : t('rules.test.start')}
  </button>
{/snippet}

{#snippet importFooter()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => (importOpen = false)}
    disabled={importing}
  >
    {t('common.cancel')}
  </button>
  <button
    type="button"
    class="btn btn-primary"
    onclick={() => void handleImport()}
    disabled={importing || !importText.trim()}
  >
    {importing ? t('rules.import.running') : t('rules.import')}
  </button>
{/snippet}

<div class="page">
  <PageHeader
    kicker={t('rules.eyebrow')}
    title={t('rules.title')}
    description={t('rules.description')}
  >
    {#snippet actions()}
      {@render headerActions()}
    {/snippet}
  </PageHeader>

  <div class="stat-grid stat-grid--3">
    <div class="stat-card">
      <span class="mono stat-label">{t('rules.stat.rules')}</span>
      <span class="stat-value">{rules.length}</span>
      <span class="stat-hint">{t('rules.stat.rulesHint')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('rules.stat.enabled')}</span>
      <span class="stat-value">{enabledCount}</span>
      <span class="stat-hint">{t('rules.stat.enabledHint')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('rules.stat.outbound')}</span>
      <span class="stat-value">{outboundCount}</span>
      <span class="stat-hint">{t('rules.stat.outboundHint')}</span>
    </div>
  </div>

  {#if status === 'error'}
    <InlineError message={error} onRetry={() => void load()} />
  {:else if status === 'loading'}
    <div class="admin-list" aria-hidden="true">
      {#each Array.from({ length: 3 }) as _, index (index)}
        <div class="admin-row admin-row--skeleton">
          <Skeleton width="36%" />
          <Skeleton width="60%" />
        </div>
      {/each}
    </div>
  {:else if rules.length === 0}
    <section class="panel empty-signal">
      <div class="signal-orbit">
        <span class="orbit orbit-a"></span>
        <span class="orbit orbit-b"></span>
        <span class="pending-core"><Icon name="Branch" size={24} /></span>
      </div>
      <h2>{t('rules.empty.title')}</h2>
      <p>{t('rules.empty.body')}</p>
      <div class="empty-actions">
        <button type="button" class="btn btn-primary" onclick={openCreate}>
          {t('rules.empty.action')}
        </button>
      </div>
    </section>
  {:else}
    <div class="admin-list">
      {#each rules as rule (rule.id)}
        <article class="panel rule-card{rule.enabled ? '' : ' is-disabled'}">
          <div class="rule-main">
            <div class="rule-title">
              <span class="status-dot{rule.enabled ? ' is-live' : ''}"></span>
              <h3>{rule.name}</h3>
              <span class="badge status-badge {rule.enabled ? 'is-success' : 'is-idle'}">
                {rule.enabled ? t('rules.enabled') : t('rules.disabled')}
              </span>
              <span class="chip mono action-chip is-{rule.action_type}">
                {rule.action_type === 'topic'
                  ? t('rules.kind.topic')
                  : rule.action_type === 'apprise'
                    ? t('rules.kind.apprise')
                    : t('rules.kind.webhook')}
              </span>
            </div>
            <p class="rule-flow">
              <span class="mono">{rule.source_pattern}</span>
              <Icon name="Copy" size={14} />
              <span class="mono">
                {rule.action_type === 'topic' ? `#${rule.target_topic}` : ruleSummary(rule)}
              </span>
            </p>
            <div class="rule-meta">
              <span class="meta-inline">
                {t('rules.minPriority', { priority: rule.min_priority })}
              </span>
              {#if rule.required_tags.length > 0}
                {#each rule.required_tags as tag (tag)}
                  <span class="tag-chip">{tag}</span>
                {/each}
              {:else}
                <span class="meta-inline">{t('rules.anyTags')}</span>
              {/if}
              {#if rule.headers_configured}
                <span class="chip mono">{t('rules.encryptedHeaders')}</span>
              {/if}
              <span class="meta-inline">
                {t('rules.updatedAt', { time: formatRelative(rule.updated_at) })}
              </span>
            </div>
          </div>
          <div class="rule-actions">
            <label
              class="switch"
              title={rule.enabled ? t('rules.toggle.disable') : t('rules.toggle.enable')}
            >
              <input
                type="checkbox"
                checked={rule.enabled}
                disabled={busyTarget === rule.id}
                onchange={() => void handleToggle(rule)}
              />
              <span class="switch-track" aria-hidden="true">
                <span class="switch-thumb"></span>
              </span>
              <span class="switch-label">
                {rule.enabled ? t('rules.toggleLabel.enabled') : t('rules.toggleLabel.disabled')}
              </span>
            </label>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              onclick={() => openTestMatch(rule)}
            >
              {t('rules.testMatch')}
            </button>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              onclick={() => void handleTargetTest(rule)}
              disabled={busyTarget === rule.id}
            >
              <Icon name="Play" size={14} />
              {t('rules.testTarget')}
            </button>
            <button
              type="button"
              class="icon-button"
              onclick={() => openCopy(rule)}
              aria-label={t('rules.copy')}
              title={t('rules.copy')}
            >
              <Icon name="Copy" size={16} />
            </button>
            <button
              type="button"
              class="icon-button"
              onclick={() => openEdit(rule)}
              aria-label={t('rules.edit')}
              title={t('rules.edit')}
            >
              <Icon name="Pencil" size={16} />
            </button>
            <button
              type="button"
              class="icon-button icon-danger"
              onclick={() => (deleteTarget = rule)}
              aria-label={t('rules.delete')}
              title={t('rules.delete')}
            >
              <Icon name="Trash" size={16} />
            </button>
          </div>
        </article>
      {/each}
    </div>
  {/if}

  <Dialog
    open={editorOpen}
    eyebrow={form.id === undefined ? t('rules.editor.newEyebrow') : t('rules.editor.editEyebrow')}
    title={form.id === undefined
      ? t('rules.editor.newTitle')
      : t('rules.editor.editTitle', { name: form.name || t('rules.title') })}
    description={t('rules.editor.description')}
    onClose={() => {
      if (!saving) editorOpen = false;
    }}
    footer={editorFooter}
  >
    <div class="form-grid">
      <div class="form-row">
        <label class="field">
          <span class="field-label">{t('rules.editor.name')}</span>
          <input
            class="input"
            bind:value={form.name}
            maxlength="64"
            placeholder={t('rules.editor.namePlaceholder')}
          />
        </label>
        <label class="checkbox-field rule-enabled-field">
          <input
            type="checkbox"
            checked={form.enabled}
            onchange={(event) => patchForm({ enabled: (event.target as HTMLInputElement).checked })}
          />
          {t('rules.editor.enableNow')}
        </label>
      </div>

      <div class="form-row">
        <label class="field">
          <span class="field-label">{t('rules.editor.source')}</span>
          <input
            class="input"
            bind:value={form.sourcePattern}
            placeholder={t('rules.editor.sourcePlaceholder')}
          />
          <span class="field-hint">{t('rules.editor.sourceHint')}</span>
        </label>
        <label class="field">
          <span class="field-label">{t('rules.editor.minPriority')}</span>
          <select
            class="input"
            value={form.minPriority}
            onchange={(event) =>
              patchForm({ minPriority: Number((event.target as HTMLSelectElement).value) })}
          >
            {#each [1, 2, 3, 4, 5] as value (value)}
              <option {value}>{t('rules.editor.minPriorityOption', { value })}</option>
            {/each}
          </select>
        </label>
      </div>

      <label class="field">
        <span class="field-label">{t('rules.editor.tags')}</span>
        <input
          class="input"
          bind:value={form.tags}
          placeholder={t('rules.editor.tagsPlaceholder')}
        />
        <span class="field-hint">{t('rules.editor.tagsHint')}</span>
      </label>

      <div class="field">
        <span class="field-label">{t('rules.editor.destination')}</span>
        <div class="segmented" role="tablist" aria-label={t('rules.editor.actionAria')}>
          <button
            type="button"
            role="tab"
            aria-selected={form.actionType === 'webhook'}
            class="segment{form.actionType === 'webhook' ? ' is-active' : ''}"
            onclick={() => patchForm({ actionType: 'webhook' })}
          >
            {t('rules.editor.actionWebhook')}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={form.actionType === 'apprise'}
            class="segment{form.actionType === 'apprise' ? ' is-active' : ''}"
            onclick={() => patchForm({ actionType: 'apprise' })}
          >
            {t('rules.editor.actionApprise')}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={form.actionType === 'topic'}
            class="segment{form.actionType === 'topic' ? ' is-active' : ''}"
            onclick={() => patchForm({ actionType: 'topic' })}
          >
            {t('rules.editor.actionTopic')}
          </button>
        </div>
      </div>

      {#if form.actionType === 'topic'}
        <label class="field">
          <span class="field-label">{t('rules.editor.targetTopic')}</span>
          <input
            class="input"
            list="chuanyan-rule-topics"
            bind:value={form.targetTopic}
            placeholder="mirror-builds"
          />
          <datalist id="chuanyan-rule-topics">
            {#each topics as topic (topic.name)}
              <option value={topic.name}></option>
            {/each}
          </datalist>
        </label>
      {:else}
        <div class="form-row rule-webhook-row">
          <label class="field">
            <span class="field-label">
              {form.actionType === 'apprise'
                ? t('rules.editor.appriseUrl')
                : t('rules.editor.webhookUrl')}
            </span>
            <input
              class="input"
              bind:value={form.webhookUrl}
              placeholder={form.actionType === 'apprise'
                ? 'https://apprise.example.com/notify/chuanyan'
                : 'https://example.com/hooks/chuanyan'}
            />
          </label>
          {#if form.actionType === 'webhook'}
            <label class="field">
              <span class="field-label">{t('rules.editor.method')}</span>
              <select class="input" bind:value={form.method}>
                {#each methodOptions as method (method)}
                  <option value={method}>{method}</option>
                {/each}
              </select>
            </label>
          {/if}
        </div>

        <div class="field">
          <div class="header-head">
            <span class="field-label">{t('rules.editor.headers')}</span>
            <button type="button" class="text-button" onclick={addHeader}>
              <Icon name="Plus" size={14} />
              {t('rules.editor.addHeader')}
            </button>
          </div>
          {#if form.headerRows.length === 0}
            <p class="field-hint">{t('rules.editor.noHeaders')}</p>
          {:else}
            <div class="header-rows">
              {#each form.headerRows as row (row.key)}
                <div class="header-row">
                  <input
                    class="input"
                    value={row.name}
                    placeholder={t('rules.editor.headerNamePlaceholder')}
                    aria-label={t('rules.editor.headers')}
                    oninput={(event) =>
                      updateHeader(row.key, { name: (event.target as HTMLInputElement).value })}
                  />
                  <input
                    class="input"
                    value={row.value}
                    placeholder={row.masked
                      ? t('rules.editor.headerMaskedPlaceholder')
                      : t('rules.editor.headerValuePlaceholder')}
                    aria-label={t('rules.editor.headerValueAria', {
                      name: row.name || t('rules.editor.headers')
                    })}
                    // 掩码只作占位语义：聚焦时全选，输入即整体替换，避免拼出“掩码+字符”的假值。
                    onfocus={(event) => {
                      if (row.masked) (event.target as HTMLInputElement).select();
                    }}
                    oninput={(event) =>
                      updateHeader(row.key, {
                        value: (event.target as HTMLInputElement).value,
                        masked: false
                      })}
                  />
                  <button
                    type="button"
                    class="icon-button icon-danger"
                    onclick={() => removeHeader(row.key)}
                    aria-label={t('rules.editor.deleteHeader')}
                  >
                    <Icon name="Trash" size={15} />
                  </button>
                </div>
              {/each}
            </div>
          {/if}
          {#if form.headerRows.some((row) => row.masked)}
            <p class="form-notice">
              <Icon name="Copy" size={15} />
              {t('rules.editor.maskedNotice')}
            </p>
          {/if}
          {#if form.headerRows.length > 0}
            <label class="checkbox-field">
              <input
                type="checkbox"
                checked={form.clearHeaders}
                onchange={(event) =>
                  patchForm({ clearHeaders: (event.target as HTMLInputElement).checked })}
              />
              {t('rules.editor.clearHeaders')}
            </label>
          {/if}
          {#if headersDirty}
            <span class="field-hint">{t('rules.editor.headersDirty')}</span>
          {/if}
        </div>

        {#if form.actionType === 'webhook'}
          <div class="field">
            <span class="field-label">{t('rules.editor.signing')}</span>
            <input
              class="input"
              type="password"
              autocomplete="new-password"
              value={form.signingSecret}
              placeholder={form.signingConfigured
                ? t('rules.editor.signingExisting')
                : t('rules.editor.signingNew')}
              aria-label={t('rules.editor.signingAria')}
              oninput={(event) =>
                patchForm({
                  signingSecret: (event.target as HTMLInputElement).value,
                  clearSigningSecret: false
                })}
            />
            <span class="field-hint">{t('rules.editor.signingHint')}</span>
            {#if form.signingConfigured}
              <label class="checkbox-field">
                <input
                  type="checkbox"
                  checked={form.clearSigningSecret}
                  onchange={(event) =>
                    patchForm({
                      clearSigningSecret: (event.target as HTMLInputElement).checked,
                      signingSecret: ''
                    })}
                />
                {t('rules.editor.clearSigning')}
              </label>
            {/if}
          </div>
        {/if}
      {/if}

      {#if formError}
        <p class="form-error">{formError}</p>
      {/if}
    </div>
  </Dialog>

  <Dialog
    open={Boolean(testTargetRule)}
    eyebrow={t('rules.test.eyebrow')}
    title={t('rules.test.title', { name: testTargetRule?.name ?? '' })}
    description={t('rules.test.description')}
    onClose={() => (testTargetRule = null)}
    size="sm"
    footer={testFooter}
  >
    <div class="form-grid">
      <label class="field">
        <span class="field-label">{t('rules.test.topic')}</span>
        <input
          class="input"
          list="chuanyan-rule-topics"
          bind:value={testForm.topic}
          placeholder="service-build"
        />
      </label>
      <div class="form-row">
        <label class="field">
          <span class="field-label">{t('rules.test.priority')}</span>
          <select
            class="input"
            value={testForm.priority}
            onchange={(event) =>
              (testForm = {
                ...testForm,
                priority: Number((event.target as HTMLSelectElement).value)
              })}
          >
            {#each [1, 2, 3, 4, 5] as value (value)}
              <option {value}>P{value}</option>
            {/each}
          </select>
        </label>
        <label class="field">
          <span class="field-label">{t('rules.test.tags')}</span>
          <input class="input" bind:value={testForm.tags} placeholder="deploy, critical" />
        </label>
      </div>
      {#if testResult}
        <div class="test-result{testResult.matched ? ' is-matched' : ' is-missed'}">
          <strong>{testResult.matched ? t('rules.test.matched') : t('rules.test.missed')}</strong>
          <p>{testResult.reason || t('rules.test.noReason')}</p>
        </div>
      {/if}
      {#if testError}
        <p class="form-error">{testError}</p>
      {/if}
    </div>
  </Dialog>

  <Dialog
    open={importOpen}
    eyebrow={t('rules.import.eyebrow')}
    title={t('rules.import.title')}
    description={t('rules.import.description')}
    onClose={() => {
      if (!importing) importOpen = false;
    }}
    footer={importFooter}
  >
    <label class="field">
      <span class="field-label">{t('rules.import.label')}</span>
      <textarea
        class="input mono"
        rows="10"
        bind:value={importText}
        placeholder={'{"rules": [{"name": "forward", "source_pattern": "alerts", "action_type": "topic", "target_topic": "digest"}]}'}
      ></textarea>
    </label>
    {#if importError}
      <p class="form-error">{importError}</p>
    {/if}
  </Dialog>

  <ConfirmDialog
    open={Boolean(deleteTarget)}
    eyebrow={t('rules.delete.eyebrow')}
    title={t('rules.delete.title', { name: deleteTarget?.name ?? '' })}
    description={t('rules.delete.body')}
    confirmLabel={t('rules.delete.confirm')}
    danger
    busy={deleting}
    onCancel={() => (deleteTarget = null)}
    onConfirm={() => void handleDelete()}
  />

  <ToastViewport toast={toasts.item} />
</div>
