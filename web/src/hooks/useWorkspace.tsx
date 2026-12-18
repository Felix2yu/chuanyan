import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode
} from 'react';

import { apiRequest, checkHealth } from '../api/client';
import type { Overview } from '../api/types';
import { translate } from '../i18n/messages';

export type RequestStatus = 'loading' | 'ready' | 'error';
export type HealthStatus = 'checking' | 'online' | 'offline';

export interface OverviewState {
  status: RequestStatus;
  data: Overview | null;
  error: string;
}

interface WorkspaceContextValue {
  overview: OverviewState;
  health: HealthStatus;
  refreshOverview: () => void;
}

const WorkspaceContext = createContext<WorkspaceContextValue | null>(null);

export function WorkspaceProvider({ children }: { children: ReactNode }) {
  const [overview, setOverview] = useState<OverviewState>({
    status: 'loading',
    data: null,
    error: ''
  });
  const [health, setHealth] = useState<HealthStatus>('checking');

  const refreshOverview = useCallback(async (silent: boolean) => {
    if (!silent) {
      setOverview((current) =>
        current.data ? current : { status: 'loading', data: null, error: '' }
      );
    }
    try {
      const data = await apiRequest<Overview>('/overview');
      setOverview({ status: 'ready', data, error: '' });
    } catch (error) {
      const message =
        error instanceof Error ? error.message : translate('workspace.overviewFailed');
      setOverview((current) =>
        current.data
          ? { ...current, error: message }
          : { status: 'error', data: null, error: message }
      );
    }
  }, []);

  useEffect(() => {
    void refreshOverview(true);
    const timer = window.setInterval(() => void refreshOverview(true), 30_000);
    const handleRefresh = () => void refreshOverview(true);
    window.addEventListener('chuanyan:refresh', handleRefresh);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener('chuanyan:refresh', handleRefresh);
    };
  }, [refreshOverview]);

  useEffect(() => {
    let alive = true;
    const check = async () => {
      const ok = await checkHealth();
      if (alive) {
        setHealth(ok ? 'online' : 'offline');
      }
    };
    void check();
    const timer = window.setInterval(check, 15_000);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, []);

  const value = useMemo<WorkspaceContextValue>(
    () => ({
      overview,
      health,
      refreshOverview: () => void refreshOverview(false)
    }),
    [overview, health, refreshOverview]
  );

  return <WorkspaceContext.Provider value={value}>{children}</WorkspaceContext.Provider>;
}

export function useWorkspace(): WorkspaceContextValue {
  const context = useContext(WorkspaceContext);
  if (!context) {
    throw new Error('useWorkspace 必须在 WorkspaceProvider 内使用');
  }
  return context;
}
