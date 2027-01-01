<script lang="ts">
  import { untrack } from 'svelte';
  import { createToken, listTokens, listTopics, revokeToken } from '../../api/admin';
  import type { TokenCreated, TokenMeta, TopicSummary } from '../../api/types';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import InlineError from '../../lib/components/InlineError.svelte';
  import PageHeader from '../../lib/components/PageHeader.svelte';
  import Skeleton from '../../lib/components/Skeleton.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import { notifyWorkspace } from '../../lib/event-stream.svelte';
  import { formatAbsolute, formatRelative } from '../../lib/format';
  import { t } from '../../lib/i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import { createToast } from '../../lib/toast.svelte';

  const toasts = createToast();
  const push = toasts.push;

  const permissionOptions: Array<{ value: string; labelKey: MessageKey; hintKey: MessageKey }> = [
    {
      value: 'publish',
      labelKey: 'tokens.permission.publish',
      hintKey: 'tokens.permission.publishHint'
    },
    {
      value: 'subscribe',
      labelKey: 'tokens.permission.subscribe',
      hintKey: 'tokens.permission.subscribeHint'
    }
  ];

  type SampleKind = 'curl' | 'apprise' | 'json';

  const sampleTabs: Array<{ value: SampleKind; labelKey: MessageKey; hintKey: MessageKey }> = [
    { value: 'curl', labelKey: 'tokens.sample.curl', hintKey: 'tokens.sample.curlHint' },
    { value: 'apprise', labelKey: 'tokens.sample.apprise', hintKey: 'tokens.sample.appriseHint' },
    { value: 'json', labelKey: 'tokens.sample.json', hintKey: 'tokens.sample.jsonHint' }
  ];

  async function copyText(value: string): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(value);
      return true;
    } catch {
      try {
        const area = document.createElement('textarea');
        area.value = value;
        area.setAttribute('readonly', 'true');
        area.style.position = 'fixed';
        area.style.opacity = '0';
        document.body.appendChild(area);
        area.select();
        const copied = document.execCommand('copy');
        document.body.removeChild(area);
        return copied;
      } catch {
        return false;
      }
    }
  }

  function buildSamples(token: string, topic: string): Record<SampleKind, string> {
    const base = window.location.origin;
    const host = window.location.host;
    const appriseScheme = window.location.protocol === 'https:' ? 'chuanyans' : 'chuanyan';
    const sampleTitle = t('tokens.sample.title');
    const sampleBody = t('tokens.sample.body');
    const jsonBody = JSON.stringify(
      {
        topic,
        title: sampleTitle,
        message: sampleBody
      },
      null,
      2
    );
    return {
      curl: [
        `curl -X POST '${base}/' \\`,
        `  -H 'Authorization: Bearer ${token}' \\`,
        `  -H 'Content-Type: application/json' \\`,
        `  -H 'X-Priority: high' \\`,
        `  -H 'X-Tags: chuanyan' \\`,
        `  -d '${jsonBody.replace(/\n/g, '')}'`
      ].join('\n'),
      apprise: [
        `apprise -t "${sampleTitle}" \\`,
        `  -b "${sampleBody}" \\`,
        `  "${appriseScheme}://${host}/${topic}?token=${token}"`
      ].join('\n'),
      json: `POST ${base}/  ·  Authorization: Bearer ${token}\nX-Priority: high  ·  X-Tags: chuanyan\n\n${jsonBody}`
    };
  }

  interface CreateState {
    name: string;
    permissions: string[];
    patterns: string;
    exampleTopic: string;
  }

  function emptyCreate(exampleTopic: string): CreateState {
    return { name: '', permissions: ['publish'], patterns: exampleTopic || '*', exampleTopic };
  }

  let tokens = $state<TokenMeta[]>([]);
  let topics = $state<TopicSummary[]>([]);
  let status = $state<'loading' | 'ready' | 'error'>('loading');
  let error = $state('');
  let createOpen = $state(false);
  let form = $state<CreateState>(emptyCreate(''));
  let creating = $state(false);
  let formError = $state('');
  let secret = $state<TokenCreated | null>(null);
  let confirmCloseSecret = $state(false);
  let sampleTopic = $state('');
  let sampleTab = $state<SampleKind>('curl');
  let revokeTarget = $state<TokenMeta | null>(null);
  let revoking = $state(false);

  const activeTokens = $derived(tokens.filter((token) => !token.revoked_at));
  const samples = $derived(secret ? buildSamples(secret.token, sampleTopic || 'demo') : null);

  async function load(silent = false): Promise<TopicSummary[]> {
    // status 是展示态而非重取依赖（原 React 函数式 setState），untrack 读。
    if (!silent && untrack(() => status) !== 'ready') status = 'loading';
    try {
      const [tokenData, topicData] = await Promise.all([listTokens(), listTopics()]);
      tokens = tokenData.tokens;
      topics = topicData.topics;
      status = 'ready';
      error = '';
      return topicData.topics;
    } catch (err) {
      error = err instanceof Error ? err.message : t('tokens.loadFailed');
      status = 'error';
      return [];
    }
  }

  $effect(() => {
    void load().then((items) => {
      if (items.length > 0) {
        form = form.exampleTopic ? form : emptyCreate(items[0].name);
      }
    });
  });

  function openCreate(): void {
    const preferred = topics[0]?.name ?? '';
    form = emptyCreate(preferred);
    formError = '';
    createOpen = true;
  }

  function togglePermission(value: string): void {
    const has = form.permissions.includes(value);
    form = {
      ...form,
      permissions: has
        ? form.permissions.filter((item) => item !== value)
        : [...form.permissions, value]
    };
  }

  async function handleCreate(): Promise<void> {
    const name = form.name.trim();
    const patterns = form.patterns
      .split(/[\s,，]+/)
      .map((item) => item.trim())
      .filter(Boolean);
    if (!name) {
      formError = t('tokens.toast.nameRequired');
      return;
    }
    if (form.permissions.length === 0) {
      formError = t('tokens.toast.permissionRequired');
      return;
    }
    if (patterns.length === 0) {
      formError = t('tokens.toast.patternRequired');
      return;
    }
    creating = true;
    formError = '';
    try {
      const created = await createToken({
        name,
        permissions: form.permissions,
        topic_patterns: patterns
      });
      createOpen = false;
      secret = created;
      sampleTopic = form.exampleTopic || patterns[0].replace(/\*$/, '') || 'demo';
      sampleTab = 'curl';
      await load(true);
      push(t('tokens.toast.created'), 'success');
      notifyWorkspace();
    } catch (err) {
      formError = err instanceof Error ? err.message : t('tokens.toast.createFailed');
    } finally {
      creating = false;
    }
  }

  function copySecretToken(): void {
    const current = secret;
    if (current) void handleCopy(current.token, 'tokens.toast.copiedToken');
  }

  async function handleCopy(value: string, successKey: MessageKey): Promise<void> {
    const ok = await copyText(value);
    push(ok ? t(successKey) : t('common.copyFailed'), ok ? 'success' : 'danger');
  }

  async function handleRevoke(): Promise<void> {
    const target = revokeTarget;
    if (!target) return;
    revoking = true;
    try {
      await revokeToken(target.id);
      push(t('tokens.toast.revoked', { name: target.name }), 'success');
      revokeTarget = null;
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('tokens.toast.revokeFailed'), 'danger');
    } finally {
      revoking = false;
    }
  }
