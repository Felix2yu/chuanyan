import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import { ApiError, apiRequest } from "../api/client";
import type { LoginResponse, MeResponse, SessionUser } from "../api/types";
import { translate } from "../i18n/messages";

type AuthStatus = "loading" | "authenticated" | "anonymous" | "error";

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

function mapUser(me: MeResponse): SessionUser {
  return {
    name: me.name || translate("auth.defaultAdmin"),
    isAdmin: Boolean(me.is_admin),
    permissions: Array.isArray(me.permissions) ? me.permissions : [],
    topicPatterns: Array.isArray(me.topic_patterns) ? me.topic_patterns : [],
  };
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState>({
    status: "loading",
    user: null,
    error: "",
  });

  const loadSession = useCallback(async (showLoading: boolean) => {
    if (showLoading) {
      setState({ status: "loading", user: null, error: "" });
    }
    try {
      const me = await apiRequest<MeResponse>("/auth/me");
      setState({ status: "authenticated", user: mapUser(me), error: "" });
    } catch (error) {
      if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
        setState({ status: "anonymous", user: null, error: "" });
        return;
      }
      setState({
        status: "error",
        user: null,
        error: error instanceof Error ? error.message : translate("auth.sessionFailed"),
      });
    }
  }, []);

  useEffect(() => {
    void loadSession(false);
  }, [loadSession]);

  useEffect(() => {
    const handleUnauthorized = () => {
      setState((current) =>
        current.status === "anonymous" ? current : { status: "anonymous", user: null, error: "" },
      );
    };
    window.addEventListener("chuanyan:unauthorized", handleUnauthorized);
    return () => window.removeEventListener("chuanyan:unauthorized", handleUnauthorized);
  }, []);

  const login = useCallback(async (token: string) => {
    await apiRequest<LoginResponse>("/auth/login", {
      method: "POST",
      json: { token },
    });
    try {
      const me = await apiRequest<MeResponse>("/auth/me");
      setState({ status: "authenticated", user: mapUser(me), error: "" });
    } catch (error) {
      setState({ status: "anonymous", user: null, error: "" });
      throw error;
    }
  }, []);

  const logout = useCallback(async () => {
    try {
      await apiRequest<{ authenticated: boolean }>("/auth/logout", { method: "POST" });
    } catch {
      // 会话已失效时也应当回到登录页。
    }
    setState({ status: "anonymous", user: null, error: "" });
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({
      ...state,
      login,
      logout,
      retry: () => void loadSession(true),
    }),
    [state, login, logout, loadSession],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error("useAuth 必须在 AuthProvider 内使用");
  }
  return context;
}
