// 登录会话状态（替代 AuthProvider）：token 由同源 Cookie 承担，这里只管
// /auth/me 会话与离线兜底缓存。
import { ApiError, apiRequest } from '../api/client';
import type { LoginResponse, MeResponse, SessionUser } from '../api/types';
import { translate } from '../i18n/messages';

export type AuthStatus = 'loading' | 'authenticated' | 'anonymous' | 'error';

// 离线兜底：/auth/me 网络不可达时用上次会话的用户信息继续只读浏览（仅清 401/403 与登出）
const SESSION_USER_KEY = 'chuanyan.session.user';

function persistUser(user: SessionUser | null): void {
  try {
    if (user) {
      localStorage.setItem(SESSION_USER_KEY, JSON.stringify(user));
    } else {
      localStorage.removeItem(SESSION_USER_KEY);
    }
  } catch {
    // 存储不可用时退化为纯内存会话
  }
}

function readCachedUser(): SessionUser | null {
  try {
    const raw = localStorage.getItem(SESSION_USER_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<SessionUser>;
    if (!parsed || typeof parsed.name !== 'string') return null;
    return {
      name: parsed.name,
      isAdmin: Boolean(parsed.isAdmin),
      permissions: Array.isArray(parsed.permissions) ? parsed.permissions.map(String) : [],
      topicPatterns: Array.isArray(parsed.topicPatterns) ? parsed.topicPatterns.map(String) : []
    };
  } catch {
    return null;
  }
}

function mapUser(me: MeResponse): SessionUser {
  return {
    name: me.name || translate('auth.defaultAdmin'),
    isAdmin: Boolean(me.is_admin),
    permissions: Array.isArray(me.permissions) ? me.permissions : [],
    topicPatterns: Array.isArray(me.topic_patterns) ? me.topic_patterns : []
  };
}

class AuthStore {
  status = $state<AuthStatus>('loading');
  user = $state<SessionUser | null>(null);
  error = $state('');

  constructor() {
    void this.loadSession(false);
    window.addEventListener('chuanyan:unauthorized', this.#onUnauthorized);
  }

  #onUnauthorized = () => {
    persistUser(null);
    if (this.status === 'anonymous') return;
    this.status = 'anonymous';
    this.user = null;
    this.error = '';
  };

  async loadSession(showLoading: boolean): Promise<void> {
    if (showLoading) {
      this.status = 'loading';
      this.user = null;
      this.error = '';
    }
    try {
      const me = await apiRequest<MeResponse>('/auth/me');
      const user = mapUser(me);
      persistUser(user);
      this.status = 'authenticated';
      this.user = user;
      this.error = '';
    } catch (error) {
      if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
        persistUser(null);
        this.status = 'anonymous';
        this.user = null;
        this.error = '';
        return;
      }
      // 离线/超时/服务不可达：保留上次会话，继续浏览本地缓存的数据
      const cached = readCachedUser();
      if (cached) {
        this.status = 'authenticated';
        this.user = cached;
        this.error = '';
        return;
      }
      this.status = 'error';
      this.user = null;
      this.error = error instanceof Error ? error.message : translate('auth.sessionFailed');
    }
  }

  async login(token: string): Promise<void> {
    await apiRequest<LoginResponse>('/auth/login', {
      method: 'POST',
      json: { token }
    });
    try {
      const me = await apiRequest<MeResponse>('/auth/me');
      const user = mapUser(me);
      persistUser(user);
      this.status = 'authenticated';
      this.user = user;
      this.error = '';
    } catch (error) {
      persistUser(null);
      this.status = 'anonymous';
      this.user = null;
      this.error = '';
      throw error;
    }
  }

  async logout(): Promise<void> {
    try {
      await apiRequest<{ authenticated: boolean }>('/auth/logout', { method: 'POST' });
    } catch {
      // 会话已失效时也应当回到登录页。
    }
    persistUser(null);
    this.status = 'anonymous';
    this.user = null;
    this.error = '';
  }

  retry = (): void => {
    void this.loadSession(true);
  };
}

export const auth = new AuthStore();