</script>

{#snippet headerActions()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => void load()}
    disabled={status === 'loading'}
  >
    <Icon name="Refresh" size={16} />
    {t('tokens.refresh')}
  </button>
  <button type="button" class="btn btn-primary" onclick={openCreate}>
    <Icon name="Key" size={16} />
    {t('tokens.create')}
  </button>
{/snippet}

{#snippet createFooter()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => (createOpen = false)}
    disabled={creating}
  >
    {t('common.cancel')}
  </button>
  <button
    type="button"
    class="btn btn-primary"
    onclick={() => void handleCreate()}
    disabled={creating}
  >
    {creating ? t('common.creating') : t('tokens.create')}
  </button>
{/snippet}

{#snippet secretFooter()}
  <button
    type="button"
    class="btn btn-primary"
    onclick={() => {
      secret = null;
      sampleTopic = '';
    }}
  >
    {t('tokens.secret.savedClose')}
  </button>
{/snippet}

<div class="page">
  <PageHeader
    kicker={t('tokens.eyebrow')}
    title={t('tokens.title')}
    description={t('tokens.description')}
  >
    {#snippet actions()}
      {@render headerActions()}
    {/snippet}
  </PageHeader>

  <section class="panel access-guide">
    <div class="access-guide-head">
      <span class="mono eyebrow">{t('tokens.guide.eyebrow')}</span>
      <h2>{t('tokens.guide.title')}</h2>
      <p>{t('tokens.guide.body')}</p>
    </div>
    <ol class="access-steps">
      <li>
        <span class="mono">01</span>
        <div>
          <strong>{t('tokens.guide.step1')}</strong>
          <p>{t('tokens.guide.step1Body')}</p>
        </div>
      </li>
      <li>
        <span class="mono">02</span>
        <div>
          <strong>{t('tokens.guide.step2')}</strong>
          <p>{t('tokens.guide.step2Body')}</p>
        </div>
      </li>
      <li>
        <span class="mono">03</span>
        <div>
          <strong>{t('tokens.guide.step3')}</strong>
          <p>{t('tokens.guide.step3Body')}</p>
        </div>
      </li>
    </ol>
  </section>

  {#if status === 'error'}
    <InlineError message={error} onRetry={() => void load()} />
  {:else if status === 'loading'}
    <div class="admin-list" aria-hidden="true">
      {#each Array.from({ length: 3 }) as _, index (index)}
        <div class="admin-row admin-row--skeleton">
          <Skeleton width="30%" />
          <Skeleton width="58%" />
        </div>
      {/each}
    </div>
  {:else if tokens.length === 0}
    <section class="panel empty-signal">
      <div class="signal-orbit">
        <span class="orbit orbit-a"></span>
        <span class="orbit orbit-b"></span>
        <span class="pending-core"><Icon name="Key" size={24} /></span>
      </div>
      <h2>{t('tokens.empty.title')}</h2>
      <p>{t('tokens.empty.body')}</p>
      <div class="empty-actions">
        <button type="button" class="btn btn-primary" onclick={openCreate}>
          {t('tokens.empty.action')}
        </button>
      </div>
    </section>
  {:else}
    <div class="list-section-head">
      <h2>{t('tokens.list.title')}</h2>
      <span class="mono">
        {t('tokens.list.count', {
          active: activeTokens.length,
          revoked: tokens.length - activeTokens.length
        })}
      </span>
    </div>
    <div class="admin-list">
      {#each tokens as token (token.id)}
        <article class="panel token-card{token.revoked_at ? ' is-revoked' : ''}">
          <div class="token-main">
            <span class="token-icon" aria-hidden="true"><Icon name="Key" size={18} /></span>
            <div class="token-copy">
              <div class="token-title">
                <h3>{token.name}</h3>
                {#if token.is_admin}
                  <span class="badge badge-signal">{t('tokens.badge.admin')}</span>
                {:else if token.revoked_at}
                  <span class="badge status-badge is-dead">{t('tokens.badge.revoked')}</span>
                {:else}
                  <span class="badge status-badge is-success">{t('tokens.badge.valid')}</span>
                {/if}
              </div>
              <span class="mono token-prefix">{token.prefix}…</span>
              <div class="token-meta">
                <div class="permission-chips">
                  {#each token.permissions as permission (permission)}
                    <span class="chip mono">{permission}</span>
                  {/each}
                  {#each token.topic_patterns as pattern (pattern)}
                    <span class="chip mono chip-pattern">{pattern}</span>
                  {/each}
                </div>
                <span class="meta-inline">
                  {t('tokens.createdAt', { time: formatAbsolute(token.created_at) })}
                </span>
                <span class="meta-inline">
                  {token.last_used_at
                    ? t('tokens.lastUsed', { time: formatRelative(token.last_used_at) })
                    : t('tokens.neverUsed')}
                </span>
              </div>
            </div>
          </div>
          <div class="token-actions">
            <button
              type="button"
              class="btn btn-danger-ghost"
              onclick={() => (revokeTarget = token)}
              disabled={token.is_admin || Boolean(token.revoked_at)}
            >
              <Icon name="Trash" size={15} />
              {t('tokens.revoke')}
            </button>
          </div>
        </article>
      {/each}
    </div>
  {/if}

  <Dialog
    open={createOpen}
    eyebrow={t('tokens.form.eyebrow')}
    title={t('tokens.form.title')}
    description={t('tokens.form.description')}
    onClose={() => {
      if (!creating) createOpen = false;
    }}
    footer={createFooter}
  >
    <div class="form-grid">
      <label class="field">
        <span class="field-label">{t('tokens.form.name')}</span>
        <input
          class="input"
          bind:value={form.name}
          maxlength="64"
          placeholder={t('tokens.form.namePlaceholder')}
        />
      </label>
      <div class="field">
        <span class="field-label">{t('tokens.form.permission')}</span>
        <div class="choice-grid">
          {#each permissionOptions as option (option.value)}
            <label class="choice{form.permissions.includes(option.value) ? ' is-selected' : ''}">
              <input
                type="checkbox"
                checked={form.permissions.includes(option.value)}
                onchange={() => togglePermission(option.value)}
              />
              <span>
                <strong>{t(option.labelKey)}</strong>
                <small>{t(option.hintKey)}</small>
              </span>
            </label>
          {/each}
        </div>
      </div>
      <label class="field">
        <span class="field-label">{t('tokens.form.patterns')}</span>
        <input
          class="input"
          bind:value={form.patterns}
          placeholder={t('tokens.form.patternsPlaceholder')}
        />
        <span class="field-hint">{t('tokens.form.patternsHint')}</span>
      </label>
      <label class="field">
        <span class="field-label">{t('tokens.form.exampleTopic')}</span>
        <input
          class="input"
          list="chuanyan-topic-options"
          bind:value={form.exampleTopic}
          placeholder="demo"
        />
        <datalist id="chuanyan-topic-options">
          {#each topics as topic (topic.name)}
            <option value={topic.name}></option>
          {/each}
        </datalist>
        <span class="field-hint">{t('tokens.form.exampleTopicHint')}</span>
      </label>
      {#if form.permissions.length > 0 && !form.permissions.includes('publish')}
        <p class="form-notice">
          <Icon name="Shield" size={15} />
          {t('tokens.form.noPublish')}
        </p>
      {/if}
      {#if formError}
        <p class="form-error">{formError}</p>
      {/if}
    </div>
  </Dialog>

  <Dialog
    open={Boolean(secret)}
    eyebrow={t('tokens.secret.eyebrow')}
    title={t('tokens.secret.title')}
    description={t('tokens.secret.description')}
    onClose={() => (confirmCloseSecret = true)}
    footer={secretFooter}
  >
    {#if secret && samples}
      <div class="secret-body">
        <div class="secret-value">
          <code class="mono">{secret.token}</code>
          <button type="button" class="btn btn-secondary" onclick={copySecretToken}>
            <Icon name="Copy" size={15} />
            {t('tokens.secret.copy')}
          </button>
        </div>
        <p class="form-notice">
          <Icon name="Shield" size={15} />
          {t('tokens.secret.warning', { name: secret.name })}
        </p>

        <div class="sample-head">
          <span class="mono eyebrow">{t('tokens.secret.ready')}</span>
          <label class="sample-topic">
            <span>{t('tokens.secret.exampleTopic')}</span>
            <input class="input" list="chuanyan-topic-options" bind:value={sampleTopic} />
          </label>
        </div>
        <div class="segmented sample-tabs" role="tablist" aria-label={t('tokens.secret.tabsAria')}>
          {#each sampleTabs as tab (tab.value)}
            <button
              type="button"
              role="tab"
              aria-selected={sampleTab === tab.value}
              class="segment{sampleTab === tab.value ? ' is-active' : ''}"
              onclick={() => (sampleTab = tab.value)}
              title={t(tab.hintKey)}
            >
              {t(tab.labelKey)}
            </button>
          {/each}
        </div>
        <div class="sample-block">
          <pre class="command-block">{samples[sampleTab]}</pre>
          <button
            type="button"
            class="btn btn-secondary sample-copy"
            onclick={() => void handleCopy(samples[sampleTab], 'tokens.toast.copiedSample')}
          >
            <Icon name="Copy" size={15} />
            {t('tokens.secret.copySample')}
          </button>
        </div>
        <p class="field-hint">{t('tokens.secret.sampleHint')}</p>
      </div>
    {/if}
  </Dialog>

  <ConfirmDialog
    open={Boolean(revokeTarget)}
    eyebrow={t('tokens.revoke.eyebrow')}
    title={t('tokens.revoke.title', { name: revokeTarget?.name ?? '' })}
    description={t('tokens.revoke.body')}
    confirmLabel={t('tokens.revoke.confirm')}
    danger
    busy={revoking}
    onCancel={() => (revokeTarget = null)}
    onConfirm={() => void handleRevoke()}
  />

  <ConfirmDialog
    open={confirmCloseSecret}
    title={t('tokens.closeSecret.title')}
    description={t('tokens.closeSecret.body')}
    confirmLabel={t('tokens.closeSecret.confirm')}
    danger
    onCancel={() => (confirmCloseSecret = false)}
    onConfirm={() => {
      confirmCloseSecret = false;
      secret = null;
      sampleTopic = '';
    }}
  />

  <ToastViewport toast={toasts.item} />
</div>
