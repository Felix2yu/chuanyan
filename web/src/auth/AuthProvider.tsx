import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode
} from 'react';

import { ApiError, apiRequest } from '../api/client';
import type { LoginResponse, MeResponse, SessionUser } from '../api/types';
import { translate } from '../i18n/messages';

type AuthStatus = 'loading' | 'authenticated' | 'anonymous' | 'error';

interface AuthState {
  status: AuthStatus;
  user: SessionUser | null;
  error: string;
}

interface AuthContextValue extends AuthState {
  login: (token: string) => Promise<void>;
  logout: () => Promise<void>;
  retry: () => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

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

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState>({
    status: 'loading',
    user: null,
    error: ''
  });

  const loadSession = useCallback(async (showLoading: boolean) => {
    if (showLoading) {
      setState({ status: 'loading', user: null, error: '' });
    }
    try {
      const me = await apiRequest<MeResponse>('/auth/me');
      const user = mapUser(me);
      persistUser(user);
      setState({ status: 'authenticated', user, error: '' });
    } catch (error) {
      if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
        persistUser(null);
        setState({ status: 'anonymous', user: null, error: '' });
        return;
      }
      // 离线/超时/服务不可达：保留上次会话，继续浏览本地缓存的数据
      const cached = readCachedUser();
      if (cached) {
        setState({ status: 'authenticated', user: cached, error: '' });
        return;
      }
      setState({
        status: 'error',
        user: null,
        error: error instanceof Error ? error.message : translate('auth.sessionFailed')
      });
    }
  }, []);

  useEffect(() => {
    void loadSession(false);
  }, [loadSession]);

  useEffect(() => {
    const handleUnauthorized = () => {
      persistUser(null);
      setState((current) =>
        current.status === 'anonymous' ? current : { status: 'anonymous', user: null, error: '' }
      );
    };
    window.addEventListener('chuanyan:unauthorized', handleUnauthorized);
    return () => window.removeEventListener('chuanyan:unauthorized', handleUnauthorized);
  }, []);

  const login = useCallback(async (token: string) => {
    await apiRequest<LoginResponse>('/auth/login', {
      method: 'POST',
      json: { token }
    });
    try {
      const me = await apiRequest<MeResponse>('/auth/me');
      const user = mapUser(me);
      persistUser(user);
      setState({ status: 'authenticated', user, error: '' });
    } catch (error) {
      persistUser(null);
      setState({ status: 'anonymous', user: null, error: '' });
      throw error;
    }
  }, []);

  const logout = useCallback(async () => {
    try {
      await apiRequest<{ authenticated: boolean }>('/auth/logout', { method: 'POST' });
    } catch {
      // 会话已失效时也应当回到登录页。
    }
    persistUser(null);
    setState({ status: 'anonymous', user: null, error: '' });
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({
      ...state,
      login,
      logout,
      retry: () => void loadSession(true)
    }),
    [state, login, logout, loadSession]
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error('useAuth 必须在 AuthProvider 内使用');
  }
  return context;
}
